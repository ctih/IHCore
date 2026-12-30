package app

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"ihc-fw/internal/engine"
	"ihc-fw/internal/hue"
	"ihc-fw/internal/hue/huetest"
	"ihc-fw/internal/project"
)

// A toggle (0x33 switches 0x35), a relay, two push buttons of which one is in use, and a
// dimmer block: its inputs recall, dim and store its scenes.
const lampHouse = `<utcs_project id1="_0x1" id2="_0x2"><groups><group id="_0x3" name="Den">
 <product_dataline name="P"><inputs>
  <dataline_input id="_0x10" name="Upper left" address_dataline="_0x5"/>
  <dataline_input id="_0x11" name="Lower left" address_dataline="_0x6"><link_from_resource id="_0x12" link="_0x21"/></dataline_input></inputs>
  <outputs><dataline_output id="_0x18" name="Relay" address_dataline="_0x7"/></outputs></product_dataline>
 <functionblock id="_0x30" name="Toggle"><inputs>
  <resource_input id="_0x33" name="Press"><link_to_resource id="_0x21" link="_0x12"/></resource_input></inputs>
  <outputs><resource_output id="_0x35" name="Out"/><resource_light_level id="_0x37" name="Level"/></outputs>
  <programs><program_simple><events><event id="_0x42" link1="_0x33" method="_0xa"/></events><actions><action id="_0x43" link1="_0x35" method="_0x23"/></actions></program_simple></programs></functionblock>
 <functionblock id="_0x50" name="Dimmer"><inputs>
  <resource_input id="_0x51" name="High"/><resource_input id="_0x52" name="Off"/><resource_input id="_0x53" name="Up"/>
  <resource_light_level id="_0x54" name="Lys niveau"/></inputs>
  <outputs><resource_scene id="_0x55" name="Højt niveau"/><resource_scene id="_0x56" name="Lavt niveau"/><resource_scene id="_0x57" name="Sluk"/><resource_output id="_0x58" name="By hand"/></outputs>
  <programs><program_simple><events><event id="_0x61" link1="_0x54" method="_0x96"/></events><actions><action id="_0x62" link1="_0x58" method="_0xa"/></actions></program_simple></programs></functionblock>
</group></groups></utcs_project>`

func newLampRig(t *testing.T) *hueRig {
	p, err := project.Parse(strings.NewReader(lampHouse))
	if err != nil {
		t.Fatal(err)
	}
	r := &hueRig{t: t, a: hueApp(t, p, t.TempDir()), sim: huetest.New()}
	r.start()
	r.pair()
	t.Cleanup(func() { r.a.Stop(); r.sim.Close() })
	return r
}

// start waits until the logic has begun.
func (r *hueRig) start() {
	r.a.rt.Start()
	begun := make(chan struct{})
	r.a.rt.Do(func() { close(begun) })
	<-begun
}

func (r *hueRig) use(v map[string]any) { r.t.Helper(); r.must("lamp", map[string]any{"set": v}) }

func (r *hueRig) set(id int, v engine.Value) {
	if err := r.a.onLoop(func() { r.a.rt.Eng.Request(id, v) }); err != nil {
		r.t.Fatal(err)
	}
}

func (r *hueRig) press(id int, d time.Duration) {
	r.set(id, 1)
	time.Sleep(d)
	r.set(id, 0)
}

func (r *hueRig) lit(id string, on bool, level float64) func() bool {
	return func() bool {
		o, n := r.sim.Light(id)
		return o == on && (level == 0 || math.Abs(n-level) < 1)
	}
}

func TestLampFollows(t *testing.T) {
	r := newLampRig(t)
	r.use(map[string]any{"lamp": "la1", "mode": "follow", "from": 0x35, "level": 70, "mirek": 300})
	if len(r.sim.Puts()) != 0 {
		t.Error("connecting switched the lamp")
	}
	r.press(0x33, 0)
	r.wait("light", r.lit("la1", true, 70))
	if p := r.sim.Puts(); len(p) != 1 || fmt.Sprint(p[0].Body) != "map[color_temperature:map[mirek:300] dimming:map[brightness:70] on:map[on:true]]" {
		t.Errorf("sent %v", p)
	}
	// the Hue app switches it off: the toggle knows, so the next press switches on
	time.Sleep(60 * time.Millisecond)
	r.sim.Switch("la1", false, 0)
	r.wait("output off", r.is(0x35, 0))
	r.press(0x33, 0)
	r.wait("light", r.lit("la1", true, 70))
	r.press(0x33, 0)
	r.wait("dark", r.lit("la1", false, 0))

	// a level both ways, together with a relay that is not two-way
	r.use(map[string]any{"lamp": "la2", "mode": "follow", "from": 0x37})
	r.use(map[string]any{"lamp": "pl1", "mode": "follow", "from": 0x18, "oneway": true})
	r.wait("the lamp's state", r.is(0x37, 0))
	r.set(0x37, 42)
	r.wait("level", r.lit("la2", true, 42))
	time.Sleep(60 * time.Millisecond)
	r.sim.Switch("la2", true, 80)
	r.wait("level from the app", r.is(0x37, 80))
	r.set(0x18, 1)
	r.wait("plug", r.lit("pl1", true, 0))
	time.Sleep(60 * time.Millisecond)
	r.sim.Puts()
	r.sim.Switch("pl1", false, 0)
	time.Sleep(60 * time.Millisecond)
	if r.value(0x18) != 1 {
		t.Error("the relay followed the plug")
	}
	// no lamp is sent what it said itself
	if p := r.sim.Puts(); len(p) != 0 {
		t.Errorf("echo: %v", p)
	}
}

