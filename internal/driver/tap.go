package driver

import (
	"fmt"
	"strconv"
	"sync"
)

// IOReport is called for each I/O event a Tap observes: dir is "in" or "out".
// It must be cheap and non-blocking (it runs on the I/O hot path); when the
// operator has I/O debug off, the wired callback is a near-no-op.
type IOReport func(dir, bus, address, value string)

// Tap wraps an OutputDriver + InputSource, reports every output applied and every
// input received to report, then delegates to the wrapped driver. It is used to
// feed the web "I/O activity" debug view without disturbing the engine. Tap
// implements both driver interfaces, so the runtime uses it transparently.
type Tap struct {
	out     OutputDriver
	src     InputSource
	report  IOReport
	onInput func(InputEvent)
	ch      chan InputEvent
	quit    chan struct{}
	once    sync.Once
}

// NewTap starts the input pump and returns the tap. report and onInput may be
// nil. onInput is a typed observer called for every input event (with Signal/
// Battery intact) — used to maintain the wireless device registry and pulse the
// activity LED; it must be cheap and non-blocking.
func NewTap(out OutputDriver, src InputSource, report IOReport, onInput func(InputEvent)) *Tap {
	t := &Tap{out: out, src: src, report: report, onInput: onInput,
		ch: make(chan InputEvent, 128), quit: make(chan struct{})}
	go t.pump()
	return t
}

func (t *Tap) pump() {
	in := t.src.Inputs()
	for {
		select {
		case <-t.quit:
			return
		case ev, ok := <-in:
			if !ok {
				return
			}
			if t.report != nil && !ev.Init {
				t.report("in", busName(ev.Point.Bus), addr(ev.Point), inValue(ev))
			}
			if t.onInput != nil {
				t.onInput(ev)
			}
			select {
			case t.ch <- ev:
			case <-t.quit:
				return
			}
		}
	}
}

// SetOutput reports and delegates.
func (t *Tap) SetOutput(p Point, on bool) error {
	if t.report != nil {
		t.report("out", busName(p.Bus), addr(p), onOff(on))
	}
	return t.out.SetOutput(p, on)
}

// SetLevel reports and delegates.
func (t *Tap) SetLevel(p Point, level int) error {
	if t.report != nil {
		t.report("out", busName(p.Bus), addr(p), strconv.Itoa(level)+"%")
	}
	return t.out.SetLevel(p, level)
}

// Inputs returns the (tapped) input channel.
func (t *Tap) Inputs() <-chan InputEvent { return t.ch }

// Close stops the pump and closes the wrapped source. Idempotent.
func (t *Tap) Close() error {
	t.once.Do(func() { close(t.quit) })
	return t.src.Close()
}

func busName(b Bus) string {
	switch b {
	case Wired:
		return "wired"
	case Airlink:
		return "airlink"
	case Rs485:
		return "rs485"
	default:
		return "bus?"
	}
}

func addr(p Point) string {
	if p.Bus == Airlink {
		s := fmt.Sprintf("0x%X/ch%d", p.Serial, p.Channel)
		switch p.Num {
		case 1: // rf.PointUp
			s += " up"
		case 2: // rf.PointDown
			s += " down"
		}
		return s
	}
	if p.Bus == Rs485 {
		return fmt.Sprintf("0x%02X/%d", p.Channel, p.Num)
	}
	if p.Measure != NoMeasure {
		return fmt.Sprintf("#%d %s", p.Num, measureNames[p.Measure])
	}
	return fmt.Sprintf("#%d", p.Num)
}

var measureNames = [...]string{Temperature: "temperature", FloorTemperature: "floor", SetTemperature: "set to",
	DewPoint: "dew point", Humidity: "humidity", Illuminance: "light", SensorFault: "fault"}

func inValue(ev InputEvent) string {
	switch ev.Point.Measure {
	case NoMeasure, SensorFault:
	case Illuminance:
		return strconv.Itoa(ev.Level)
	default:
		return strconv.FormatFloat(float64(ev.Level)/100, 'f', -1, 64)
	}
	if ev.Point.Dimming {
		return strconv.Itoa(ev.Level) + "%"
	}
	return onOff(ev.On)
}

func onOff(b bool) string {
	if b {
		return "on"
	}
	return "off"
}
