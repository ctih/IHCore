// Command spiprobe is the Phase-2 keystone test: can our own userspace process
// OWN the wired-I/O coprocessor over /dev/spidev0.0, with the stock Java app
// stopped? It mirrors the stock driver's SPI setup exactly (reverse-engineered
// from libSpiNative.so + com.schneider.io.spi) and sends the single safest,
// read-only command — GET_IO_BOARD_SW_VERSION — the SPI analogue of how rfprobe
// used getSWVersion to prove the RF link.
//
// Framing (SpiDLL.transmitCommand): STX(0x02) · id · type · data... · ETB(0x17)
// · checksum(=low byte of additive sum STX..ETB), then +50 trailing zero bytes
// (PROLONG_VALUE); the transfer is full-duplex and the coprocessor clocks its
// reply back into the same rx buffer during the padding.
//
// Version command (SpiTransmitter.getIOboardSwVersion): CommandBase(type=-1→0xFF,
// id=52=0x34 SOURCE_GATEWAY_DEST_CONTROLLER, data=[len=1, 1]). Reply is a
// frame from address 0x43 (IHC-controller gateway), explicit-length:
// 02 43 FF <len> [ackByte, frameType=4, 14 version chars] 17 <cksum>.
//
// SPI config (from libSpiNative.so): only MAX_SPEED_HZ is set (= 937500); mode
// defaults to 0, bits-per-word to 8.
//
// NOTHING is written to any output — this only reads the board version.
package main

import (
	"fmt"
	"os"
	"syscall"
	"time"
	"unsafe"
)

const (
	spiDev   = "/dev/spidev0.0"
	spiSpeed = 937500

	// ioctl request codes (ARM, _IOC encoding).
	spiIocWrMode       = 0x40016B01 // _IOW('k',1,__u8)
	spiIocWrBits       = 0x40016B03 // _IOW('k',3,__u8)
	spiIocWrMaxSpeedHz = 0x40046B04 // _IOW('k',4,__u32)
	spiIocMessage1     = 0x40206B00 // _IOW('k',0, sizeof(spi_ioc_transfer)=32)

	stx = 0x02
	etb = 0x17

	prolong = 50
)

// spiIocTransfer mirrors struct spi_ioc_transfer (32 bytes on 32-bit ARM).
type spiIocTransfer struct {
	txBuf       uint64
	rxBuf       uint64
	length      uint32
	speedHz     uint32
	delayUsecs  uint16
	bitsPerWord uint8
	csChange    uint8
	pad         uint32
}

func ioctl(fd int, req uintptr, arg unsafe.Pointer) error {
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), req, uintptr(arg))
	if errno != 0 {
		return errno
	}
	return nil
}

func ioctlByte(fd int, req uintptr, v uint8) {
	if err := ioctl(fd, req, unsafe.Pointer(&v)); err != nil {
		fmt.Printf("  ioctl 0x%08x (=%d) FAILED: %v (errno %d)\n", req, v, err, int(err.(syscall.Errno)))
	} else {
		fmt.Printf("  ioctl 0x%08x set to %d: OK\n", req, v)
	}
}

// buildFrame constructs STX·id·type·data·ETB·checksum (no padding yet).
func buildFrame(id, typ byte, data []byte) []byte {
	pkt := make([]byte, 0, 5+len(data))
	pkt = append(pkt, stx, id, typ)
	pkt = append(pkt, data...)
	pkt = append(pkt, etb)
	var sum int
	for _, b := range pkt {
		sum += int(b)
	}
	pkt = append(pkt, byte(sum))
	return pkt
}

// transfer does one full-duplex SPI_IOC_MESSAGE of len(tx) bytes, with the
// given per-transfer speed_hz and bits_per_word (0 = inherit device default).
func transfer(fd int, tx []byte, speed uint32, bits uint8) ([]byte, error) {
	rx := make([]byte, len(tx))
	tr := spiIocTransfer{
		txBuf:       uint64(uintptr(unsafe.Pointer(&tx[0]))),
		rxBuf:       uint64(uintptr(unsafe.Pointer(&rx[0]))),
		length:      uint32(len(tx)),
		speedHz:     speed,
		bitsPerWord: bits,
	}
	if err := ioctl(fd, spiIocMessage1, unsafe.Pointer(&tr)); err != nil {
		return nil, err
	}
	return rx, nil
}

func hexdump(label string, b []byte) {
	fmt.Printf("%s (%d bytes):\n", label, len(b))
	for i := 0; i < len(b); i += 16 {
		end := i + 16
		if end > len(b) {
			end = len(b)
		}
		fmt.Printf("  %04x:", i)
		for j := i; j < end; j++ {
			fmt.Printf(" %02x", b[j])
		}
		fmt.Println()
	}
}

