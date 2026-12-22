// Package nand reads, writes, backs up and restores the controller's internal
// NAND flash (128 MiB, 2 KiB pages with 64 bytes OOB, 128 KiB erase blocks)
// through the kernel's MTD character devices.
//
// Two kinds of content live there and need different handling:
//
//   - Raw images (boot script, kernels, initramfs) are written front to back,
//     skipping bad blocks, because U-Boot's "nand read" skips them the same way
//     (WriteImage / ReadImage).
//   - Whole partitions are backed up and restored block by block, including the
//     OOB bytes: the stock file system (yaffs2) keeps its block and file numbers
//     there, so a copy without OOB cannot be restored (Backup / Restore).
//
// Every write is read back and compared. The boot loader partitions are refused
// for writing by name, whatever the kernel would allow.
package nand

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
)

// Info is the geometry of a partition.
type Info struct {
	Name      string
	Size      int64
	BlockSize int
	PageSize  int
	OOBSize   int
	Writable  bool
}

// Blocks is the number of erase blocks.
func (i Info) Blocks() int { return int(i.Size / int64(i.BlockSize)) }

func (i Info) pages() int { return i.BlockSize / i.PageSize }

// ECC counts what the error correction did during reads.
type ECC struct {
	Corrected   int
	Uncorrected int
}

func (e *ECC) add(o ECC) { e.Corrected += o.Corrected; e.Uncorrected += o.Uncorrected }

// Dev is one MTD partition. Block and page numbers are relative to it.
type Dev interface {
	Info() Info
	// ReadBlock fills data (BlockSize) and oob (pages*OOBSize) with ECC applied.
	// Uncorrectable errors are reported in ECC and as an error; the buffers then
	// hold the data as read.
	ReadBlock(block int, data, oob []byte) (ECC, error)
	// WritePage programs one erased page. oob may be nil; its ECC bytes are
	// replaced by freshly computed ones.
	WritePage(block, page int, data, oob []byte) error
	EraseBlock(block int) error
	IsBad(block int) (bool, error)
	MarkBad(block int) error
	Close() error
}

// protected partitions are never written: with a damaged boot loader neither
// the stick nor anything else can start the box.
var protected = map[string]bool{"Bootstrap": true, "Bootloader": true}

// Protected reports whether a partition must never be written.
func Protected(name string) bool { return protected[name] }

// MaxNewBad limits how many blocks one operation may retire. More failures
// than this mean something else is wrong (driver, power), and marking blocks
// bad cannot be undone.
const MaxNewBad = 2

// Errors callers may want to tell apart.
var (
	ErrProtected = errors.New("boot loader partition: writing is never allowed")
	ErrReadOnly  = errors.New("partition is read-only")
	ErrNoSpace   = errors.New("image does not fit (bad blocks included)")
)

// Progress reports bytes done of a total; nil is allowed.
type Progress func(done, total int64)

func (p Progress) call(d, t int64) {
	if p != nil {
		p(d, t)
	}
}

func writable(d Dev) error {
	in := d.Info()
	if Protected(in.Name) {
		return fmt.Errorf("%s: %w", in.Name, ErrProtected)
	}
	if !in.Writable {
		return fmt.Errorf("%s: %w", in.Name, ErrReadOnly)
	}
	return nil
}

func isFF(b []byte) bool {
	for _, v := range b {
		if v != 0xff {
			return false
		}
	}
	return true
}

func fillFF(b []byte) {
	for i := range b {
		b[i] = 0xff
	}
}

// BadBlocks lists the partition's bad blocks.
func BadBlocks(d Dev) ([]int, error) {
	var bad []int
	for b := 0; b < d.Info().Blocks(); b++ {
		is, err := d.IsBad(b)
		if err != nil {
			return nil, fmt.Errorf("bad-block check of block %d: %w", b, err)
		}
		if is {
			bad = append(bad, b)
		}
	}
	return bad, nil
}

// retirer marks failing blocks bad, up to MaxNewBad per operation.
type retirer struct {
	d Dev
	n int
}

func (r *retirer) retire(b int, cause error) error {
	name := r.d.Info().Name
	if r.n++; r.n > MaxNewBad {
		return fmt.Errorf("%s: too many failing blocks, giving up: %w", name, cause)
	}
	if err := r.d.MarkBad(b); err != nil {
		return fmt.Errorf("%s block %d failed (%v) and could not be marked bad: %w", name, b, cause, err)
	}
	return nil
}

// span checks a block-aligned byte range and returns it in blocks.
func span(in Info, off, limit int64) (first, end int, err error) {
	bs := int64(in.BlockSize)
	if off < 0 || limit <= 0 || off%bs != 0 || limit%bs != 0 || off+limit > in.Size {
		return 0, 0, fmt.Errorf("%s: range 0x%x+0x%x is outside the partition or not block-aligned", in.Name, off, limit)
	}
	return int(off / bs), int((off + limit) / bs), nil
}

