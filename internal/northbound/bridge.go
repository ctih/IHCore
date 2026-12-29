// Package northbound bridges the logic engine to Home Assistant over MQTT: it
// publishes each exposed resource's state (and HA auto-discovery), and turns HA
// commands into engine value requests. Unlike the old southbound bridge (which
// polled the stock app's Open API), this sits directly on the native engine — the
// controller's source of truth — so it is push-based and fast.
package northbound

import (
	"errors"
	"maps"
	"strconv"
	"strings"
	"sync"
	"time"

	"ihc-fw/internal/brand"
	"ihc-fw/internal/devices"
	"ihc-fw/internal/engine"
	"ihc-fw/internal/ha"
	"ihc-fw/internal/project"
)

// Publisher is the subset of the MQTT client the bridge needs (so it can be
// tested without a broker). *mqtt.Client satisfies it.
type Publisher interface {
	Publish(topic string, payload []byte, retain bool) error
	Subscribe(filter string) error
}

// Entity is a resource that Home Assistant can get.
type Entity struct {
	ha.Entity
	Device devices.Device
	Part   string // of the function block it is a variable of, "" for a real input or output
}

// Selection says which entities Home Assistant gets.
type Selection struct {
	All    bool         // everything, not only what is usual
	Choice map[int]bool // what the user decided, by resource id
}

// Has reports whether Home Assistant gets e.
func (s Selection) Has(e Entity) bool {
	if on, ok := s.Choice[e.ID]; ok {
		return on
	}
	return e.Part == "" && (s.All || e.Device.Usual())
}

// Options are the settings of a Bridge.
type Options struct {
	Prefix  string // HA discovery prefix
	Device  string // name of the controller in HA
	Version string
	Select  Selection

	// Known has the device in Home Assistant that every entity was announced on last,
	// and Save is called when that has changed.
	Known map[int]string
	Save  func(map[int]string)

	// Driven has the inputs of function blocks that something else than the project and
	// Home Assistant drives. They only report.
	Driven map[int]bool
}

type exposed struct {
	Entity
	kind    engine.Kind
	enabled bool // false = not for Home Assistant
}

// Bridge publishes engine state to MQTT/HA and applies HA commands.
type Bridge struct {
	eng     *engine.Engine
	pub     Publisher
	submit  func(func()) // run on the engine's single goroutine (Loop.Submit)
	opt     Options
	exposed []exposed
	pos     map[int]int // resource id -> index in exposed

	stale  []string     // topics of entities as earlier versions announced them
	remove []func()     // takes the change publishers out of the engine again
	held   map[int]bool // inputs of function blocks that Home Assistant has switched on

	mu sync.Mutex // guards opt.Known
}

// Entities returns what the resources of a project are in Home Assistant. Those that it
// has no use for are left out. The variables of function blocks come last: they must not
// change the names of the others.
func Entities(rs []project.Resource, driven map[int]bool) (es []Entity) {
	var home []project.Resource
	of := map[int]devices.Device{}
	for _, block := range []bool{false, true} {
		for _, r := range rs {
			d, ok := devices.Of(r)
			if block {
				d, ok = devices.OfBlock(r, driven[r.ID])
			}
			if ok {
				home, of[r.ID] = append(home, r), d
			}
		}
	}
	names := devices.InRoom(home)
	for _, r := range home {
		e := entity(of[r.ID])
		e.ID, e.Name, e.Room = r.ID, names[r.ID], strings.TrimSpace(r.Room)
		x := Entity{Entity: e, Device: of[r.ID]}
		if r.Block != 0 {
			x.Part = r.Part
		}
		es = append(es, x)
	}
	return es
}

func entity(d devices.Device) ha.Entity {
	e := ha.Entity{Class: d.Class, Dimmable: d.Dimmable, Inverted: d.Inverted}
	switch d.Type {
	case devices.Light:
		e.Component = ha.Light
	case devices.Outlet:
		e.Component, e.Class = ha.Switch, "outlet"
	case devices.Switch:
		e.Component = ha.Switch
		if d.Class == devices.Fan { // Home Assistant has no such class of switches
			e.Class, e.Icon = "", "mdi:fan"
		}
	case devices.Sensor:
		e.Component = ha.Sensor
	default:
		e.Component = ha.BinarySensor
	}
	return e
}

