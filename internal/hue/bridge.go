package hue

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"
)

// Times. A sensor that says "motion" stays on until the bridge says otherwise, however
// long that takes. Only when the bridge or the sensor cannot be reached is it off after
// Grace, so that no light stays on for ever.
type Times struct {
	Grace  time.Duration // out of reach for this long: nothing is on any more
	Read   time.Duration // ask for everything this often, since the bridge gives no sign of life
	Press  time.Duration // the shortest press; the logic must be able to see it
	Hold   time.Duration // a button without news for this long has been released
	Turned time.Duration // a knob counts as turning this long after a message
	Dim    time.Duration // from the lowest level of a lamp to the highest
	Settle time.Duration // after a command the lamp counts as told for this long
	Keep   time.Duration // a command that could not be sent for this long is given up
	Gap    time.Duration // between two commands for the same lamp
	Retry  []time.Duration
}

var usual = Times{Grace: 2 * time.Minute, Read: time.Minute, Press: 100 * time.Millisecond, Hold: 10 * time.Second,
	Turned: 500 * time.Millisecond, Dim: 5 * time.Second, Settle: 3 * time.Second, Keep: 30 * time.Second, Gap: 100 * time.Millisecond, Retry: []time.Duration{time.Second, 2 * time.Second, 5 * time.Second, 10 * time.Second, 30 * time.Second}}

// Bridge keeps in touch with a bridge.
type Bridge struct {
	T Times

	// Changed is called after something changed, on the goroutine of Run: a press and its
	// release are two calls.
	Changed func()
	// Moved is called when the bridge has got another address.
	Moved func(Access)

	mu      sync.Mutex
	access  Access
	home    *home
	devs    []Device
	known   map[string]Point // as they count, by id
	press   map[string]*press
	news    map[string][]Change
	up      bool
	err     error
	since   time.Time // when up last changed
	gone    bool      // out of reach for longer than Grace
	away    map[string]time.Time
	missed  int // readings in a row with something the stream should have told
	started time.Time

	stale  bool // devs and lamps are older than home
	lamps  []Lamp
	looks  map[string]look // how they looked when Changed was called
	want   map[string]*want
	queue  []*job
	client client
	work   chan struct{} // there is something in queue
	poked  chan struct{} // something changed without the bridge
}

// look is what is worth telling about a lamp.
type look struct {
	on, reach    bool
	level, mirek int
	color, fx    string
}

// press is what somebody does with a button or a knob.
type press struct {
	on      bool
	from    time.Time
	release time.Time // when it ends if nothing else is heard
	last    time.Time // the bridge's time of the last message about it
	event   string    // what that was
}

// Change is one entry of what happened to a sensor.
type Change struct {
	Time time.Time `json:"time"`
	On   bool      `json:"on"`
}

// maxNews is how many changes are remembered for each sensor.
const maxNews = 10

// New returns the connection to a bridge that was paired. Run starts it.
func New(a Access) *Bridge {
	now := time.Now()
	return &Bridge{T: usual, access: a, known: map[string]Point{}, press: map[string]*press{}, news: map[string][]Change{},
		away: map[string]time.Time{}, since: now, started: now,
		want: map[string]*want{}, work: make(chan struct{}, 1), poked: make(chan struct{}, 1)}
}

// State is how the bridge and its devices are now.
type State struct {
	Up      bool
	Err     error
	Since   time.Time
	Devices []Device
	News    map[string][]Change
	Lamps   []Lamp
}

// State returns a copy.
func (b *Bridge) State() State {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := State{Up: b.up, Err: b.err, Since: b.since, News: map[string][]Change{}}
	for _, d := range b.devs {
		d.Points = slices.Clone(d.Points)
		for i, p := range d.Points {
			if k, ok := b.known[p.ID]; ok {
				d.Points[i] = k
			}
		}
		s.Devices = append(s.Devices, d)
	}
	for id, n := range b.news {
		s.News[id] = slices.Clone(n)
	}
	for _, l := range b.lamps {
		s.Lamps = append(s.Lamps, b.now(l))
	}
	return s
}

// Point returns a point as it counts. known is false as long as nobody can say how it
// is: before the first answer of the bridge.
func (b *Bridge) Point(id string) (p Point, known bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	p, known = b.known[id]
	if !known && (b.home != nil || time.Since(b.started) > b.T.Grace) {
		return Point{ID: id}, true // it does not exist, or the bridge is not there
	}
	return p, known
}

type message struct {
	round   int
	opened  bool
	changes []change
	all     []*resource
	read    bool
	found   []Info
	search  bool
	err     error
}

