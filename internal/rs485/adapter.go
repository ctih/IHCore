package rs485

import (
	"bytes"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"ihc-fw/internal/driver"
)

// The points of a channel (driver.Point.Num); the light level is 0.
const (
	PointFault = 1 // 1..4: the errors in the order of faultNames
	PointUp    = 5
	PointDown  = 6
)

const (
	pollEvery  = 2048 * time.Millisecond // each channel
	fastPoll   = 250 * time.Millisecond  // any channel, for a while after a command:
	fastFor    = 2 * time.Second         // the next press of a button builds on the level
	shortPress = 500 * time.Millisecond
	answerWait = 100 * time.Millisecond
	frameGap   = 5 * time.Millisecond
	tries      = 3
	offlineTry = 3 // polls without an answer until a channel counts as offline
	unknown    = -1
)

// Line is the serial line (Port, or a dimmer in a test).
type Line interface {
	Send(frame []byte) error
	Read(b []byte) (int, error) // waits a short while; 0 if nothing came
	Close() error
}

// Channel is one dimmer channel as the project describes it.
type Channel struct {
	ID       int // 0x80..0xBF
	Name     string
	Sync     bool // both channels of the dimmer follow each other
	Settings Settings
	Scenes   []Scene
}

type channel struct {
	Channel
	ready  bool // its settings and scenes are right
	level  int  // last level handed to the engine, or unknown
	faults byte
	skip   int // polls to ignore after a command: the light is still moving
	missed int
	online bool
	up     press
	down   press
}

// press tells a short press from a long one.
type press struct {
	timer *time.Timer
	long  bool
}

// Adapter is the master of the line. Commands never block: a goroutine sends them
// between the polls that read back the light levels.
type Adapter struct {
	line Line
	ch   chan driver.InputEvent
	quit chan struct{}
	done chan struct{}
	wake chan struct{}

	mu     sync.Mutex // guards everything below
	chans  []*channel
	queue  []message
	run    bool
	closed bool
}

// NewAdapter wraps an open line. Start begins to use it.
func NewAdapter(l Line) *Adapter {
	return &Adapter{line: l, ch: make(chan driver.InputEvent, 64),
		quit: make(chan struct{}), done: make(chan struct{}), wake: make(chan struct{}, 1)}
}

// Start brings the channels in line with the project and keeps polling them.
func (a *Adapter) Start(chans []Channel) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.run || a.closed || len(chans) == 0 {
		return
	}
	for _, c := range chans {
		a.chans = append(a.chans, &channel{Channel: c, level: unknown, online: true})
	}
	a.run = true
	go a.master()
}

// Inputs returns the levels and errors that the dimmers report.
func (a *Adapter) Inputs() <-chan driver.InputEvent { return a.ch }

// Close stops the polling and closes the line.
func (a *Adapter) Close() error {
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return nil
	}
	a.closed = true
	run := a.run
	a.mu.Unlock()
	close(a.quit)
	if run {
		<-a.done
	}
	return a.line.Close()
}

// Fault says what is wrong with a channel, "" if nothing is.
func (a *Adapter) Fault(id int) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	c := a.find(id)
	switch {
	case c == nil:
		return ""
	case !c.online:
		return "offline"
	}
	return faultText(c.faults)
}

func faultText(flags byte) string {
	var s []string
	for i, n := range faultNames {
		if flags&(0x80>>i) != 0 {
			s = append(s, n)
		}
	}
	return strings.Join(s, ", ")
}

func (a *Adapter) find(id int) *channel {
	for _, c := range a.chans {
		if c.ID == id {
			return c
		}
	}
	return nil
}

// ---- commands ----

// post queues a message; the caller holds mu. A newer level replaces one of the
// same channel that is still waiting.
func (a *Adapter) post(m message) {
	if m.typ == typeSetLevel {
		for i, q := range a.queue {
			if q.typ == m.typ && q.id == m.id {
				a.queue = append(a.queue[:i], a.queue[i+1:]...)
				break
			}
		}
	}
	a.queue = append(a.queue, m)
	select {
	case a.wake <- struct{}{}:
	default:
	}
}

// SetLevel sets a channel's light to 0..100 percent.
func (a *Adapter) SetLevel(p driver.Point, level int) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	c := a.find(p.Channel)
	if c == nil {
		return fmt.Errorf("no dimmer channel 0x%02X", p.Channel)
	}
	c.level, c.skip = unknown, 1
	a.post(message{byte(c.ID), typeSetLevel, []byte{byte(level)}})
	return nil
}

// SetOutput is a press or release of "up" or "down".
func (a *Adapter) SetOutput(p driver.Point, on bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	c := a.find(p.Channel)
	if c == nil {
		return fmt.Errorf("no dimmer channel 0x%02X", p.Channel)
	}
	a.press(c, p.Num == PointUp, on)
	return nil
}

