package stick

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"unsafe"
)

// disk is the stick below a mounted data area.
type disk struct {
	dev, partDev string // /dev/sda, /dev/sda2
	part         int
	start, size  int64 // partition, in sectors
	total        int64 // disk, in sectors
	mbr          []byte
	want         int64 // partition size after growing
	blockSize    int64 // of the file system
	blocks       int64
}

func number(name string) (int64, error) {
	b, err := os.ReadFile(name)
	if err != nil {
		return 0, err
	}
	return strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
}

// find looks up what dir is mounted from. Only ext4 on a USB or loop disk counts.
func find(dir string) (*disk, error) {
	mounts, err := os.ReadFile("/proc/mounts")
	if err != nil {
		return nil, err
	}
	d := &disk{}
	for _, l := range strings.Split(string(mounts), "\n") {
		if f := strings.Fields(l); len(f) > 2 && f[1] == dir {
			d.partDev = "" // the last mount is the visible one
			if f[2] == "ext4" && (strings.HasPrefix(f[0], "/dev/sd") || strings.HasPrefix(f[0], "/dev/loop")) {
				d.partDev = f[0]
			}
		}
	}
	if d.partDev == "" {
		return nil, errors.New("the data area is not on a USB stick")
	}
	sys, err := filepath.EvalSymlinks("/sys/class/block/" + filepath.Base(d.partDev))
	if err != nil {
		return nil, err
	}
	d.dev = "/dev/" + filepath.Base(filepath.Dir(sys))
	part, err := number(sys + "/partition")
	if err != nil {
		return nil, errLayout
	}
	d.part = int(part)
	for name, to := range map[string]*int64{"/start": &d.start, "/size": &d.size, "/../size": &d.total} {
		if *to, err = number(sys + name); err != nil {
			return nil, err
		}
	}
	if d.mbr, err = readAt(d.dev, 0, sector); err != nil {
		return nil, err
	}
	if d.want, err = target(d.mbr, d.part, d.start, d.total); err != nil {
		return nil, err
	}
	return d, d.readFS()
}

func readAt(name string, at int64, n int) ([]byte, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b := make([]byte, n)
	_, err = f.ReadAt(b, at)
	return b, err
}

// readFS reads the size of the file system from its superblock.
func (d *disk) readFS() error {
	sb, err := readAt(d.partDev, 1024, 1024)
	if err != nil {
		return err
	}
	le := binary.LittleEndian
	if le.Uint16(sb[0x38:]) != 0xef53 || le.Uint32(sb[0x18:]) > 6 {
		return errors.New("not an ext4 file system")
	}
	d.blockSize = 1024 << le.Uint32(sb[0x18:])
	d.blocks = int64(le.Uint32(sb[4:]))
	if le.Uint32(sb[0x60:])&0x80 != 0 { // 64bit
		d.blocks |= int64(le.Uint32(sb[0x150:])) << 32
	}
	return nil
}

func (d *disk) info() Info {
	have := d.blocks * d.blockSize
	return Info{Supported: true, Size: have, Disk: d.total * sector, CanGrow: d.want*sector-have >= worthIt*sector}
}

// Read describes the stick that dir is mounted from. Any other disk is unsupported.
func Read(dir string) Info {
	d, err := find(dir)
	if err != nil {
		return Info{}
	}
	return d.info()
}

// Grow gives the data area the rest of the stick, while it is in use. The partition
// comes first and is on the stick before the file system uses it, so after a power cut
// at any moment everything is still there and Grow can be called again.
func Grow(dir string) (Info, error) {
	d, err := find(dir)
	if err != nil {
		return Info{}, err
	}
	if !d.info().CanGrow {
		return d.info(), nil
	}
	if d.size < d.want {
		if err := d.growPartition(); err != nil {
			return d.info(), fmt.Errorf("partition: %w", err)
		}
	}
	if err := d.growFS(dir); err != nil {
		return d.info(), fmt.Errorf("file system: %w", err)
	}
	syscall.Sync()
	if err := d.readFS(); err != nil {
		return d.info(), err
	}
	if d.info().CanGrow {
		return d.info(), errors.New("the file system did not grow")
	}
	return d.info(), nil
}

func ioctl(f *os.File, req uintptr, arg unsafe.Pointer) error {
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), req, uintptr(arg)); e != 0 {
		return e
	}
	return nil
}

func (d *disk) growPartition() error {
	f, err := os.OpenFile(d.dev, os.O_RDWR|syscall.O_SYNC, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.WriteAt(withSize(d.mbr, d.part, d.want), 0); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	// Tell the kernel, which does not read the table again while it is in use.
	p := struct { // struct blkpg_partition
		start, length int64
		pno           int32
		names         [128]byte
		_             [4]byte
	}{start: d.start * sector, length: d.want * sector, pno: int32(d.part)}
	arg := struct { // struct blkpg_ioctl_arg
		op, flags, datalen int32
		data               unsafe.Pointer
	}{op: 3 /* BLKPG_RESIZE_PARTITION */, datalen: int32(unsafe.Sizeof(p)), data: unsafe.Pointer(&p)}
	const blkpg = 0x1269
	if err := ioctl(f, blkpg, unsafe.Pointer(&arg)); err != nil {
		_, _ = f.WriteAt(d.mbr, 0) // as before
		_ = f.Sync()
		return err
	}
	d.size = d.want
	return nil
}

func (d *disk) growFS(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	blocks := uint64(d.want * sector / d.blockSize)
	const resizeFS = 0x40086610 // EXT4_IOC_RESIZE_FS
	return ioctl(f, resizeFS, unsafe.Pointer(&blocks))
}