// CheckRoom reports whether an image of size bytes fits the slot
// [off, off+limit) with its bad blocks skipped. It changes nothing.
func CheckRoom(d Dev, off, limit int64, size int) error {
	in := d.Info()
	first, end, err := span(in, off, limit)
	if err != nil {
		return err
	}
	need, good := (size+in.BlockSize-1)/in.BlockSize, 0
	for b := first; b < end; b++ {
		is, err := d.IsBad(b)
		if err != nil {
			return err
		}
		if !is {
			good++
		}
	}
	if good < need {
		return fmt.Errorf("%s at 0x%x: %w: needs %d blocks, %d usable", in.Name, off, ErrNoSpace, need, good)
	}
	return nil
}

// WriteImage writes img into the slot [off, off+limit), skipping bad blocks,
// and verifies every block by reading it back. A block that fails twice is
// marked bad and its data goes to the next one. Blocks of the slot behind the
// image are left as they are.
func WriteImage(ctx context.Context, d Dev, off, limit int64, img []byte, p Progress) error {
	if err := writable(d); err != nil {
		return err
	}
	if len(img) == 0 {
		return errors.New("empty image")
	}
	// Check the room before the first erase.
	if err := CheckRoom(d, off, limit, len(img)); err != nil {
		return err
	}
	in := d.Info()
	b, end, err := span(in, off, limit)
	if err != nil {
		return err
	}
	bad := retirer{d: d}
	data := make([]byte, in.BlockSize)
	for pos := 0; pos < len(img); b++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		if b >= end {
			return fmt.Errorf("%s at 0x%x: %w", in.Name, off, ErrNoSpace)
		}
		is, err := d.IsBad(b)
		if err != nil {
			return err
		}
		if is {
			continue
		}
		fillFF(data)
		n := copy(data, img[pos:])
		if err := putBlock(d, b, data, nil); err != nil {
			if err := bad.retire(b, err); err != nil {
				return err
			}
			continue
		}
		pos += n
		p.call(int64(pos), int64(len(img)))
	}
	return nil
}

// ReadImage reads size bytes from the slot [off, off+limit) the way U-Boot's
// "nand read" does: bad blocks are skipped.
func ReadImage(d Dev, off, limit int64, size int) ([]byte, ECC, error) {
	in := d.Info()
	var ecc ECC
	b, end, err := span(in, off, limit)
	if err != nil {
		return nil, ecc, err
	}
	out := make([]byte, 0, size)
	buf, oob := make([]byte, in.BlockSize), make([]byte, in.pages()*in.OOBSize)
	for ; len(out) < size; b++ {
		if b >= end {
			return nil, ecc, fmt.Errorf("%s at 0x%x: slot ends before %d bytes", in.Name, off, size)
		}
		is, err := d.IsBad(b)
		if err != nil {
			return nil, ecc, err
		}
		if is {
			continue
		}
		e, err := d.ReadBlock(b, buf, oob)
		ecc.add(e)
		if err != nil {
			return nil, ecc, fmt.Errorf("%s block %d: %w", in.Name, b, err)
		}
		out = append(out, buf[:min(len(buf), size-len(out))]...)
	}
	return out, ecc, nil
}

// putBlock erases, programs and verifies one block, with one retry. Pages that
// are completely empty are left erased.
func putBlock(d Dev, b int, data, oob []byte) (err error) {
	for try := 0; try < 2; try++ {
		if err = putBlockOnce(d, b, data, oob); err == nil {
			return nil
		}
	}
	return err
}

func putBlockOnce(d Dev, b int, data, oob []byte) error {
	in := d.Info()
	if err := d.EraseBlock(b); err != nil {
		return fmt.Errorf("erase block %d: %w", b, err)
	}
	for pg := 0; pg < in.pages(); pg++ {
		pd := data[pg*in.PageSize : (pg+1)*in.PageSize]
		var po []byte
		if oob != nil {
			po = oob[pg*in.OOBSize : (pg+1)*in.OOBSize]
		}
		if isFF(pd) && isFF(po) {
			continue
		}
		if err := d.WritePage(b, pg, pd, po); err != nil {
			return fmt.Errorf("write block %d page %d: %w", b, pg, err)
		}
	}
	return verifyBlock(d, b, data, oob)
}

// The part of a page's 64 OOB bytes that belongs to the file system. Bytes 0-1
// are the bad-block marker, 40-63 the ECC, which is computed on writing.
const oobUserFrom, oobUserTo = 2, 40

func verifyBlock(d Dev, b int, data, oob []byte) error {
	in := d.Info()
	gotData, gotOOB := make([]byte, in.BlockSize), make([]byte, in.pages()*in.OOBSize)
	if _, err := d.ReadBlock(b, gotData, gotOOB); err != nil {
		return fmt.Errorf("read back block %d: %w", b, err)
	}
	if !bytes.Equal(gotData, data) {
		return fmt.Errorf("block %d does not read back as written", b)
	}
	if oob == nil {
		return nil
	}
	for pg := 0; pg < in.pages(); pg++ {
		from, to := pg*in.OOBSize+oobUserFrom, pg*in.OOBSize+oobUserTo
		if !bytes.Equal(gotOOB[from:to], oob[from:to]) {
			return fmt.Errorf("block %d page %d: OOB does not read back as written", b, pg)
		}
	}
	return nil
}

