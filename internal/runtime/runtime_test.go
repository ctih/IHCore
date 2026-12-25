package runtime

import (
	"strings"
	"testing"
	"time"

	"ihc-fw/internal/driver"
	"ihc-fw/internal/engine"
	"ihc-fw/internal/project"
	"ihc-fw/internal/rf"
)

// buildProject makes a tiny project: a wired push button (input, point 5) linked
// through a function-block "Kip" toggle to a wired relay (output, point 9), plus
// an RF button (serial+channel) linked straight to an RF relay. This exercises
// address parsing (via hand-built Resources) and both buses.
func testProject() *project.Project {
	p := &project.Project{
		Resources: []project.Resource{
			{ID: 1, Kind: "dataline_input", Name: "Button", Addr: 5},
			{ID: 2, Kind: "resource_input", Name: "Kip"},     // FB input
			{ID: 3, Kind: "resource_output", Name: "Udgang"}, // FB output
			{ID: 4, Kind: "dataline_output", Name: "Relay", Addr: 9},
			{ID: 10, Kind: "airlink_input", Name: "RF Button", Serial: 0x640111223344, Channel: 1},
			{ID: 11, Kind: "airlink_output", Name: "RF Relay", Serial: 0x640111223344, Channel: 2},
		},
		// Links: button->Kip, Udgang->relay, RF button->RF relay.
		Links: []project.Link{
			{Kind: "link_from_resource", ID: 100, Target: 200, Owner: 1},
			{Kind: "link_to_resource", ID: 200, Owner: 2},
			{Kind: "link_from_resource", ID: 101, Target: 201, Owner: 3},
			{Kind: "link_to_resource", ID: 201, Owner: 4},
			{Kind: "link_from_resource", ID: 102, Target: 202, Owner: 10},
			{Kind: "link_to_resource", ID: 202, Owner: 11},
		},
		// Program: on Kip -> ON, toggle Udgang.
		Programs: []project.Program{{
			Events:  []project.EventDef{{ResourceID: 2, Method: 10}},
			Actions: []project.ActionNode{{Simple: &project.SimpleActionDef{TargetID: 3, Method: 35}}},
		}},
	}
	return p
}

func TestWiringEndToEnd(t *testing.T) {
	p := testProject()
	mock := driver.NewMock()
	rt := New(p, mock, mock, 0)

	if rt.Bind.Inputs() != 2 || rt.Bind.Outputs() != 2 {
		t.Fatalf("bind counts: inputs=%d outputs=%d (want 2/2)", rt.Bind.Inputs(), rt.Bind.Outputs())
	}

	wiredBtn := driver.Point{Bus: driver.Wired, Num: 5}
	wiredRelay := driver.Point{Bus: driver.Wired, Num: 9, Output: true}
	rfBtn := driver.Point{Bus: driver.Airlink, Serial: 0x640111223344, Channel: 1}
	rfRelay := driver.Point{Bus: driver.Airlink, Serial: 0x640111223344, Channel: 2, Output: true}

	// Press the wired button (ON edge then OFF) -> Kip toggles Udgang -> relay ON.
	rt.Bind.Dispatch(driver.InputEvent{Point: wiredBtn, On: true})
	rt.Bind.Dispatch(driver.InputEvent{Point: wiredBtn, On: false})
	if !mock.Output(wiredRelay) {
		t.Fatal("wired relay should be ON after first press")
	}
	// Press again -> toggles OFF.
	rt.Bind.Dispatch(driver.InputEvent{Point: wiredBtn, On: true})
	rt.Bind.Dispatch(driver.InputEvent{Point: wiredBtn, On: false})
	if mock.Output(wiredRelay) {
		t.Fatal("wired relay should be OFF after second press")
	}

	// RF button straight-linked to RF relay: ON follows the input.
	rt.Bind.Dispatch(driver.InputEvent{Point: rfBtn, On: true})
	if !mock.Output(rfRelay) {
		t.Fatal("RF relay should follow RF button ON")
	}
	rt.Bind.Dispatch(driver.InputEvent{Point: rfBtn, On: false})
	if mock.Output(rfRelay) {
		t.Fatal("RF relay should follow RF button OFF")
	}

	// Unknown point is ignored (no panic).
	rt.Bind.Dispatch(driver.InputEvent{Point: driver.Point{Bus: driver.Wired, Num: 99}, On: true})
}

// TestLoopPumpsInputs checks the goroutine path: Start() runs the loop, input
// events injected into the mock flow through to the output driver.
func TestLoopPumpsInputs(t *testing.T) {
	p := testProject()
	mock := driver.NewMock()
	rt := New(p, mock, mock, 10*time.Millisecond)
	rt.Start()
	defer rt.Stop()

	rfBtn := driver.Point{Bus: driver.Airlink, Serial: 0x640111223344, Channel: 1}
	rfRelay := driver.Point{Bus: driver.Airlink, Serial: 0x640111223344, Channel: 2, Output: true}

	mock.Press(rfBtn, true)
	// Wait for the event to be pumped through the loop goroutine.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if mock.Output(rfRelay) {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("RF relay never turned on via the loop goroutine")
}

