package matter

import (
	"math"
	"slices"
	"strconv"
	"strings"
)

// The bridge: one device for every lamp, outlet, contact and sensor of the house.

// Kind is what a device is to Matter.
type Kind uint32

const (
	Light       Kind = 0x0100
	Dimmer      Kind = 0x0101 // a lamp with a level of 0..100
	Plug        Kind = 0x010A
	Contact     Kind = 0x0015 // a door or window; on = open
	Occupancy   Kind = 0x0107
	Leak        Kind = 0x0043
	Smoke       Kind = 0x0076
	Temperature Kind = 0x0302 // hundredths of a degree
	Humidity    Kind = 0x0307 // hundredths of a percent
	Illuminance Kind = 0x0106 // lux
)

// Device is something in the house.
type Device struct {
	ID      int // in the project
	Kind    Kind
	Name    string // with the room
	Room    string
	Product string
	Set     func(level int) // 0..100, for those that can be switched
	Battery Battery
}

// Battery is what a device with a battery says about it. More than this it does not know.
type Battery uint8

const (
	NoBattery Battery = iota // or nothing is known about it
	BatteryOK
	BatteryLow
)

type device struct {
	Device
	endpoint uint16
	value    int64
	known    bool // there is a value
	level    int  // the last one that was not 0
}

const (
	clIdentify    = 0x03
	clOnOff       = 0x06
	clLevel       = 0x08
	clActions     = 0x25
	clPower       = 0x2F
	clBridged     = 0x39
	clBoolean     = 0x45
	clSmoke       = 0x5C
	clIlluminance = 0x400
	clTemperature = 0x402
	clHumidity    = 0x405
	clOccupancy   = 0x406
)

func (n *Node) build(devices []Device) {
	n.model = model{devices: map[int]*device{}}
	add := func(e *endpoint) { n.model.endpoints = append(n.model.endpoints, e) }
	add(newEndpoint(0, []uint32{typeRoot}, accessControl, basic, general, network, diagnostics, admin, credentials, groupKeys))
	add(newEndpoint(1, []uint32{typeAggregator}, actions))
	rooms := map[string][]uint16{}
	for _, d := range devices {
		own := clustersOf[d.Kind]
		if own == nil || n.model.devices[d.ID] != nil {
			continue
		}
		id := n.st.Endpoints[d.ID]
		if id == 0 {
			id = n.st.NextEndpoint
			n.st.NextEndpoint++
			n.st.Endpoints[d.ID] = id
		}
		x := &device{Device: d, endpoint: id, level: 100}
		n.model.devices[d.ID] = x
		types, has := []uint32{uint32(d.Kind), typeBridged}, append([]*cluster{bridged}, own...)
		if d.Battery != NoBattery {
			types, has = append(types, typePower), append(has, battery)
		}
		e := newEndpoint(id, types, has...)
		e.device = x
		add(e)
		if d.Room != "" {
			rooms[d.Room] = append(rooms[d.Room], id)
		}
	}
	slices.SortFunc(n.model.endpoints, func(a, b *endpoint) int { return int(a.id) - int(b.id) })
	for name, ids := range rooms {
		slices.Sort(ids)
		n.model.rooms = append(n.model.rooms, room{name, ids})
	}
	slices.SortFunc(n.model.rooms, func(a, b room) int { return strings.Compare(a.name, b.name) })
	n.save()
}

// Update tells the node the value of a device. It never waits, because the engine of the
// house calls it.
func (n *Node) Update(id int, value int64) {
	n.mu.Lock()
	n.fresh[id] = value
	n.mu.Unlock()
	select {
	case n.wake <- struct{}{}:
	default:
	}
}

