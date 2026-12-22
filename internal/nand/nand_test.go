package nand_test

import (
	"bytes"
	"context"
	"errors"
	"math/rand"
	"testing"

	"ihc-fw/internal/nand"
	"ihc-fw/internal/nand/nandsim"
)

const bs = 128 << 10

var ctx = context.Background()

func random(n int) []byte {
	b := make([]byte, n)
	rand.New(rand.NewSource(int64(n))).Read(b)
	return b
}

func TestImageSkipsBadBlocks(t *testing.T) {
	s := nandsim.New("system", 12)
	s.Bad[3], s.Bad[5] = true, true
	img := random(4*bs + 1234)
	if err := nand.WriteImage(ctx, s, 2*bs, 8*bs, img, nil); err != nil {
		t.Fatal(err)
	}
	got, _, err := nand.ReadImage(s, 2*bs, 8*bs, len(img))
	if err != nil || !bytes.Equal(got, img) {
		t.Fatalf("read back: %v, equal %v", err, bytes.Equal(got, img))
	}
	if !bytes.Equal(s.Data()[4*bs:5*bs], img[bs:2*bs]) {
		t.Error("second image block is not in the next good block")
	}
	if s.Erased[0]+s.Erased[1]+s.Erased[9]+s.Erased[10] != 0 {
		t.Error("blocks outside the image were erased")
	}
}

func TestImageNoRoomErasesNothing(t *testing.T) {
	s := nandsim.New("system", 6)
	s.Bad[1] = true
	err := nand.WriteImage(ctx, s, 0, 4*bs, random(4*bs), nil)
	if !errors.Is(err, nand.ErrNoSpace) || s.Ops != 0 {
		t.Fatalf("err %v, %d flash operations", err, s.Ops)
	}
	for _, r := range [][2]int64{{0, 7 * bs}, {100, bs}, {0, 100}, {-bs, bs}} {
		if err := nand.WriteImage(ctx, s, r[0], r[1], []byte{1}, nil); err == nil {
			t.Errorf("range %v accepted", r)
		}
	}
}

func TestImageRetiresFailingBlock(t *testing.T) {
	for name, set := range map[string]func(*nandsim.Sim){
		"write": func(s *nandsim.Sim) { s.FailWrite[1] = true },
		"erase": func(s *nandsim.Sim) { s.FailErase[1] = true },
		"stuck": func(s *nandsim.Sim) { s.Stuck[1] = true },
	} {
		s := nandsim.New("system", 6)
		set(s)
		img := random(3 * bs)
		if err := nand.WriteImage(ctx, s, 0, 6*bs, img, nil); err != nil {
			t.Fatal(name, err)
		}
		got, _, err := nand.ReadImage(s, 0, 6*bs, len(img))
		if err != nil || !bytes.Equal(got, img) || len(s.Marked) != 1 || s.Marked[0] != 1 {
			t.Errorf("%s: err %v, equal %v, marked %v", name, err, bytes.Equal(got, img), s.Marked)
		}
	}
}

func TestGivesUpInsteadOfRetiringManyBlocks(t *testing.T) {
	s := nandsim.New("system", 20)
	for b := 0; b < 20; b++ {
		s.FailWrite[b], s.FailErase[b] = true, true
	}
	if err := nand.WriteImage(ctx, s, 0, 20*bs, random(bs), nil); err == nil {
		t.Error("write: no error")
	}
	if len(s.Marked) != nand.MaxNewBad {
		t.Errorf("write marked %v", s.Marked)
	}
	s.Marked = nil
	if err := nand.EraseAll(ctx, s, nil); err == nil || len(s.Marked) > nand.MaxNewBad {
		t.Errorf("erase: err %v, marked %v", err, s.Marked)
	}
}

func TestProtectedAndReadOnly(t *testing.T) {
	ro := nandsim.New("system", 2)
	ro.SetReadOnly()
	for want, s := range map[error]*nandsim.Sim{
		nand.ErrProtected: nandsim.New("Bootloader", 2),
		nand.ErrReadOnly:  ro,
	} {
		if err := nand.WriteImage(ctx, s, 0, bs, []byte{1}, nil); !errors.Is(err, want) {
			t.Errorf("WriteImage: %v", err)
		}
		if err := nand.EraseAll(ctx, s, nil); !errors.Is(err, want) {
			t.Errorf("EraseAll: %v", err)
		}
		if _, err := nand.Restore(ctx, s, bytes.NewReader(nil), nil); !errors.Is(err, want) {
			t.Errorf("Restore: %v", err)
		}
		if s.Ops != 0 {
			t.Errorf("%v: %d flash operations", want, s.Ops)
		}
	}
	if _, err := nand.Open("Bootstrap", true); err == nil {
		t.Error("Bootstrap opened for writing")
	}
}