// Logic and app switch the same lamp all the time. It ends in one state, without a loop.
func TestLampNoLoop(t *testing.T) {
	r := newLampRig(t)
	r.use(map[string]any{"lamp": "la1", "mode": "follow", "from": 0x37})
	r.use(map[string]any{"lamp": "gl2", "mode": "follow", "from": 0x35})
	for i := range 40 {
		r.set(0x37, engine.Value(1+i*2))
		if i%3 == 0 {
			r.sim.Switch("la1", i%2 == 0, float64(100-i))
		}
		if i%5 == 0 {
			r.press(0x33, 0)
		}
		time.Sleep(3 * time.Millisecond)
	}
	time.Sleep(300 * time.Millisecond)
	r.sim.Puts()
	time.Sleep(200 * time.Millisecond)
	if p := r.sim.Puts(); len(p) != 0 {
		t.Errorf("it goes on: %d commands", len(p))
	}
	on, n := r.sim.Light("la1")
	if v := r.value(0x37); (v > 0) != on || on && math.Abs(float64(v)-n) > 1 {
		t.Errorf("logic %d, lamp %v %.1f", v, on, n)
	}
}

func TestLampButton(t *testing.T) {
	r := newLampRig(t)
	r.use(map[string]any{"lamp": "la1", "mode": "button", "from": 0x10})
	r.press(0x10, 50*time.Millisecond)
	r.wait("on, as it was", r.lit("la1", true, 40.32))
	r.press(0x10, 50*time.Millisecond)
	r.wait("off", r.lit("la1", false, 0))
	level := func(what string, from, to float64) float64 {
		t.Helper()
		time.Sleep(130 * time.Millisecond)
		on, n := r.sim.Light("la1")
		if !on || n < from || n > to {
			t.Errorf("%s: on=%v %.0f, expected %.0f to %.0f", what, on, n, from, to)
		}
		if l, _ := r.a.hue.bridge.Lamp("la1"); math.Abs(float64(l.Level)-n) > 2 {
			t.Errorf("%s: it is %.0f, known %d", what, n, l.Level)
		}
		return n
	}
	// 1 s from the lowest to the highest here
	r.press(0x10, holdAfter+300*time.Millisecond)
	n := level("up from off", 20, 45)
	r.press(0x10, holdAfter+100*time.Millisecond)
	n = level("down", 5, n-5)
	r.press(0x10, holdAfter+300*time.Millisecond)
	level("up again", n+20, n+45)
	r.press(0x10, holdAfter+1200*time.Millisecond)
	level("down to the lowest", 0.5, 1.5)
	r.press(0x10, holdAfter+1200*time.Millisecond)
	level("up to the highest", 99, 100)
	r.press(0x10, holdAfter+200*time.Millisecond)
	level("down from the highest", 65, 90)

	// two halves of a switch, for a room and with a level
	r.must("cut", map[string]any{"to": 1})
	r.use(map[string]any{"lamp": "gl2", "mode": "button", "from": 0x10, "dir": "up", "level": 60})
	r.use(map[string]any{"lamp": "gl2", "mode": "button", "from": 0x11, "dir": "down"})
	for range 2 {
		r.press(0x10, 0)
		r.wait("on", r.lit("la2", true, 60))
	}
	r.press(0x11, holdAfter+200*time.Millisecond)
	level("room down", 30, 50)
	for range 2 {
		r.press(0x11, 0)
		r.wait("off", r.lit("la2", false, 0))
	}
	// a plug cannot dim: a long press switches it when it ends
	r.use(map[string]any{"lamp": "pl1", "mode": "button", "from": 0x10})
	r.press(0x10, holdAfter+50*time.Millisecond)
	r.wait("plug", r.lit("pl1", true, 0))
}

