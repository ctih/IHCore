// Command rfprobe is the Phase 0 RF-gateway probe for the IHC firmware project.
//
// It opens the Airlink radio coprocessor UART (/dev/ttyS2) and sends the
// getGatewaySWVersion command (TX opcode 32), then reads and decodes the
// reply (RX frame type 160). This proves bidirectional serial comms with the
// STM32 radio gateway from a pure-Go, CGO-free binary — no libRfNative.so, no
// JVM.
//
// Wire framing (reverse-engineered, see ihc-rf-protocol.md):
//
//	STX(0x02) · opcode · [DLE-stuffed payload] · ETX(0x03)
//
// In the payload, a literal 0x02/0x03/0x10 is escaped by a preceding DLE(0x10).
// opcode 32 (0x20) has no payload, so the request is simply: 02 20 03.
// The reply frame type 160 carries: [type=160, major, minor, charCode].
//
// IMPORTANT: /dev/ttyS2 is owned by the stock Java application. Run this only
// while that app is stopped, or it will steal bytes from the live RF link.
//
// The probe configures the serial line itself (38400 8N1, raw) via termios
// ioctls, so it needs no external stty and no cgo.
package main

import (
	"fmt"
	"os"
	"syscall"
	"time"
	"unsafe"
)

const (
	devPath = "/dev/ttyS2"

	stx = 0x02
	etx = 0x03
	dle = 0x10

	opGetGatewaySWVersion = 32
	rxGatewaySWVersion    = 160
)

// Linux asm-generic termios (kernel struct, NCCS=19, 36 bytes). Valid for
// arm/x86 and most arches.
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

	// c_cflag bits (asm-generic/termbits.h)
	b38400 = 0x0000000f // B38400
	cs8    = 0x00000030 // CSIZE = CS8
	cread  = 0x00000080
	clocal = 0x00000800

	// c_cc indices
	vtime = 5
	vmin  = 6
)

// configurePort sets fd to 38400 8N1, fully raw, VMIN=0/VTIME=0 (we poll).
func configurePort(fd int) error {
	var t termios
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), tcgets, uintptr(unsafe.Pointer(&t))); e != 0 {
		return fmt.Errorf("TCGETS: %v", e)
	}
	t.Iflag = 0 // no IXON/ICRNL/ISTRIP etc.
	t.Oflag = 0 // no OPOST
	t.Lflag = 0 // no ICANON/ECHO/ISIG/IEXTEN
	t.Cflag = b38400 | cs8 | cread | clocal
	t.Cc[vmin] = 0
	t.Cc[vtime] = 0
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), tcsets, uintptr(unsafe.Pointer(&t))); e != 0 {
		return fmt.Errorf("TCSETS: %v", e)
	}
	return nil
}

func main() {
	dev := devPath
	if len(os.Args) > 1 {
		dev = os.Args[1]
	}

	// Open non-blocking so an idle/quiet port never wedges the probe.
	fd, err := syscall.Open(dev, syscall.O_RDWR|syscall.O_NOCTTY|syscall.O_NONBLOCK, 0)
	if err != nil {
		fmt.Fprintf(os.Stderr, "open %s: %v\n", dev, err)
		os.Exit(1)
	}
	defer syscall.Close(fd)
	fmt.Printf("opened %s (fd %d)\n", dev, fd)

	if err := configurePort(fd); err != nil {
		fmt.Fprintf(os.Stderr, "configure %s: %v\n", dev, err)
		os.Exit(1)
	}
	fmt.Println("port set 38400 8N1 raw")

	// Drain any stale bytes already sitting in the kernel buffer.
	drain(fd)

	req := []byte{stx, opGetGatewaySWVersion, etx}
	fmt.Printf("TX  %s  (getGatewaySWVersion, opcode 32)\n", hexs(req))
	if _, err := syscall.Write(fd, req); err != nil {
		fmt.Fprintf(os.Stderr, "write: %v\n", err)
		os.Exit(1)
	}

	frame, raw, ok := readFrame(fd, 2*time.Second)
	if len(raw) > 0 {
		fmt.Printf("RX  %s  (raw, %d bytes)\n", hexs(raw), len(raw))
	}
	if !ok {
		fmt.Fprintln(os.Stderr, "no complete frame within timeout")
		os.Exit(2)
	}
	fmt.Printf("frame (de-stuffed) %s\n", hexs(frame))

	if len(frame) == 0 {
		fmt.Fprintln(os.Stderr, "empty frame")
		os.Exit(2)
	}
	typ := frame[0]
	fmt.Printf("frame type %d (0x%02X)\n", typ, typ)

	switch {
	case typ == rxGatewaySWVersion && len(frame) >= 5:
		// De-stuffed frame = [type, payload...]. The payload's first byte is a
		// status/reserved byte (0x00); the version triplet follows it, so with
		// the type at frame[0] the bytes land at frame[2..4]:
		//   major = frame[2], minor = frame[3], patch-char = frame[4]
		// e.g. 00 03 06 64 -> "3.06.d" (matches AIR.R.03.06.04).
		ver := fmt.Sprintf("%d.%02d.%c", frame[2], frame[3], rune(frame[4]))
		fmt.Printf("GATEWAY SOFTWARE VERSION: %s\n", ver)
		fmt.Println("OK: RF gateway answered — serial link proven.")
	default:
		fmt.Printf("unexpected/partial reply (type=%d, len=%d)\n", typ, len(frame))
	}
}

// readFrame collects bytes until an unescaped ETX closes the frame, then
// de-stuffs the content. Returns the de-stuffed frame, the raw bytes seen, and
// whether a complete frame was found before the deadline.
func readFrame(fd int, timeout time.Duration) (frame, raw []byte, ok bool) {
	deadline := time.Now().Add(timeout)
	buf := make([]byte, 256)
	started := false
	escaped := false
	for time.Now().Before(deadline) {
		n, err := syscall.Read(fd, buf)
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
				if b == stx {
					started = true
				}
				continue // skip until STX
			}
			if escaped {
				frame = append(frame, b)
				escaped = false
				continue
			}
			switch b {
			case dle:
				escaped = true
			case etx:
				return frame, raw, true
			case stx:
				// unexpected re-sync: restart the frame
				frame = frame[:0]
			default:
				frame = append(frame, b)
			}
		}
	}
	return frame, raw, false
}

// drain reads and discards whatever is already buffered on the port.
func drain(fd int) {
	buf := make([]byte, 256)
	for {
		n, err := syscall.Read(fd, buf)
		if n <= 0 || err != nil {
			return
		}
	}
}

func hexs(b []byte) string {
	const hexchars = "0123456789abcdef"
	if len(b) == 0 {
		return "(none)"
	}
	out := make([]byte, 0, len(b)*3)
	for i, c := range b {
		if i > 0 {
			out = append(out, ' ')
		}
		out = append(out, hexchars[c>>4], hexchars[c&0x0f])
	}
	return string(out)
}