// TestAddressParsingFromVis confirms the parser captures wired/RF addresses from
// real .vis-style XML.
func TestAddressParsingFromVis(t *testing.T) {
	xml := `<?xml version="1.0" encoding="iso-8859-1"?>
<utcs_project version_major="4" version_minor="0">
 <groups><group name="Room">
  <product_dataline name="Mod"><inputs>
   <dataline_input id="_0x2c365a" name="Tryk" address_dataline="_0x53"/>
  </inputs></product_dataline>
  <product_airlink name="Tryk" serialnumber="_0x640111223344"><inputs>
   <airlink_input id="_0x44895c" name="RFBtn" address_channel="_0x2"/>
  </inputs></product_airlink>
 </group></groups>
</utcs_project>`
	p, err := project.Parse(strings.NewReader(xml))
	if err != nil {
		t.Fatal(err)
	}
	var wired, rf *project.Resource
	for i := range p.Resources {
		switch p.Resources[i].Kind {
		case "dataline_input":
			wired = &p.Resources[i]
		case "airlink_input":
			rf = &p.Resources[i]
		}
	}
	if wired == nil || wired.Addr != 0x53 {
		t.Fatalf("wired addr: %+v (want 0x53=83)", wired)
	}
	if rf == nil || rf.Serial != 0x640111223344 || rf.Channel != 2 {
		t.Fatalf("rf addr: %+v (want serial 0x640111223344 ch 2)", rf)
	}
}

// ensure the engine package is referenced (kept for clarity of intent).
var _ = engine.On

// States found at first contact become starting values: nothing is switched and
// no program runs, but the next real change is seen.
func TestInitRunsNoPrograms(t *testing.T) {
	mock := driver.NewMock()
	p := testProject()
	p.Resources[3].Backup = true // the board remembers it
	rt := New(p, mock, mock, 0)
	btn := driver.Point{Bus: driver.Wired, Num: 5}
	rt.Bind.Dispatch(driver.InputEvent{Point: btn, On: true, Init: true})
	rt.Bind.Dispatch(driver.InputEvent{Point: driver.Point{Bus: driver.Wired, Num: 9, Output: true}, On: true, Init: true})
	rt.PowerUp()
	for id, want := range map[int]engine.Value{1: engine.On, 2: engine.On, 3: engine.On, 4: engine.On, 11: engine.Off} {
		if got := rt.Eng.Get(id).Value(); got != want {
			t.Errorf("resource %d = %v, want %v", id, got, want)
		}
	}
	// release and press again: the toggle now switches the lamp off
	rt.Bind.Dispatch(driver.InputEvent{Point: btn, On: false})
	rt.Bind.Dispatch(driver.InputEvent{Point: btn, On: true})
	if rt.Eng.Get(4).Value() != engine.Off {
		t.Error("the first press after a restart did not switch the lamp off")
	}
}

// A motion sensor has two resources on one input, presence and alarm. Both get
// the signal, whichever of them comes last in the project.
func TestSharedInput(t *testing.T) {
	alarm := project.Resource{ID: 20, Kind: "dataline_input", Name: "Alarm", Addr: 5}
	for _, last := range []bool{false, true} {
		p := testProject()
		if last {
			p.Resources = append(p.Resources, alarm)
		} else {
			p.Resources = append([]project.Resource{alarm}, p.Resources...)
		}
		mock := driver.NewMock()
		rt := New(p, mock, mock, 0)
		in := driver.Point{Bus: driver.Wired, Num: 5}
		both := func(want engine.Value) {
			t.Helper()
			if a, b := rt.Eng.Get(1).Value(), rt.Eng.Get(20).Value(); a != want || b != want {
				t.Errorf("alarm last %v: values %v and %v, want %v", last, a, b, want)
			}
		}
		rt.Bind.Dispatch(driver.InputEvent{Point: in, On: true, Init: true})
		rt.PowerUp()
		both(engine.On)
		rt.Bind.Dispatch(driver.InputEvent{Point: in, On: false})
		both(engine.Off)
		rt.Bind.Dispatch(driver.InputEvent{Point: in, On: true})
		both(engine.On)
		if !mock.Output(driver.Point{Bus: driver.Wired, Num: 9, Output: true}) {
			t.Errorf("alarm last %v: the lamp did not come on", last)
		}
	}
}