// findVersionReply scans rx for a 02 43 FF <len> ... 17 <cksum> frame and, if
// valid, returns the ack byte, frame type, and version string.
func findVersionReply(rx []byte) (ok bool, ack, ftype byte, version string) {
	for i := 0; i+4 < len(rx); i++ {
		if rx[i] != 0x02 || rx[i+1] != 0x43 || rx[i+2] != 0xFF {
			continue
		}
		ln := int(rx[i+3])
		dStart := i + 4
		dEnd := dStart + ln
		if dEnd+1 >= len(rx) {
			return false, 0, 0, ""
		}
		if rx[dEnd] != etb {
			continue
		}
		data := rx[dStart:dEnd]
		if len(data) < 2 {
			continue
		}
		ack = data[0]
		ftype = data[1]
		var sb []byte
		for _, c := range data[2:] {
			if c == 0 {
				break
			}
			sb = append(sb, c)
		}
		return true, ack, ftype, string(sb)
	}
	return false, 0, 0, ""
}

func main() {
	fd, err := syscall.Open(spiDev, syscall.O_RDWR, 0)
	if err != nil {
		fmt.Printf("open %s ERROR: %v (is the stock app still holding it?)\n", spiDev, err)
		os.Exit(1)
	}
	defer syscall.Close(fd)
	fmt.Printf("opened %s (fd %d)\n", spiDev, fd)

	sp := uint32(spiSpeed)
	if err := ioctl(fd, spiIocWrMaxSpeedHz, unsafe.Pointer(&sp)); err != nil {
		fmt.Printf("set max speed FAILED: %v\n", err)
		os.Exit(1)
	}
	ioctlByte(fd, spiIocWrBits, 8)

	// IO coprocessor reset line: gpio36 = 1 releases reset (active-low), as
	// controller.sh does at boot. Leave it released.
	setGpio(36, 1)

	// GET_IO_BOARD_SW_VERSION: id=0x34, type=0xFF, data=[len=1, cmd=1].
	frame := buildFrame(0x34, 0xFF, []byte{0x01, 0x01})
	fmt.Printf("version request frame: % x\n\n", frame)

	// The stock driver never sets SPI mode (board default) and gpio104's comms
	// state is ambiguous (boot=1, running=0). Sweep gpio104 in {0,1} x mode 0-3,
	// one full-duplex transfer (frame + 100 pad) each, looking for a 02 43 reply.
	for _, g104 := range []int{0, 1} {
		setGpio(104, g104)
		time.Sleep(20 * time.Millisecond)
		for mode := uint8(0); mode <= 3; mode++ {
			if err := ioctl(fd, spiIocWrMode, unsafe.Pointer(&mode)); err != nil {
				fmt.Printf("gpio104=%d mode %d: set mode FAILED: %v\n", g104, mode, err)
				continue
			}
			tx := append(append([]byte{}, frame...), make([]byte, 100)...)
			rx, err := transfer(fd, tx, 0, 0)
			if err != nil {
				fmt.Printf("gpio104=%d mode %d: transfer FAILED: %v\n", g104, mode, err)
				continue
			}
			if !nonzero(rx) {
				fmt.Printf("gpio104=%d mode %d: all-zero\n", g104, mode)
				continue
			}
			fmt.Printf("gpio104=%d mode %d: NON-ZERO response!\n", g104, mode)
			hexdump("  rx", rx)
			if ok, ack, ft, ver := findVersionReply(rx); ok {
				fmt.Printf("  *** MATCH gpio104=%d mode %d: ack=0x%02x frameType=%d version=%q ***\n", g104, mode, ack, ft, ver)
				fmt.Println("OK")
				os.Exit(0)
			}
		}
	}

	fmt.Println("RESULT: no coprocessor reply (all-zero / no 02 43) across gpio104 x mode. See above.")
	os.Exit(2)
}

// setGpio writes val to /sys/class/gpio/gpioN/value (assumes already exported
// and set to output by controller.sh at boot).
func setGpio(num, val int) {
	path := fmt.Sprintf("/sys/class/gpio/gpio%d/value", num)
	if err := os.WriteFile(path, []byte(fmt.Sprintf("%d", val)), 0); err != nil {
		fmt.Printf("  setGpio %d=%d FAILED: %v\n", num, val, err)
		return
	}
	rb, _ := os.ReadFile(path)
	fmt.Printf("  gpio%d set %d, reads %s", num, val, string(rb))
}

func nonzero(b []byte) bool {
	for _, x := range b {
		if x != 0 {
			return true
		}
	}
	return false
}

func done(mode uint8, method string) {
	fmt.Printf("OK (mode %d, method %s)\n", mode, method)
	os.Exit(0)
}
