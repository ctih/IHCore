package engine

import (
	"strings"
	"testing"
	"time"

	"ihc-fw/internal/project"
)

// A small house: a hall button with a long press, a toggle that drives a lamp, a
// second function switching the same lamp, and a scene.
const house = `<?xml version="1.0" encoding="iso-8859-1"?>
<utcs_project version_major="4" version_minor="0" id1="_0xa1" id2="_0xb2"><groups><group name="Hall">
 <product_dataline name="P"><inputs>
  <dataline_input id="_0x1" name="Button" address_dataline="_0x5"><link_from_resource id="_0x101" link="_0x201"/><link_from_resource id="_0x105" link="_0x205"/></dataline_input>
 </inputs></product_dataline>
 <product_dataline name="L"><outputs>
  <dataline_output id="_0x2" name="Lamp" address_dataline="_0x9" backup="yes"><link_to_resource id="_0x202" link="_0x102"/><link_to_resource id="_0x203" link="_0x103"/></dataline_output>
  <dataline_output id="_0x3" name="Pump" address_dataline="_0xa"/>
 </outputs>
 <scenes scene_resource="_0x2"><scene_relay id="_0x301" link="_0x300" relay_value="on"/></scenes>
 </product_dataline>
 <functionblock name="Long"><inputs>
  <resource_input id="_0x10" name="In"><link_to_resource id="_0x201" link="_0x101"/></resource_input></inputs>
  <internalsettings><resource_timer id="_0x11" name="T" hour="0" minute="0" second="0" millisecond="0"/>
   <resource_flag id="_0x12" name="A" backup="yes"/><resource_flag id="_0x13" name="B"/>
   <resource_counter id="_0x14" name="N" backup="yes" inivalue="3"/>
   <resource_input id="_0x15" name="Start" inivalue="on"/>
   <resource_scene id="_0x16" name="S"><scene_link id="_0x300"/></resource_scene>
   <resource_flag id="_0x17" name="Or"/><resource_flag id="_0x18" name="Case"/><resource_flag id="_0x19" name="Up"/>
  </internalsettings>
  <programs>
   <program_simple><events><event id="_0x20" link1="_0x10" method="_0xa"/></events>
    <actions><action id="_0x21" link1="_0x11" method="_0xa"/><action id="_0x22" link1="_0x11" method="_0xc8"/></actions></program_simple>
   <program_simple><events><event id="_0x23" link1="_0x10" method="_0x14"/></events>
    <actions><action id="_0x24" link1="_0x11" method="_0xdc"/></actions></program_simple>
   <program_simple><events><event id="_0x25" link1="_0x11" method="_0x1e" link2="_0x26"><resource_timer id="_0x26" hour="0" minute="0" second="1" millisecond="0"/></event></events>
    <actions><action id="_0x27" link1="_0x14" method="_0x54"/><action id="_0x28" link1="_0x11" method="_0xdc"/>
     <program_sub><conditions type="or"><condition id="_0x29" link1="_0x12" method="_0xa"/>
       <conditions type="and"><condition id="_0x2a" link1="_0x15" method="_0xa"/><condition id="_0x2b" link1="_0x13" method="_0x14"/></conditions></conditions>
      <actions type="_0x1"><action id="_0x2c" link1="_0x17" method="_0x23"/></actions><actions><action id="_0x2b" link1="_0x13" method="_0xa"/></actions></program_sub>
     <program_case link="_0x14"><case_action id="_0x2d" variable="_0x14" value="_0x2e"><resource_integer id="_0x2e" inivalue="9"/><action id="_0x2f" link1="_0x13" method="_0xa"/></case_action>
      <case_action id="_0x30" variable="_0x14" value="_0x31"><resource_integer id="_0x31" inivalue="4"/><action id="_0x32" link1="_0x18" method="_0xa"/></case_action></program_case>
    </actions></program_simple>
   <program_simple><events><event_power id="_0x33"/></events><actions><action id="_0x34" link1="_0x19" method="_0xa"/></actions></program_simple>
  </programs></functionblock>
 <functionblock name="Toggle"><inputs><resource_input id="_0x40" name="Kip"><link_to_resource id="_0x205" link="_0x105"/></resource_input></inputs>
  <outputs><resource_output id="_0x41" name="Out"><link_from_resource id="_0x102" link="_0x202"/></resource_output></outputs>
  <programs><program_simple><events><event id="_0x42" link1="_0x40" method="_0xa"/></events><actions><action id="_0x43" link1="_0x41" method="_0x23"/></actions></program_simple></programs></functionblock>
 <functionblock name="Other"><outputs><resource_output id="_0x50" name="Out"><link_from_resource id="_0x103" link="_0x203"/></resource_output></outputs></functionblock>
</group></groups></utcs_project>`

