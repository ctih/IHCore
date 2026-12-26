package app

import (
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"syscall"
	"unsafe"
)

const (
	ipv6Here = "/proc/net/if_inet6"
	ipv6File = "/usr/lib/ihc/ipv6.ko.gz" // part of the system, so it always fits its kernel
)

// enableIPv6 loads the driver for IPv6, which Matter needs. It stays until the controller
// restarts: Linux cannot take it out again.
func (a *App) enableIPv6() error {
	if _, err := os.Stat(ipv6Here); err == nil {
		return nil
	}
	err := loadPacked(ipv6File)
	if errors.Is(err, os.ErrNotExist) { // an older system: it is in the folder Drivers
		err = a.drv.LibraryLoad("ipv6")
	}
	if err != nil {
		return fmt.Errorf("this system has no IPv6: %w", err)
	}
	log.Print("matter: IPv6 is on")
	return nil
}

func loadPacked(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	b, err := io.ReadAll(z)
	if err != nil {
		return err
	}
	if len(b) == 0 {
		return io.ErrUnexpectedEOF
	}
	none := []byte{0}
	_, _, e := syscall.Syscall(syscall.SYS_INIT_MODULE, uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)), uintptr(unsafe.Pointer(&none[0])))
	if e != 0 && e != syscall.EEXIST {
		return e
	}
	return nil
}