func TestLampStart(t *testing.T) {
	r := newLampRig(t)
	r.use(map[string]any{"lamp": "gl2", "mode": "start", "from": 0x10, "scene": "sc1"})
	r.use(map[string]any{"lamp": "la1", "mode": "start", "from": 0x55, "level": 90})
	r.press(0x10, 0)
	r.wait("scene", r.lit("la2", true, 55))
	r.set(0x55, engine.SceneRecall)
	r.wait("level", r.lit("la1", true, 90))
	time.Sleep(50 * time.Millisecond)
	if on, _ := r.sim.Light("la2"); !on {
		t.Error("the end of the press switched it off")
	}
	// a scene as the way to switch on
	r.use(map[string]any{"lamp": "gl2", "mode": "follow", "from": 0x35, "scene": "sc1"})
	r.set(0x35, 0)
	r.wait("off", r.lit("la2", false, 0))
	r.set(0x35, 1)
	r.wait("scene", r.lit("la2", true, 55))
	r.set(0x35, 0)
	r.wait("off", r.lit("la2", false, 0))
}

func TestLampBlock(t *testing.T) {
	r := newLampRig(t)
	blocks := r.a.huePoints().(huePoints).Blocks
	if got := fmt.Sprint(blocks); got != "[{80 Den Dimmer [{85 Højt niveau 100} {86 Lavt niveau 20} {87 Sluk 0}] false}]" {
		t.Errorf("blocks %s", got)
	}
	r.use(map[string]any{"lamp": "la1", "mode": "block", "from": 0x50, "levels": map[int]int{0x55: 90}})
	do := func(scene int, v engine.Value) { t.Helper(); r.set(scene, v) }
	do(0x55, engine.SceneRecall)
	r.wait("high", r.lit("la1", true, 90))
	r.wait("the block knows", r.is(0x54, 90))
	do(0x56, engine.SceneRecall)
	r.wait("low", r.lit("la1", true, 20))
	r.wait("the block knows", r.is(0x54, 20))
	do(0x55, engine.SceneIncrease)
	time.Sleep(300 * time.Millisecond)
	do(0x55, engine.SceneStop)
	time.Sleep(150 * time.Millisecond)
	_, n := r.sim.Light("la1")
	if n < 40 || n > 65 || math.Abs(float64(r.value(0x54))-n) > 2 {
		t.Errorf("dimmed to %.0f, the block has %d", n, r.value(0x54))
	}
	// the level is stored for the scene, and still there after a restart
	do(0x56, engine.SceneStore)
	do(0x57, engine.SceneRecall)
	r.wait("off", r.lit("la1", false, 0))
	r.wait("the block knows", r.is(0x54, 0))
	r.wait("stored", func() bool {
		r.a.hue.mu.Lock()
		defer r.a.hue.mu.Unlock()
		return math.Abs(float64(r.a.hue.store.Lamps[0].Levels[0x56])-n) <= 2
	})
	r.wait("app", func() bool { r.sim.Switch("la1", true, 33); return r.value(0x54) == 33 })
	// a start and a stop in one run of the logic: a short press on the dimmer
	tap := func(v engine.Value) {
		if err := r.a.onLoop(func() {
			r.a.rt.Eng.Request(0x55, v)
			r.a.rt.Eng.Request(0x55, engine.SceneStop)
		}); err != nil {
			t.Fatal(err)
		}
	}
	tap(engine.SceneDecrease)
	r.wait("short down", r.lit("la1", false, 0))
	tap(engine.SceneIncrease)
	r.wait("short up", r.lit("la1", true, 33))
	r.sim.Puts()
	tap(engine.SceneIncrease)
	time.Sleep(50 * time.Millisecond)
	if p := r.sim.Puts(); len(p) != 0 {
		t.Errorf("short up on a lamp that is on: %v", p)
	}
	r.wait("the block knows", r.is(0x54, 33))
	// the same while it dims only ends that
	for _, up := range []bool{true, false} {
		v, from, to := engine.SceneIncrease, 45.0, 75.0
		if !up {
			v, from, to = engine.SceneDecrease, 25.0, 55.0
		}
		_, was := r.sim.Light("la1")
		do(0x55, v)
		time.Sleep(200 * time.Millisecond)
		if n := r.value(0x54); math.Abs(float64(n)-was) > 1 {
			t.Errorf("the block has level %d while it dims from %.0f", n, was)
		}
		tap(v)
		time.Sleep(150 * time.Millisecond)
		on, n := r.sim.Light("la1")
		if !on || n < from || n > to || (n > was) != up || math.Abs(float64(r.value(0x54))-n) > 2 {
			t.Errorf("dimmed from %.0f to %v %.0f, the block has %d", was, on, n, r.value(0x54))
		}
	}
	r.wait("app", func() bool { r.sim.Switch("la1", true, 33); return r.value(0x54) == 33 })
	// a small difference is not a change by hand
	time.Sleep(60 * time.Millisecond)
	r.sim.Switch("la1", true, 36)
	time.Sleep(60 * time.Millisecond)
	if n := r.value(0x54); n != 33 {
		t.Errorf("the block has %d after a small difference", n)
	}
	r.sim.Switch("la1", true, 50)
	r.wait("change by hand", r.is(0x54, 50))
	r.sim.Switch("la1", true, 33)
	r.wait("change by hand", r.is(0x54, 33))

	dir := r.a.storage
	r.a.Stop()
	r.sim.Puts()
	r.a = hueApp(t, r.a.proj, dir)
	r.start()
	r.a.startHue()
	r.wait("level after a restart", r.is(0x54, 33))
	if r.value(0x58) != 0 {
		t.Error("the block takes the restart for a change by hand")
	}
	if p := r.sim.Puts(); len(p) != 0 {
		t.Errorf("the restart switched: %v", p)
	}
	r.set(0x56, engine.SceneRecall)
	r.wait("stored level", r.lit("la1", true, math.Round(n)))
	r.wait("program for the level", r.is(0x58, 1))
}

