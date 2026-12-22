//go:build linux

package rf

import (
	"errors"
	"log"
	"sync"
	"time"

	"ihc-fw/internal/driver"
)

// The times of the stock firmware, except that it waits longer (5 s) before it
// asks for the level.
var (
	ackTimeout  = 750 * time.Millisecond
	dimFirst    = 500 * time.Millisecond  // the first "still held" after a start
	dimRepeat   = 2500 * time.Millisecond // and the further ones
	dimLimit    = 10 * time.Second        // no more of them after this time
	levelDelay  = time.Second             // between the questions for the level
	levelProbes = 6
)

// sender passes commands to the gateway one at a time: it takes the next only when
// it has answered the last.
type sender struct {
	queue chan command
	acks  chan [2]byte
}

type command struct {
	frame []byte
	op    byte
}

func newSender() sender {
	return sender{queue: make(chan command, 128), acks: make(chan [2]byte, 8)}
}

func (s *sender) send(frame []byte, op byte) error {
	select {
	case s.queue <- command{frame, op}:
		return nil
	default:
		return errors.New("rf: too many commands waiting")
	}
}

// answered takes a frame of the gateway that answers a command.
func (s *sender) answered(frame []byte) {
	if len(frame) < 2 {
		return
	}
	select {
	case s.acks <- [2]byte{frame[0], frame[1]}:
	default:
	}
}

func (s *sender) sendQueue(p gateway, quit chan struct{}) {
	for {
		select {
		case <-quit:
			return
		case c := <-s.queue:
			for range 2 { // once more if the gateway refuses it, as when it is busy
				if err := p.write(c.frame); err != nil {
					log.Printf("rf: command %d: %v", c.op, err)
					break
				}
				status, ok := s.await(c.op, quit)
				if !ok {
					log.Printf("rf: no answer to command %d", c.op)
					break
				}
				if status == 0 {
					break
				}
				log.Printf("rf: command %d refused, status %d", c.op, status)
			}
		}
	}
}

// await returns the gateway's answer to op.
func (s *sender) await(op byte, quit chan struct{}) (status byte, ok bool) {
	timeout := time.NewTimer(ackTimeout)
	defer timeout.Stop()
	for {
		select {
		case a := <-s.acks:
			if a[0] == op|RxAck {
				return a[1], true
			}
		case <-timeout.C:
			return 0, false
		case <-quit:
			return 0, true
		}
	}
}

// dims holds the dimmers that are being dimmed or whose level is being asked for.
type dims struct {
	mu sync.Mutex
	m  map[uint64]*dim
}

type dim struct {
	timer  *time.Timer
	held   bool // the dimming goes on
	probes int  // questions for the level still allowed
}

// ramp starts or stops dimming. A dimmer gives up by itself when it no longer hears
// that the button is still held. After the stop it is asked where it ended up.
func (a *Adapter) ramp(pt driver.Point, on bool) error {
	start, hold, stop := byte(dimUp), byte(dimUpHold), byte(dimUpStop)
	if pt.Num == PointDown {
		start, hold, stop = dimDown, dimDownHold, dimDownStop
	}
	d := a.replace(pt.Serial)
	defer a.dims.mu.Unlock()
	if !on {
		d.probes = levelProbes
		d.timer = time.AfterFunc(levelDelay, func() { a.probe(pt.Serial, d) })
		return a.send(dimControlFrame(pt.Serial, stop), OpDimControl)
	}
	d.held = true
	end := time.Now().Add(dimLimit)
	d.timer = time.AfterFunc(dimFirst, func() {
		a.dims.mu.Lock()
		defer a.dims.mu.Unlock()
		if a.dims.m[pt.Serial] == d && time.Now().Before(end) {
			_ = a.send(dimControlFrame(pt.Serial, hold), OpDimControl)
			d.timer.Reset(dimRepeat)
		}
	})
	return a.send(dimControlFrame(pt.Serial, start), OpDimControl)
}

// replace ends what is going on with a dimmer and returns its new entry, with
// dims.mu locked.
func (a *Adapter) replace(serial uint64) *dim {
	a.dims.mu.Lock()
	if old := a.dims.m[serial]; old != nil {
		old.timer.Stop()
	}
	d := &dim{}
	a.dims.m[serial] = d
	return d
}

// forget ends what is going on with a dimmer that gets a level.
func (a *Adapter) forget(serial uint64) {
	a.replace(serial)
	delete(a.dims.m, serial)
	a.dims.mu.Unlock()
}

// AskLevel asks a dimmer for its level, which arrives as an input event.
func (a *Adapter) AskLevel(serial uint64) {
	a.dims.mu.Lock()
	defer a.dims.mu.Unlock()
	if a.dims.m[serial] == nil { // else it is asked anyway
		d := &dim{probes: levelProbes}
		a.dims.m[serial] = d
		d.timer = time.AfterFunc(0, func() { a.probe(serial, d) })
	}
}

// probe asks for the level, again and again until settled has it.
func (a *Adapter) probe(serial uint64, d *dim) {
	a.dims.mu.Lock()
	defer a.dims.mu.Unlock()
	if a.dims.m[serial] != d {
		return
	}
	if d.probes == 0 {
		delete(a.dims.m, serial)
		log.Printf("rf: dimmer %012X does not tell its level", serial)
		return
	}
	d.probes--
	_ = a.send(getLightLevelFrame(serial), OpGetLightLevel)
	d.timer.Reset(levelDelay)
}

// settled reports whether a dimmer's level is one to pass on: not while it is still
// on its way there.
func (a *Adapter) settled(ev Event) bool {
	a.dims.mu.Lock()
	defer a.dims.mu.Unlock()
	d := a.dims.m[ev.Serial]
	if d == nil {
		return true
	}
	if d.held || ev.Level != ev.Target && d.probes > 0 {
		return false
	}
	d.timer.Stop()
	delete(a.dims.m, ev.Serial)
	return true
}