func (n *Node) update(id int, value int64) {
	d := n.model.devices[id]
	if d == nil || d.known && d.value == value {
		return
	}
	d.value, d.known = value, true
	if value > 0 {
		d.level = int(min(value, 100))
	}
	switch d.Kind {
	case Dimmer:
		n.changed(d.endpoint, clLevel, 0)
		n.changed(d.endpoint, clOnOff, 0)
	case Light, Plug:
		n.changed(d.endpoint, clOnOff, 0)
	case Contact, Leak:
		n.changed(d.endpoint, clBoolean, 0)
	case Occupancy:
		n.changed(d.endpoint, clOccupancy, 0)
	case Smoke:
		n.changed(d.endpoint, clSmoke, 0, 1)
	case Temperature:
		n.changed(d.endpoint, clTemperature, 0)
	case Humidity:
		n.changed(d.endpoint, clHumidity, 0)
	case Illuminance:
		n.changed(d.endpoint, clIlluminance, 0)
	}
}

// SetDevices changes what is offered, while the apps stay connected.
func (n *Node) SetDevices(devices []Device) {
	n.call(func() {
		old := n.model
		n.build(devices)
		for _, e := range n.model.endpoints {
			var o *endpoint
			if i := slices.IndexFunc(old.endpoints, func(o *endpoint) bool { return o.id == e.id }); i >= 0 {
				o = old.endpoints[i]
			}
			for i, k := range e.clusters {
				if o != nil {
					if before, j := o.cluster(k.id); before != nil {
						e.versions[i] = o.versions[j]
						continue
					}
				}
				for _, a := range slices.Concat(k.attrs, everyCluster) {
					n.changed(e.id, k.id, a.id)
				}
			}
			if o == nil || o.device == nil {
				continue
			}
			d, was := e.device, o.device
			d.value, d.known, d.level = was.value, was.known, was.level
			if !slices.Equal(e.types, o.types) {
				n.changed(e.id, clDescriptor, 0, 1)
			}
			if d.Battery != was.Battery {
				n.changed(e.id, clPower, batLevel, batReplace)
				n.changed(e.id, clSmoke, 0, 3)
			}
		}
		if slices.EqualFunc(old.endpoints, n.model.endpoints, func(a, b *endpoint) bool { return a.id == b.id }) {
			return
		}
		n.changed(0, clDescriptor, 3)
		n.changed(1, clDescriptor, 3)
		n.changed(1, clActions, 1)
	})
}

const (
	batLevel   = 14
	batReplace = 15
)

// lowBattery is 1 when the battery is low, which is a warning to Matter.
func lowBattery(c *ctx) uint64 {
	if c.e.device.Battery == BatteryLow {
		return 1
	}
	return 0
}

var battery = &cluster{id: clPower, revision: 3, features: 2, attrs: []attribute{
	fixed(0, 1), fixed(1, 0), // in use, and the first choice
	text(2, func(*ctx) string { return "Battery" }),
	number(batLevel, lowBattery),
	{id: batReplace, read: func(c *ctx, w *Writer, t Tag) { w.Bool(t, lowBattery(c) != 0) }},
	fixed(16, 0), // who can replace it depends on the product
	{id: 31, read: func(c *ctx, w *Writer, t Tag) { w.Array(t); w.Uint(Anon, uint64(c.e.id)); w.End() }},
}}

func (c *ctx) on() bool { return c.e.device.value != 0 }

// switchTo sets a lamp or outlet: 0 = off, 100 = on.
func (c *ctx) switchTo(level int) status {
	d := c.e.device
	if level > 0 && d.Kind != Dimmer {
		level = 100
	}
	if d.Set != nil {
		d.Set(level)
	}
	return ok
}

func levelOf(percent int) uint64 { return uint64(max(1, (percent*254+50)/100)) }

func percentOf(level uint64) int { return max(1, int(min(level, 254)*100+127)/254) }

func uniqueID(c *ctx) string { return c.n.st.Unique[:20] + strconv.Itoa(c.e.device.ID) }

