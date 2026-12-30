package engine

import (
	"os"
	"testing"
	"time"

	"ihc-fw/internal/project"
)

// house2 runs the project of the editor's tests, which has all of IHCore's own function
// blocks, by the names of their inputs and outputs.
type house2 struct {
	*Engine
	t  *testing.T
	id map[string]int
}

func ownBlocks(t *testing.T) *house2 {
	t.Helper()
	f, err := os.Open("../project/testdata/sample.xml")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	p, err := project.Parse(f)
	if err != nil {
		t.Fatal(err)
	}
	h := &house2{BuildFromProject(p), t, map[string]int{}}
	h.SetWallClock(time.Date(2026, 1, 5, 12, 0, 0, 0, time.UTC))
	for _, r := range p.Resources {
		if r.Part != "" {
			h.id[r.Product+"/"+r.Name+"/"+r.Part] = r.ID
		} else if r.Addr != 0 {
			h.id[r.Product+"/"+r.Kind] = r.ID
		}
	}
	return h
}

// use returns what a test needs for one block: set an input, press it for a time, and check
// an output.
func (h *house2) use(block string) (set func(string, Value), press func(string, time.Duration), is func(string, string, Value)) {
	find := func(name, part string) int {
		id := h.id[block+"/"+name+"/"+part]
		if id == 0 {
			h.t.Helper()
			h.t.Fatalf("no %s in %s", name, block)
		}
		return id
	}
	set = func(name string, v Value) { h.Request(find(name, project.Inputs), v) }
	press = func(name string, d time.Duration) {
		set(name, On)
		h.Advance(d)
		set(name, Off)
	}
	is = func(when, name string, v Value) {
		h.t.Helper()
		if got := h.Get(find(name, project.Outputs)).Value(); got != v {
			h.t.Errorf("%s: %s is %d, want %d", when, name, got, v)
		}
	}
	return
}

const short = 200 * time.Millisecond

func TestBlockOnOff(t *testing.T) {
	h := ownBlocks(t)
	h.PowerUp()
	_, press, is := h.use("On and off")
	for i := range 4 {
		press("Toggle", short)
		is("toggle", "Light", On*Value(1-i%2))
	}
	press("On", short)
	press("On", short)
	is("on twice", "Light", On)
	press("Off", short)
	is("off", "Light", Off)
}

// From the button on the wall to the lamp, over the links that the editor made.
func TestBlockOverWires(t *testing.T) {
	h := ownBlocks(t)
	h.PowerUp()
	button, lamp := h.id["Stairs/dataline_input"], h.Get(h.id["Stairs/dataline_output"])
	if button == 0 || lamp == nil {
		t.Fatal("no lamp")
	}
	h.Request(button, On)
	h.Request(button, Off)
	if lamp.Value() != On {
		t.Error("the lamp is off")
	}
	h.Advance(301 * time.Second)
	if lamp.Value() != Off {
		t.Error("the lamp is on")
	}
}

func TestBlockTimed(t *testing.T) {
	h := ownBlocks(t)
	h.PowerUp()
	set, press, is := h.use("Timed light")
	press("Button", short)
	h.Advance(4 * time.Minute)
	is("before the time", "Light", On)
	press("Button", short)
	h.Advance(4 * time.Minute)
	is("started again", "Light", On)
	h.Advance(61 * time.Second)
	is("time is up", "Light", Off)
	press("Button", short)
	press("Off", short)
	is("switched off", "Light", Off)
	press("Button", short)
	set("Stay on", On)
	h.Advance(3 * time.Hour)
	is("door open", "Light", On)
	press("Button", short)
	h.Advance(10 * time.Minute)
	is("pressed while the door is open", "Light", On)
	set("Stay on", Off)
	h.Advance(299 * time.Second)
	is("door shut", "Light", On)
	h.Advance(2 * time.Second)
	is("time after the door", "Light", Off)
	press("Button", time.Hour)
	is("held for an hour", "Light", On)
	h.Advance(301 * time.Second)
	is("time after that", "Light", Off)
}

func TestBlockMotion(t *testing.T) {
	h := ownBlocks(t)
	h.PowerUp()
	set, press, is := h.use("Light with motion")
	set("Motion", On)
	is("motion", "Light", On)
	h.Advance(2 * time.Hour)
	is("motion for two hours", "Light", On)
	set("Motion", Off)
	h.Advance(4 * time.Minute)
	set("Motion", On)
	h.Advance(4 * time.Minute)
	set("Motion", Off)
	h.Advance(299 * time.Second)
	is("motion again", "Light", On)
	h.Advance(2 * time.Second)
	is("after the time", "Light", Off)

	// switched off by hand: stays off while someone is there, and a minute longer
	set("Motion", On)
	press("Button", short)
	is("off by hand", "Light", Off)
	for range 5 {
		set("Motion", Off)
		h.Advance(30 * time.Second)
		set("Motion", On)
		is("moving on", "Light", Off)
	}
	set("Motion", Off)
	h.Advance(61 * time.Second)
	set("Motion", On)
	is("after the pause", "Light", On)
	set("Motion", Off)
	h.Advance(301 * time.Second)
	is("off again", "Light", Off)

	// by hand without motion
	press("Button", short)
	is("on by hand", "Light", On)
	h.Advance(301 * time.Second)
	is("goes off by itself", "Light", Off)

	// bright: motion does not switch on, but keeps on what is on
	set("Bright enough", On)
	set("Motion", On)
	is("bright", "Light", Off)
	set("Bright enough", Off)
	is("it gets dark", "Light", On)
	set("Bright enough", On)
	set("Motion", Off)
	h.Advance(time.Minute)
	set("Motion", On)
	h.Advance(10 * time.Minute)
	is("bright while it is on", "Light", On)
}

