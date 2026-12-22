package driver

import (
	"testing"
	"time"
)

func TestMultiRoutesOutputsByBus(t *testing.T) {
	wired := NewMock()
	rfm := NewMock()
	m := NewMulti()
	m.AddOutput(Wired, wired)
	m.AddOutput(Airlink, rfm)

	wp := Point{Bus: Wired, Num: 3, Output: true}
	rp := Point{Bus: Airlink, Serial: 0x11, Channel: 2, Output: true}
	_ = m.SetOutput(wp, true)
	_ = m.SetOutput(rp, true)

	if !wired.Output(wp) {
		t.Error("wired output not routed to wired driver")
	}
	if !rfm.Output(rp) {
		t.Error("RF output not routed to RF driver")
	}
	// Cross-check isolation: the RF driver never saw the wired point.
	if rfm.Output(wp) {
		t.Error("wired point leaked to RF driver")
	}
	// Unknown bus is a no-op (no panic).
	_ = m.SetOutput(Point{Bus: Bus(99)}, true)
}

func TestMultiFansInInputs(t *testing.T) {
	a := NewMock()
	b := NewMock()
	m := NewMulti()
	m.AddSource(a)
	m.AddSource(b)
	m.Run()
	defer m.Close()

	a.Press(Point{Bus: Wired, Num: 7}, true)
	b.Press(Point{Bus: Airlink, Serial: 0x22, Channel: 1}, true)

	got := map[int]bool{} // collect by a distinguishing field
	for i := 0; i < 2; i++ {
		select {
		case ev := <-m.Inputs():
			if ev.Point.Bus == Wired {
				got[ev.Point.Num] = true
			} else {
				got[1000+ev.Point.Channel] = true
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("missing input event %d", i)
		}
	}
	if !got[7] || !got[1001] {
		t.Fatalf("fan-in missing events: %v", got)
	}
}

// TestMultiCloseIdempotent reproduces the shutdown double-close: the runtime
// closes its input source (the Multi) and then the daemon closes the driver, so
// Close() is reached twice. It must not panic ("close of closed channel").
func TestMultiCloseIdempotent(t *testing.T) {
	a := NewMock()
	m := NewMulti()
	m.AddSource(a)
	m.Run()
	if err := m.Close(); err != nil {
		t.Fatalf("first Close: %v", err)
	}
	if err := m.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
}