var bridged = &cluster{id: clBridged, revision: 4, attrs: []attribute{
	text(3, func(c *ctx) string { return short(c.e.device.Product, 32) }),
	text(5, func(c *ctx) string { return short(c.e.device.Name, 32) }),
	fixedBool(17, true),
	text(18, func(c *ctx) string { return short(uniqueID(c), 32) }),
}}

var identify = &cluster{id: clIdentify, revision: 5, attrs: []attribute{
	{id: 0, read: func(_ *ctx, w *Writer, t Tag) { w.Uint(t, 0) }, write: func(*ctx, Value, bool) status { return ok }},
	fixed(1, 0), // there is nothing to see
}, commands: []command{{id: 0, answer: none, needs: manage, run: func(*ctx, Value, *Writer) status { return ok }}}}

func switchCommand(id uint32, f func(c *ctx) int) command {
	return command{id: id, answer: none, run: func(c *ctx, _ Value, _ *Writer) status { return c.switchTo(f(c)) }}
}

func onLevel(c *ctx) int { return c.e.device.level }

func toggle(c *ctx) int {
	if c.on() {
		return 0
	}
	return onLevel(c)
}

func off(*ctx) int { return 0 }

func onOff(lamp bool) *cluster {
	k := &cluster{id: clOnOff, revision: 6, attrs: []attribute{
		{id: 0, read: func(c *ctx, w *Writer, t Tag) { w.Bool(t, c.on()) }},
	}, commands: []command{switchCommand(0, off), switchCommand(1, onLevel), switchCommand(2, toggle)}}
	k.features = 1
	number := func(id uint32, null bool) attribute { // timers and scenes that the project does itself
		return attribute{id: id, read: func(_ *ctx, w *Writer, t Tag) {
			if null {
				w.Null(t)
			} else {
				w.Uint(t, 0)
			}
		}, write: func(*ctx, Value, bool) status { return constraintError }}
	}
	k.attrs = append(k.attrs, fixedBool(0x4000, true), number(0x4001, false), number(0x4002, false), number(0x4003, true))
	k.commands = append(k.commands, switchCommand(0x40, off), switchCommand(0x41, onLevel), switchCommand(0x42, onLevel))
	return k
}

// move handles the commands that set or change the level. How fast it changes is up to
// the dimmer.
func move(id uint32, onlyWhenOn bool, target func(c *ctx, v Value) (percent int, good bool)) command {
	return command{id: id, answer: none, run: func(c *ctx, v Value, _ *Writer) status {
		if onlyWhenOn && !c.on() {
			mask, _ := v.Get(3).Uint()
			override, _ := v.Get(4).Uint()
			if mask&override&1 == 0 {
				return ok
			}
		}
		p, good := target(c, v)
		if !good {
			return invalidCommand
		}
		return c.switchTo(p)
	}}
}

func moveTo(_ *ctx, v Value) (int, bool) {
	l, good := v.Get(0).Uint()
	return percentOf(l), good
}

func moveUpDown(_ *ctx, v Value) (int, bool) {
	down, good := v.Get(0).Uint()
	if down == 1 {
		return 1, good
	}
	return 100, good
}

func step(c *ctx, v Value) (int, bool) {
	down, ok1 := v.Get(0).Uint()
	size, ok2 := v.Get(1).Uint()
	now, by := int(c.e.device.value), percentOf(size)
	if down == 1 {
		by = -by
	}
	return min(100, max(1, now+by)), ok1 && ok2
}

func levelControl() *cluster {
	k := &cluster{id: clLevel, revision: 6, features: 3, attrs: []attribute{
		{id: 0, read: func(c *ctx, w *Writer, t Tag) { w.Uint(t, levelOf(c.e.device.level)) }},
		fixed(1, 0), fixed(2, 1), fixed(3, 254),
		{id: 15, read: func(_ *ctx, w *Writer, t Tag) { w.Uint(t, 0) }, write: func(_ *ctx, v Value, _ bool) status {
			if u, _ := v.Uint(); u != 0 {
				return constraintError
			}
			return ok
		}},
		fixedNull(17), fixedNull(0x4000),
	}}
	k.attrs[5].write = func(*ctx, Value, bool) status { return constraintError }
	k.attrs[6].write = k.attrs[5].write
	stop := func(id uint32) command {
		return command{id: id, answer: none, run: func(*ctx, Value, *Writer) status { return ok }}
	}
	k.commands = []command{move(0, true, moveTo), move(1, true, moveUpDown), move(2, true, step), stop(3),
		move(4, false, moveTo), move(5, false, moveUpDown), move(6, false, step), stop(7)}
	return k
}