// Lights that were on when the controller stopped do not stay on for ever.
func TestBlocksAfterRestart(t *testing.T) {
	h := ownBlocks(t)
	for name, id := range h.id {
		if name == "Wall/dataline_output" || name == "Stairs/dataline_output" || name == "Fan/dataline_output" {
			h.Initialise(id, On)
		}
	}
	h.KeepOutputs = true
	h.PowerUp()
	_, _, motion := h.use("Light with motion")
	_, _, timed := h.use("Timed light")
	_, _, fan := h.use("Light with fan")
	motion("start", "Light", On)
	timed("start", "Light", On)
	fan("start", "Fan", On)
	h.Advance(11 * time.Minute)
	motion("later", "Light", Off)
	timed("later", "Light", Off)
	fan("later", "Fan", Off)
}

func TestBlockDim(t *testing.T) {
	h := ownBlocks(t)
	h.PowerUp()
	set, press, is := h.use("Dimming")
	son, soff := h.id["Dimming/On/"+project.Outputs], h.id["Dimming/Off/"+project.Outputs]
	names := map[Value]string{SceneRecall: "use", SceneIncrease: "up", SceneDecrease: "down", SceneStop: "stop"}
	var log []string
	h.OnScene(son, func(v Value) { log = append(log, "on:"+names[v]) })
	h.OnScene(soff, func(v Value) { log = append(log, "off:"+names[v]) })
	did := func(when string, want ...string) {
		t.Helper()
		if len(log) != len(want) {
			t.Errorf("%s: %v, want %v", when, log, want)
		} else {
			for i := range want {
				if log[i] != want[i] {
					t.Errorf("%s: %v, want %v", when, log, want)
				}
			}
		}
		log = nil
	}
	press("Button", short)
	did("short", "on:use")
	is("short", "The light is on", On)
	press("Button", short)
	did("short again", "off:use")
	is("short again", "The light is on", Off)
	press("Button", 2*time.Second)
	did("hold when it is off", "on:up", "on:stop")
	set("Light level", 60)
	is("dimmed up", "The light is on", On)
	press("Button", 2*time.Second)
	did("hold", "on:down", "on:stop")
	press("Button", 2*time.Second)
	did("hold again", "on:up", "on:stop")
	set("Light level", 0) // switched off on the dimmer
	is("off on the dimmer", "The light is on", Off)
	press("Button", short)
	did("short after that", "on:use")
	press("Button", time.Second)
	did("the first hold after it goes down", "on:down", "on:stop")
	press("Off", short)
	did("off", "off:use")
	press("Up", time.Second)
	did("up", "on:up", "on:stop")
	press("Down", time.Second)
	did("down", "on:down", "on:stop")

	// the scenes reach the dimmer, and its level comes back
	var level int
	for _, r := range h.sorted() {
		if r.Kind == LightLevel && r.physical {
			level = r.ID
		}
	}
	press("On", short)
	if v := h.Get(level).Value(); v != 80 {
		t.Errorf("the dimmer is at %d", v)
	}
	press("Off", short)
	if v := h.Get(level).Value(); v != 0 {
		t.Errorf("the dimmer is at %d", v)
	}
}

func TestBlockFan(t *testing.T) {
	h := ownBlocks(t)
	h.PowerUp()
	_, press, is := h.use("Light with fan")
	press("Light button", short)
	is("light", "Light", On)
	h.Advance(time.Minute)
	press("Light button", short)
	h.Advance(5 * time.Minute)
	is("a short visit", "Fan", Off)
	press("Light on", short)
	h.Advance(121 * time.Second)
	is("a long one", "Fan", On)
	h.Advance(time.Hour)
	is("a very long one", "Fan", On)
	press("Light off", short)
	h.Advance(599 * time.Second)
	is("runs on", "Fan", On)
	h.Advance(2 * time.Second)
	is("done", "Fan", Off)
	press("Fan button", short)
	is("by hand", "Fan", On)
	h.Advance(601 * time.Second)
	is("by hand, done", "Fan", Off)
	press("Light button", short)
	press("Fan button", short)
	press("Fan button", short)
	h.Advance(time.Hour)
	is("switched off by hand", "Fan", Off)
	is("switched off by hand", "Light", On)
}

func TestBlockHold(t *testing.T) {
	h := ownBlocks(t)
	h.PowerUp()
	_, press, is := h.use("Short and long press")
	n := map[string]int{}
	for _, name := range []string{"Short", "Long"} {
		h.Get(h.id["Short and long press/"+name+"/"+project.Outputs]).OnChange(func(r *Resource) {
			if r.Value() == On {
				n[name]++
			}
		})
	}
	press("Button", short)
	is("after", "Short", Off)
	if n["Short"] != 1 || n["Long"] != 0 {
		t.Errorf("short: %v", n)
	}
	press("Button", time.Second)
	is("after", "Long", Off)
	if n["Short"] != 1 || n["Long"] != 1 {
		t.Errorf("long: %v", n)
	}
}