// Run keeps the connection until ctx ends.
func (b *Bridge) Run(ctx context.Context) {
	in := make(chan message, 16)
	var (
		round    int // of the connection; messages of an earlier one do not count
		stop     context.CancelFunc
		tries    int
		reading  bool
		late     []change // came while everything was being read
		nextRead time.Time
		again    = time.Now()
		access   = b.access
	)
	send := func(m message) {
		select {
		case in <- m:
		case <-ctx.Done():
		}
	}
	var sctx context.Context
	client := access.client(nil)
	b.mu.Lock()
	b.client = client
	b.mu.Unlock()
	var sending sync.WaitGroup
	defer sending.Wait()
	ctx, end := context.WithCancel(ctx)
	defer end()
	sending.Add(1)
	go func() { defer sending.Done(); b.send(ctx) }()
	read := func() {
		reading, late = true, nil
		n, sctx, a, c := round, sctx, access, client
		go func() {
			all, err := a.read(sctx, c)
			send(message{round: n, read: true, all: all, err: err})
		}()
	}
	connect := func() {
		round++
		sctx, stop = context.WithCancel(ctx)
		again = time.Time{}
		n, sctx, a, c := round, sctx, access, client
		go func() {
			err := a.listen(sctx, c, func() { send(message{round: n, opened: true}) },
				func(cs []change) { send(message{round: n, changes: cs}) })
			send(message{round: n, err: err})
		}()
	}
	lost := func(err error) {
		stop()
		round++
		reading = false
		client.CloseIdleConnections()
		again = time.Now().Add(b.T.Retry[min(tries, len(b.T.Retry)-1)])
		tries++
		b.down(err)
		if tries%5 == 0 && !errors.Is(err, ErrKey) { // perhaps it has a new address
			go func() { send(message{search: true, found: Find(ctx)}) }()
		}
	}
	stop = func() {}
	defer func() { stop(); client.CloseIdleConnections() }()
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		next := b.tick(time.Now())
		for _, at := range []time.Time{again, nextRead} {
			if !at.IsZero() && (next.IsZero() || at.Before(next)) {
				next = at
			}
		}
		if next.IsZero() {
			next = time.Now().Add(time.Hour)
		}
		timer.Reset(max(time.Until(next), time.Millisecond))
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			now := time.Now()
			if !again.IsZero() && !now.Before(again) {
				connect()
			}
			if !nextRead.IsZero() && !now.Before(nextRead) {
				nextRead = time.Time{}
				if again.IsZero() && !reading {
					read()
				}
			}
		case <-b.poked:
			b.settle(false)
		case m := <-in:
			switch {
			case m.search:
				for _, f := range m.found {
					if f.ID == access.ID && f.Host != access.Host && !b.isUp() {
						stop()
						client.CloseIdleConnections()
						access.Host = f.Host
						client = access.client(nil)
						b.mu.Lock()
						b.access, b.client = access, client
						b.mu.Unlock()
						if b.Moved != nil {
							b.Moved(access)
						}
						round++
						reading, tries, again = false, 0, time.Now()
					}
				}
			case m.round != round:
			case m.err != nil:
				nextRead = time.Time{}
				lost(m.err)
			case m.opened:
				read()
			case m.read:
				reading, tries, nextRead = false, 0, time.Now().Add(b.T.Read)
				if !b.takeAll(m.all, late) {
					nextRead = time.Time{}
					lost(errStream)
				}
				late = nil
			default:
				if reading {
					late = append(late, m.changes...)
				}
				b.takeChanges(m.changes)
			}
		}
	}
}

var errStream = errors.New("the bridge does not tell about changes any more")

func (b *Bridge) isUp() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.up
}

func (b *Bridge) setUp(up bool, err error) {
	if b.up != up {
		b.up, b.since = up, time.Now()
		poke(b.work)
	}
	b.err = err
}

// down notes that the bridge cannot be reached. The sensors keep their state for now, but
// nobody can hold a button of which nothing is heard.
func (b *Bridge) down(err error) {
	b.mu.Lock()
	b.setUp(false, err)
	for _, p := range b.press {
		p.on = false
	}
	b.mu.Unlock()
	b.settle(true)
}

// takeAll takes over everything the bridge has, and then what changed meanwhile. It
// reports false if the stream seems to be dead although it is open.
func (b *Bridge) takeAll(all []*resource, late []change) (alive bool) {
	b.mu.Lock()
	h := newHome(all)
	for _, c := range late {
		h.take(c)
	}
	// Once can be a message that is still on its way.
	if b.up && b.home.differs(h) {
		b.missed++
	} else {
		b.missed = 0
	}
	alive = b.missed < 2
	b.home, b.stale = h, true
	b.setUp(true, nil)
	b.mu.Unlock()
	b.settle(true)
	return alive
}

func (b *Bridge) takeChanges(cs []change) {
	for _, c := range cs {
		b.mu.Lock()
		if b.home != nil {
			b.home.take(c)
			b.stale = true
		}
		b.mu.Unlock()
		if c.Type != "update" {
			continue
		}
		for _, r := range c.Data {
			if r.Button != nil && r.Button.Report != nil {
				b.pressed(r.ID, r.Button.Report.Event, r.Button.Report.Updated)
			}
			if r.Rotary != nil && r.Rotary.Report != nil {
				b.turned(r.ID, r.Rotary.Report.Rotation.Direction == "clock_wise", r.Rotary.Report.Rotation.Duration, r.Rotary.Report.Updated)
			}
		}
	}
	b.settle(false)
}

