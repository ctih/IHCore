// Package runtime wires the logic engine to the hardware drivers (see package
// driver). It builds the engine from a parsed project, binds each physical
// resource to its hardware point — engine output changes flow to the driver, and
// driver input events flow back into the engine — and runs everything on a single
// goroutine (the engine is not concurrency-safe), the "interpreter thread" of the
// original design: input events, MQTT/web requests and timer ticks are all
// serialized through one loop.
package runtime

import (
	"strings"
	"time"

	"ihc-fw/internal/driver"
	"ihc-fw/internal/engine"
	"ihc-fw/internal/project"
	"ihc-fw/internal/rf"
	"ihc-fw/internal/rs485"
)

// isOutputTag reports whether a physical resource tag is an actuator the engine
// drives (vs a sensor/button that drives the engine).
func isOutputTag(tag string) bool {
	return project.IsRelayTag(tag) || tag == "airlink_dimming" || rampPoint(tag) != 0
}

// rampPoint returns the point of a wireless dimmer that dims it while on, or 0.
func rampPoint(tag string) int {
	switch tag {
	case "airlink_dimmer_increase", "airlink_dimmer_touch":
		return rf.PointUp
	case "airlink_dimmer_decrease":
		return rf.PointDown
	}
	return 0
}

// isDimmingTag reports whether a point carries a 0..100 light level (vs on/off).
func isDimmingTag(tag string) bool {
	return tag == "airlink_dimming"
}

// pointFor derives the hardware point for a physical resource, or ok=false for a
// function-block variable (no address).
func pointFor(r project.Resource) (driver.Point, bool) {
	if r.Dimmer != 0 {
		return ledPoint(r)
	}
	switch {
	case r.Measure != driver.NoMeasure && r.Addr > 0:
		return driver.Point{Bus: driver.Wired, Num: r.Addr, Measure: r.Measure}, true
	case strings.HasPrefix(r.Kind, "dataline_") && r.Addr > 0:
		return driver.Point{Bus: driver.Wired, Num: r.Addr, Output: isOutputTag(r.Kind)}, true
	case strings.HasPrefix(r.Kind, "airlink_") && r.Serial != 0 && r.Channel > 0:
		return driver.Point{
			Bus: driver.Airlink, Serial: r.Serial, Channel: r.Channel, Num: rampPoint(r.Kind),
			Output: isOutputTag(r.Kind), Dimming: isDimmingTag(r.Kind),
		}, true
	}
	return driver.Point{}, false
}

// ledPoint is pointFor for the resources of an RS485 LED dimmer channel.
func ledPoint(r project.Resource) (driver.Point, bool) {
	p := driver.Point{Bus: driver.Rs485, Channel: r.Dimmer, Output: true}
	switch r.Kind {
	case "airlink_dimming":
		p.Dimming = true
	case "airlink_dimmer_increase":
		p.Num = rs485.PointUp
	case "airlink_dimmer_decrease":
		p.Num = rs485.PointDown
	default:
		n, ok := rs485.FaultPoint(strings.TrimPrefix(r.Kind, "rs485_led_dimmer_error_state_"))
		p.Num, p.Output = n, false
		return p, ok
	}
	return p, true
}

// Binding connects an engine to an output driver and routes input events.
type Binding struct {
	eng     *engine.Engine
	out     driver.OutputDriver
	inByKey map[driver.Key][]int // input point -> ids of the resources that show it
	outByID map[int]driver.Point
	levels  map[driver.Key]int   // outputs that report their state (light levels, wireless relays) -> resource id
	real    map[int]engine.Value // the last state the hardware reported of an input, by resource id
	offsets map[int]int          // measured value -> id of the resource that is added to it

	// The level being taken over from a dimmer: it is not sent back.
	reported   int
	reportedAt engine.Value

	// Until the hardware's states are known, real events wait in held.
	holding bool
	held    []driver.InputEvent
	later   []func() // see Runtime.Do
	ready   func()   // the wired bus has reported all its states
}