// press: short turns the light on or off, long dims until the release. The caller
// holds mu.
func (a *Adapter) press(c *channel, up, on bool) {
	p, short, start, stop := &c.down, byte(0), byte(dimDownStart), byte(dimDownStop)
	if up {
		p, short, start, stop = &c.up, 1, dimUpStart, dimUpStop
	}
	if on {
		p.clear()
		var t *time.Timer
		t = time.AfterFunc(shortPress, func() {
			a.mu.Lock()
			defer a.mu.Unlock()
			if p.timer == t && !a.closed {
				p.long = true
				a.post(message{byte(c.ID), typeDim, []byte{start}})
			}
		})
		p.timer = t
		return
	}
	switch {
	case p.timer == nil:
		return
	case p.long:
		a.post(message{byte(c.ID), typeDim, []byte{stop}})
	default:
		a.post(message{byte(c.ID), typeOnOff, []byte{short}})
	}
	p.clear()
}

func (p *press) clear() {
	if p.timer != nil {
		p.timer.Stop()
	}
	p.timer, p.long = nil, false
}

// RecallScene lets every channel go to its level of a scene.
func (a *Adapter) RecallScene(num int) { a.scene(num, typeRecallScene) }

// StoreScene makes the present levels the ones of a scene.
func (a *Adapter) StoreScene(num int) { a.scene(num, typeStoreScene) }

func (a *Adapter) scene(num int, typ byte) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.post(message{broadcast, typ, []byte{byte(num)}})
}

// DimScene starts to dim the channels of a scene up or down.
func (a *Adapter) DimScene(num int, up bool) {
	a.eachOf(num, func(c *channel) {
		if up {
			c.down.clear()
		} else {
			c.up.clear()
		}
		a.press(c, up, true)
	})
}

// StopScene ends DimScene.
func (a *Adapter) StopScene(num int) {
	a.eachOf(num, func(c *channel) {
		a.press(c, true, false)
		a.press(c, false, false)
	})
}

// eachOf runs fn, with mu held, for every channel that has the scene.
func (a *Adapter) eachOf(num int, fn func(*channel)) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, c := range a.chans {
		for _, s := range c.Scenes {
			if s.Num == num {
				fn(c)
				break
			}
		}
	}
}

// ---- the master goroutine ----

func (a *Adapter) master() {
	defer close(a.done)
	next := time.Now()
	var fastUntil time.Time
	for i := 0; ; {
		select {
		case <-a.quit:
			return
		case <-a.wake:
			a.sendQueue()
			now := time.Now()
			fastUntil = now.Add(fastFor)
			if t := now.Add(fastPoll); t.Before(next) {
				next = t
			}
			continue
		case <-time.After(time.Until(next)):
		}
		a.poll(a.chans[i%len(a.chans)])
		i++
		next = time.Now()
		switch {
		case i < len(a.chans): // the first round needs no waiting
		case next.Before(fastUntil):
			next = next.Add(fastPoll)
		default:
			next = next.Add(pollEvery / time.Duration(len(a.chans)))
		}
	}
}

// sendQueue sends the waiting commands. The dimmers do not answer them.
func (a *Adapter) sendQueue() {
	for {
		a.mu.Lock()
		if len(a.queue) == 0 {
			a.mu.Unlock()
			return
		}
		m := a.queue[0]
		a.queue = a.queue[1:]
		a.mu.Unlock()
		if err := a.line.Send(m.encode()); err != nil {
			log.Printf("rs485: %v", err)
		}
		time.Sleep(frameGap)
	}
}

// ask sends a question and returns the data of the answer.
func (a *Adapter) ask(m message) ([]byte, error) {
	if err := a.line.Send(m.encode()); err != nil {
		return nil, err
	}
	defer time.Sleep(frameGap)
	var got []byte
	buf := make([]byte, 300)
	for end := time.Now().Add(answerWait); ; {
		n, err := a.line.Read(buf)
		if err != nil {
			return nil, err
		}
		got = append(got, buf[:n]...)
		r, err := decode(got)
		if err != nil {
			return nil, err
		}
		if r != nil {
			if r.id != m.id || r.typ != m.typ {
				return nil, fmt.Errorf("answer to something else: % x", got)
			}
			return r.data, nil
		}
		if n == 0 || time.Now().After(end) {
			return nil, errTimeout
		}
	}
}

func (a *Adapter) askAgain(m message) (d []byte, err error) {
	for i := 0; i < tries; i++ {
		if d, err = a.ask(m); err == nil {
			return d, nil
		}
	}
	return nil, err
}