// before returns the component that earlier versions announced a resource as.
func before(r project.Resource) string {
	switch {
	case !r.Physical():
		return ""
	case r.Dimmable():
		return ha.Light
	case r.Switchable():
		return ha.Switch
	case strings.Contains(r.Kind, "input"):
		return ha.BinarySensor
	}
	return ""
}

// New builds a bridge for the lamps, outlets, contacts and sensors among the resources
// of the project. Those that are not selected are kept in the model but not published to
// HA. submit funnels commands onto the engine goroutine.
func New(eng *engine.Engine, rs []project.Resource, pub Publisher, submit func(func()), opt Options) *Bridge {
	b := &Bridge{eng: eng, pub: pub, submit: submit, opt: opt, pos: map[int]int{}, held: map[int]bool{}}
	b.opt.Known = maps.Clone(opt.Known)
	for _, e := range Entities(rs, opt.Driven) {
		x := exposed{Entity: e, enabled: opt.Select.Has(e)}
		if res := eng.Get(e.ID); res != nil {
			x.kind = res.Kind
		}
		b.pos[e.ID] = len(b.exposed)
		b.exposed = append(b.exposed, x)
	}
	for _, r := range rs {
		now := ""
		if i, ok := b.pos[r.ID]; ok {
			now = b.exposed[i].Component
		}
		if old := before(r); old != "" && old != now {
			b.stale = append(b.stale, ha.DiscoveryTopic(opt.Prefix, old, r.ID))
		}
	}
	return b
}

// errLoopStopped: the engine goroutine did not run a job (loop stopped/stuck).
var errLoopStopped = errors.New("northbound: engine loop not running")

// onLoop runs fn on the engine goroutine and waits for it. The engine (and the
// exposed[].enabled flags, which SetSelection changes there) is single-goroutine;
// Start/Resync/Count are called from the MQTT supervisor's goroutine.
func (b *Bridge) onLoop(fn func()) error {
	done := make(chan struct{})
	b.submit(func() {
		fn()
		close(done)
	})
	select {
	case <-done:
		return nil
	case <-time.After(10 * time.Second): // Submit drops jobs once the loop stopped
		return errLoopStopped
	}
}

// Count returns how many entities the bridge currently exposes to HA (enabled).
func (b *Bridge) Count() int {
	n := 0
	_ = b.onLoop(func() {
		for i := range b.exposed {
			if b.exposed[i].enabled {
				n++
			}
		}
	})
	return n
}

// Start publishes discovery + initial state for every enabled resource, removes
// discovery for the others, registers a per-resource state publisher, and
// subscribes for commands. Set the MQTT client's OnMessage to HandleCommand.
func (b *Bridge) Start() error {
	err := b.onLoop(func() {
		for i := range b.exposed {
			id := b.exposed[i].ID
			if res := b.eng.Get(id); res != nil {
				b.remove = append(b.remove, res.OnChange(func(r *engine.Resource) {
					if b.enabledFor(id) {
						b.publishState(id, r.Value())
					}
				}))
			}
		}
	})
	if err != nil {
		return err
	}
	return b.Resync()
}

// Stop says goodbye to Home Assistant and takes the bridge out of the engine, so that
// nothing holds on to it any more. Call it while the connection is still there.
func (b *Bridge) Stop() {
	_ = b.onLoop(func() {
		for _, remove := range b.remove {
			remove()
		}
		b.remove = nil
		b.release()
	})
	_ = b.pub.Publish(ha.StatusTopic, []byte(ha.Offline), true)
}

