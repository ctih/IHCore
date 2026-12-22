//go:build linux

package rf

import (
	"slices"
	"sync"
	"testing"
	"time"

	"ihc-fw/internal/driver"
)

// fakeGateway answers commands as the radio gateway does, with one dimmer behind it.
type fakeGateway struct {
	mu     sync.Mutex
	codes  []byte // the dim codes it was sent, 200 for a level set, 201 for a question
	frames chan []byte
	levels [][2]byte // answers to the questions: level, target; the last one stays
	refuse int       // answer this many commands with "busy"
	busy   bool      // a command is waiting for its answer
	early  bool      // a command came before the last was answered
}

func (g *fakeGateway) write(f []byte) error {
	var c []byte // without the framing
	for i := 1; i < len(f)-1; i++ {
		if f[i] == DLE {
			i++
		}
		c = append(c, f[i])
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.early = g.early || g.busy
	g.busy = true
	if g.refuse > 0 {
		g.refuse--
		g.answer([]byte{c[0] | RxAck, 129})
		return nil
	}
	switch c[0] {
	case OpDimControl:
		g.codes = append(g.codes, c[len(c)-1])
	case OpSetLightLevel:
		g.codes = append(g.codes, 200)
	}
	if c[0] != OpGetLightLevel {
		g.answer([]byte{c[0] | RxAck, 0})
		return nil
	}
	g.codes = append(g.codes, 201)
	l := g.levels[0]
	if len(g.levels) > 1 {
		g.levels = g.levels[1:]
	}
	g.answer([]byte{c[0] | RxAck, 0}, append(append([]byte{RxLightLevel}, c[1:7]...), 1, l[0], l[1], 40, 1))
	return nil
}

func (g *fakeGateway) answer(frames ...[]byte) {
	time.AfterFunc(3*time.Millisecond, func() {
		g.mu.Lock()
		g.busy = false
		g.mu.Unlock()
		for _, f := range frames {
			g.frames <- f
		}
	})
}

func (g *fakeGateway) readFrame(d time.Duration) (frame, raw []byte, ok bool) {
	select {
	case f := <-g.frames:
		return f, nil, true
	case <-time.After(d):
		return nil, nil, false
	}
}
func (g *fakeGateway) EnterConfig() error        { return nil }
func (g *fakeGateway) ExitConfig() error         { return nil }
func (g *fakeGateway) ResetFactory(uint64) error { return nil }
func (g *fakeGateway) DeleteLinks(uint64) error  { return nil }

func (g *fakeGateway) sent() []byte {
	g.mu.Lock()
	defer g.mu.Unlock()
	s := g.codes
	g.codes = nil
	return s
}

func TestDim(t *testing.T) {
	first, repeat, limit, delay := dimFirst, dimRepeat, dimLimit, levelDelay
	defer func() { dimFirst, dimRepeat, dimLimit, levelDelay = first, repeat, limit, delay }()
	dimFirst, dimRepeat, dimLimit, levelDelay = 50*time.Millisecond, 100*time.Millisecond, 220*time.Millisecond, 50*time.Millisecond

	g := &fakeGateway{frames: make(chan []byte, 16)}
	a := newAdapter(g)
	go a.Run()
	defer a.Close()
	up := driver.Point{Bus: driver.Airlink, Serial: testSerial, Channel: 1, Num: PointUp, Output: true}
	down := up
	down.Num = PointDown
	level := func(want int) {
		t.Helper()
		select {
		case ev := <-a.Inputs():
			pt := driver.Point{Bus: driver.Airlink, Serial: testSerial, Channel: 1, Output: true, Dimming: true}
			if ev.Point != pt || ev.Level != want {
				t.Errorf("%+v, want level %d", ev, want)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("no level")
		}
		select {
		case ev := <-a.Inputs():
			t.Errorf("a second report: %+v", ev)
		case <-time.After(3 * levelDelay):
		}
	}
	codes := func(want ...byte) {
		t.Helper()
		if got := g.sent(); !slices.Equal(got, want) {
			t.Errorf("sent %v, want %v", got, want)
		}
	}

	// a short press down: off. The dimmer fades, only the end is reported.
	g.levels = [][2]byte{{70, 0}, {30, 0}, {0, 0}}
	_ = a.SetOutput(down, true)
	_ = a.SetOutput(down, false)
	level(0)
	codes(dimDown, dimDownStop, 201, 201, 201)

	// a long press up is kept alive, but not for ever
	g.levels = [][2]byte{{80, 80}}
	_ = a.SetOutput(up, true)
	time.Sleep(400 * time.Millisecond)
	codes(dimUp, dimUpHold, dimUpHold)
	_ = a.SetOutput(up, false)
	level(80)
	codes(dimUpStop, 201)

	// a new level ends the dimming
	_ = a.SetOutput(up, true)
	_ = a.SetLevel(driver.Point{Bus: driver.Airlink, Serial: testSerial, Channel: 1, Output: true, Dimming: true}, 30)
	time.Sleep(150 * time.Millisecond)
	codes(dimUp, 200)

	// a refused command is sent again
	g.mu.Lock()
	g.refuse = 1
	g.mu.Unlock()
	_ = a.SetOutput(down, false)
	level(80)
	codes(dimDownStop, 201)

	// a dimmer that never arrives: the last answer counts
	g.levels = [][2]byte{{40, 60}}
	_ = a.SetOutput(up, false)
	level(40)
	codes(dimUpStop, 201, 201, 201, 201, 201, 201)
	// asked without having been dimmed
	g.levels = [][2]byte{{15, 15}}
	a.AskLevel(testSerial)
	a.AskLevel(testSerial)
	level(15)
	codes(201)
	if g.early {
		t.Error("a command was sent before the last one was answered")
	}
}
