package spi

import (
	"errors"
	"log"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"ihc-fw/internal/driver"
)

// board is what the adapter needs from the wired-I/O coprocessor (Dev; a fake in
// the tests).
type board interface {
	Version() (string, error)
	GetInputs() ([16]byte, error)
	GetOutputs() ([16]byte, error)
	SetOutputs(picture [16]byte) error
	SetOutput(point int, on bool) error
	SetSensors(points [16]byte) error
	ReadSensor(point int) ([]byte, error)
	Reset() error
}

var errSilent = errors.New("the I/O board does not answer")

// Adapter exposes the coprocessor as a driver.OutputDriver + driver.InputSource
// for the Wired bus.
//
// One goroutine (Run) does all the talking. On first contact it takes over the
// states the board reports, as Init events, so that a restart of the daemon
// neither switches anything nor starts a program (the stock software does the
// same). After that it polls the inputs, reports changes and sends what
// SetOutput asked for, again and again until the board accepts.
type Adapter struct {
	dev  board
	ch   chan driver.InputEvent
	quit chan struct{}
	done sync.Once
	wake chan struct{}
	poll time.Duration

	// single sends an output change as a command for that output alone, instead of
	// reading and sending the picture of all 128.
	single atomic.Bool

	mu  sync.Mutex
	chg map[int]bool // requested outputs the board has not confirmed yet

	// owned by Run
	ready    bool
	in, out  [16]byte // the board's state as last known
	outOK    bool     // out is certain: nothing went wrong since it was read
	silent   int      // failed exchanges in a row
	lost     bool     // reported as silent
	resetAt  time.Time
	resetGap time.Duration
	lastErr  string
	sens     sensors
}

const (
	silentMax   = 10 // failed exchanges before the board counts as gone (stock: 10)
	resetGapMin = 30 * time.Second
	resetGapMax = 10 * time.Minute

	// singleMax is how many changes at once still go one by one. The board writes
	// every command to its EEPROM, and one picture is shorter than three commands.
	singleMax = 2
)

// NewAdapter wraps an open Dev. poll ≤ 0 defaults to 50 ms.
func NewAdapter(dev board, poll time.Duration) *Adapter {
	if poll <= 0 {
		poll = 50 * time.Millisecond
	}
	return &Adapter{dev: dev, ch: make(chan driver.InputEvent, 128), quit: make(chan struct{}),
		wake: make(chan struct{}, 1), poll: poll, chg: map[int]bool{}, resetGap: resetGapMin}
}

// SetSingle selects how output changes are sent: each as a command of its own, or
// as the picture of all outputs like the stock software.
func (a *Adapter) SetSingle(on bool) { a.single.Store(on) }

// SetOutput switches a wired output point. It returns at once; Run sends it.
func (a *Adapter) SetOutput(pt driver.Point, on bool) error {
	if pt.Bus != driver.Wired || pt.Num < 1 || pt.Num > 128 {
		return nil
	}
	a.mu.Lock()
	a.chg[pt.Num] = on
	a.mu.Unlock()
	select {
	case a.wake <- struct{}{}:
	default:
	}
	return nil
}

// SetLevel is a no-op: wired digital outputs have no dimming.
func (a *Adapter) SetLevel(driver.Point, int) error { return nil }

// Inputs returns the input-event channel.
func (a *Adapter) Inputs() <-chan driver.InputEvent { return a.ch }

// Run talks to the board until Close. Start it in its own goroutine.
func (a *Adapter) Run() {
	t := time.NewTicker(a.poll)
	defer t.Stop()
	for a.step() {
		select {
		case <-a.quit:
			return
		case <-a.wake:
		case <-t.C:
		}
	}
}

// step does one round: first contact or outputs, then inputs. It returns false
// when the adapter was closed.
func (a *Adapter) step() bool {
	if !a.ready {
		ok, alive := a.connect()
		if !alive || !ok {
			return alive
		}
	}
	if !a.flush() {
		return true
	}
	b, err := a.dev.GetInputs()
	if !a.result(err) {
		return true
	}
	for p := 1; p <= 128; p++ {
		if on := BitSet(b, p); on != BitSet(a.in, p) {
			if !a.send(driver.InputEvent{Point: driver.Point{Bus: driver.Wired, Num: p}, On: on}) {
				return false
			}
		}
	}
	a.in = b
	return a.readSensor(time.Now())
}

