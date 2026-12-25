// Package spi is the native driver for the IHC wired-I/O coprocessor on
// /dev/spidev0.0 (128 digital inputs + 128 digital outputs). It replaces
// libSpiNative.so + com.schneider.io.spi with pure Go. See memory ihc-wired-spi.
//
// This file is the pure protocol codec (framing, checksum, output bitmaps, reply
// parsing); it builds and unit-tests on any platform. The spidev transport and
// the driver adapter are in the *_linux.go files.
//
// Frame (SpiDLL.transmitCommand): STX(0x02) · id · type · data... · ETB(0x17) ·
// checksum, where checksum = low byte of the additive sum of every byte from STX
// through ETB. Host commands use id=0x34 (SOURCE_GATEWAY_DEST_CONTROLLER) and
// type=0xFF (new frame format): 02 34 FF. Swapped, the checksum still fits but
// the board ignores the frame without a word. For the SPI transfer 50 trailing zero bytes
// are appended (PROLONG_VALUE) so the coprocessor clocks its reply back during
// the padding of the same full-duplex transfer.
package spi

const (
	STX = 0x02
	ETB = 0x17

	idHost      = 0x34 // SOURCE_GATEWAY_DEST_CONTROLLER (52)
	typeCommand = 0xFF // new frame format, explicit length

	addrController = 0x12 // frames to the wired controller
	addrGateway    = 0x43 // frames FROM the IHC-controller coprocessor

	prolong = 50 // trailing zero bytes appended for the full-duplex reply

	// cmd codes (low 5 bits of data[1]); see SpiTransmitter.
	cmdVersion       = 1
	cmdChangeOutput  = 2 // one output; the stock software does not use it
	cmdChangeOutputs = 3
	cmdGetOutputs    = 4
	cmdGetInputs     = 5
	cmdSetSensors    = 8 // which inputs have a sensor
	cmdReadSensor    = 9

	// reply subtypes (after the ack byte); see SpiReceiver dispatch.
	subInputStatus  = 0
	subOutputStatus = 1
	subTempSensors  = 5
	subErrors       = 6
)

// checksum is the low byte of the additive sum of b.
func checksum(b []byte) byte {
	sum := 0
	for _, x := range b {
		sum += int(x)
	}
	return byte(sum)
}

// frame wraps a data payload as STX·id·type·data·ETB·checksum (no padding).
func frame(data []byte) []byte {
	pkt := make([]byte, 0, 5+len(data))
	pkt = append(pkt, STX, idHost, typeCommand)
	pkt = append(pkt, data...)
	pkt = append(pkt, ETB)
	pkt = append(pkt, checksum(pkt))
	return pkt
}

// cmdData builds a data payload [len, (0<<5)|cmd, params...] (responseValue 0 —
// the fire-and-forget path). len = bytes after the len byte.
func cmdData(cmd byte, params ...byte) []byte {
	data := make([]byte, 0, 2+len(params))
	data = append(data, byte(1+len(params)), cmd)
	data = append(data, params...)
	return data
}

// VersionFrame is GET_IO_BOARD_SW_VERSION (the safe read-only probe).
func VersionFrame() []byte { return frame(cmdData(cmdVersion)) }

// GetInputsFrame is GET_INPUT_ARRAY.
func GetInputsFrame() []byte { return frame(cmdData(cmdGetInputs)) }

// GetOutputsFrame is GET_OUTPUT_ARRAY.
func GetOutputsFrame() []byte { return frame(cmdData(cmdGetOutputs)) }

// SetOutputsFrame is CHANGE_OUTPUTS the way the stock software uses it: always
// with setClear=1 and the COMPLETE picture, all 128 outputs (SetWiredOutput fills
// in the outputs that did not change). An output missing from the picture goes off.
func SetOutputsFrame(picture [16]byte) []byte {
	return frame(cmdData(cmdChangeOutputs, append([]byte{1}, picture[:]...)...))
}

// SetOutputFrame switches one output (1-based point) and leaves the others alone.
func SetOutputFrame(point int, on bool) []byte {
	v := byte(0)
	if on {
		v = 1
	}
	return frame(cmdData(cmdChangeOutput, byte(point-1), v))
}

// SetSensorsFrame tells the board which inputs (1-based points) have a sensor.
func SetSensorsFrame(points [16]byte) []byte {
	return frame(cmdData(cmdSetSensors, points[:]...))
}

