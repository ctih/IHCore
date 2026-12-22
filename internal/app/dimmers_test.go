package app

import (
	"slices"
	"strings"
	"testing"
	"time"

	"ihc-fw/internal/config"
	"ihc-fw/internal/driver"
	"ihc-fw/internal/engine"
	"ihc-fw/internal/project"
	"ihc-fw/internal/rs485"
)

const dimmerProject = `<?xml version="1.0" encoding="ISO-8859-1"?>
<utcs_project id1="_0x1" id2="_0x2">
 <groups><group id="_0x10" name="Hall">
  <product_rs485_led_dimmer id="_0x11" name="Dimmer" position="Spots" serialnumber="PL0000000001">
   <resource_flag id="_0x12" name="Sync" inivalue="on"/>
   <rs485_led_dimmer_channel id="_0x13" name="Ch 1" channel_id="_0x80">
    <airlink_dimmer_increase id="_0x14" name="Up" address_channel="_0x1"/>
    <airlink_dimmer_decrease id="_0x15" name="Down" address_channel="_0x1"/>
    <airlink_dimming id="_0x16" name="Level" address_channel="_0x1"/>
    <light_indication id="_0x17" name="Lit"><link_from_resource id="_0x18" link="_0x61"/></light_indication>
    <scenes id="_0x19" scene_resource="_0x16">
     <scene_dimmer id="_0x1a" dimming_value="60" ramptime_ms="1000" link="_0x71"/>
     <scene_dimmer id="_0x1b" ramptime_ms="10000" link="_0x72"/>
    </scenes>
    <rs485_led_dimmer_error_state_overheating id="_0x1c" name="Hot"/>
    <dimmer_settings id="_0x1d">
     <dimmer_setting_minimum_value id="_0x1e" value="22"/>
     <dimmer_setting_maximum_value id="_0x1f" value="90"/>
     <dimmer_setting_fade_rate_up id="_0x20" value="200"/>
     <dimmer_setting_fade_rate_down id="_0x21" value="400"/>
     <dimmer_setting_dimming_rate id="_0x22" value="3000"/>
     <dimmer_setting_load_mode id="_0x23" value="rl"/>
    </dimmer_settings>
   </rs485_led_dimmer_channel>
   <rs485_led_dimmer_channel id="_0x33" name="Ch 2" channel_id="_0x0">
    <airlink_dimming id="_0x36" name="Level" address_channel="_0x1"/>
   </rs485_led_dimmer_channel>
  </product_rs485_led_dimmer>
  <functionblock id="_0x50" name="F">
   <inputs>
    <resource_input id="_0x60" name="In"><link_to_resource id="_0x61" link="_0x18"/></resource_input>
    <resource_scene id="_0x70" name="Evening"><scene_link id="_0x71" link="_0x1a"/></resource_scene>
    <resource_scene id="_0x73" name="Off"><scene_link id="_0x72" link="_0x1b"/></resource_scene>
   </inputs>
  </functionblock>
 </group></groups>
</utcs_project>`

type fakeDimmers struct {
	chans []rs485.Channel
	log   []string
}

func (f *fakeDimmers) Start(c []rs485.Channel) { f.chans = c }
func (f *fakeDimmers) RecallScene(n int)       { f.log = append(f.log, "recall "+string(rune('0'+n))) }
func (f *fakeDimmers) StoreScene(n int)        { f.log = append(f.log, "store "+string(rune('0'+n))) }
func (f *fakeDimmers) DimScene(n int, up bool) {}
func (f *fakeDimmers) StopScene(n int)         {}
func (f *fakeDimmers) Fault(int) string        { return "overheating" }

func TestLEDDimmer(t *testing.T) {
	p, err := project.Parse(strings.NewReader(dimmerProject))
	if err != nil {
		t.Fatal(err)
	}
	if len(p.LEDDimmers) != 1 { // the second channel is not in use
		t.Fatalf("%+v", p.LEDDimmers)
	}
	cfg := config.Default()
	m := driver.NewMock()
	a := Build(cfg, p, t.TempDir(), "", "test", m, m, nil, nil)
	f := &fakeDimmers{}
	a.Dimmers = f
	a.startDimmers()
	want := rs485.Channel{ID: 0x80, Name: "Hall / Spots / Ch 1", Sync: true,
		Settings: rs485.Settings{Min: 22, Max: 90, FadeUp: 200, FadeDown: 400, Rate: 3000, LoadMode: 2},
		Scenes:   []rs485.Scene{{Num: 0, Level: 60, Ramp: 1000}, {Num: 1, Level: 0, Ramp: 10000}}}
	if c := f.chans[0]; c.Name != want.Name || c.ID != want.ID || !c.Sync || c.Settings != want.Settings || !slices.Equal(c.Scenes, want.Scenes) {
		t.Errorf("%+v\nwant %+v", c, want)
	}

	a.rt.Start()
	defer a.rt.Stop()
	value := func(id int) (v engine.Value) {
		done := make(chan struct{})
		a.rt.Loop.Submit(func() { v = a.rt.Eng.Get(id).Value(); close(done) })
		<-done
		return v
	}
	wait := func(id int, want engine.Value) {
		t.Helper()
		for range 100 {
			if value(id) == want {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("%#x is %d, want %d", id, value(id), want)
	}
	level := driver.Point{Bus: driver.Rs485, Channel: 0x80, Output: true, Dimming: true}

	// what the dimmer reports is followed, passed on, and not sent back
	m.Dim(level, 40)
	wait(0x16, 40)
	wait(0x17, engine.On)
	wait(0x60, engine.On)
	if m.Level(level) != 0 {
		t.Error("the reported level was sent back")
	}
	hot := driver.Point{Bus: driver.Rs485, Channel: 0x80, Num: rs485.PointFault + 2}
	m.Press(hot, true)
	wait(0x1c, engine.On)

	// a scene is left to the dimmer; storing it takes the present level
	a.rt.Loop.Submit(func() { a.rt.Eng.Request(0x70, engine.SceneRecall) })
	wait(0x70, engine.SceneRecall)
	if value(0x16) != 40 {
		t.Error("the engine set the level itself")
	}
	a.rt.Loop.Submit(func() { a.rt.Eng.Request(0x70, engine.SceneStore) })
	wait(0x70, engine.SceneStore)
	if !slices.Equal(f.log, []string{"recall 0", "store 0"}) {
		t.Error(f.log)
	}
	if v, _ := a.rt.Eng.SceneValue(0x70, 0x1a); v != 40 {
		t.Error("stored", v)
	}

	// web
	set := func(on bool, l *int, want int) {
		t.Helper()
		if err := a.setOutput(0x16, on, l); err != nil {
			t.Fatal(err)
		}
		wait(0x16, engine.Value(want))
		if m.Level(level) != want {
			t.Errorf("sent %d, want %d", m.Level(level), want)
		}
	}
	l := 25
	set(true, &l, 25)
	set(true, nil, 100)
	set(false, nil, 0)
	wait(0x17, engine.Off)
	v := a.outputs().(outputsView)
	if v.Count != 1 || v.Rooms[0].Items[0].Level == nil || v.Rooms[0].Items[0].Fault != "overheating" {
		t.Errorf("%+v", v)
	}
}