// Bind registers output listeners (engine → driver) and builds the input map
// (driver → engine) for every physical resource in the project.
func Bind(eng *engine.Engine, p *project.Project, out driver.OutputDriver) *Binding {
	b := &Binding{eng: eng, out: out, inByKey: map[driver.Key][]int{}, outByID: map[int]driver.Point{},
		levels: map[driver.Key]int{}, offsets: map[int]int{}, real: map[int]engine.Value{}}
	for _, r := range p.Resources {
		pt, ok := pointFor(r)
		if !ok {
			continue
		}
		res := eng.Get(r.ID)
		if res == nil {
			continue
		}
		if pt.Output {
			b.outByID[r.ID] = pt
			pt := pt // capture per-iteration
			if pt.Dimming {
				b.levels[pt.Key()] = r.ID
				res.OnChange(func(rr *engine.Resource) {
					if rr.ID == b.reported && rr.Value() == b.reportedAt {
						return
					}
					_ = out.SetLevel(pt, int(rr.Value()))
				})
			} else {
				if pt.Bus == driver.Airlink && pt.Num == 0 {
					b.levels[pt.Key()] = r.ID
				}
				res.OnChange(func(rr *engine.Resource) {
					if rr.ID == b.reported && rr.Value() == b.reportedAt {
						return
					}
					_ = out.SetOutput(pt, rr.Value() == engine.On)
				})
			}
		} else {
			// A project may have several resources on one input, such as the presence
			// and the alarm signal of a motion sensor. All get it, the last one first.
			b.inByKey[pt.Key()] = append([]int{r.ID}, b.inByKey[pt.Key()]...)
			if r.Offset != 0 {
				b.offsets[r.ID] = r.Offset
			}
		}
	}
	for _, s := range p.Scenes {
		if pt, ok := b.outByID[s.Target]; ok && pt.Bus == driver.Airlink && pt.Dimming {
			b.rampWith(s.Scene, pt)
		}
	}
	return b
}

// rampWith dims a wireless dimmer when the logic dims a scene it is in.
func (b *Binding) rampWith(scene int, pt driver.Point) {
	pt.Dimming, pt.Num = false, rf.PointDown
	b.eng.OnScene(scene, func(v engine.Value) {
		switch v {
		case engine.SceneIncrease:
			pt.Num = rf.PointUp
		case engine.SceneDecrease:
			pt.Num = rf.PointDown
		case engine.SceneStop:
		default:
			return
		}
		_ = b.out.SetOutput(pt, v != engine.SceneStop)
	})
}

// Dispatch applies one hardware input event to the engine. Unknown points (not
// in the project) are ignored.
func (b *Binding) Dispatch(ev driver.InputEvent) {
	switch {
	case ev.Ready:
		if b.ready != nil {
			b.ready()
		}
		return
	case ev.Init:
		b.initialise(ev)
		return
	case b.holding:
		b.held = append(b.held, ev)
		return
	}
	ids := b.inByKey[ev.Point.Key()]
	state := ev.Point.Output // the state of an output, not a press or a contact
	if len(ids) == 0 && ev.Point.Bus == driver.Airlink && ev.Push == 0 {
		state = true // the radio does not say so for a relay
	}
	if state {
		ids = nil
		if id, ok := b.levels[ev.Point.Key()]; ok && b.outByID[id].Dimming == ev.Point.Dimming {
			ids = []int{id}
		}
	}
	if ev.Point.Measure != driver.NoMeasure && ev.Point.Measure != driver.SensorFault {
		b.measured(ids, engine.Value(ev.Level))
		return
	}
	v := engine.Off
	if ev.Point.Dimming {
		v = engine.Value(ev.Level)
	} else if ev.On {
		v = engine.On
	}
	for _, id := range ids {
		if ev.Point.Bus == driver.Rs485 || ev.Point.Measure != 0 || state { // polled: may be what we know already
			if b.eng.Get(id).Value() == v {
				continue
			}
			b.reported, b.reportedAt = id, v
		}
		if !ev.Point.Output && !state {
			b.real[id] = v
		}
		b.eng.Request(id, v)
		b.reported = 0
	}
}

// measured hands on what a sensor measures, corrected by the offset the project has
// for it.
func (b *Binding) measured(ids []int, v engine.Value) {
	for _, id := range ids {
		n := v
		if o := b.eng.Get(b.offsets[id]); o != nil {
			n += o.Value()
		}
		if b.eng.Get(id).Value() != n {
			b.eng.Request(id, n)
		}
	}
}

// initialise takes over a state the hardware reported at first contact.
func (b *Binding) initialise(ev driver.InputEvent) {
	v := engine.Off
	if ev.On {
		v = engine.On
	}
	if !ev.Point.Output {
		for _, id := range b.inByKey[ev.Point.Key()] {
			b.real[id] = v
			b.eng.Initialise(id, v)
		}
		return
	}
	for id, pt := range b.outByID {
		if pt.Key() == ev.Point.Key() {
			b.eng.Initialise(id, v)
		}
	}
}

// Real returns the state that the hardware reported last for an input, if it has.
func (b *Binding) Real(id int) (v engine.Value, ok bool) {
	v, ok = b.real[id]
	return v, ok
}

// Inputs returns how many input points are bound (for diagnostics).
func (b *Binding) Inputs() int { return len(b.inByKey) }

// Outputs returns how many output points are bound.
func (b *Binding) Outputs() int { return len(b.outByID) }

