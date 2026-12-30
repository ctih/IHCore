package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"slices"
	"time"

	"ihc-fw/internal/engine"
	"ihc-fw/internal/project"
	"ihc-fw/internal/web"
)

// The project page shows the running logic live (GET /api/project/live) and can press its
// inputs and switch its outputs (POST). Everything here runs on the engine's goroutine.

const (
	liveEvery   = 200 * time.Millisecond
	liveViews   = 8
	livePress   = 20 * time.Second  // a press ends by then, even if the page never says so
	liveSilence = 150 * time.Second // the page is gone if it has said nothing for this long
)

var errLiveGone = errors.New("the live view has ended")

// liveView is one page that is watching.
type liveView struct {
	last time.Time        // when the page was heard
	seen []int            // what happened since the last message, in order
	in   map[int]bool     // what is in seen
	sent map[int]int64    // the second a counting timer was last told at
	held map[int]liveHold // inputs that the page keeps in a state
	news bool             // held is another than the page knows
}

type liveHold struct {
	before, now engine.Value
	until       time.Time // zero for no end
}

// live sends what the page needs until ctx ends or the page falls silent: first all values,
// then what changes.
func (a *App) liveRun(ctx context.Context, send func(web.Live) error) error {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	id, first := hex.EncodeToString(b), web.Live{Rev: a.startRev}
	first.View = id
	defer a.rt.Do(func() { a.liveEnd(id) })
	err := a.liveLoop(ctx, func() error {
		if len(a.live) >= liveViews {
			return errors.New("too many pages show the project live")
		}
		if a.live == nil {
			a.live = map[string]*liveView{}
		}
		a.live[id] = &liveView{last: time.Now(), in: map[int]bool{}, sent: map[int]int64{}, held: map[int]liveHold{}}
		a.rt.Eng.Watch = a.liveSeen
		for _, r := range a.proj.Resources {
			if e := a.rt.Eng.Get(r.ID); e != nil && (r.Block != 0 || r.In != project.Product{}) {
				first.Values = append(first.Values, [2]int64{int64(r.ID), int64(e.Value())})
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if err := send(first); err != nil {
		return err
	}
	t := time.NewTicker(liveEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
		var m web.Live
		if err := a.liveLoop(ctx, func() (err error) { m, err = a.liveNews(id); return }); err != nil {
			return err
		}
		if len(m.Values) == 0 && len(m.Ran) == 0 && m.Held == nil {
			continue
		}
		if err := send(m); err != nil {
			return err
		}
	}
}

// liveLoop runs fn on the engine's goroutine and waits for it.
func (a *App) liveLoop(ctx context.Context, fn func() error) error {
	done := make(chan error, 1)
	a.rt.Do(func() { done <- fn() })
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(10 * time.Second):
		return errors.New("the logic does not answer")
	}
}

func (a *App) liveSeen(id int) {
	for _, v := range a.live {
		if !v.in[id] {
			v.in[id] = true
			v.seen = append(v.seen, id)
		}
	}
}

func (a *App) liveNews(id string) (m web.Live, err error) {
	v := a.live[id]
	now := time.Now()
	if v == nil || now.Sub(v.last) > liveSilence {
		return m, errLiveGone
	}
	for r, h := range v.held {
		if !h.until.IsZero() && now.After(h.until) {
			a.liveFree(v, r)
		}
	}
	for _, id := range v.seen {
		r := a.rt.Eng.Get(id)
		if r == nil {
			m.Ran = append(m.Ran, id) // a line of a program
			continue
		}
		val := int64(r.Value())
		if r.Counting() { // it changes all the time: once a second is enough
			if s, ok := v.sent[id]; ok && s == val/1000 {
				continue
			}
			v.sent[id] = val / 1000
		} else {
			delete(v.sent, id)
		}
		m.Values = append(m.Values, [2]int64{int64(id), val})
	}
	v.seen = v.seen[:0]
	clear(v.in)
	if v.news {
		v.news, m.Held = false, []int{}
		for r := range v.held {
			m.Held = append(m.Held, r)
		}
		slices.Sort(m.Held)
	}
	return m, nil
}

// liveEnd forgets a page and puts back what it held.
func (a *App) liveEnd(id string) {
	v := a.live[id]
	if v == nil {
		return
	}
	for r := range v.held {
		a.liveFree(v, r)
	}
	delete(a.live, id)
	if len(a.live) == 0 {
		a.rt.Eng.Watch = nil
	}
}

// liveFree gives an input back: it gets the state its hardware has, or else had before. If
// something else has changed it meanwhile, it stays as it is.
func (a *App) liveFree(v *liveView, id int) {
	h, ok := v.held[id]
	if !ok {
		return
	}
	delete(v.held, id)
	v.news = true
	if r := a.rt.Eng.Get(id); r == nil || r.Value() != h.now {
		return
	}
	to := h.before
	if real, ok := a.rt.Bind.Real(id); ok {
		to = real
	}
	if to != h.now {
		a.rt.Eng.Request(id, to)
	}
}

// liveDo does what the page asks for. Inputs only keep a state while the page is there.
func (a *App) liveDo(ctx context.Context, d web.LiveDo) error {
	return a.liveLoop(ctx, func() error {
		v := a.live[d.View]
		if v == nil {
			return errLiveGone
		}
		v.last = time.Now()
		switch d.Do {
		case "":
			return nil
		case "free":
			if d.ID != 0 {
				a.liveFree(v, d.ID)
				return nil
			}
			for id := range v.held {
				a.liveFree(v, id)
			}
			return nil
		}
		r, ok := a.proj.ByID(d.ID)
		res := a.rt.Eng.Get(d.ID)
		if !ok || res == nil {
			return errors.New("the running project does not have it")
		}
		val := engine.Value(d.Value)
		if !liveCan(*r, res.Kind, val) {
			return errors.New("that cannot be done with it")
		}
		if hold := d.Do == "press" || isInput(*r); hold {
			h, ok := v.held[d.ID]
			if !ok {
				h.before = res.Value()
			}
			h.now, h.until = val, time.Time{}
			if d.Do == "press" {
				h.until = v.last.Add(livePress)
			}
			v.held[d.ID], v.news = h, true
		}
		a.rt.Eng.Request(d.ID, val)
		return nil
	})
}

// isInput tells whether something else than the logic decides what the resource is.
func isInput(r project.Resource) bool {
	return r.Kind == "dataline_input" || r.Kind == "airlink_input" || r.Part == project.Inputs
}

// liveCan tells whether the page may give a resource this value.
func liveCan(r project.Resource, k engine.Kind, v engine.Value) bool {
	switch {
	case r.Block != 0:
		if r.Part == project.Settings {
			return false
		}
	case !isInput(r) && !isOutput(r) && r.Kind != "airlink_dimmer_increase" && r.Kind != "airlink_dimmer_decrease":
		return false
	}
	switch k {
	case engine.Boolean, engine.Flag:
		return v == engine.Off || v == engine.On
	case engine.LightLevel:
		return v >= 0 && v <= 100
	case engine.Scene:
		return v == engine.SceneRecall
	case engine.Integer, engine.Counter, engine.Decimal, engine.Enum:
		return v >= -1<<31 && v < 1<<31
	}
	return false
}