// What the logic wants while the bridge is away for long is not done later. The logic learns
// instead how the lamp is.
func TestLampAfterBreak(t *testing.T) {
	r := newLampRig(t)
	r.use(map[string]any{"lamp": "la1", "mode": "follow", "from": 0x35})
	r.set(0x35, 1)
	r.wait("light", r.lit("la1", true, 0))
	time.Sleep(60 * time.Millisecond)
	r.sim.Do(func() { r.sim.NoKey = true })
	r.sim.Drop()
	r.wait("loss", func() bool { return !r.a.hueView().(hueView).Up })
	r.set(0x35, 0)
	time.Sleep(700 * time.Millisecond)
	r.sim.Do(func() { r.sim.NoKey = false })
	r.wait("return", func() bool { return r.a.hueView().(hueView).Up })
	r.wait("the lamp's state", r.is(0x35, 1))
	if on, _ := r.sim.Light("la1"); !on {
		t.Error("the lamp was switched when the connection came back")
	}
}

func TestLampRefusals(t *testing.T) {
	r := newLampRig(t)
	for what, x := range map[string]struct {
		set map[string]any
		err error
	}{
		"unknown lamp":     {map[string]any{"lamp": "zz", "mode": "follow", "from": 0x35}, errNoLamp},
		"unknown output":   {map[string]any{"lamp": "la1", "mode": "follow", "from": 0x99}, errNoSource},
		"button as output": {map[string]any{"lamp": "la1", "mode": "follow", "from": 0x10}, errNoSource},
		"no mode":          {map[string]any{"lamp": "la1", "from": 0x35}, errNoSource},
		"plug with level":  {map[string]any{"lamp": "pl1", "mode": "follow", "from": 0x35, "level": 10}, errSettings},
		"colour":           {map[string]any{"lamp": "la1", "mode": "follow", "from": 0x35, "color": "red"}, errSettings},
		"scene of a lamp":  {map[string]any{"lamp": "la1", "mode": "follow", "from": 0x35, "scene": "sc1"}, errSettings},
		"start of nothing": {map[string]any{"lamp": "la1", "mode": "start", "from": 0x10}, errSettings},
		"not a dimmer":     {map[string]any{"lamp": "la1", "mode": "block", "from": 0x30}, errNoSource},
	} {
		if err := r.do("lamp", map[string]any{"set": x.set}); err != x.err {
			t.Errorf("%s: %v", what, err)
		}
	}
	if err := r.do("switch", map[string]any{"lamp": "zz", "on": true}); err != hue.ErrGone {
		t.Errorf("unknown lamp switched: %v", err)
	}
	r.must("switch", map[string]any{"lamp": "la2", "on": true, "set": map[string]any{"level": 35}})
	r.wait("light", r.lit("la2", true, 35))
	r.must("switch", map[string]any{"lamp": "la2", "on": false})
	r.wait("dark", r.lit("la2", false, 0))
	// another bridge has other lamps
	r.use(map[string]any{"lamp": "la1", "mode": "follow", "from": 0x35})
	r.use(map[string]any{"id": 1, "lamp": "la2", "mode": "button", "from": 0x10})
	v := r.a.hueView().(hueView)
	if len(v.Uses) != 1 || v.Uses[0].Lamp != "la2" || v.Names[0x10].Name != "Upper left" {
		t.Errorf("uses %+v names %v", v.Uses, v.Names)
	}
	r.must("forget", map[string]any{})
	if v := r.a.hueView().(hueView); len(v.Uses) != 0 {
		t.Error("the connections of the lamps are still there")
	}
}
