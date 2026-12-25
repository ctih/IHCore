//go:build linux

package spi

import (
	"fmt"
	"os"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

// spidev ioctl request codes (ARM, _IOC encoding) and the controller's SPI clock,
// confirmed from libSpiNative.so (see memory ihc-wired-spi / cmd/spiprobe).
const (
	spiIocWrBits       = 0x40016B03 // _IOW('k',3,__u8)
	spiIocWrMaxSpeedHz = 0x40046B04 // _IOW('k',4,__u32)
	spiIocMessage1     = 0x40206B00 // _IOW('k',0, sizeof(spi_ioc_transfer)=32)

	spiSpeed = 937500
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
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), req, uintptr(arg)); e != 0 {
		return e
	}
	return nil
}

// Dev is an open connection to the wired-I/O coprocessor on a spidev node.
type Dev struct {
	fd int
}

// Open opens the spidev node and configures the clock + word size. It does NOT
// set the SPI mode (the board default is used — forcing a mode breaks the link,
// per the reverse-engineering), and it assumes the coprocessor reset line was
// released at boot (controller.sh / fw_loader).
func Open(dev string) (*Dev, error) {
	fd, err := syscall.Open(dev, syscall.O_RDWR, 0)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w (stock app still holding it?)", dev, err)
	}
	sp := uint32(spiSpeed)
	if err := ioctl(fd, spiIocWrMaxSpeedHz, unsafe.Pointer(&sp)); err != nil {
		syscall.Close(fd)
		return nil, fmt.Errorf("set max speed: %w", err)
	}
	bits := uint8(8)
	if err := ioctl(fd, spiIocWrBits, unsafe.Pointer(&bits)); err != nil {
		syscall.Close(fd)
		return nil, fmt.Errorf("set bits: %w", err)
	}
	return &Dev{fd: fd}, nil
}

// Close closes the device.
func (d *Dev) Close() error { return syscall.Close(d.fd) }

// transfer does one full-duplex SPI_IOC_MESSAGE of len(tx) bytes. Per-transfer
// speed/bits are 0 (inherit the device defaults) — setting them non-zero returns
// ENOPROTOOPT on this controller.
func (d *Dev) transfer(tx []byte) ([]byte, error) {
	rx := make([]byte, len(tx))
	tr := spiIocTransfer{
		txBuf:  uint64(uintptr(unsafe.Pointer(&tx[0]))),
		rxBuf:  uint64(uintptr(unsafe.Pointer(&rx[0]))),
		length: uint32(len(tx)),
	}
	if err := ioctl(d.fd, spiIocMessage1, unsafe.Pointer(&tr)); err != nil {
		return nil, err
	}
	return rx, nil
}

// command sends a framed packet (with the 50-byte reply padding) and returns the
// raw rx buffer, in which the coprocessor's reply is clocked back.
func (d *Dev) command(pkt []byte) ([]byte, error) {
	return d.transfer(Prolong(pkt))
}

// Version reads the IO board software version (safe, read-only).
func (d *Dev) Version() (string, error) {
	rx, err := d.command(VersionFrame())
	if err != nil {
		return "", err
	}
	data, ok := ExtractGatewayReply(rx)
	if !ok || len(data) < 3 {
		return "", fmt.Errorf("no version reply (rx % x)", rx)
	}
	// data = [ack, frameType, version chars...]
	return strings.TrimRight(string(data[2:]), "\x00 "), nil
}

// GetInputs reads the 128-input bitmap.
func (d *Dev) GetInputs() ([16]byte, error) { return d.status(GetInputsFrame(), subInputStatus) }

// GetOutputs reads the picture of the 128 outputs as the board drives them.
func (d *Dev) GetOutputs() ([16]byte, error) { return d.status(GetOutputsFrame(), subOutputStatus) }

func (d *Dev) status(pkt []byte, kind byte) ([16]byte, error) {
	rx, err := d.command(pkt)
	if err != nil {
		return [16]byte{}, err
	}
	data, ok := ExtractGatewayReply(rx)
	if !ok {
		return [16]byte{}, errSilent
	}
	b, ok := StatusBitmap(data, kind)
	if !ok {
		return [16]byte{}, fmt.Errorf("unexpected reply % x", data)
	}
	return b, nil
}

// SetOutputs switches all 128 outputs to the given picture.
func (d *Dev) SetOutputs(picture [16]byte) error {
	return d.change(SetOutputsFrame(picture), acked)
}

// SetOutput switches one output.
func (d *Dev) SetOutput(point int, on bool) error {
	return d.change(SetOutputFrame(point, on), ackedOne)
}

// SetSensors tells the board which inputs have a sensor.
func (d *Dev) SetSensors(points [16]byte) error {
	return d.change(SetSensorsFrame(points), ackedSensors)
}

// ReadSensor returns what the sensor on an input measured last, not decoded.
func (d *Dev) ReadSensor(point int) ([]byte, error) {
	rx, err := d.command(ReadSensorFrame(point))
	if err != nil {
		return nil, err
	}
	reply, ok := ExtractGatewayReply(rx)
	if !ok {
		return nil, errSilent
	}
	data, ok := SensorData(reply, point)
	if !ok {
		return nil, fmt.Errorf("unexpected reply % x", reply)
	}
	return data, nil
}

func (d *Dev) change(pkt []byte, acked func([]byte) bool) error {
	rx, err := d.command(pkt)
	if err != nil {
		return err
	}
	data, ok := ExtractGatewayReply(rx)
	if !ok {
		return errSilent
	}
	if !acked(data) {
		return fmt.Errorf("not accepted: % x", data)
	}
	return nil
}

// Reset restarts the board's processor (PA4, active low), as the stock software
// does at start and whenever the board stays silent. The pin has another number
// under the stock kernel, which counts GPIOs from 32.
func (d *Dev) Reset() error {
	const dir = "/sys/class/gpio/"
	n := "4"
	if _, err := os.Stat(dir + "gpiochip32"); err == nil {
		if _, err := os.Stat(dir + "gpiochip0"); err != nil {
			n = "36"
		}
	}
	pin := dir + "gpio" + n + "/direction"
	if _, err := os.Stat(pin); err != nil {
		if err := os.WriteFile(dir+"export", []byte(n), 0); err != nil {
			return err
		}
	}
	if err := os.WriteFile(pin, []byte("low"), 0); err != nil {
		return err
	}
	time.Sleep(50 * time.Millisecond)
	return os.WriteFile(pin, []byte("high"), 0)
}