// poll reads a channel's level and errors.
func (a *Adapter) poll(c *channel) {
	d, err := a.ask(message{id: byte(c.ID), typ: typeLevel})
	if err == nil && len(d) < 2 {
		err = fmt.Errorf("short level answer % x", d)
	}
	if err != nil {
		a.missed(c, err)
		return
	}
	a.mu.Lock()
	back := !c.online
	c.missed, c.online = 0, true
	a.mu.Unlock()
	if back {
		log.Printf("rs485: %s is back", c.Name)
		c.ready = false
	}
	if !c.ready {
		if err := a.setUp(c); err != nil {
			log.Printf("rs485: %s: set up: %v", c.Name, err)
		}
	}

	level, faults := int(d[0]), d[1]
	a.mu.Lock()
	newLevel := false
	if c.skip > 0 {
		c.skip--
	} else if level <= 100 && level != c.level {
		c.level, newLevel = level, true
	}
	changed := c.faults ^ faults
	c.faults = faults
	a.mu.Unlock()

	if newLevel {
		a.emit(driver.InputEvent{Point: driver.Point{Bus: driver.Rs485, Channel: c.ID, Output: true, Dimming: true},
			On: level > 0, Level: level})
	}
	if changed != 0 {
		if s := faultText(faults); s != "" {
			log.Printf("rs485: %s reports: %s", c.Name, s)
		} else {
			log.Printf("rs485: %s: no errors any more", c.Name)
		}
	}
	for i := range faultNames {
		if bit := byte(0x80 >> i); changed&bit != 0 {
			a.emit(driver.InputEvent{Point: driver.Point{Bus: driver.Rs485, Channel: c.ID, Num: PointFault + i},
				On: faults&bit != 0})
		}
	}
}

func (a *Adapter) missed(c *channel, err error) {
	a.mu.Lock()
	c.missed++
	gone := c.missed == offlineTry
	if gone {
		c.online = false
	}
	a.mu.Unlock()
	if gone {
		log.Printf("rs485: %s (0x%02X) does not answer: %v", c.Name, c.ID, err)
	}
}

func (a *Adapter) emit(ev driver.InputEvent) {
	ev.Signal, ev.Battery = -1, -1
	select {
	case a.ch <- ev:
	case <-a.quit:
	}
}

// setUp gives a channel the project's settings and scenes. The dimmer remembers
// them, so only what differs is written.
func (a *Adapter) setUp(c *channel) error {
	id := byte(c.ID)
	d, err := a.askAgain(message{id: id, typ: typeInfo})
	if err != nil {
		return err
	}
	about := "unknown version"
	if len(d) > serialLen {
		if v, err := a.askAgain(message{bySerial, typeVersion, d[:serialLen]}); err == nil {
			about = version(v)
		}
	}
	sync := []byte{0}
	if c.Sync {
		sync[0] = 1
	}
	if _, err = a.askAgain(message{id, typeSync, sync}); err != nil {
		return fmt.Errorf("synchronisation: %w", err)
	}
	var wrote []string
	want := c.Settings.encode()
	if d, err = a.askAgain(message{id: id, typ: typeSettings}); err != nil || !bytes.Equal(d, want) {
		if _, err = a.askAgain(message{id, typeSetSettings, want}); err != nil {
			return fmt.Errorf("settings: %w", err)
		}
		wrote = append(wrote, "settings")
	}
	if !a.scenesRight(c) {
		if _, err = a.askAgain(message{id: id, typ: typeDeleteScenes}); err != nil {
			return fmt.Errorf("delete scenes: %w", err)
		}
		for _, s := range c.Scenes {
			if _, err = a.askAgain(message{id, typeAssignScene, s.encode()}); err != nil {
				return fmt.Errorf("scene %d: %w", s.Num, err)
			}
		}
		wrote = append(wrote, "scenes")
	}
	c.ready = true
	s := "already as in the project"
	if len(wrote) > 0 {
		s = "wrote " + strings.Join(wrote, " and ")
	}
	log.Printf("rs485: %s (0x%02X) online, %s, %s", c.Name, c.ID, about, s)
	return nil
}

// scenesRight reports whether the channel has just its scenes, as far as any scene
// number of the project goes.
func (a *Adapter) scenesRight(c *channel) bool {
	want := map[int][]byte{}
	last := 0
	for _, o := range a.chans {
		for _, s := range o.Scenes {
			if s.Num > last {
				last = s.Num
			}
			if o == c {
				want[s.Num] = s.encode()
			}
		}
	}
	for n := 0; n <= last; n++ {
		q := message{byte(c.ID), typeScene, []byte{byte(n)}}
		if w := want[n]; w != nil {
			if d, err := a.askAgain(q); err != nil || !bytes.Equal(d, w) {
				return false
			}
		} else if _, err := a.ask(q); err != errTimeout { // no answer: no such scene
			return false
		}
	}
	return true
}

// version reads the application version, e.g. "firmware T.01.01.37".
func version(d []byte) string {
	if len(d) < serialLen+8 {
		return "unknown version"
	}
	v := d[serialLen+4:]
	return fmt.Sprintf("firmware %c.%02d.%02d.%02d", v[0], v[1], v[2], v[3])
}
