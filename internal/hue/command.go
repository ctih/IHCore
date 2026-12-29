package hue

import (
	"context"
	"errors"
	"io"
	"log"
	"math"
	"time"
)

// Command is what a lamp shall do. What it leaves out stays as it is.
type Command struct {
	On     *bool
	Level  float64 // 1 to 100, 0: as it is
	Mirek  int     // white tone
	Color  string  // #rrggbb
	Effect string
	Scene  string        // of a room or zone, instead of all this
	Over   time.Duration // how long the change takes, 0: as the lamp likes
}

var yesOn, notOn = true, false

// Off and Lit are for Command.On.
var (
	Off = &notOn
	Lit = &yesOn
)

// with adds a newer command to one that was not sent yet.
func (c Command) with(n Command) Command {
	if n.On != nil && !*n.On || n.Scene != "" {
		return n
	}
	if c.On != nil && !*c.On || c.Scene != "" {
		c = Command{}
	}
	if n.On != nil {
		c.On = n.On
	}
	if n.Level > 0 {
		c.Level = n.Level
	}
	if n.Mirek > 0 || n.Color != "" {
		c.Mirek, c.Color, c.Effect = n.Mirek, n.Color, ""
	}
	if n.Effect != "" {
		c.Effect = n.Effect
	}
	c.Over = n.Over
	return c
}

type fields = map[string]any

// body is the command as the bridge wants it, without what the lamp cannot do.
func (c Command) body(l *Lamp) fields {
	f := fields{}
	if c.On != nil {
		f["on"] = fields{"on": *c.On}
		if !*c.On {
			return f
		}
	}
	if c.Level > 0 && l.Dims {
		f["dimming"] = fields{"brightness": math.Round(c.Level*100) / 100}
	}
	switch {
	case c.Color != "" && l.Colors:
		x, y := xyOf(c.Color)
		f["color"] = fields{"xy": fields{"x": x, "y": y}}
	case c.Mirek > 0 && l.White != nil:
		f["color_temperature"] = fields{"mirek": min(max(c.Mirek, l.White[0]), l.White[1])}
	}
	if c.Effect != "" && len(l.Effects) > 0 {
		f["effects_v2"] = fields{"action": fields{"effect": c.Effect}}
	} else if l.Effect != "" && (c.Color != "" || c.Mirek > 0) {
		f["effects_v2"] = fields{"action": fields{"effect": noEffect}}
	}
	if c.Over > 0 {
		f["dynamics"] = fields{"duration": c.Over.Milliseconds()}
	}
	return f
}

// job is a command on its way to the bridge.
type job struct {
	lamp string
	c    Command
	then *Command // follows at once, unless something newer comes
	dim  *dim
	from time.Time // when it was given
}

// want is how a lamp shall be. For a while it counts instead of what the bridge says: the
// bridge tells the end of a slow change at its beginning, and an answer to an older command
// can come after a newer one was given.
type want struct {
	on    bool
	level float64
	dim   *dim
	until time.Time
}

// dim is a slow change of the level that somebody can stop.
type dim struct {
	from, to float64
	start    time.Time // zero until it is sent
	takes    time.Duration
}

func (d *dim) at(now time.Time) float64 {
	if d.start.IsZero() {
		return d.from
	}
	part := float64(now.Sub(d.start)) / float64(max(d.takes, 1))
	return d.from + (d.to-d.from)*min(max(part, 0), 1)
}

// ErrGone is the answer to a command for a lamp or scene that the bridge does not have.
var ErrGone = errors.New("the bridge does not have this lamp any more")

// Lamp returns how a lamp is, or shall be.
func (b *Bridge) Lamp(id string) (Lamp, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if l := b.lampOf(id); l != nil {
		return b.now(*l), true
	}
	return Lamp{}, false
}

func (b *Bridge) lampOf(id string) *Lamp {
	for i := range b.lamps {
		if b.lamps[i].ID == id {
			return &b.lamps[i]
		}
	}
	return nil
}

func (b *Bridge) now(l Lamp) Lamp {
	if w := b.want[l.ID]; w != nil {
		if w.dim != nil {
			w.level = w.dim.at(time.Now())
		}
		l.On, l.exact, l.Level = w.on, w.level, whole(w.level)
	}
	return l
}

// Set gives a lamp a command. It does not wait for the bridge.
func (b *Bridge) Set(id string, c Command) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	l := b.lampOf(id)
	if l == nil {
		return ErrGone
	}
	n := b.now(*l)
	if c.On == nil && c.Level > 0 && !n.On {
		c.On = Lit
	}
	w := &want{on: n.On, level: n.exact}
	if c.On != nil {
		w.on = *c.On
	}
	if c.Scene != "" {
		w.on = true
	}
	if c.Level > 0 && l.Dims {
		w.level = min(max(c.Level, 1), 100)
		c.Level = w.level
	}
	b.give(&job{lamp: id, c: c}, w)
	return nil
}

// Dim starts to make a lamp brighter or darker. It ends at StopDim, or at the highest or
// lowest level: a lamp is never switched off by it.
func (b *Bridge) Dim(id string, up bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	l := b.lampOf(id)
	if l == nil {
		return ErrGone
	}
	n := b.now(*l)
	if !n.Dims {
		if up && !n.On {
			b.give(&job{lamp: id, c: Command{On: Lit}}, &want{on: true, level: 100})
		}
		return nil
	}
	d := &dim{from: max(n.exact, 1), to: 1}
	if up {
		d.to = 100
	}
	if !n.On {
		if !up {
			return nil
		}
		d.from = 1
	}
	d.takes = time.Duration(math.Abs(d.to-d.from) / 100 * float64(b.T.Dim))
	c := Command{Level: d.to, Over: d.takes}
	j := &job{lamp: id, c: c, dim: d}
	if !n.On { // from the lowest level, not from the one it had
		j.c, j.then = Command{On: Lit, Level: 1}, &c
	}
	b.give(j, &want{on: true, level: d.from, dim: d})
	return nil
}