// connect reads the board's states and hands them over as Init events. Outputs
// with a request waiting are left to flush.
func (a *Adapter) connect() (ok, alive bool) {
	in, err := a.dev.GetInputs()
	if !a.result(err) {
		return false, true
	}
	out, err := a.dev.GetOutputs()
	if !a.result(err) {
		return false, true
	}
	a.mu.Lock()
	waiting := make(map[int]bool, len(a.chg))
	for p := range a.chg {
		waiting[p] = true
	}
	a.mu.Unlock()
	for p := 1; p <= 128; p++ {
		pt := driver.Point{Bus: driver.Wired, Num: p}
		if !a.send(driver.InputEvent{Point: pt, On: BitSet(in, p), Init: true}) {
			return false, false
		}
		if pt.Output = true; !waiting[p] && !a.send(driver.InputEvent{Point: pt, On: BitSet(out, p), Init: true}) {
			return false, false
		}
	}
	if !a.send(driver.InputEvent{Init: true, Ready: true}) {
		return false, false
	}
	a.in, a.out, a.outOK, a.ready = in, out, true, true
	v, err := a.dev.Version()
	if err != nil {
		v = err.Error()
	}
	log.Printf("wired I/O board ready: %s, outputs on: %v", v, BitmapPoints(out))
	return true, true
}

// flush sends the requested output changes to the board.
func (a *Adapter) flush() bool {
	a.mu.Lock()
	todo := make(map[int]bool, len(a.chg))
	for p, on := range a.chg {
		todo[p] = on
	}
	a.mu.Unlock()
	if len(todo) == 0 {
		return true
	}
	if !a.write(todo) {
		a.outOK = false
		return false
	}
	a.mu.Lock()
	for p, on := range todo {
		if v, ok := a.chg[p]; ok && v == on {
			delete(a.chg, p)
		}
	}
	a.mu.Unlock()
	return true
}

// write brings the outputs in todo to the board. The picture starts from what the
// board itself reports, so outputs nobody asked about stay as they are.
func (a *Adapter) write(todo map[int]bool) bool {
	single := a.single.Load()
	if !single || !a.outOK {
		pic, err := a.dev.GetOutputs()
		if !a.result(err) {
			return false
		}
		a.out, a.outOK = pic, true
	}
	pic := a.out
	var changed []int
	for p, on := range todo {
		if BitSet(pic, p) != on {
			SetBit(&pic, p, on)
			changed = append(changed, p)
		}
	}
	if single && len(changed) <= singleMax {
		sort.Ints(changed)
		for _, p := range changed {
			if !a.result(a.dev.SetOutput(p, todo[p])) {
				return false
			}
			SetBit(&a.out, p, todo[p])
		}
		return true
	}
	if len(changed) > 0 {
		if !a.result(a.dev.SetOutputs(pic)) {
			return false
		}
		a.out = pic
	}
	return true
}

// result keeps track of the link after every exchange and reports whether it
// worked. A board that stays silent is logged once and reset, at growing
// intervals (there may be no wired I/O at all).
func (a *Adapter) result(err error) bool {
	if err == nil {
		if a.lost {
			log.Printf("wired I/O board answers again")
		}
		a.silent, a.lost, a.resetGap, a.lastErr = 0, false, resetGapMin, ""
		return true
	}
	a.silent++
	if a.silent < silentMax {
		return false
	}
	if !a.lost || a.lastErr != err.Error() {
		log.Printf("wired I/O: %v", err)
		a.lost, a.lastErr = true, err.Error()
	}
	if now := time.Now(); a.resetAt.IsZero() || now.Sub(a.resetAt) >= a.resetGap {
		if !a.resetAt.IsZero() {
			a.resetGap = min(2*a.resetGap, resetGapMax)
		}
		a.resetAt = now
		a.sens.told = false
		if err := a.dev.Reset(); err != nil {
			log.Printf("wired I/O: reset of the board: %v", err)
		}
	}
	return false
}

func (a *Adapter) send(ev driver.InputEvent) bool {
	select {
	case a.ch <- ev:
		return true
	case <-a.quit:
		return false
	}
}

// Close stops Run.
func (a *Adapter) Close() error {
	a.done.Do(func() { close(a.quit) })
	return nil
}
