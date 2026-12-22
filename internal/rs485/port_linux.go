//go:build linux

package rs485

import (
	"fmt"
	"syscall"
	"time"
	"unsafe"
)

// termios is the kernel's own struct (NCCS=19).
type termios struct {
	iflag, oflag, cflag, lflag uint32
	line                       uint8
	cc                         [19]uint8
}

const (
	tcsets     = 0x5402
	tcflsh     = 0x540B
	tiocsrs485 = 0x542F

	rs485Enabled   = 1
	rs485RTSOnSend = 2

	byteTime = 87 * time.Microsecond // 10 bits at 115200
)

// Port is the serial port of the RS485 line. The port itself switches between
// sending and receiving.
type Port struct{ fd int }

// Open opens and configures the port.
func Open(dev string) (*Port, error) {
	fd, err := syscall.Open(dev, syscall.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", dev, err)
	}
	t := termios{cflag: syscall.B115200 | syscall.CS8 | syscall.CREAD | syscall.CLOCAL}
	t.cc[syscall.VTIME] = 1 // a read waits up to 0.1 s for the first byte
	mode := [8]uint32{rs485Enabled | rs485RTSOnSend}
	if err = ioctl(fd, tcsets, unsafe.Pointer(&t)); err == nil {
		err = ioctl(fd, tiocsrs485, unsafe.Pointer(&mode))
	}
	if err != nil {
		syscall.Close(fd)
		return nil, fmt.Errorf("set up %s: %w", dev, err)
	}
	return &Port{fd: fd}, nil
}

func ioctl(fd int, req uintptr, arg unsafe.Pointer) error {
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), req, uintptr(arg)); e != 0 {
		return e
	}
	return nil
}

// Send drops what is left of older answers and sends a frame.
func (p *Port) Send(f []byte) error {
	syscall.Syscall(syscall.SYS_IOCTL, uintptr(p.fd), tcflsh, 0) // TCIFLUSH
	n, err := syscall.Write(p.fd, f)
	if err == nil && n != len(f) {
		err = fmt.Errorf("only %d of %d bytes sent", n, len(f))
	}
	time.Sleep(time.Duration(len(f)) * byteTime)
	return err
}

// Read returns what arrives within 0.1 s, possibly nothing.
func (p *Port) Read(b []byte) (int, error) {
	n, err := syscall.Read(p.fd, b)
	if err == syscall.EINTR {
		return 0, nil
	}
	return n, err
}

// Close closes the port.
func (p *Port) Close() error { return syscall.Close(p.fd) }
