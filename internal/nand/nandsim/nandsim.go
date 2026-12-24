// Package nandsim is an in-memory NAND partition for tests. It behaves like
// the real chip where it matters: programming only clears bits, erasing works
// on whole blocks, blocks can be bad or fail, and power can go away after any
// number of write operations.
package nandsim

import (
	"errors"

	"ihc-fw/internal/nand"
)

// ErrPower is returned by every write after the simulated power cut.
var ErrPower = errors.New("simulated power cut")

// ErrIO is a failing block's error.
var ErrIO = errors.New("simulated I/O error")

const (
	pageSize  = 2048
	oobSize   = 64
	pages     = 64
	blockSize = pageSize * pages
)

// Sim implements nand.Dev.
type Sim struct {
	info        nand.Info
	data, oob   []byte
	Bad         map[int]bool
	FailWrite   map[int]bool // programming this block fails
	FailErase   map[int]bool // erasing this block fails
	Stuck       map[int]bool // programming "succeeds" but one bit stays wrong
	Uncorrected map[int]bool // reading this block has uncorrectable errors
	PowerAfter  int          // cut the power after this many writes/erases (0 = never)
	Ops         int          // writes + erases so far
	Erased      map[int]int  // erase count per block
	Marked      []int        // blocks marked bad by the code under test
}

// New returns an erased, writable partition.
func New(name string, blocks int) *Sim {
	s := &Sim{
		info: nand.Info{Name: name, Size: int64(blocks) * blockSize, BlockSize: blockSize, PageSize: pageSize, OOBSize: oobSize, Writable: true},
		data: make([]byte, blocks*blockSize), oob: make([]byte, blocks*pages*oobSize),
		Bad: map[int]bool{}, FailWrite: map[int]bool{}, FailErase: map[int]bool{},
		Stuck: map[int]bool{}, Uncorrected: map[int]bool{}, Erased: map[int]int{},
	}
	erased(s.data)
	erased(s.oob)
	return s
}

// erased sets all bytes to 0xff, in big steps: a loop is very slow with -race.
func erased(b []byte) {
	b[0] = 0xff
	for i := 1; i < len(b); i *= 2 {
		copy(b[i:], b[:i])
	}
}

// SetReadOnly makes the partition read-only.
func (s *Sim) SetReadOnly() { s.info.Writable = false }

// Data is the raw content without OOB.
func (s *Sim) Data() []byte { return s.data }

func (s *Sim) op() error {
	if s.PowerAfter > 0 && s.Ops >= s.PowerAfter {
		return ErrPower
	}
	s.Ops++
	return nil
}

// Info implements nand.Dev.
func (s *Sim) Info() nand.Info { return s.info }

// Close implements nand.Dev.
func (s *Sim) Close() error { return nil }

// ReadBlock implements nand.Dev.
func (s *Sim) ReadBlock(b int, data, oob []byte) (nand.ECC, error) {
	copy(data, s.data[b*blockSize:(b+1)*blockSize])
	copy(oob, s.oob[b*pages*oobSize:(b+1)*pages*oobSize])
	if s.Uncorrected[b] {
		return nand.ECC{Uncorrected: 1}, ErrIO
	}
	return nand.ECC{}, nil
}

// WritePage implements nand.Dev.
func (s *Sim) WritePage(b, pg int, data, oob []byte) error {
	if s.Bad[b] {
		return ErrIO
	}
	if err := s.op(); err != nil {
		return err
	}
	if s.FailWrite[b] {
		return ErrIO
	}
	d := s.data[b*blockSize+pg*pageSize:]
	for i, v := range data {
		d[i] &= v
	}
	if s.Stuck[b] {
		d[7] ^= 1
	}
	o := s.oob[(b*pages+pg)*oobSize:]
	for i, v := range oob {
		if i < 40 {
			o[i] &= v
		}
	}
	// ECC bytes: any value derived from the data, as the driver computes them
	for i := 40; i < oobSize; i++ {
		o[i] = data[i] ^ byte(i)
	}
	return nil
}

// EraseBlock implements nand.Dev.
func (s *Sim) EraseBlock(b int) error {
	if s.Bad[b] {
		return ErrIO
	}
	if err := s.op(); err != nil {
		return err
	}
	if s.FailErase[b] {
		return ErrIO
	}
	s.Erased[b]++
	erased(s.data[b*blockSize : (b+1)*blockSize])
	erased(s.oob[b*pages*oobSize : (b+1)*pages*oobSize])
	return nil
}

// IsBad implements nand.Dev.
func (s *Sim) IsBad(b int) (bool, error) { return s.Bad[b], nil }

// MarkBad implements nand.Dev.
func (s *Sim) MarkBad(b int) error {
	if err := s.op(); err != nil {
		return err
	}
	s.Bad[b] = true
	s.Marked = append(s.Marked, b)
	return nil
}
