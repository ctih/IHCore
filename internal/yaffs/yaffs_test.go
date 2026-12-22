package yaffs

import (
	"bytes"
	"encoding/binary"
	"testing"

	"ihc-fw/internal/nand/nandsim"
)

// writer builds a file system page by page, as the stock driver logs it.
type writer struct {
	t   *testing.T
	s   *nandsim.Sim
	blk int
	pg  int
	seq uint32
}

func (w *writer) page(data []byte, id, chunk, n uint32) {
	w.t.Helper()
	oob := bytes.Repeat([]byte{0xff}, 64)
	le := binary.LittleEndian
	le.PutUint32(oob[2:], w.seq)
	le.PutUint32(oob[6:], id)
	le.PutUint32(oob[10:], chunk)
	le.PutUint32(oob[14:], n)
	full := bytes.Repeat([]byte{0xff}, 2048)
	copy(full, data)
	if err := w.s.WritePage(w.blk, w.pg, full, oob); err != nil {
		w.t.Fatal(err)
	}
	if w.pg++; w.pg == 64 {
		w.next(w.blk+1, w.seq+1)
	}
}

func (w *writer) next(blk int, seq uint32) { w.blk, w.pg, w.seq = blk, 0, seq }

func (w *writer) hdr(id, typ, parent uint32, name string, size uint32, alias string, equiv, shadows uint32) {
	h := bytes.Repeat([]byte{0xff}, 512)
	le := binary.LittleEndian
	le.PutUint32(h[0:], typ)
	le.PutUint32(h[4:], parent)
	copy(h[10:266], append([]byte(name), 0))
	le.PutUint32(h[268:], 0o100755)
	le.PutUint32(h[272:], 3)
	le.PutUint32(h[276:], 4)
	le.PutUint32(h[284:], 1000)
	le.PutUint32(h[292:], size)
	le.PutUint32(h[296:], equiv)
	copy(h[300:460], append([]byte(alias), 0))
	le.PutUint32(h[504:], shadows)
	w.page(h, id|typ<<28, 0x80000000|parent, size)
}

const none = 0xffffffff

func fill(b byte, n int) []byte { return bytes.Repeat([]byte{b}, n) }

func TestReplay(t *testing.T) {
	s := nandsim.New("userFS", 8)
	s.Bad[1] = true
	w := &writer{t: t, s: s}

	// newest block first on the flash: order must come from the sequence number
	w.next(5, 0x1001)
	w.hdr(256, Dir, 1, "dir", 0, "", 0, none)
	w.hdr(257, File, 256, "a", 0, "", 0, none)
	w.page(fill('1', 2048), 257, 1, 2048)
	w.page(fill('2', 2048), 257, 2, 2048)
	w.page(fill('3', 100), 257, 3, 100)
	w.hdr(257, File, 256, "a", 4196, "", 0, none)
	w.hdr(258, File, 1, "gone", 0, "", 0, none)
	w.hdr(259, Symlink, 256, "sym", 0, "../target", 0, none)
	w.hdr(260, Hardlink, 1, "hard", 0, "", 257, none)
	w.hdr(261, File, 1, "short", 0, "", 0, none)
	w.page(fill('x', 2048), 261, 1, 2048)
	w.page(fill('y', 2048), 261, 2, 2048)
	w.hdr(262, File, 1, "conf", 3, "", 0, none)
	w.page([]byte("old"), 262, 1, 3)
	w.hdr(265, Dir, 256, "sub", 0, "", 0, none)

	w.next(0, 0x1002)
	w.page(fill('B', 2048), 257, 2, 2048)           // a changed in the middle
	w.hdr(258, File, 4, "deleted", 0, "", 0, none)  // gone was deleted
	w.hdr(261, File, 1, "short", 10, "", 0, none)   // cut to 10 bytes ...
	w.hdr(261, File, 1, "short", 5000, "", 0, none) // ... and stretched: a hole
	w.hdr(263, File, 1, "conf.tmp", 3, "", 0, none) // replaced by rename
	w.page([]byte("new"), 263, 1, 3)
	w.hdr(263, File, 1, "conf", 3, "", 0, 262)
	w.hdr(264, File, 256, "tail", 0, "", 0, none) // power cut before the last header
	w.page([]byte("tail"), 264, 1, 4)
	w.page(fill(0, 100), 0x10, 1, 100) // block summary: not an object

	w.next(3, 0x21) // checkpoint block
	w.page(fill(0, 100), 0x20, 1, 100)

	fs, err := Open(s, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"dir": "", "dir/sub": "",
		"dir/a":    string(fill('1', 2048)) + string(fill('B', 2048)) + string(fill('3', 100)),
		"dir/sym":  "-> ../target",
		"dir/tail": "tail",
		"hard":     "=> dir/a",
		"short":    string(fill('x', 2048)) + string(fill(0, 2952)),
		"conf":     "new",
	}
	// yaffs zeroes the rest of the last page when it cuts a file, which logs a
	// new page; this test does not, so the first 2048 bytes of "short" stay.
	es := fs.Entries()
	for _, e := range es {
		got := ""
		switch e.Type {
		case Symlink:
			got = "-> " + e.Link
		case Hardlink:
			got = "=> " + e.Link
		case File:
			var b bytes.Buffer
			if err := fs.WriteTo(&b, e); err != nil {
				t.Fatal(err)
			}
			if got = b.String(); int64(len(got)) != e.Size {
				t.Errorf("%s: %d bytes, size %d", e.Path, len(got), e.Size)
			}
		}
		if w, ok := want[e.Path]; !ok || w != got {
			t.Errorf("%s: unexpected or wrong content (%d bytes)", e.Path, len(got))
		}
		delete(want, e.Path)
		if e.Mode != 0o755 || e.UID != 3 || e.GID != 4 || e.Time != 1000 {
			t.Errorf("%s: attributes %+v", e.Path, e)
		}
	}
	for p := range want {
		t.Error("missing:", p)
	}
	if s.Ops != 0 && s.Erased[0] != 0 {
		t.Error("reading must not erase")
	}
}

func TestNotYaffs(t *testing.T) {
	if _, err := Open(nandsim.New("rootFS", 3), nil); err == nil {
		t.Error("empty flash accepted")
	}
}

func TestUnreadableBlock(t *testing.T) {
	s := nandsim.New("rootFS", 3)
	s.Uncorrected[1] = true
	if _, err := Open(s, nil); err == nil {
		t.Error("uncorrectable block ignored")
	}
}