// A wireless dimmer is dimmed by its own points or by a scene it is in. The level it
// then reports is followed and not sent back.
func TestWirelessDimming(t *testing.T) {
	const serial = 0x640811223344
	p := &project.Project{
		Resources: []project.Resource{
			{ID: 1, Kind: "airlink_dimmer_increase", Serial: serial, Channel: 1},
			{ID: 2, Kind: "airlink_dimmer_decrease", Serial: serial, Channel: 1},
			{ID: 3, Kind: "airlink_dimming", Serial: serial, Channel: 1},
			{ID: 4, Kind: "resource_scene"},
		},
		Scenes: []project.SceneValue{{ID: 5, Scene: 4, Target: 3, Value: 70}},
	}
	mock := driver.NewMock()
	rt := New(p, mock, mock, 0)
	level := driver.Point{Bus: driver.Airlink, Serial: serial, Channel: 1, Output: true, Dimming: true}
	up := driver.Point{Bus: driver.Airlink, Serial: serial, Channel: 1, Num: rf.PointUp, Output: true}
	down := up
	down.Num = rf.PointDown
	expect := func(what string, u, d bool) {
		t.Helper()
		if mock.Output(up) != u || mock.Output(down) != d {
			t.Errorf("%s: up %v down %v", what, mock.Output(up), mock.Output(down))
		}
	}
	rt.Eng.Request(1, engine.On)
	expect("up point on", true, false)
	rt.Eng.Request(1, engine.Off)
	rt.Eng.Request(2, engine.On)
	expect("down point on", false, true)
	rt.Eng.Request(2, engine.Off)
	expect("points off", false, false)

	rt.Eng.Request(4, engine.SceneIncrease)
	expect("scene up", true, false)
	rt.Eng.Request(4, engine.SceneStop)
	expect("scene stop", false, false)
	rt.Eng.Request(4, engine.SceneDecrease)
	expect("scene down", false, true)
	rt.Eng.Request(4, engine.SceneStop)
	expect("scene stop", false, false)

	rt.Bind.Dispatch(driver.InputEvent{Point: level, On: true, Level: 35})
	if v := rt.Eng.Get(3).Value(); v != 35 || mock.Level(level) != 0 {
		t.Errorf("level %d, sent back %d", v, mock.Level(level))
	}
	if rt.Eng.Get(1).Value() != 0 || rt.Eng.Get(2).Value() != 0 {
		t.Error("the level went to the points that dim")
	}
	rt.Eng.Request(4, engine.SceneRecall)
	if mock.Level(level) != 70 {
		t.Errorf("recall sent %d", mock.Level(level))
	}
}

// A wireless relay is an output: the logic switches it, and what it reports itself is
// taken over without sending it back. Pressing a button is no report.
func TestWirelessRelay(t *testing.T) {
	p := &project.Project{Resources: []project.Resource{
		{ID: 1, Kind: "airlink_relay", Serial: 0x640100000001, Channel: 3},
		{ID: 2, Kind: "airlink_input", Serial: 0x640100000001, Channel: 1},
	}}
	mock := driver.NewMock()
	rt := New(p, mock, mock, 0)
	pt := driver.Point{Bus: driver.Airlink, Serial: 0x640100000001, Channel: 3}
	sent := 0
	count := &countingOut{n: &sent}
	rt = New(p, count, mock, 0)
	rt.Eng.Request(1, engine.On)
	if sent != 1 {
		t.Fatalf("sent %d times", sent)
	}
	rt.Bind.Dispatch(driver.InputEvent{Point: pt, On: false})
	if rt.Eng.Get(1).Value() != engine.Off || sent != 1 {
		t.Errorf("report: value %d, sent %d", rt.Eng.Get(1).Value(), sent)
	}
	rt.Bind.Dispatch(driver.InputEvent{Point: pt, On: true, Push: driver.PushPress})
	if rt.Eng.Get(1).Value() != engine.Off {
		t.Error("a push switched the relay")
	}
	pt.Channel = 1
	rt.Bind.Dispatch(driver.InputEvent{Point: pt, On: true, Push: driver.PushPress})
	if rt.Eng.Get(2).Value() != engine.On {
		t.Error("button")
	}
}

type countingOut struct{ n *int }

func (c *countingOut) SetOutput(driver.Point, bool) error { *c.n++; return nil }
func (c *countingOut) SetLevel(driver.Point, int) error   { *c.n++; return nil }

func TestSensorValues(t *testing.T) {
	p := &project.Project{Resources: []project.Resource{
		{ID: 1, Kind: "resource_temperature", Measure: driver.Temperature, Addr: 20, Offset: 2},
		{ID: 2, Kind: "resource_temperature", Init: -150},
		{ID: 3, Kind: "resource_input", Measure: driver.SensorFault, Addr: 20},
		{ID: 4, Kind: "dataline_input", Addr: 20},
	}}
	mock := driver.NewMock()
	rt := New(p, mock, mock, 0)
	pt := driver.Point{Bus: driver.Wired, Num: 20, Measure: driver.Temperature}
	rt.Bind.Dispatch(driver.InputEvent{Point: pt, Level: 2140})
	pt.Measure = driver.SensorFault
	rt.Bind.Dispatch(driver.InputEvent{Point: pt, On: true})
	for id, want := range map[int]engine.Value{1: 1990, 3: engine.On, 4: engine.Off} {
		if got := rt.Eng.Get(id).Value(); got != want {
			t.Errorf("%d: %d, want %d", id, got, want)
		}
	}
}