// StopDim leaves the lamp at the level it has now. The bridge has a command for this too,
// but then it goes on saying that the lamp is at the end of the change.
func (b *Bridge) StopDim(id string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	w := b.want[id]
	if w == nil || w.dim == nil {
		return
	}
	level := w.dim.at(time.Now())
	b.give(&job{lamp: id, c: Command{Level: level, Over: 100 * time.Millisecond}}, &want{on: true, level: level})
}

// give queues a command. Of those for the same lamp only the newest is sent. Call it with
// b.mu held.
func (b *Bridge) give(j *job, w *want) {
	j.from = time.Now()
	w.until = j.from.Add(b.T.Keep)
	b.want[j.lamp] = w
	b.push(j)
	poke(b.work)
	poke(b.poked)
}

func (b *Bridge) push(j *job) {
	for _, q := range b.queue {
		if q.lamp != j.lamp {
			continue
		}
		if q.c.Scene != "" && j.c.Scene == "" { // first the scene, then this
			continue
		}
		q.c, q.then, q.dim, q.from = q.c.with(j.c), j.then, j.dim, j.from
		return
	}
	b.queue = append(b.queue, j)
}

func poke(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

// send hands the commands to the bridge until ctx ends, one after the other.
func (b *Bridge) send(ctx context.Context) {
	next := map[string]time.Time{} // when a lamp may get its next command
	var pause time.Time            // after a failure
	timer := time.NewTimer(time.Hour)
	defer timer.Stop()
	for {
		now := time.Now()
		var j *job
		wake := now.Add(time.Hour)
		b.mu.Lock()
		keep := b.queue[:0]
		for _, q := range b.queue {
			due := next[q.lamp]
			if pause.After(due) {
				due = pause
			}
			switch {
			case now.Sub(q.from) > b.T.Keep: // too late: nobody expects it any more
				delete(b.want, q.lamp)
				poke(b.poked)
				continue
			case !b.up:
				wake = minTime(wake, q.from.Add(b.T.Keep+time.Millisecond))
			case due.After(now):
				wake = minTime(wake, due)
			case j == nil:
				j = q
				continue
			default:
				wake = now
			}
			keep = append(keep, q)
		}
		clear(b.queue[len(keep):])
		b.queue = keep
		if j == nil {
			b.mu.Unlock()
			timer.Reset(max(time.Until(wake), time.Millisecond))
			select {
			case <-ctx.Done():
				return
			case <-b.work:
			case <-timer.C:
			}
			continue
		}
		l, access, client := b.lampOf(j.lamp), b.access, b.client
		var body fields
		path := ""
		if l != nil {
			path, body = "/clip/v2/resource/"+l.of+"/"+l.ID, j.c.body(l)
			if j.c.Scene != "" {
				path, body = scenePath(l, j.c.Scene)
			}
		}
		b.mu.Unlock()
		if len(body) == 0 {
			continue
		}
		at := time.Now()
		err := put(ctx, access, client, path, body)
		gap := b.T.Gap
		if l.of != "light" {
			gap *= 4 // every lamp of it gets a message
		}
		next[j.lamp] = at.Add(gap)
		b.mu.Lock()
		b.sent(j, at, err)
		b.mu.Unlock()
		if err != nil {
			pause = time.Now().Add(b.T.Gap * 5)
		}
		poke(b.poked)
	}
}

// sent notes how a command went. Call it with b.mu held.
func (b *Bridge) sent(j *job, at time.Time, err error) {
	newer := false
	for _, q := range b.queue {
		newer = newer || q.lamp == j.lamp
	}
	w := b.want[j.lamp]
	switch {
	case errors.Is(err, errRefused):
		log.Printf("hue: a command was refused: %v", err)
		if !newer {
			delete(b.want, j.lamp)
		}
	case err != nil: // again, together with what came meanwhile
		if !newer {
			b.queue = append(b.queue, j)
			return
		}
		for _, q := range b.queue {
			if q.lamp == j.lamp {
				q.c = j.c.with(q.c)
				return
			}
		}
	case newer || w == nil:
	case j.then != nil:
		b.queue = append(b.queue, &job{lamp: j.lamp, c: *j.then, dim: j.dim, from: j.from})
	default:
		if j.dim != nil {
			j.dim.start = at
		}
		w.until = time.Now().Add(j.c.Over + b.T.Settle)
	}
}

func scenePath(l *Lamp, id string) (string, fields) {
	for _, s := range l.Scenes {
		if s.ID == id && s.Smart {
			return "/clip/v2/resource/smart_scene/" + id, fields{"recall": fields{"action": "activate"}}
		} else if s.ID == id {
			return "/clip/v2/resource/scene/" + id, fields{"recall": fields{"action": "active"}}
		}
	}
	return "", nil
}

// errRefused: the same command again would not help.
var errRefused = errors.New("not accepted")

func put(ctx context.Context, a Access, c client, path string, body fields) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := a.request(ctx, "PUT", path, body)
	if err != nil {
		return err
	}
	res, err := do(c, req)
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 1<<16)) // so that the connection can be used again
	return res.Body.Close()
}

func minTime(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}