// Resync (re)subscribes for commands and republishes discovery and current state
// for every entity, without registering new change publishers. Call it after
// the underlying MQTT connection was re-established (the broker forgets the
// subscription of a clean session, and HA may have restarted meanwhile).
func (b *Bridge) Resync() error {
	if err := b.pub.Subscribe(ha.CommandWildcard); err != nil {
		return err
	}
	_ = b.pub.Subscribe(ha.HomeStatusTopic) // a broker may keep it to itself
	// Snapshot flags + values on the engine goroutine, publish from here (the
	// network writes must not stall the interpreter).
	type snap struct {
		e     exposed
		has   bool
		value engine.Value
	}
	var snaps []snap
	err := b.onLoop(func() {
		snaps = make([]snap, 0, len(b.exposed))
		for _, e := range b.exposed {
			s := snap{e: e}
			if res := b.eng.Get(e.ID); res != nil {
				s.has, s.value = true, res.Value()
			}
			snaps = append(snaps, s)
		}
	})
	if err != nil {
		return err
	}
	for _, topic := range b.stale {
		_ = b.pub.Publish(topic, nil, true)
	}
	// The controller first: the other devices refer to it.
	_ = b.pub.Publish(ha.ControllerTopic(b.opt.Prefix), ha.ControllerPayload(b.opt.Device, brand.Name, b.opt.Version), true)
	b.mu.Lock()
	known := maps.Clone(b.opt.Known)
	b.mu.Unlock()
	now := make(map[int]string, len(snaps))
	for _, s := range snaps {
		if s.e.Part != "" { // there are hundreds, so nothing is said about the others
			if !s.e.enabled {
				if known[s.e.ID] != "" {
					b.removeBoth(s.e)
				}
				continue
			}
			b.removeOther(s.e)
		}
		now[s.e.ID] = s.e.DeviceID()
		if !s.e.enabled {
			b.removeDiscovery(s.e) // clear any retained config from a previous run
			continue
		}
		// Older versions of Home Assistant leave an entity that they know on its old device.
		// Taken away and announced again, it moves and gets its id and history back.
		if known[s.e.ID] != now[s.e.ID] {
			b.removeDiscovery(s.e)
		}
		b.publishDiscovery(s.e)
		if s.has {
			b.publishState(s.e.ID, s.value) // current state (retained)
		}
	}
	if err := b.pub.Publish(ha.StatusTopic, []byte(ha.Online), true); err != nil {
		return err
	}
	b.know(func(m map[int]string) map[int]string {
		if maps.Equal(m, now) {
			return nil
		}
		return now
	})
	return nil
}

// know changes what is known about earlier announcements, unless change returns nil.
func (b *Bridge) know(change func(map[int]string) map[int]string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if m := change(b.opt.Known); m != nil {
		b.opt.Known = m
		if b.opt.Save != nil {
			b.opt.Save(m)
		}
	}
}

func (b *Bridge) enabledFor(id int) bool {
	if i, ok := b.pos[id]; ok {
		return b.exposed[i].enabled
	}
	return false
}

func (b *Bridge) publishDiscovery(e exposed) {
	_ = b.pub.Publish(ha.DiscoveryTopic(b.opt.Prefix, e.Component, e.ID), e.Payload(b.opt.Device, brand.Name, b.opt.Version), true)
}

// removeDiscovery clears a retained discovery config so HA drops the entity.
func (b *Bridge) removeDiscovery(e exposed) {
	_ = b.pub.Publish(ha.DiscoveryTopic(b.opt.Prefix, e.Component, e.ID), nil, true)
}

// An input of a function block is a switch or, while something else drives it, a sensor.
// removeOther clears what it is not now.
func (b *Bridge) removeOther(e exposed) {
	switch e.Component {
	case ha.Switch:
		e.Component = ha.BinarySensor
	case ha.BinarySensor:
		e.Component = ha.Switch
	default:
		return
	}
	b.removeDiscovery(e)
}

func (b *Bridge) removeBoth(e exposed) {
	b.removeDiscovery(e)
	b.removeOther(e)
}

