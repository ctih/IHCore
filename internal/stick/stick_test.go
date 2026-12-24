package stick

import (
	"bytes"
	"encoding/binary"
	"errors"
	"testing"
)

type entry struct {
	kind        byte
	first, size uint32
}

func mbrOf(es ...entry) []byte {
	b := make([]byte, sector)
	copy(b[440:], "IHC1")
	for i, e := range es {
		p := b[446+16*i:]
		p[4] = e.kind
		binary.LittleEndian.PutUint32(p[8:], e.first)
		binary.LittleEndian.PutUint32(p[12:], e.size)
	}
	b[510], b[511] = 0x55, 0xaa
	return b
}

// The partitions of the image.
var boot, data = entry{0x0e, 2048, 524288}, entry{0x83, 526336, 1048576}

func TestTarget(t *testing.T) {
	const gb = 1 << 30 / sector
	bad := mbrOf(boot, data)
	bad[511] = 0
	for _, c := range []struct {
		name string
		mbr  []byte
		part int
		disk int64
		want int64 // 0 = refused
	}{
		{"16 GB stick", mbrOf(boot, data), 2, 16*gb + 777, 16*gb - 526336},
		{"exactly the image", mbrOf(boot, data), 2, 526336 + 1048576, 1048576},
		{"4 TB disk", mbrOf(boot, data), 2, 4096 * gb, 1<<32 - 526336},
		{"something behind it", mbrOf(boot, data, entry{0x07, 1574912, gb}), 2, 16 * gb, 0},
		{"behind it, first in the table", mbrOf(entry{0x07, 1574912, gb}, data), 2, 16 * gb, 0},
		{"the FAT partition", mbrOf(boot, data), 1, 16 * gb, 0},
		{"another start than the kernel's", mbrOf(boot, entry{0x83, 4096, 100}), 2, 16 * gb, 0},
		{"GPT", mbrOf(entry{0xee, 1, 16*gb - 1}, data), 2, 16 * gb, 0},
		{"a logical partition", mbrOf(boot, data), 7, 16 * gb, 0},
		{"no partition table", bad, 2, 16 * gb, 0},
		{"smaller than its partitions", mbrOf(boot, data), 2, 4096, 0},
	} {
		got, err := target(c.mbr, c.part, 526336, c.disk)
		if got != c.want || (err != nil) != (c.want == 0) {
			t.Errorf("%s: %d, %v, want %d", c.name, got, err, c.want)
		}
	}
}

func TestWithSize(t *testing.T) {
	old := mbrOf(boot, data)
	got := withSize(old, 2, 30_000_000)
	want := mbrOf(boot, entry{0x83, 526336, 30_000_000})
	copy(want[446+16+5:], []byte{0xfe, 0xff, 0xff})
	if !bytes.Equal(got, want) {
		t.Errorf("%x", got[440:])
	}
	if !bytes.Equal(old, mbrOf(boot, data)) {
		t.Error("the original changed")
	}
}

func TestGrower(t *testing.T) {
	size, step, ended, calls := int64(1), make(chan error), make(chan bool), 0
	g := &Grower{
		Done: func(Info, error) { ended <- true },
		read: func(string) Info { return Info{Supported: true, Size: size, Disk: 10, CanGrow: size < 10} },
		grow: func(string) (Info, error) { calls++; return Info{}, <-step },
	}
	if i := g.State(); i.Growing || !i.CanGrow {
		t.Fatalf("before: %+v", i)
	}
	if i := g.Start(); !i.Growing {
		t.Fatalf("started: %+v", i)
	}
	if i := g.Start(); !i.Growing { // pressed twice
		t.Fatalf("again: %+v", i)
	}
	step <- errors.New("no luck")
	<-ended
	if i := g.State(); i.Growing || i.Error != "no luck" || calls != 1 {
		t.Fatalf("failed: %+v, %d calls", i, calls)
	}
	if i := g.Start(); !i.Growing || i.Error != "" {
		t.Fatalf("second try: %+v", i)
	}
	size = 10
	step <- nil
	<-ended
	if i := g.State(); i.Growing || i.CanGrow || i.Error != "" {
		t.Fatalf("done: %+v", i)
	}
	if i := g.Start(); i.Growing || calls != 2 {
		t.Fatalf("nothing left to do: %+v, %d calls", i, calls)
	}
}