func measured(id uint32, revision uint16, low, high int64, convert func(v int64) int64) *cluster {
	write := func(w *Writer, t Tag, v int64) {
		if low < 0 {
			w.Int(t, v)
		} else {
			w.Uint(t, uint64(v))
		}
	}
	return &cluster{id: id, revision: revision, attrs: []attribute{
		{id: 0, read: func(c *ctx, w *Writer, t Tag) {
			if d := c.e.device; d.known {
				write(w, t, min(high, max(low, convert(d.value))))
			} else {
				w.Null(t)
			}
		}},
		{id: 1, read: func(_ *ctx, w *Writer, t Tag) { write(w, t, low) }},
		{id: 2, read: func(_ *ctx, w *Writer, t Tag) { write(w, t, high) }},
	}}
}

func same(v int64) int64 { return v }

func boolean(inverted bool) *cluster {
	return &cluster{id: clBoolean, revision: 1, attrs: []attribute{
		{id: 0, read: func(c *ctx, w *Writer, t Tag) { w.Bool(t, c.on() != inverted) }},
	}}
}

func smokeState(c *ctx) uint64 {
	if c.on() {
		return 2 // critical
	}
	return 0
}

var clustersOf = map[Kind][]*cluster{
	Light:       {identify, onOff(true)},
	Dimmer:      {identify, onOff(true), levelControl()},
	Plug:        {identify, onOff(false)},
	Contact:     {identify, boolean(true)}, // true = touching = closed
	Leak:        {identify, boolean(false)},
	Temperature: {identify, measured(clTemperature, 4, -5000, 12500, same)},
	Humidity:    {identify, measured(clHumidity, 3, 0, 10000, same)},
	Illuminance: {identify, measured(clIlluminance, 3, 0, 0xFFFE, func(lux int64) int64 {
		if lux <= 0 {
			return 0
		}
		return int64(10000*math.Log10(float64(lux))) + 1
	})},
	Occupancy: {identify, {id: clOccupancy, revision: 5, features: 2, attrs: []attribute{
		number(0, func(c *ctx) uint64 {
			if c.on() {
				return 1
			}
			return 0
		}),
		fixed(1, 0), fixed(2, 1), // by warmth (PIR)
	}}},
	Smoke: {identify, {id: clSmoke, revision: 1, features: 1, attrs: []attribute{
		number(0, func(c *ctx) uint64 { // the most important
			if c.on() {
				return 1
			}
			return 3 * lowBattery(c)
		}), number(1, smokeState),
		number(3, lowBattery), fixedBool(5, false), fixedBool(6, false), fixed(7, 0),
	}}},
}

// actions tells the rooms. Home Assistant makes its areas from them.
var actions = &cluster{id: clActions, revision: 1, attrs: []attribute{
	{id: 0, read: func(_ *ctx, w *Writer, t Tag) { w.Array(t); w.End() }},
	{id: 1, read: func(c *ctx, w *Writer, t Tag) {
		w.Array(t)
		for i, r := range c.n.model.rooms {
			w.Struct(Anon)
			w.Uint(0, uint64(i+1))
			w.Text(1, short(r.name, 32))
			w.Uint(2, 1) // a room
			w.Array(3)
			for _, id := range r.endpoints[:min(len(r.endpoints), 256)] {
				w.Uint(Anon, uint64(id))
			}
			w.End()
			w.End()
		}
		w.End()
	}},
}}
