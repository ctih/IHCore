// Package northbound bridges the logic engine to Home Assistant over MQTT: it
// publishes each exposed resource's state (and HA auto-discovery), and turns HA
// commands into engine value requests. Unlike the old southbound bridge (which
// polled the stock app's Open API), this sits directly on the native engine — the
// controller's source of truth — so it is push-based and fast.
package northbound

import (
	"errors"
	"strings"
	"time"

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

type exposed struct {
	id           int
	name         string
	component    string // ha.Switch | ha.BinarySensor | ha.Light
	controllable bool
	enabled      bool // false = excluded from Home Assistant by the operator
}

// Bridge publishes engine state to MQTT/HA and applies HA commands.
type Bridge struct {
	eng     *engine.Engine
	pub     Publisher
	submit  func(func()) // run on the engine's single goroutine (Loop.Submit)
	prefix  string       // HA discovery prefix
	device  string       // HA device name
	exposed []exposed
	pos     map[int]int // resource id -> index in exposed
}

// ComponentFor returns the HA component of a resource, or ok=false when it is not
// exposed.
func ComponentFor(r project.Resource) (component string, controllable, ok bool) {
	switch {
	case !r.Physical():
	case r.Dimmable():
		return ha.Light, true, true
	case r.Switchable():
		return ha.Switch, true, true
	case strings.Contains(r.Kind, "input"):
		return ha.BinarySensor, false, true
	}
	return "", false, false
}

// New builds a bridge exposing the project's physical I/O: outputs as HA switches
// and dimmers as lights (controllable), inputs as binary sensors. Resource ids in exclude are kept in
// the model but not published to HA. submit funnels commands onto the engine
// goroutine.
func New(eng *engine.Engine, p *project.Project, pub Publisher, submit func(func()), prefix, device string, exclude map[int]bool) *Bridge {
	b := &Bridge{eng: eng, pub: pub, submit: submit, prefix: prefix, device: device, pos: map[int]int{}}
	for _, r := range p.Resources {
		comp, controllable, ok := ComponentFor(r)
		if !ok {
			continue
		}
		b.pos[r.ID] = len(b.exposed)
		b.exposed = append(b.exposed, exposed{
			id: r.ID, name: r.FriendlyName(), component: comp,
			controllable: controllable, enabled: !exclude[r.ID],
		})
	}
	return b
}

// errLoopStopped: the engine goroutine did not run a job (loop stopped/stuck).
var errLoopStopped = errors.New("northbound: engine loop not running")

// onLoop runs fn on the engine goroutine and waits for it. The engine (and the
// exposed[].enabled flags, which SetExcluded changes there) is single-goroutine;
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
// discovery for excluded ones, registers a per-resource state publisher, and
// subscribes for commands. Set the MQTT client's OnMessage to HandleCommand.
func (b *Bridge) Start() error {
	err := b.onLoop(func() {
		for i := range b.exposed {
			id := b.exposed[i].id
			if res := b.eng.Get(id); res != nil {
				res.OnChange(func(r *engine.Resource) {
					if b.enabledFor(id) {
						b.publishState(id, r.Value())
					}
				})
			}
		}
	})
	if err != nil {
		return err
	}
	return b.Resync()
}

// Resync (re)subscribes for commands and republishes discovery and current state
// for every entity, without registering new change publishers. Call it after
// the underlying MQTT connection was re-established (the broker forgets the
// subscription of a clean session, and HA may have restarted meanwhile).
func (b *Bridge) Resync() error {
	if err := b.pub.Subscribe(ha.CommandWildcard); err != nil {
		return err
	}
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
			if res := b.eng.Get(e.id); res != nil {
				s.has, s.value = true, res.Value()
			}
			snaps = append(snaps, s)
		}
	})
	if err != nil {
		return err
	}
	for _, s := range snaps {
		if !s.e.enabled {
			b.removeDiscovery(s.e) // clear any retained config from a previous run
			continue
		}
		b.publishDiscovery(s.e)
		if s.has {
			b.publishState(s.e.id, s.value) // current state (retained)
		}
	}
	return nil
}

func (b *Bridge) enabledFor(id int) bool {
	if i, ok := b.pos[id]; ok {
		return b.exposed[i].enabled
	}
	return false
}

func (b *Bridge) publishDiscovery(e exposed) {
	b.pub.Publish(
		ha.DiscoveryTopic(b.prefix, e.component, e.id),
		ha.DiscoveryPayloadNamed(e.component, e.id, e.name, b.device),
		true,
	)
}

// removeDiscovery clears a retained discovery config so HA drops the entity.
func (b *Bridge) removeDiscovery(e exposed) {
	_ = b.pub.Publish(ha.DiscoveryTopic(b.prefix, e.component, e.id), nil, true)
}

func (b *Bridge) publishState(id int, v engine.Value) {
	s := ha.BoolState(v != engine.Off)
	if b.exposed[b.pos[id]].component == ha.Light {
		s = ha.LightState(int(v))
	}
	_ = b.pub.Publish(ha.StateTopic(id), []byte(s), true)
}

// SetExcluded re-applies the operator's exposure choice live: entities turned on
// get discovery + current state (re)published, entities turned off get their
// retained discovery cleared so HA removes them. Runs on the engine goroutine so
// it serializes with the OnChange publishers.
func (b *Bridge) SetExcluded(exclude map[int]bool) {
	b.submit(func() {
		for i := range b.exposed {
			e := &b.exposed[i]
			want := !exclude[e.id]
			if want == e.enabled {
				continue
			}
			e.enabled = want
			if want {
				b.publishDiscovery(*e)
				if res := b.eng.Get(e.id); res != nil {
					b.publishState(e.id, res.Value())
				}
			} else {
				b.removeDiscovery(*e)
			}
		}
	})
}

// HandleCommand applies an inbound HA command (topic "ihc/<id>/set", payload
// ON/OFF, or JSON for a light) to the engine, on the engine goroutine. Commands for excluded or
// non-controllable entities are ignored.
func (b *Bridge) HandleCommand(topic string, payload []byte) {
	id, ok := ha.ParseCommandID(topic)
	if !ok {
		return
	}
	v := engine.Off
	if strings.EqualFold(strings.TrimSpace(string(payload)), "ON") {
		v = engine.On
	}
	if i, ok := b.pos[id]; ok && b.exposed[i].component == ha.Light {
		level, ok := ha.LightCommand(payload)
		if !ok {
			return
		}
		v = engine.Value(level)
	}
	b.submit(func() {
		if !b.enabledFor(id) {
			return
		}
		b.eng.Request(id, v)
	})
}
