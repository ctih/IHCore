package app

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"ihc-fw/internal/config"
	"ihc-fw/internal/driver"
	"ihc-fw/internal/project"
	"ihc-fw/internal/web"
)

// livePage is a page that watches.
type livePage struct {
	t    *testing.T
	a    *App
	view string
	msgs chan web.Live
	stop func()
	end  chan error
}

func openLive(t *testing.T, a *App) *livePage {
	ctx, cancel := context.WithCancel(context.Background())
	p := &livePage{t: t, a: a, msgs: make(chan web.Live, 100), stop: cancel, end: make(chan error, 1)}
	go func() { p.end <- a.liveRun(ctx, func(m web.Live) error { p.msgs <- m; return nil }) }()
	m := <-p.msgs
	if m.View == "" || len(m.Values) == 0 {
		t.Fatalf("first message: %+v", m)
	}
	p.view = m.View
	return p
}

func (p *livePage) do(what string, id int, v int64) {
	p.t.Helper()
	if err := p.a.liveDo(context.Background(), web.LiveDo{View: p.view, Do: what, ID: id, Value: v}); err != nil {
		p.t.Fatalf("%s %d: %v", what, id, err)
	}
}

// wait reads messages until id has the value v.
func (p *livePage) wait(id int, v int64) {
	p.t.Helper()
	end := time.After(3 * time.Second)
	for {
		select {
		case m := <-p.msgs:
			for _, x := range m.Values {
				if x == [2]int64{int64(id), v} {
					return
				}
			}
		case <-end:
			p.t.Fatalf("%d never became %d", id, v)
		}
	}
}

func liveApp(t *testing.T) (*App, *driver.Mock) {
	in := project.Product{ID: 1, Name: "x"}
	p := &project.Project{
		Resources: []project.Resource{
			{ID: 1, Kind: "dataline_input", Addr: 5, In: in},
			{ID: 2, Kind: "resource_input", Block: 50, Part: project.Inputs},
			{ID: 3, Kind: "resource_output", Block: 50, Part: project.Outputs},
			{ID: 4, Kind: "dataline_output", Addr: 9, In: in},
			{ID: 5, Kind: "resource_integer", Block: 50, Part: project.Settings},
			{ID: 6, Kind: "resource_integer", Block: 50, Part: project.Internal},
			{ID: 7, Kind: "resource_timer", Init: 5000},
		},
		Links: []project.Link{
			{Kind: "link_from_resource", ID: 100, Target: 200, Owner: 1}, {Kind: "link_to_resource", ID: 200, Owner: 2},
			{Kind: "link_from_resource", ID: 101, Target: 201, Owner: 3}, {Kind: "link_to_resource", ID: 201, Owner: 4},
		},
		Programs: []project.Program{{
			Events: []project.EventDef{{ID: 60, ResourceID: 2, Method: 10}},
			Actions: []project.ActionNode{{Simple: &project.SimpleActionDef{ID: 61, TargetID: 3, Method: 35}},
				{Simple: &project.SimpleActionDef{ID: 62, TargetID: 7, Method: 190}}},
		}},
	}
	m := driver.NewMock()
	a := Build(&config.Config{HolidayCountry: "DK"}, p, t.TempDir(), "", "test", m, m, nil, nil)
	a.Start()
	t.Cleanup(a.Stop)
	return a, m
}

func TestLive(t *testing.T) {
	a, m := liveApp(t)
	p := openLive(t, a)

	// a press runs the logic and is told with the lines that ran
	p.do("press", 1, 1)
	ran, on := map[int]bool{}, false
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end) && !(ran[60] && ran[61] && on); {
		x := <-p.msgs
		for _, id := range x.Ran {
			ran[id] = true
		}
		for _, v := range x.Values {
			on = on || v == [2]int64{4, 1}
		}
	}
	if !ran[60] || !ran[61] || !on || !m.Output(driver.Point{Bus: driver.Wired, Num: 9, Output: true}) {
		t.Fatalf("ran %v, on %v", ran, on)
	}
	p.do("free", 1, 0)
	p.wait(1, 0)

	// what the hardware says counts, also for what the input goes back to
	button := driver.Point{Bus: driver.Wired, Num: 5}
	p.do("set", 1, 1)
	p.wait(1, 1)
	m.Press(button, true) // the same state, but now it is real
	time.Sleep(50 * time.Millisecond)
	p.do("free", 1, 0)
	p.do("set", 6, 7)
	p.wait(6, 7)
	if v := a.outputStates([]int{1})[1]; v != 1 {
		t.Error("the input was let go although it is really on")
	}
	m.Press(button, false)
	p.wait(1, 0)

	// not everything can be changed
	for _, d := range []web.LiveDo{{ID: 5, Value: 1}, {ID: 7, Value: 1}, {ID: 4, Value: 2}, {ID: 99, Value: 1}} {
		d.View, d.Do = p.view, "set"
		if a.liveDo(context.Background(), d) == nil {
			t.Errorf("%+v was done", d)
		}
	}
	if a.liveDo(context.Background(), web.LiveDo{View: "x", Do: "set", ID: 4, Value: 1}) == nil {
		t.Error("done for a page that is not there")
	}

	// a page that goes lets go of its inputs, but outputs stay
	p.do("set", 2, 1)
	p.do("set", 4, 1)
	p.wait(4, 1)
	p.stop()
	if err := <-p.end; err != nil {
		t.Error(err)
	}
	time.Sleep(100 * time.Millisecond)
	if s := a.outputStates([]int{2, 4}); s[2] != 0 || s[4] != 1 {
		t.Errorf("after the page is gone: %v", s)
	}
	done := make(chan bool)
	a.rt.Do(func() { done <- a.rt.Eng.Watch == nil && len(a.live) == 0 })
	if !<-done {
		t.Error("the engine is still watched")
	}
}

func TestLiveEnds(t *testing.T) {
	a, _ := liveApp(t)
	p := openLive(t, a)
	defer p.stop()
	back := func(fn func(v *liveView)) {
		done := make(chan bool)
		a.rt.Do(func() { fn(a.live[p.view]); close(done) })
		<-done
	}
	p.do("press", 1, 1)
	p.wait(1, 1)
	back(func(v *liveView) { h := v.held[1]; h.until = time.Now().Add(-time.Second); v.held[1] = h })
	p.wait(1, 0)
	back(func(v *liveView) { v.last = time.Now().Add(-liveSilence - time.Second) })
	if err := <-p.end; err == nil {
		t.Error("a silent page is still there")
	}
}

// A running timer is told once a second, not ten times.
func TestLiveTimer(t *testing.T) {
	a, _ := liveApp(t)
	p := openLive(t, a)
	defer p.stop()
	p.do("press", 1, 1) // starts it
	n := 0
	for end := time.After(2300 * time.Millisecond); ; {
		select {
		case m := <-p.msgs:
			for _, v := range m.Values {
				if v[0] == 7 {
					n++
				}
			}
			continue
		case <-end:
		}
		break
	}
	if n < 2 || n > 4 {
		t.Errorf("told %d times", n)
	}
}

// An empty list of held inputs has to reach the page, or it goes on showing the last one.
func TestLiveNoneHeld(t *testing.T) {
	for want, l := range map[string]web.Live{`{"held":[]}`: {Held: []int{}}, `{}`: {}} {
		if b, err := json.Marshal(l); err != nil || string(b) != want {
			t.Errorf("%s %v, want %s", b, err, want)
		}
	}
}
