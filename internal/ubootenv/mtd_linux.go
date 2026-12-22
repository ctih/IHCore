package ubootenv

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"os"
	"strings"
	"syscall"
	"unsafe"
)

// MTD ioctls (asm-generic encoding, same on ARM and x86).
const (
	memErase       = 0x40084d02 // _IOW('M', 2, struct erase_info_user)
	memGetBadBlock = 0x40084d0b // _IOW('M', 11, __kernel_loff_t)
)

// partNames are the environment partition's names: ours (6.18 DT), stock's.
var partNames = []string{"Boot-Env", "U-Boot_Env"}

// Device finds the environment partition in /proc/mtd, e.g. "/dev/mtd2".
func Device() (string, error) {
	f, err := os.Open("/proc/mtd")
	if err != nil {
		return "", err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		// mtd2: 00040000 00020000 "Boot-Env"
		fs := strings.Fields(sc.Text())
		if len(fs) < 4 || !strings.HasPrefix(fs[0], "mtd") {
			continue
		}
		name := strings.Trim(strings.Join(fs[3:], " "), `"`)
		for _, want := range partNames {
			if name == want {
				if fs[1] != "00040000" || fs[2] != "00020000" {
					return "", fmt.Errorf("%s: size %s erase %s, want 2 x 128 KiB", name, fs[1], fs[2])
				}
				return "/dev/" + strings.TrimSuffix(fs[0], ":"), nil
			}
		}
	}
	return "", errors.New("no U-Boot environment partition in /proc/mtd")
}

// Read returns both raw copies.
func Read(dev string) (raw0, raw1 []byte, err error) {
	f, err := os.Open(dev)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	raw0, raw1 = make([]byte, Size), make([]byte, Size)
	if _, err = f.ReadAt(raw0, 0); err != nil {
		return nil, nil, fmt.Errorf("read copy 0: %w", err)
	}
	if _, err = f.ReadAt(raw1, Size); err != nil {
		return nil, nil, fmt.Errorf("read copy 1: %w", err)
	}
	return raw0, raw1, nil
}

// Get returns the current environment's variables.
func Get() (map[string]string, error) {
	dev, err := Device()
	if err != nil {
		return nil, err
	}
	raw0, raw1, err := Read(dev)
	if err != nil {
		return nil, err
	}
	c0, _ := Decode(raw0)
	c1, _ := Decode(raw1)
	cur := Current(c0, c1)
	if cur < 0 {
		return nil, errors.New("no valid environment copy")
	}
	return []Copy{c0, c1}[cur].Vars, nil
}

// Set applies changes (empty value = delete) by writing the non-current copy,
// like U-Boot's saveenv, and verifies it by reading it back. It reports
// whether anything was written.
func Set(changes map[string]string) (bool, error) {
	dev, err := Device()
	if err != nil {
		return false, err
	}
	raw0, raw1, err := Read(dev)
	if err != nil {
		return false, err
	}
	idx, img, err := Update(raw0, raw1, changes)
	if err != nil || idx < 0 {
		return false, err
	}
	f, err := os.OpenFile(dev, os.O_RDWR, 0)
	if err != nil {
		return false, err
	}
	defer f.Close()
	off := int64(idx) * Size
	fd := f.Fd()
	if r, _, e := syscall.Syscall(syscall.SYS_IOCTL, fd, memGetBadBlock, uintptr(unsafe.Pointer(&off))); e != 0 {
		return false, fmt.Errorf("bad-block check: %v", e)
	} else if r != 0 {
		return false, fmt.Errorf("environment copy %d is on a bad block", idx)
	}
	erase := struct{ start, length uint32 }{uint32(off), Size}
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, fd, memErase, uintptr(unsafe.Pointer(&erase))); e != 0 {
		return false, fmt.Errorf("erase copy %d: %v", idx, e)
	}
	if _, err := f.WriteAt(img, off); err != nil {
		return true, fmt.Errorf("write copy %d: %w", idx, err)
	}
	back := make([]byte, Size)
	if _, err := f.ReadAt(back, off); err != nil {
		return true, fmt.Errorf("read back copy %d: %w", idx, err)
	}
	if !bytes.Equal(back, img) {
		return true, fmt.Errorf("copy %d does not read back as written", idx)
	}
	return true, nil
}