// release switches the inputs off that Home Assistant has switched on: it is not there to
// do it any more. Flags keep their state. Call it on the engine goroutine.
func (b *Bridge) release() {
	for id := range b.held {
		b.eng.Request(id, engine.Off)
	}
	clear(b.held)
}

// SetDriven tells which inputs of function blocks something else drives now.
func (b *Bridge) SetDriven(driven map[int]bool) {
	b.submit(func() {
		for i := range b.exposed {
			e := &b.exposed[i]
			if e.Part != project.Inputs || e.Component != ha.Switch && e.Component != ha.BinarySensor {
				continue
			}
			want := ha.Switch
			if driven[e.ID] {
				want = ha.BinarySensor
				delete(b.held, e.ID)
			}
			if e.Component == want {
				continue
			}
			if e.enabled {
				b.removeDiscovery(*e)
			}
			e.Component = want
			if e.enabled {
				b.publishDiscovery(*e)
			}
		}
	})
}

func (b *Bridge) publishState(id int, v engine.Value) {
	var s string
	switch e := b.exposed[b.pos[id]]; {
	case e.Dimmable:
		s = ha.LightState(int(v))
	case e.Component == ha.Sensor && e.kind == engine.Decimal:
		s = ha.Decimal(int64(v))
	case e.Component == ha.Sensor:
		s = strconv.FormatInt(int64(v), 10)
	default:
		s = ha.BoolState(v != engine.Off)
	}
	_ = b.pub.Publish(ha.StateTopic(id), []byte(s), true)
}

// SetSelection re-applies the operator's choice live: entities turned on
// get discovery + current state (re)published, entities turned off get their
// retained discovery cleared so HA removes them. Runs on the engine goroutine so
// it serializes with the OnChange publishers.
func (b *Bridge) SetSelection(sel Selection) {
	b.submit(func() {
		b.know(func(old map[int]string) map[int]string { // to take them away again some day
			m, more := maps.Clone(old), false
			for i := range b.exposed {
				if e := &b.exposed[i]; e.Part != "" && m[e.ID] == "" && sel.Has(e.Entity) {
					if m == nil {
						m = map[int]string{}
					}
					m[e.ID], more = e.DeviceID(), true
				}
			}
			if !more {
				return nil
			}
			return m
		})
		for i := range b.exposed {
			e := &b.exposed[i]
			want := sel.Has(e.Entity)
			if want == e.enabled {
				continue
			}
			e.enabled = want
			if want {
				b.publishDiscovery(*e)
				if res := b.eng.Get(e.ID); res != nil {
					b.publishState(e.ID, res.Value())
				}
			} else {
				b.removeDiscovery(*e)
				if b.held[e.ID] {
					delete(b.held, e.ID)
					b.eng.Request(e.ID, engine.Off)
				}
			}
		}
	})
}

// HandleCommand applies an inbound HA command (topic "ihc/<id>/set", payload
// ON/OFF, or JSON for a dimmable light) to the engine, on the engine goroutine.
// Commands for entities that are not selected and for those that only report are ignored.
func (b *Bridge) HandleCommand(topic string, payload []byte) {
	if topic == ha.HomeStatusTopic {
		if string(payload) == ha.Offline {
			b.submit(b.release)
		}
		return
	}
	id, ok := ha.ParseCommandID(topic)
	if !ok {
		return
	}
	i, ok := b.pos[id]
	if !ok || !b.exposed[i].Device.Controllable() {
		return
	}
	v := engine.Off
	if strings.EqualFold(strings.TrimSpace(string(payload)), "ON") {
		v = engine.On
	}
	if b.exposed[i].Dimmable {
		level, ok := ha.LightCommand(payload)
		if !ok {
			return
		}
		v = engine.Value(level)
	}
	b.submit(func() {
		if !b.enabledFor(id) || b.exposed[i].Component == ha.BinarySensor {
			return
		}
		if b.exposed[i].Part == project.Inputs {
			if v == engine.Off {
				delete(b.held, id)
			} else {
				b.held[id] = true
			}
		}
		b.eng.Request(id, v)
	})
}
