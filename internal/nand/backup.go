package nand

import (
	"errors"
	"fmt"
	"os"
)

// OpenBackup opens a partition backup as a read-only Dev. The file holds every
// page followed by its spare bytes, as nanddump and our own backup write it.
func OpenBackup(file, name string, blockSize, pageSize, oobSize int) (Dev, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	raw := int64(blockSize / pageSize * (pageSize + oobSize))
	if err == nil && (st.Size() == 0 || st.Size()%raw != 0) {
		err = fmt.Errorf("%s: %d bytes is not a whole number of blocks", file, st.Size())
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return &backupDev{f: f, buf: make([]byte, raw), info: Info{Name: name, Size: st.Size() / raw * int64(blockSize),
		BlockSize: blockSize, PageSize: pageSize, OOBSize: oobSize}}, nil
}

type backupDev struct {
	f    *os.File
	info Info
	buf  []byte
}

func (d *backupDev) Info() Info                            { return d.info }
func (d *backupDev) Close() error                          { return d.f.Close() }
func (d *backupDev) IsBad(int) (bool, error)               { return false, nil } // read as erased
func (d *backupDev) MarkBad(int) error                     { return ErrReadOnly }
func (d *backupDev) EraseBlock(int) error                  { return ErrReadOnly }
func (d *backupDev) WritePage(_, _ int, _, _ []byte) error { return ErrReadOnly }

func (d *backupDev) ReadBlock(b int, data, oob []byte) (ECC, error) {
	if b < 0 || b >= d.info.Blocks() {
		return ECC{}, errors.New("outside the partition")
	}
	if _, err := d.f.ReadAt(d.buf, int64(b)*int64(len(d.buf))); err != nil {
		return ECC{}, err
	}
	ps, os := d.info.PageSize, d.info.OOBSize
	for p := 0; p*(ps+os) < len(d.buf); p++ {
		page := d.buf[p*(ps+os):]
		if data != nil {
			copy(data[p*ps:(p+1)*ps], page)
		}
		if oob != nil {
			copy(oob[p*os:(p+1)*os], page[ps:])
		}
	}
	return ECC{}, nil
}
