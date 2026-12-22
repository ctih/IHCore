package nand

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"syscall"
	"unsafe"
)

// MTD ioctls (asm-generic encoding, same on ARM and x86).
const (
	memGetInfo     = 0x80204d01 // _IOR('M', 1, struct mtd_info_user)
	memErase       = 0x40084d02 // _IOW('M', 2, struct erase_info_user)
	memGetBadBlock = 0x40084d0b // _IOW('M', 11, __kernel_loff_t)
	memSetBadBlock = 0x40084d0c // _IOW('M', 12, __kernel_loff_t)
	memWrite       = 0xc0304d18 // _IOWR('M', 24, struct mtd_write_req)
	memRead        = 0xc0404d1a // _IOWR('M', 26, struct mtd_read_req), Linux 6.1+

	mtdWriteable   = 0x400
	opsPlaceOOB    = 0
	mtdTypeNAND    = 4
	mtdTypeMLCNAND = 8
)

type mtdInfoUser struct {
	Type      uint8
	_         [3]byte
	Flags     uint32
	Size      uint32
	EraseSize uint32
	WriteSize uint32
	OOBSize   uint32
	_         uint64
}

type mtdWriteReq struct {
	Start, Len, OOBLen uint64
	UsrData, UsrOOB    uint64
	Mode               uint8
	_                  [7]byte
}

type mtdReadReq struct {
	mtdWriteReq
	Uncorrectable uint32
	Corrected     uint32
	MaxBitflips   uint32
	_             uint32
}

type mtdDev struct {
	f    *os.File
	info Info
}

// Partitions lists /proc/mtd as name -> "/dev/mtdN".
func Partitions() (map[string]string, error) {
	f, err := os.Open("/proc/mtd")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return parseProcMTD(f)
}

func parseProcMTD(r io.Reader) (map[string]string, error) {
	out := map[string]string{}
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		// mtd2: 00040000 00020000 "Boot-Env"
		dev, rest, ok := strings.Cut(sc.Text(), ":")
		from, to := strings.Index(rest, `"`), strings.LastIndex(rest, `"`)
		if !ok || !strings.HasPrefix(dev, "mtd") || from < 0 || to <= from {
			continue
		}
		name := rest[from+1 : to]
		if _, dup := out[name]; dup {
			return nil, fmt.Errorf("two flash partitions are named %q", name)
		}
		out[name] = "/dev/" + dev
	}
	return out, sc.Err()
}

// Open opens a partition by name, for reading only unless write is set.
func Open(name string, write bool) (Dev, error) {
	if write && Protected(name) {
		return nil, fmt.Errorf("%s: %w", name, ErrProtected)
	}
	parts, err := Partitions()
	if err != nil {
		return nil, err
	}
	path, ok := parts[name]
	if !ok {
		return nil, fmt.Errorf("no flash partition %q", name)
	}
	mode := os.O_RDONLY
	if write {
		mode = os.O_RDWR
	}
	f, err := os.OpenFile(path, mode, 0)
	if err != nil {
		return nil, err
	}
	d := &mtdDev{f: f}
	var mi mtdInfoUser
	if _, err := d.ioctl(memGetInfo, unsafe.Pointer(&mi)); err != nil {
		f.Close()
		return nil, fmt.Errorf("%s: MEMGETINFO: %w", name, err)
	}
	if (mi.Type != mtdTypeNAND && mi.Type != mtdTypeMLCNAND) || mi.WriteSize != 2048 || mi.OOBSize != 64 || mi.EraseSize != 128<<10 {
		f.Close()
		return nil, fmt.Errorf("%s: unexpected flash: type %d, page %d+%d, block %d", name, mi.Type, mi.WriteSize, mi.OOBSize, mi.EraseSize)
	}
	d.info = Info{
		Name: name, Size: int64(mi.Size), BlockSize: int(mi.EraseSize),
		PageSize: int(mi.WriteSize), OOBSize: int(mi.OOBSize),
		Writable: write && mi.Flags&mtdWriteable != 0,
	}
	return d, nil
}