func (b *Bridge) pressOf(id string) *press {
	p := b.press[id]
	if p == nil {
		p = &press{}
		b.press[id] = p
	}
	return p
}

// pressed follows a button. at is the bridge's time of the message.
func (b *Bridge) pressed(id, event string, at time.Time) {
	now := time.Now()
	b.mu.Lock()
	p := b.pressOf(id)
	if at.Before(p.last) || at.Equal(p.last) && event == p.event { // told twice
		b.mu.Unlock()
		return
	}
	begin := false
	switch event {
	case "initial_press":
		begin = true
	case "repeat", "long_press": // the first message got lost
		begin = !p.on
	case "short_release": // a press so short that only its end is told
		begin = !p.on
	}
	p.last, p.event = at, event
	again := begin && p.on // pressed again before the release was noticed
	if again {
		p.on = false
	}
	b.mu.Unlock()
	if again {
		b.settle(false)
	}
	b.mu.Lock()
	if begin {
		p.on, p.from = true, now
	}
	switch event {
	case "short_release", "long_release", "double_short_release":
		if e := p.from.Add(b.T.Press); p.on && e.After(now) {
			p.release = e
		} else {
			p.on = false
		}
	default:
		p.release = now.Add(b.T.Hold)
	}
	b.mu.Unlock()
	b.settle(false)
}

// turned follows a knob.
func (b *Bridge) turned(id string, up bool, ms int, at time.Time) {
	on, off := id+"/up", id+"/down"
	if !up {
		on, off = off, on
	}
	now := time.Now()
	b.mu.Lock()
	b.pressOf(off).on = false
	p := b.pressOf(on)
	if !p.on {
		p.on, p.from = true, now
	}
	p.last = at
	p.release = now.Add(b.T.Turned + time.Duration(min(max(ms, 0), 2000))*time.Millisecond)
	b.mu.Unlock()
	b.settle(false)
}

// tick ends what has to end by itself, and returns when to look again.
func (b *Bridge) tick(now time.Time) (next time.Time) {
	b.mu.Lock()
	soon := func(t time.Time) {
		if next.IsZero() || t.Before(next) {
			next = t
		}
	}
	for _, p := range b.press {
		if p.on = p.on && now.Before(p.release); p.on {
			soon(p.release)
		}
	}
	grace := func(from time.Time) {
		if t := from.Add(b.T.Grace); now.Before(t) {
			soon(t)
		}
	}
	if !b.up {
		grace(b.since)
	}
	for _, t := range b.away {
		grace(t)
	}
	for id, w := range b.want {
		if now.Before(w.until) {
			soon(w.until)
		} else {
			delete(b.want, id)
		}
	}
	b.mu.Unlock()
	b.settle(false)
	return next
}

// settle works out how every point counts now, and tells if something changed. always
// tells it anyway.
func (b *Bridge) settle(always bool) {
	b.mu.Lock()
	now := time.Now()
	changed := always
	if b.home != nil && b.stale {
		b.devs, b.lamps, b.stale = b.home.devices(), b.home.lamps(), false
	}
	looks := make(map[string]look, len(b.lamps))
	for _, l := range b.lamps {
		l = b.now(l)
		k := look{l.On, l.Reachable, l.Level, l.Mirek, l.Color, l.Effect}
		looks[l.ID] = k
		old, had := b.looks[l.ID]
		changed = changed || !had || old != k
	}
	changed = changed || len(looks) != len(b.looks)
	b.looks = looks
	gone := !b.up && now.Sub(b.since) >= b.T.Grace
	changed, b.gone = changed || gone != b.gone, gone
	known := make(map[string]Point, len(b.known))
	for _, d := range b.devs {
		if d.Reachable {
			delete(b.away, d.ID)
		} else if _, ok := b.away[d.ID]; !ok {
			b.away[d.ID] = now
		}
		t, away := b.away[d.ID]
		away = away && now.Sub(t) >= b.T.Grace
		for _, p := range d.Points {
			p.Valid = p.Valid && !gone && !away
			p.On = p.On && p.Valid
			// a press counts even if the bridge still takes the device for lost
			if s := b.press[p.ID]; s != nil && (p.Kind == Button || p.Kind == Turn) {
				p.On, p.Since = s.on && !gone, s.last
			}
			old, had := b.known[p.ID]
			switch {
			case !had:
				changed = true
			case old.On != p.On:
				changed = true
				if !p.Since.After(old.Since) { // without a word from the bridge
					p.Since = now
				}
				n := append(b.news[p.ID], Change{p.Since, p.On})
				b.news[p.ID] = n[max(0, len(n)-maxNews):]
			default:
				changed = changed || old.Valid != p.Valid || old.Value != p.Value
				if old.Since.After(p.Since) {
					p.Since = old.Since
				}
			}
			known[p.ID] = p
		}
	}
	changed = changed || len(known) != len(b.known)
	b.known = known
	b.mu.Unlock()
	if changed && b.Changed != nil {
		b.Changed()
	}
}
