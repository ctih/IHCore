// Package rs485 drives the LED dimmers on the controller's RS485 line (IHC LED
// Dimmer 2 kanaler), as the stock software does: 115200 baud, one master, each
// dimmer channel has an id from 0x80 to 0xBF. A frame is
//
//	02 <id> <type> <len> <data> 17 <checksum>
//
// with the checksum the sum of all bytes before it. A dimmer answers a question
// with the same id and type, and does not answer a command to change its light.
//
// Scenes live in the dimmer: a recall is one frame to all channels, and each fades
// to its own level by itself.
package rs485

import (
	"errors"
	"fmt"
	"strings"
)

const (
	stx = 0x02
	etb = 0x17

	broadcast = 0xFF
	bySerial  = 0xFE // the data begins with the serial number

	typeInfo         = 32
	typeSync         = 34
	typeAssignScene  = 35
	typeRecallScene  = 36
	typeLevel        = 37
	typeSetLevel     = 38
	typeVersion      = 39
	typeScene        = 40
	typeDeleteScenes = 41
	typeDim          = 42 // hold-to-dim: start and stop
	typeStoreScene   = 43
	typeSettings     = 44
	typeSetSettings  = 45
	typeOnOff        = 50

	dimUpStart, dimUpStop     = 9, 8
	dimDownStart, dimDownStop = 1, 0

	serialLen = 12
	overhead  = 6 // bytes of a frame without data
)

// Errors a dimmer reports, by bit from the top of the flag byte.
var faultNames = [4]string{"overcurrent", "overvoltage", "overheating", "load failure"}

// FaultPoint returns the point (driver.Point.Num) of an error by the name that the
// project gives it.
func FaultPoint(name string) (int, bool) {
	for i, n := range faultNames {
		if strings.ReplaceAll(n, " ", "") == name {
			return PointFault + i, true
		}
	}
	return 0, false
}

var errTimeout = errors.New("no answer")

type message struct {
	id, typ byte
	data    []byte
}

func (m message) encode() []byte {
	f := make([]byte, 0, len(m.data)+overhead)
	f = append(f, stx, m.id, m.typ, byte(len(m.data)))
	f = append(f, m.data...)
	f = append(f, etb)
	return append(f, sum(f))
}

func sum(b []byte) (s byte) {
	for _, c := range b {
		s += c
	}
	return s
}

// decode reads one frame from the start of b. It returns nil and no error if the
// frame is not complete yet.
func decode(b []byte) (*message, error) {
	if len(b) > 0 && b[0] != stx {
		return nil, fmt.Errorf("bad start of frame % x", b)
	}
	if len(b) < overhead || len(b) < int(b[3])+overhead {
		return nil, nil
	}
	n := int(b[3]) + overhead
	if b[n-2] != etb || b[n-1] != sum(b[:n-1]) {
		return nil, fmt.Errorf("damaged frame % x", b[:n])
	}
	return &message{id: b[1], typ: b[2], data: b[4 : n-2]}, nil
}

// Settings are a channel's own limits and speeds.
type Settings struct {
	Min, Max         int // percent
	FadeUp, FadeDown int // ms
	Rate             int // hold-to-dim from one end to the other, ms
	LoadMode         int // 0 automatic, 1 RC, 2 RL
}

func (s Settings) encode() []byte {
	r := s.Rate / 1000
	return []byte{
		byte(s.FadeUp >> 8), byte(s.FadeUp), byte(s.FadeDown >> 8), byte(s.FadeDown),
		byte(r >> 8), byte(r), byte(s.LoadMode), byte(s.Max), byte(s.Min),
	}
}

// Scene is what one channel does when the scene with this number is recalled.
type Scene struct {
	Num         int // 0..255
	Level       int // percent
	Ramp, Delay int // ms
}

func (s Scene) encode() []byte {
	r, d := s.Ramp/1000, s.Delay/1000
	return []byte{byte(s.Num), byte(s.Level), byte(r >> 8), byte(r), byte(d >> 8), byte(d)}
}