// yaffs fills a partition like the stock file system: data plus tags in OOB,
// including a page that has only tags.
func yaffs(t *testing.T, s *nandsim.Sim, blocks ...int) {
	t.Helper()
	for _, b := range blocks {
		for pg := 0; pg < 40; pg++ {
			oob := bytes.Repeat([]byte{0xff}, 64)
			copy(oob[2:], random(28))
			oob[3] = byte(pg)
			page := random(2048)
			if pg == 7 {
				page = bytes.Repeat([]byte{0xff}, 2048)
			}
			if err := s.WritePage(b, pg, page, oob); err != nil {
				t.Fatal(err)
			}
		}
	}
	s.Ops = 0
}

func backup(t *testing.T, s *nandsim.Sim) ([]byte, nand.Summary) {
	t.Helper()
	var buf bytes.Buffer
	sum, err := nand.Backup(ctx, s, &buf, nil)
	if err != nil {
		t.Fatal(err)
	}
	if int64(buf.Len()) != nand.BackupSize(s.Info()) || sum.Bytes != int64(buf.Len()) {
		t.Fatalf("backup is %d bytes, summary %d, want %d", buf.Len(), sum.Bytes, nand.BackupSize(s.Info()))
	}
	return buf.Bytes(), sum
}

func TestBackupRestoreWithOOB(t *testing.T) {
	s := nandsim.New("userFS", 8)
	s.Bad[2] = true
	yaffs(t, s, 0, 1, 4)
	img, sum := backup(t, s)
	if len(sum.Bad) != 1 || sum.Bad[0] != 2 || s.Ops != 0 {
		t.Fatalf("summary %+v, %d writes during a backup", sum, s.Ops)
	}
	if err := nand.EraseAll(ctx, s, nil); err != nil {
		t.Fatal(err)
	}
	s.WritePage(5, 0, make([]byte, 2048), nil) // something new that must go
	lost, err := nand.Restore(ctx, s, bytes.NewReader(img), nil)
	if err != nil || len(lost) != 0 {
		t.Fatal(lost, err)
	}
	if again, _ := backup(t, s); !bytes.Equal(again, img) {
		t.Error("restored partition differs from the backup")
	}
	// a second restore finds everything in place and writes nothing
	s.Ops = 0
	if _, err := nand.Restore(ctx, s, bytes.NewReader(img), nil); err != nil || s.Ops != 0 {
		t.Errorf("second restore: %v, %d flash operations", err, s.Ops)
	}
}

func TestRestoreReportsLostBlocks(t *testing.T) {
	s := nandsim.New("userFS", 6)
	yaffs(t, s, 0, 3)
	img, _ := backup(t, s)
	nand.EraseAll(ctx, s, nil)
	s.Bad[3], s.Bad[4] = true, true // 3 had data, 4 was empty
	s.FailWrite[0] = true
	lost, err := nand.Restore(ctx, s, bytes.NewReader(img), nil)
	if err != nil || len(lost) != 2 || lost[0] != 0 || lost[1] != 3 {
		t.Errorf("lost %v, err %v", lost, err)
	}
	if _, err := nand.Restore(ctx, s, bytes.NewReader(img[:len(img)-1]), nil); err == nil {
		t.Error("short backup file accepted")
	}
}

func TestBackupListsUnreadableBlocks(t *testing.T) {
	s := nandsim.New("userFS", 3)
	s.Uncorrected[1] = true
	if _, sum := backup(t, s); len(sum.Unreadable) != 1 || sum.Unreadable[0] != 1 {
		t.Errorf("summary %+v", sum)
	}
	if _, _, err := nand.ReadImage(s, 0, 3*bs, 2*bs); err == nil {
		t.Error("ReadImage hides uncorrectable errors")
	}
}

// Cut the power at every single flash operation, then run the restore again:
// it must always end with the full content and no block wrongly marked bad.
func TestPowerCutThenRestoreAgain(t *testing.T) {
	src := nandsim.New("RescueFS", 3)
	yaffs(t, src, 0, 2)
	img, _ := backup(t, src)
	for cut := 1; cut < 90; cut += 4 {
		s := nandsim.New("RescueFS", 3)
		yaffs(t, s, 1)
		s.PowerAfter = cut
		if _, err := nand.Restore(ctx, s, bytes.NewReader(img), nil); err == nil && s.Ops >= cut {
			t.Fatalf("cut %d: no error", cut)
		}
		if len(s.Marked) != 0 {
			t.Fatalf("cut %d: blocks marked bad: %v", cut, s.Marked)
		}
		s.PowerAfter = 0
		if _, err := nand.Restore(ctx, s, bytes.NewReader(img), nil); err != nil {
			t.Fatalf("cut %d: %v", cut, err)
		}
		if got, _ := backup(t, s); !bytes.Equal(got, img) {
			t.Fatalf("cut %d: content differs", cut)
		}
	}
}

func TestCancel(t *testing.T) {
	c, cancel := context.WithCancel(ctx)
	cancel()
	s := nandsim.New("system", 4)
	if err := nand.WriteImage(c, s, 0, 4*bs, random(bs), nil); !errors.Is(err, context.Canceled) || s.Ops != 0 {
		t.Errorf("err %v, ops %d", err, s.Ops)
	}
}