func build(t *testing.T) (*Engine, *project.Project) {
	t.Helper()
	p, err := project.Parse(strings.NewReader(house))
	if err != nil {
		t.Fatal(err)
	}
	e := BuildFromProject(p)
	e.SetWallClock(time.Date(2026, 1, 5, 12, 0, 0, 0, time.UTC))
	return e, p
}

func want(t *testing.T, e *Engine, what string, vals map[int]Value) {
	t.Helper()
	for id, v := range vals {
		if r := e.Get(id); r == nil || r.Value() != v {
			t.Errorf("%s: 0x%x = %+v, want %d", what, id, r.Value(), v)
		}
	}
}

func TestLongPress(t *testing.T) {
	e, p := build(t)
	if p.ID1 != 0xa1 || p.ID2 != 0xb2 {
		t.Errorf("project ids %x %x", p.ID1, p.ID2)
	}
	e.PowerUp()
	want(t, e, "power-up program", map[int]Value{0x19: On, 0x15: On, 0x14: 3})
	// short: the timer does not reach its second
	e.Request(1, On)
	e.Advance(600 * time.Millisecond)
	e.Request(1, Off)
	e.Advance(3 * time.Second)
	want(t, e, "short", map[int]Value{0x14: 3, 0x17: Off})
	// long
	e.Request(1, On)
	e.Advance(1100 * time.Millisecond)
	e.Request(1, Off)
	want(t, e, "long", map[int]Value{0x14: 4, 0x17: On, 0x18: On, 0x13: Off})
}

// The toggle follows a lamp that something else switched: the next press works.
func TestLampFeedsBack(t *testing.T) {
	e, _ := build(t)
	e.Initialise(2, On) // the board remembered the lamp
	e.PowerUp()
	want(t, e, "start", map[int]Value{2: On, 0x41: On, 0x50: On})
	press := func() { e.Request(1, On); e.Request(1, Off) }
	press()
	want(t, e, "first press", map[int]Value{2: Off, 0x41: Off, 0x50: Off})
	e.Request(0x50, On)
	want(t, e, "other function", map[int]Value{2: On, 0x41: On})
	press()
	want(t, e, "press after it", map[int]Value{2: Off, 0x50: Off})
}

func TestStartValues(t *testing.T) {
	e, _ := build(t)
	told := 0
	e.Get(3).OnChange(func(*Resource) { told++ })
	e.Initialise(3, On) // not marked for backup: goes back to its start value
	e.PowerUp()
	want(t, e, "start", map[int]Value{3: Off})
	if told != 2 {
		t.Errorf("told %d times", told)
	}
	e, _ = build(t) // only the program was restarted
	e.KeepOutputs = true
	e.Initialise(3, On)
	e.PowerUp()
	want(t, e, "restart", map[int]Value{3: On})
}

func TestScene(t *testing.T) {
	e, _ := build(t)
	e.PowerUp()
	e.Request(0x16, SceneRecall)
	want(t, e, "recall", map[int]Value{2: On, 0x41: On})
	e.Request(2, Off)
	e.Request(0x16, SceneStore)
	e.Request(2, On)
	e.Request(0x16, SceneRecall)
	want(t, e, "recall stored", map[int]Value{2: Off})
}

func TestSaveRestore(t *testing.T) {
	e, _ := build(t)
	e.PowerUp()
	e.TakeDirty()
	e.Request(0x13, On) // not to be kept
	if e.TakeDirty() {
		t.Error("dirty without a value to keep")
	}
	e.Request(0x12, On)
	e.Request(0x14, 7)
	e.Request(0x16, SceneStore)
	if !e.TakeDirty() || e.TakeDirty() {
		t.Error("dirty flag")
	}
	m := e.Saved()
	e, _ = build(t)
	e.Restore(m)
	e.PowerUp()
	want(t, e, "restored", map[int]Value{0x12: On, 0x13: Off, 0x14: 7})
	e.Request(2, On)
	e.Request(0x16, SceneRecall)
	want(t, e, "stored scene", map[int]Value{2: Off})
	if _, ok := m[2]; ok || len(m) != 3 {
		t.Errorf("saved %v", m)
	}
}

func TestNumbers(t *testing.T) {
	e := New()
	n, op := e.NewResource(1, Integer, 5), e.NewResource(2, Integer, 3)
	for _, c := range []struct {
		method int
		want   Value
	}{{84, 6}, {87, 5}, {90, 8}, {100, 5}, {120, 15}, {110, 5}, {10, 0}, {30, 3}} {
		if n.performAction(e, c.method, op); n.Value() != c.want {
			t.Fatalf("method %d: %d, want %d", c.method, n.Value(), c.want)
		}
	}
	l := e.NewResource(3, LightLevel, 98)
	if l.performAction(e, 90, op); l.Value() != 98 {
		t.Fatalf("light level %d", l.Value())
	}
	if !n.evaluateTest(30, op) || n.evaluateTest(50, op) || !n.evaluateTest(80, op) || n.evaluateTest(10, nil) {
		t.Fatal("tests")
	}
}
