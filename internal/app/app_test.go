package app

import (
	"testing"
	"time"

	"ihc-fw/internal/config"
	"ihc-fw/internal/driver"
	"ihc-fw/internal/engine"
	"ihc-fw/internal/project"
)

// TestAppBuildAndRun assembles the app with a mock driver and the servers
// disabled, then drives a hardware input through to a hardware output via the real
// toggle program — exercising the full engine↔driver path inside the app.
func TestAppBuildAndRun(t *testing.T) {
	p := &project.Project{
		Resources: []project.Resource{
			{ID: 1, Kind: "dataline_input", Name: "Button", Addr: 5},
			{ID: 2, Kind: "resource_input", Name: "Kip"},
			{ID: 3, Kind: "resource_output", Name: "Udgang"},
			{ID: 4, Kind: "dataline_output", Name: "Relay", Addr: 9},
		},
		Links: []project.Link{
			{Kind: "link_from_resource", ID: 100, Target: 200, Owner: 1},
			{Kind: "link_to_resource", ID: 200, Owner: 2},
			{Kind: "link_from_resource", ID: 101, Target: 201, Owner: 3},
			{Kind: "link_to_resource", ID: 201, Owner: 4},
		},
		Programs: []project.Program{{
			Events:  []project.EventDef{{ResourceID: 2, Method: 10}},
			Actions: []project.ActionNode{{Simple: &project.SimpleActionDef{TargetID: 3, Method: 35}}},
		}},
	}
	cfg := &config.Config{WebEnabled: false, HolidayCountry: "DK"} // no web, no mqtt
	mock := driver.NewMock()

	a := Build(cfg, p, t.TempDir(), "", "test", mock, mock, nil, nil)
	a.Start()
	defer a.Stop()

	if a.Engine().Eng.Get(4) == nil {
		t.Fatal("engine not built from project")
	}

	relay := driver.Point{Bus: driver.Wired, Num: 9, Output: true}
	button := driver.Point{Bus: driver.Wired, Num: 5}

	// Press the button (ON then OFF) → Kip toggles the output → relay on.
	mock.Press(button, true)
	mock.Press(button, false)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if mock.Output(relay) {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("relay never turned on through the assembled app")
}

var _ = engine.On

// A flag marked for backup keeps its value when the app stops and starts again.
func TestStatesSurviveRestart(t *testing.T) {
	p := &project.Project{ID1: 1, ID2: 2, Resources: []project.Resource{
		{ID: 1, Kind: "resource_flag", Backup: true}, {ID: 2, Kind: "resource_flag"}}}
	dir := t.TempDir()
	run := func(p *project.Project, fn func(e *engine.Engine)) {
		m := driver.NewMock()
		a := Build(&config.Config{HolidayCountry: "DK"}, p, dir, "", "test", m, m, nil, nil)
		a.Start()
		done := make(chan struct{})
		time.Sleep(250 * time.Millisecond) // the logic has begun
		a.rt.Loop.Submit(func() { fn(a.rt.Eng); close(done) })
		<-done
		a.Stop()
	}
	run(p, func(e *engine.Engine) { e.Request(1, engine.On); e.Request(2, engine.On) })
	run(p, func(e *engine.Engine) {
		if e.Get(1).Value() != engine.On || e.Get(2).Value() != engine.Off {
			t.Errorf("after restart: %v %v", e.Get(1).Value(), e.Get(2).Value())
		}
	})
	other := *p
	other.ID2 = 3
	run(&other, func(e *engine.Engine) {
		if e.Get(1).Value() != engine.Off {
			t.Error("values of another project were used")
		}
	})
}
