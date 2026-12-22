//go:build linux

// Package rf is the native driver for the IHC Wireless ("Airlink") radio
// gateway — an STM32 coprocessor on a plain UART (/dev/ttyS2, 38400 8N1). It
// replaces libRfNative.so + the Java RF stack with pure Go (CGO-free): it
// configures the serial line via termios ioctls, frames commands, and parses
// the gateway's replies. See memory ihc-rf-protocol for the full protocol, and
// codec.go for the pure framing/addressing/decoding (which this file uses).
//
// Wire framing (DLE byte-stuffing, no checksum):
//
//	STX(0x02) · opcode · [stuffed payload] · ETX(0x03)
//
// NOTE: /dev/ttyS2 is owned by the stock Java app; stop it (and pet the
// watchdog, see cmd/wdpet) before using this driver on the live controller.
package rf

import (
	"fmt"
	"syscall"
	"time"
	"unsafe"
)

// termios mirrors the Linux asm-generic kernel struct (NCCS=19, 36 bytes).
type termios struct {
	Iflag uint32
	Oflag uint32
	Cflag uint32
	Lflag uint32
	Line  uint8
	Cc    [19]uint8
}

const (
	tcgets = 0x5401
	tcsets = 0x5402

	b38400 = 0x0000000f
	cs8    = 0x00000030
	cread  = 0x00000080
	clocal = 0x00000800

	vtime = 5
	vmin  = 6
)

// Port is an open, configured connection to the RF gateway UART.
type Port struct {
	fd int
}

// Open opens dev non-blocking and configures it to 38400 8N1, fully raw.
func Open(dev string) (*Port, error) {
	fd, err := syscall.Open(dev, syscall.O_RDWR|syscall.O_NOCTTY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", dev, err)
	}
	p := &Port{fd: fd}
	if err := p.configure(); err != nil {
		syscall.Close(fd)
		return nil, err
	}
	return p, nil
}

func (p *Port) configure() error {
	var t termios
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, uintptr(p.fd), tcgets, uintptr(unsafe.Pointer(&t))); e != 0 {
		return fmt.Errorf("TCGETS: %v", e)
	}
	t.Iflag, t.Oflag, t.Lflag = 0, 0, 0
	t.Cflag = b38400 | cs8 | cread | clocal
	t.Cc[vmin] = 0
	t.Cc[vtime] = 0
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, uintptr(p.fd), tcsets, uintptr(unsafe.Pointer(&t))); e != 0 {
		return fmt.Errorf("TCSETS: %v", e)
	}
	return nil
}

// Close closes the underlying fd.
func (p *Port) Close() error { return syscall.Close(p.fd) }

// Drain discards any bytes already buffered on the port.
func (p *Port) Drain() {
	buf := make([]byte, 256)
	for {
		n, err := syscall.Read(p.fd, buf)
		if n <= 0 || err != nil {
			return
		}
	}
}

// Command sends one command and reads the next complete reply frame, returning
// the de-stuffed frame ([type, payload...]) and the raw bytes seen.
func (p *Port) Command(opcode byte, payload []byte, timeout time.Duration) (frame, raw []byte, err error) {
	if _, err := syscall.Write(p.fd, encode(opcode, payload)); err != nil {
		return nil, nil, fmt.Errorf("write: %w", err)
	}
	frame, raw, ok := p.readFrame(timeout)
	if !ok {
		return frame, raw, fmt.Errorf("no complete frame within %s", timeout)
	}
	return frame, raw, nil
}

// readFrame collects bytes until an unescaped ETX, then de-stuffs. The returned
// frame includes the type byte at index 0.
func (p *Port) readFrame(timeout time.Duration) (frame, raw []byte, ok bool) {
	deadline := time.Now().Add(timeout)
	buf := make([]byte, 256)
	started, escaped := false, false
	for time.Now().Before(deadline) {
		n, err := syscall.Read(p.fd, buf)
		if err == syscall.EAGAIN || (err == nil && n == 0) {
			time.Sleep(10 * time.Millisecond)
			continue
		}
		if err != nil {
			return frame, raw, false
		}
		for _, b := range buf[:n] {
			raw = append(raw, b)
			if !started {
				if b == STX {
					started = true
				}
				continue
			}
			if escaped {
				frame = append(frame, b)
				escaped = false
				continue
			}
			switch b {
			case DLE:
				escaped = true
			case ETX:
				return frame, raw, true
			case STX:
				frame = frame[:0] // resync
			default:
				frame = append(frame, b)
			}
		}
	}
	return frame, raw, false
}

// write sends a complete wire frame. The gateway answers in the event stream.
func (p *Port) write(frame []byte) error {
	_, err := syscall.Write(p.fd, frame)
	return err
}

// EnterConfig puts the gateway into pairing/config mode (TX opcode 2). While in
// config mode, pressing a wireless device's button makes the gateway emit a
// DEVICE_DETECTED (type 2) frame.
func (p *Port) EnterConfig() error {
	_, err := syscall.Write(p.fd, enterConfigFrame())
	return err
}

// ExitConfig leaves pairing/config mode (TX opcode 3).
func (p *Port) ExitConfig() error {
	_, err := syscall.Write(p.fd, exitConfigFrame())
	return err
}

// DeleteLinks removes all links and scenes for a device (TX opcode 5).
func (p *Port) DeleteLinks(serial uint64) error {
	_, err := syscall.Write(p.fd, deleteLinksFrame(serial))
	return err
}

// ResetFactory factory-resets an individual device (TX opcode 28), unpairing it.
func (p *Port) ResetFactory(serial uint64) error {
	_, err := syscall.Write(p.fd, resetFactoryFrame(serial))
	return err
}

// ReadEvent reads the next device event frame and decodes it. ok=false on timeout
// or an undecodable/unrelated frame.
func (p *Port) ReadEvent(timeout time.Duration) (Event, bool) {
	frame, _, got := p.readFrame(timeout)
	if !got {
		return Event{}, false
	}
	return DecodeEvent(frame)
}

// GetSWVersion queries the gateway software version (e.g. "3.06.d"). The reply
// (type 160) carries [status=0, major, minor, charPatch] after the type byte.
func (p *Port) GetSWVersion(timeout time.Duration) (string, []byte, error) {
	frame, raw, err := p.Command(OpGetGatewaySWVersion, nil, timeout)
	if err != nil {
		return "", raw, err
	}
	if len(frame) < 5 || frame[0] != RxGatewaySWVersion {
		return "", raw, fmt.Errorf("unexpected reply: % x", frame)
	}
	return fmt.Sprintf("%d.%02d.%c", frame[2], frame[3], rune(frame[4])), raw, nil
}

// GetGatewaySerial queries the gateway's 6-byte serial. The reply (type 152)
// carries [status=0, serial[6]] after the type byte; the serial is big-endian.
func (p *Port) GetGatewaySerial(timeout time.Duration) (string, []byte, error) {
	frame, raw, err := p.Command(OpGetGatewaySerial, nil, timeout)
	if err != nil {
		return "", raw, err
	}
	if len(frame) < 8 || frame[0] != RxGatewaySerial {
		return "", raw, fmt.Errorf("unexpected reply: % x", frame)
	}
	serial := frame[2:8]
	return fmt.Sprintf("%02X%02X%02X%02X%02X%02X",
		serial[0], serial[1], serial[2], serial[3], serial[4], serial[5]), raw, nil
}