// ReadSensorFrame asks for what the sensor on an input (1-based point) measures.
func ReadSensorFrame(point int) []byte {
	return frame(cmdData(cmdReadSensor, byte(point-1)))
}

// SetBit sets or clears a 1-based point in a bitmap.
func SetBit(b *[16]byte, point int, on bool) {
	if point < 1 || point > 128 {
		return
	}
	i := point - 1
	if on {
		b[i/8] |= 1 << (i % 8)
	} else {
		b[i/8] &^= 1 << (i % 8)
	}
}

// Prolong appends the 50 trailing zero bytes required for the full-duplex reply.
func Prolong(pkt []byte) []byte {
	return append(pkt, make([]byte, prolong)...)
}

// ExtractGatewayReply scans a full-duplex rx buffer for a valid explicit-length
// frame from the coprocessor (02 43 FF len data[len] 17 checksum) and returns its
// data payload. The checksum is verified.
func ExtractGatewayReply(rx []byte) (data []byte, ok bool) {
	for i := 0; i+5 < len(rx); i++ {
		if rx[i] != STX || rx[i+1] != addrGateway || rx[i+2] != 0xFF {
			continue
		}
		ln := int(rx[i+3])
		end := i + 4 + ln // index of ETB
		if end+1 >= len(rx) || rx[end] != ETB {
			continue
		}
		if checksum(rx[i:end+1]) != rx[end+1] {
			continue
		}
		return rx[i+4 : end], true
	}
	return nil, false
}

// acked reports whether a reply payload acknowledges CHANGE_OUTPUTS (the ack
// numbers SetWiredOutput accepts).
func acked(payload []byte) bool {
	if len(payload) == 0 || (payload[0]>>5 != 2 && payload[0]>>5 != 6) {
		return false
	}
	n := payload[0] & 0x4F
	return n == 0x40 || n == 0x43 || n == 0x45
}

// ackedOne reports whether a reply payload acknowledges SetOutputFrame.
func ackedOne(payload []byte) bool {
	return len(payload) > 0 && payload[0]&0x7F == 0x40|cmdChangeOutput
}

func ackedSensors(payload []byte) bool {
	return len(payload) > 0 && payload[0]&0x4F == 0x40|cmdSetSensors
}

// SensorData takes the measured data out of the reply to ReadSensorFrame:
// [ack, subTempSensors, length, number, data...]; the length counts the number.
func SensorData(payload []byte, point int) ([]byte, bool) {
	if len(payload) < 4 || payload[0]&0x4F != 0x40|cmdReadSensor || payload[1] != subTempSensors || int(payload[3]) != point-1 {
		return nil, false
	}
	n := int(payload[2]) - 1
	if n != 2 && n != 5 || len(payload) < 4+n {
		return nil, false
	}
	return payload[4 : 4+n], true
}

// StatusBitmap extracts the 128-point bitmap of one kind (subInputStatus or
// subOutputStatus) from a reply payload. The payload is [ackByte, subtype,
// data...]; it walks the subtypes to find the wanted 16-byte block.
func StatusBitmap(payload []byte, want byte) ([16]byte, bool) {
	var out [16]byte
	if len(payload) < 1 {
		return out, false
	}
	i := 1 // skip ack byte
	for i < len(payload) {
		sub := payload[i]
		i++
		switch sub {
		case want:
			if i+16 > len(payload) {
				return out, false
			}
			copy(out[:], payload[i:i+16])
			return out, true
		case subInputStatus, subOutputStatus:
			i += 16
		case subErrors: // a length byte that counts itself
			i += 17
		case subTempSensors: // a length byte that does not
			if i < len(payload) {
				i += int(payload[i])
			}
			i++
		default:
			return out, false
		}
	}
	return out, false
}

// BitmapPoints returns the 1-based point numbers set in a bitmap.
func BitmapPoints(b [16]byte) []int {
	var pts []int
	for byteIdx := 0; byteIdx < 16; byteIdx++ {
		for bit := 0; bit < 8; bit++ {
			if b[byteIdx]&(1<<bit) != 0 {
				pts = append(pts, byteIdx*8+bit+1)
			}
		}
	}
	return pts
}

// BitSet reports whether a 1-based point is set in the bitmap.
func BitSet(b [16]byte, point int) bool {
	if point < 1 || point > 128 {
		return false
	}
	i := point - 1
	return b[i/8]&(1<<(i%8)) != 0
}