// EraseAll erases every good block of the partition. A block that cannot be
// erased is marked bad, within MaxNewBad.
func EraseAll(ctx context.Context, d Dev, p Progress) error {
	if err := writable(d); err != nil {
		return err
	}
	in, bad := d.Info(), retirer{d: d}
	for b := 0; b < in.Blocks(); b++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		is, err := d.IsBad(b)
		if err != nil {
			return err
		}
		if !is {
			if err := d.EraseBlock(b); err != nil {
				if err := bad.retire(b, err); err != nil {
					return err
				}
			}
		}
		p.call(int64(b+1)*int64(in.BlockSize), in.Size)
	}
	return nil
}

// Summary describes a partition backup.
type Summary struct {
	Bad        []int `json:"bad,omitempty"`        // blocks marked bad (stored as 0xFF)
	Unreadable []int `json:"unreadable,omitempty"` // blocks with uncorrectable errors
	Corrected  int   `json:"corrected"`            // bits the ECC repaired
	Bytes      int64 `json:"bytes"`                // bytes written to the file
}

// BackupSize is the file size Backup produces for a partition.
func BackupSize(in Info) int64 {
	return int64(in.Blocks()) * int64(in.pages()) * int64(in.PageSize+in.OOBSize)
}

// Backup streams the whole partition to w as "page data, page OOB" repeated,
// the layout of `nanddump --oob`. Bad blocks are stored as 0xFF so that block
// numbers stay the same. A block with uncorrectable errors is stored as read
// and listed in the summary.
func Backup(ctx context.Context, d Dev, w io.Writer, p Progress) (Summary, error) {
	in := d.Info()
	var s Summary
	data, oob := make([]byte, in.BlockSize), make([]byte, in.pages()*in.OOBSize)
	out := make([]byte, len(data)+len(oob))
	for b := 0; b < in.Blocks(); b++ {
		if err := ctx.Err(); err != nil {
			return s, err
		}
		is, err := d.IsBad(b)
		if err != nil {
			return s, fmt.Errorf("%s: bad-block check of block %d: %w", in.Name, b, err)
		}
		if is {
			s.Bad = append(s.Bad, b)
			fillFF(out)
		} else {
			e, err := d.ReadBlock(b, data, oob)
			s.Corrected += e.Corrected
			if e.Uncorrected > 0 {
				s.Unreadable = append(s.Unreadable, b)
			} else if err != nil {
				return s, fmt.Errorf("%s block %d: %w", in.Name, b, err)
			}
			interleave(in, out, data, oob)
		}
		n, err := w.Write(out)
		s.Bytes += int64(n)
		if err != nil {
			return s, err
		}
		p.call(int64(b+1)*int64(in.BlockSize), in.Size)
	}
	return s, nil
}

func interleave(in Info, out, data, oob []byte) {
	st := in.PageSize + in.OOBSize
	for pg := 0; pg < in.pages(); pg++ {
		copy(out[pg*st:], data[pg*in.PageSize:(pg+1)*in.PageSize])
		copy(out[pg*st+in.PageSize:], oob[pg*in.OOBSize:(pg+1)*in.OOBSize])
	}
}

func deinterleave(in Info, buf, data, oob []byte) {
	st := in.PageSize + in.OOBSize
	for pg := 0; pg < in.pages(); pg++ {
		copy(data[pg*in.PageSize:(pg+1)*in.PageSize], buf[pg*st:])
		copy(oob[pg*in.OOBSize:(pg+1)*in.OOBSize], buf[pg*st+in.PageSize:])
	}
}

// Restore writes a Backup stream back, block for block, and verifies it.
// Blocks that already hold the wanted content are left alone, so a second run
// after an interruption only does the rest. It returns the blocks whose content
// could not be placed because the block has gone bad since the backup; their
// data is not moved, since the position of raw images matters to the boot
// loader.
func Restore(ctx context.Context, d Dev, r io.Reader, p Progress) (lost []int, err error) {
	if err := writable(d); err != nil {
		return nil, err
	}
	in, bad := d.Info(), retirer{d: d}
	data, oob := make([]byte, in.BlockSize), make([]byte, in.pages()*in.OOBSize)
	buf := make([]byte, len(data)+len(oob))
	for b := 0; b < in.Blocks(); b++ {
		if err := ctx.Err(); err != nil {
			return lost, err
		}
		if _, err := io.ReadFull(r, buf); err != nil {
			return lost, fmt.Errorf("%s: backup file ends at block %d: %w", in.Name, b, err)
		}
		deinterleave(in, buf, data, oob)
		is, err := d.IsBad(b)
		if err != nil {
			return lost, err
		}
		empty := isFF(data) && isFF(oob)
		switch {
		case is:
			if !empty {
				lost = append(lost, b)
			}
		case verifyBlock(d, b, data, oob) == nil:
			// already right
		default:
			if err := putBlock(d, b, data, oob); err != nil {
				if err := bad.retire(b, err); err != nil {
					return lost, err
				}
				if !empty {
					lost = append(lost, b)
				}
			}
		}
		p.call(int64(b+1)*int64(in.BlockSize), in.Size)
	}
	return lost, nil
}
