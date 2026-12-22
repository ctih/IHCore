//go:build linux

package rf

import (
	"log"
	"sync"
	"time"

	"ihc-fw/internal/driver"
)

// Adapter exposes a Port as a driver.OutputDriver + driver.InputSource for the
// Airlink (RF) bus, so the runtime binding can drive and observe wireless devices
// through the same seam as any other bus. Wired points are ignored here.
//
// It also owns the gateway's pairing mode: because Run is the sole reader of the
// UART, pairing is a mode on the live Adapter (a second reader would split
// frames). Run branches on the frame type, routing DEVICE_DETECTED frames to the
// pairing channel while pairing is active and device events to the input channel.
type Adapter struct {
	p    gateway
	ch   chan driver.InputEvent
	quit chan struct{}
	sender
	dims dims

	mu        sync.Mutex
	pairing   bool
	pairTimer *time.Timer
	detected  chan driver.DetectedDevice
}

// gateway is what the Adapter uses of a Port.
type gateway interface {
	write(frame []byte) error
	readFrame(timeout time.Duration) (frame, raw []byte, ok bool)
	EnterConfig() error
	ExitConfig() error
	ResetFactory(serial uint64) error
	DeleteLinks(serial uint64) error
}

// NewAdapter wraps an open Port.
func NewAdapter(p *Port) *Adapter { return newAdapter(p) }

func newAdapter(p gateway) *Adapter {
	return &Adapter{
		p:        p,
		sender:   newSender(),
		dims:     dims{m: map[uint64]*dim{}},
		ch:       make(chan driver.InputEvent, 64),
		quit:     make(chan struct{}),
		detected: make(chan driver.DetectedDevice, 8),
	}
}

// SetOutput drives a wireless relay on/off, or dims a dimmer up or down for as
// long as its PointUp or PointDown is on.
func (a *Adapter) SetOutput(pt driver.Point, on bool) error {
	switch {
	case pt.Bus != driver.Airlink:
		return nil
	case pt.Num == PointUp || pt.Num == PointDown:
		return a.ramp(pt, on)
	}
	return a.send(setOnOffFrame(pt.Serial, on), OpSetOnOff)
}

// SetLevel drives a wireless dimmer to 0..100.
func (a *Adapter) SetLevel(pt driver.Point, level int) error {
	if pt.Bus != driver.Airlink {
		return nil
	}
	a.forget(pt.Serial)
	return a.send(setLightLevelFrame(pt.Serial, level), OpSetLightLevel)
}

// Inputs returns the decoded device-event channel.
func (a *Adapter) Inputs() <-chan driver.InputEvent { return a.ch }

// Run is the gateway read loop: it reads raw frames and dispatches them until
// Close. Start it in its own goroutine.
func (a *Adapter) Run() {
	go a.sendQueue(a.p, a.quit)
	for {
		select {
		case <-a.quit:
			return
		default:
		}
		frame, _, got := a.p.readFrame(500 * time.Millisecond)
		if !got || len(frame) == 0 {
			continue
		}
		if a.Pairing() {
			log.Printf("rf[pair]: frame type=%d len=%d % x", frame[0], len(frame), frame)
		}
		if frame[0]&RxAck != 0 {
			a.answered(frame)
			continue
		}
		switch frame[0] {
		case RxDeviceDetected:
			log.Printf("rf: DEVICE_DETECTED len=%d pairing=%v % x", len(frame), a.Pairing(), frame)
			if a.Pairing() {
				if d, ok := DecodeDetected(frame); ok {
					log.Printf("rf: detected serial=%012X type=%d version=%d ch=%d signal=%d battery=%d",
						d.Serial, d.DeviceType, d.Version, len(d.Channels), d.Signal, d.Battery)
					a.pushDetected(d)
				} else {
					log.Printf("rf: DEVICE_DETECTED decode FAILED (len=%d, need 25)", len(frame))
				}
			}
		case RxDeviceDeleted:
			// A device removed itself / was reset; registry upkeep is done by
			// the app via Remove, so nothing to route here.
		default:
			if ev, ok := DecodeEvent(frame); ok {
				if ev.Type == RxPushButtonEvent {
					log.Printf("rf[push]: serial=%012X ch=%d code=%d on=%v % x", ev.Serial, ev.Channel, ev.Push, ev.On, frame)
				}
				level := ev.Type == RxLightLevel
				if level && !a.settled(ev) {
					continue
				}
				a.ch <- driver.InputEvent{
					Point: driver.Point{
						Bus: driver.Airlink, Serial: ev.Serial, Channel: ev.Channel,
						Dimming: level, Output: level,
					},
					On:      ev.On,
					Level:   ev.Level,
					Push:    ev.Push,
					Signal:  ev.Signal,
					Battery: ev.Battery,
				}
			}
		}
	}
}

func (a *Adapter) pushDetected(d DetectedDevice) {
	total := 0
	for _, c := range d.Channels {
		total += c.Count
	}
	nd := driver.DetectedDevice{
		Serial:     d.Serial, // already the 48-bit control serial (DecodeDetected did >>16)
		DeviceType: d.DeviceType,
		Version:    d.Version,
		Channels:   total,
		Signal:     d.Signal,
		Battery:    d.Battery,
	}
	select {
	case a.detected <- nd:
	default: // drop if the consumer is not keeping up
	}
}

// StartPairing enters config mode and arms an auto-stop after d. Detected devices
// arrive on Detected() until StopPairing or the timeout.
func (a *Adapter) StartPairing(d time.Duration) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.pairing {
		return nil
	}
	if err := a.p.EnterConfig(); err != nil {
		return err
	}
	a.pairing = true
	a.pairTimer = time.AfterFunc(d, func() { a.StopPairing() })
	log.Printf("rf: pairing mode ON (enterConfig sent, window %s)", d)
	return nil
}

// StopPairing leaves config mode. Safe to call when not pairing.
func (a *Adapter) StopPairing() {
	a.mu.Lock()
	if !a.pairing {
		a.mu.Unlock()
		return
	}
	a.pairing = false
	if a.pairTimer != nil {
		a.pairTimer.Stop()
		a.pairTimer = nil
	}
	a.mu.Unlock()
	_ = a.p.ExitConfig()
}

// Pairing reports whether the gateway is currently in pairing mode.
func (a *Adapter) Pairing() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.pairing
}

// Detected is the stream of devices announced while pairing.
func (a *Adapter) Detected() <-chan driver.DetectedDevice { return a.detected }

// Remove unpairs a device: factory-reset then delete its links/scenes.
func (a *Adapter) Remove(serial uint64) error {
	if err := a.p.ResetFactory(serial); err != nil {
		return err
	}
	return a.p.DeleteLinks(serial)
}

// Close stops the read loop.
func (a *Adapter) Close() error {
	a.StopPairing()
	close(a.quit)
	return nil
}