func (d *mtdDev) ioctl(req uintptr, arg unsafe.Pointer) (uintptr, error) {
	r, _, e := syscall.Syscall(syscall.SYS_IOCTL, d.f.Fd(), req, uintptr(arg))
	if e != 0 {
		return r, e
	}
	return r, nil
}

func (d *mtdDev) Info() Info   { return d.info }
func (d *mtdDev) Close() error { return d.f.Close() }

func (d *mtdDev) check(block int) error {
	if block < 0 || block >= d.info.Blocks() {
		return fmt.Errorf("%s: block %d outside the partition", d.info.Name, block)
	}
	return nil
}

func (d *mtdDev) off(block int) int64 { return int64(block) * int64(d.info.BlockSize) }

func (d *mtdDev) ReadBlock(block int, data, oob []byte) (ECC, error) {
	if err := d.check(block); err != nil {
		return ECC{}, err
	}
	if len(data) != d.info.BlockSize || len(oob) != d.info.pages()*d.info.OOBSize {
		return ECC{}, errors.New("ReadBlock: wrong buffer size")
	}
	var pin runtime.Pinner
	defer pin.Unpin()
	pin.Pin(&data[0])
	pin.Pin(&oob[0])
	req := mtdReadReq{mtdWriteReq: mtdWriteReq{
		Start: uint64(d.off(block)), Len: uint64(len(data)), OOBLen: uint64(len(oob)),
		UsrData: uint64(uintptr(unsafe.Pointer(&data[0]))),
		UsrOOB:  uint64(uintptr(unsafe.Pointer(&oob[0]))),
		Mode:    opsPlaceOOB,
	}}
	_, err := d.ioctl(memRead, unsafe.Pointer(&req))
	ecc := ECC{Corrected: int(req.Corrected), Uncorrected: int(req.Uncorrectable)}
	if err == syscall.EUCLEAN { // bit flips, all corrected
		err = nil
	}
	return ecc, err
}

func (d *mtdDev) WritePage(block, page int, data, oob []byte) error {
	if err := writable(d); err != nil {
		return err
	}
	if err := d.check(block); err != nil {
		return err
	}
	if page < 0 || page >= d.info.pages() || len(data) != d.info.PageSize || (oob != nil && len(oob) != d.info.OOBSize) {
		return errors.New("WritePage: wrong page or buffer size")
	}
	var pin runtime.Pinner
	defer pin.Unpin()
	pin.Pin(&data[0])
	req := mtdWriteReq{
		Start: uint64(d.off(block) + int64(page)*int64(d.info.PageSize)), Len: uint64(len(data)),
		UsrData: uint64(uintptr(unsafe.Pointer(&data[0]))),
		Mode:    opsPlaceOOB,
	}
	if oob != nil {
		pin.Pin(&oob[0])
		req.OOBLen = uint64(len(oob))
		req.UsrOOB = uint64(uintptr(unsafe.Pointer(&oob[0])))
	}
	_, err := d.ioctl(memWrite, unsafe.Pointer(&req))
	return err
}

func (d *mtdDev) EraseBlock(block int) error {
	if err := writable(d); err != nil {
		return err
	}
	if err := d.check(block); err != nil {
		return err
	}
	e := struct{ start, length uint32 }{uint32(d.off(block)), uint32(d.info.BlockSize)}
	_, err := d.ioctl(memErase, unsafe.Pointer(&e))
	return err
}

func (d *mtdDev) IsBad(block int) (bool, error) {
	if err := d.check(block); err != nil {
		return false, err
	}
	off := d.off(block)
	r, err := d.ioctl(memGetBadBlock, unsafe.Pointer(&off))
	return r != 0, err
}

func (d *mtdDev) MarkBad(block int) error {
	if err := writable(d); err != nil {
		return err
	}
	if err := d.check(block); err != nil {
		return err
	}
	off := d.off(block)
	_, err := d.ioctl(memSetBadBlock, unsafe.Pointer(&off))
	return err
}