// Loop is the single interpreter thread: it serializes submitted jobs (input
// dispatch, MQTT/web requests) and advances engine time on a fixed tick, so the
// engine is only ever touched from one goroutine.
type Loop struct {
	eng  *engine.Engine
	jobs chan func()
	quit chan struct{}
	tick time.Duration

	// While begin is set, time stands still: it is called once at the deadline or
	// when release is, and starts the project's logic.
	begin    func()
	deadline time.Time
	last     time.Time
}

// NewLoop creates a loop for an engine with the given tick period (0 → 100 ms).
func NewLoop(eng *engine.Engine, tick time.Duration) *Loop {
	if tick <= 0 {
		tick = 100 * time.Millisecond
	}
	return &Loop{eng: eng, jobs: make(chan func(), 256), quit: make(chan struct{}), tick: tick}
}

// Submit queues a job to run on the loop goroutine. It is safe to call from any
// goroutine. It drops the job if the loop has stopped.
func (l *Loop) Submit(fn func()) {
	select {
	case l.jobs <- fn:
	case <-l.quit:
	}
}

// Run drives the loop until Stop. It sets the wall clock to now, then advances
// engine time by the real elapsed interval on each tick so timers and calendar
// schedules fire in real time.
func (l *Loop) Run() {
	l.last = time.Now()
	l.eng.SetWallClock(l.last)
	t := time.NewTicker(l.tick)
	defer t.Stop()
	for {
		select {
		case fn := <-l.jobs:
			fn()
		case now := <-t.C:
			if l.begin != nil {
				if !now.After(l.deadline) {
					continue
				}
				l.release()
			}
			// whole milliseconds; the rest counts for the next tick
			el := now.Sub(l.last).Truncate(time.Millisecond)
			l.last = l.last.Add(el)
			l.eng.Advance(el)
		case <-l.quit:
			return
		}
	}
}

// release ends the wait for the hardware (loop goroutine only).
func (l *Loop) release() {
	begin := l.begin
	l.begin = nil
	l.last = time.Now()
	l.eng.SetWallClock(l.last)
	begin()
}

// Stop ends the loop.
func (l *Loop) Stop() { close(l.quit) }

// Runtime ties the engine, binding, loop and drivers together.
type Runtime struct {
	Eng  *engine.Engine
	Bind *Binding
	Loop *Loop
	out  driver.OutputDriver
	in   driver.InputSource

	// WaitForIO is how long Start lets the wired bus report its states before the
	// project's logic begins; 0 if there is no such bus.
	WaitForIO time.Duration
}

// New builds a runtime: engine from the project, bound to the output driver, with
// an optional input source. Call Start to run it.
func New(p *project.Project, out driver.OutputDriver, in driver.InputSource, tick time.Duration) *Runtime {
	eng := engine.BuildFromProject(p)
	return &Runtime{
		Eng:  eng,
		Bind: Bind(eng, p, out),
		Loop: NewLoop(eng, tick),
		out:  out,
		in:   in,
	}
}

// PowerUp starts the project's logic from the states known by now and lets the
// waiting events in. Start does it; tests without a loop may call it themselves.
func (rt *Runtime) PowerUp() {
	rt.Eng.PowerUp()
	rt.Bind.holding = false
	held := rt.Bind.held
	rt.Bind.held = nil
	for _, ev := range held {
		rt.Bind.Dispatch(ev)
	}
	later := rt.Bind.later
	rt.Bind.later = nil
	for _, fn := range later {
		fn()
	}
}

// Do runs fn on the loop, but not before the project's logic has started: what comes from
// other systems then counts as a real event.
func (rt *Runtime) Do(fn func()) {
	rt.Loop.Submit(func() {
		if rt.Bind.holding {
			rt.Bind.later = append(rt.Bind.later, fn)
			return
		}
		fn()
	})
}

// Start runs the loop and, if an input source is set, pumps its events onto the
// loop goroutine. It returns immediately; call Stop to shut down.
func (rt *Runtime) Start() {
	rt.Bind.holding = true
	rt.Loop.begin = rt.PowerUp
	rt.Loop.deadline = time.Now().Add(rt.WaitForIO)
	rt.Bind.ready = func() {
		if rt.Loop.begin != nil {
			rt.Loop.release()
		} else { // the board came late
			rt.Eng.LinkValues()
		}
	}
	go rt.Loop.Run()
	if rt.in != nil {
		go func() {
			for ev := range rt.in.Inputs() {
				ev := ev
				rt.Loop.Submit(func() { rt.Bind.Dispatch(ev) })
			}
		}()
	}
}

// Stop shuts down the loop and the input source.
func (rt *Runtime) Stop() {
	rt.Loop.Stop()
	if rt.in != nil {
		_ = rt.in.Close()
	}
}
