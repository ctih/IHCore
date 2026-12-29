package hue

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"ihc-fw/internal/hue/huetest"
)

func quick(x *Times) {
	x.Dim, x.Settle, x.Keep, x.Gap = time.Second, 150*time.Millisecond, time.Second, 10*time.Millisecond
}

func lamp(t *testing.T, b *Bridge, id string) Lamp {
	t.Helper()
	l, ok := b.Lamp(id)
	if !ok {
		t.Fatalf("no lamp %s", id)
	}
	return l
}

func TestLamps(t *testing.T) {
	t.Parallel()
	sim := huetest.New()
	b, _ := start(t, sim, quick)
	got := ""
	for _, l := range b.State().Lamps {
		got += fmt.Sprintf("%s %s %q %q dims=%v white=%v colors=%v effects=%v scenes=%d reach=%v\n", l.ID, l.Kind, l.Name, l.Room, l.Dims, l.White, l.Colors, l.Effects, len(l.Scenes), l.Reachable)
	}
	want := `pl1 plug "Fan" "" dims=false white=[] colors=false effects=[] scenes=0 reach=true
la1 lamp "Ceiling" "Den" dims=true white=[153 500] colors=true effects=[candle fire] scenes=0 reach=true
la2 lamp "Spot" "Den" dims=true white=[] colors=false effects=[] scenes=0 reach=true
gl2 room "Den" "" dims=true white=[153 500] colors=true effects=[] scenes=2 reach=true
glz zone "Reading" "" dims=true white=[153 500] colors=true effects=[] scenes=0 reach=true
glh home "" "" dims=true white=[153 500] colors=true effects=[] scenes=0 reach=true
`
	if got != want {
		t.Errorf("got\n%swant\n%s", got, want)
	}
	if err := b.Set("nothing", Command{On: Lit}); err != ErrGone {
		t.Errorf("unknown lamp: %v", err)
	}
	// it counts at once, and the bridge gets it
	if _ = b.Set("la1", Command{Level: 60}); !lamp(t, b, "la1").On || lamp(t, b, "la1").Level != 60 {
		t.Error("not on at once")
	}
	wait(t, "light", func() bool { on, n := sim.Light("la1"); return on && n == 60 })
	_ = b.Set("la1", Command{Color: "#ff0000", Effect: "candle"})
	wait(t, "colour", func() bool { l := lamp(t, b, "la1"); return l.Color != "" && l.Mirek == 0 && l.Effect == "candle" })
	_ = b.Set("la1", Command{Mirek: 9999})
	wait(t, "white", func() bool { l := lamp(t, b, "la1"); return l.Mirek == 500 && l.Effect == "" })
	wait(t, "room", func() bool { return lamp(t, b, "gl2").On && lamp(t, b, "glh").On })
	_ = b.Set("gl2", Command{On: Off})
	wait(t, "room off", func() bool { on, _ := sim.Light("la1"); return !on })
	_ = b.Set("gl2", Command{Scene: "sc1"})
	wait(t, "scene", func() bool { on, n := sim.Light("la2"); return on && n == 55 })
	_ = b.Set("gl2", Command{Scene: "sm1"})
	wait(t, "smart scene", func() bool {
		for _, p := range sim.Puts() {
			if p.ID == "sm1" {
				return fmt.Sprint(p.Body) == "map[recall:map[action:activate]]"
			}
		}
		return false
	})
	// somebody uses the Hue app
	time.Sleep(200 * time.Millisecond)
	sim.Switch("la2", false, 0)
	wait(t, "app", func() bool { return !lamp(t, b, "la2").On })
	// a plug only gets what it understands
	sim.Puts()
	_ = b.Set("pl1", Command{Level: 30, Color: "#00ff00"})
	wait(t, "plug", func() bool { on, _ := sim.Light("pl1"); return on })
	if p := sim.Puts(); len(p) != 1 || fmt.Sprint(p[0].Body) != "map[on:map[on:true]]" {
		t.Errorf("plug got %v", p)
	}
	sim.Change("spot-zigbee", map[string]any{"status": "connectivity_issue"})
	wait(t, "loss", func() bool { return !lamp(t, b, "la2").Reachable && lamp(t, b, "gl2").Reachable })
}

// However it is dimmed, the level that IHCore works out is the one the lamp really has.
func TestDim(t *testing.T) {
	t.Parallel()
	sim := huetest.New()
	b, _ := start(t, sim, quick)
	near := func(what string, want float64) {
		t.Helper()
		_, real := sim.Light("la1")
		l := lamp(t, b, "la1")
		if math.Abs(real-float64(l.Level)) > 2 || math.Abs(real-want) > 12 {
			t.Errorf("%s: the lamp is at %.0f, known %d, expected about %.0f", what, real, l.Level, want)
		}
	}
	hold := func(up bool, d time.Duration) {
		_ = b.Dim("la1", up)
		time.Sleep(d)
		b.StopDim("la1")
		time.Sleep(130 * time.Millisecond) // the last bit takes 100 ms
	}
	hold(true, 300*time.Millisecond) // from off
	near("up from off", 30)
	hold(true, 300*time.Millisecond)
	near("further up", 60)
	hold(false, 300*time.Millisecond)
	near("down", 30)
	time.Sleep(200 * time.Millisecond) // now the bridge's word counts again
	near("later", 30)
	hold(false, 700*time.Millisecond)
	if on, n := sim.Light("la1"); !on || n > 1.5 {
		t.Errorf("at the lowest level: on=%v %.1f", on, n)
	}
	_ = b.Dim("la1", true) // and nobody stops it
	wait(t, "end", func() bool { _, n := sim.Light("la1"); return n == 100 && lamp(t, b, "la1").Level == 100 })
	_ = b.Set("la1", Command{On: Off})
	wait(t, "off", func() bool { on, _ := sim.Light("la1"); return !on })
	sim.Puts()
	hold(false, 50*time.Millisecond)
	if p := sim.Puts(); len(p) != 0 {
		t.Errorf("a lamp that is off was dimmed down: %v", p)
	}
}

// Many commands at once: the newest arrives, and not all of the others.
func TestNewestCommand(t *testing.T) {
	t.Parallel()
	sim := huetest.New()
	b, _ := start(t, sim, func(x *Times) { quick(x); x.Gap = 50 * time.Millisecond })
	for i := 1; i <= 100; i++ {
		_ = b.Set("la1", Command{Level: float64(i)})
		time.Sleep(2 * time.Millisecond)
	}
	wait(t, "last level", func() bool { on, n := sim.Light("la1"); return on && n == 100 })
	if n := len(sim.Puts()); n > 12 {
		t.Errorf("%d commands", n)
	}
	// on and off in a hurry
	for i := range 21 {
		_ = b.Set("la2", Command{On: []*bool{Off, Lit}[i%2]})
	}
	time.Sleep(200 * time.Millisecond)
	if on, _ := sim.Light("la2"); on || lamp(t, b, "la2").On {
		t.Error("the last command was off")
	}
}

func TestCommandWhileAway(t *testing.T) {
	t.Parallel()
	sim := huetest.New()
	b, _ := start(t, sim, func(x *Times) { quick(x); x.Keep = 400 * time.Millisecond })
	// a busy bridge gets it later
	sim.Do(func() { sim.Busy = 2 })
	_ = b.Set("la1", Command{On: Lit, Level: 70})
	wait(t, "light", func() bool { on, n := sim.Light("la1"); return on && n == 70 })
	// a short break does no harm
	sim.Do(func() { sim.NoKey = true })
	sim.Drop()
	wait(t, "loss", func() bool { return !b.isUp() })
	_ = b.Set("la1", Command{On: Off})
	sim.Do(func() { sim.NoKey = false })
	wait(t, "off", func() bool { on, _ := sim.Light("la1"); return !on })
	// after a long one nothing is switched any more
	sim.Do(func() { sim.NoKey = true })
	sim.Drop()
	wait(t, "loss", func() bool { return !b.isUp() })
	_ = b.Set("la1", Command{On: Lit})
	time.Sleep(600 * time.Millisecond)
	sim.Puts()
	sim.Do(func() { sim.NoKey = false })
	wait(t, "return", b.isUp)
	time.Sleep(100 * time.Millisecond)
	if on, _ := sim.Light("la1"); on || lamp(t, b, "la1").On || len(sim.Puts()) != 0 {
		t.Error("switched just because the connection came back")
	}
}

func TestColor(t *testing.T) {
	for _, c := range []string{"#ff0000", "#00ff00", "#0000ff", "#ffffff", "#ffa040"} {
		x, y := xyOf(c)
		got := hexOf(x, y)
		for i := 1; i < 7; i += 2 {
			var a, b int
			fmt.Sscanf(c[i:i+2], "%x", &a)
			fmt.Sscanf(got[i:i+2], "%x", &b)
			if a-b > 6 || b-a > 6 {
				t.Errorf("%s became %s (x %.4f y %.4f)", c, got, x, y)
				break
			}
		}
	}
	for _, c := range []string{"", "red", "#12345", "#12345g", "1234567", "#+12345"} {
		if ValidColor(c) {
			t.Errorf("%q is taken as a colour", c)
		}
	}
	if x, y := xyOf("#000000"); x != 0.3127 || y != 0.329 || !strings.HasPrefix(hexOf(x, y), "#f") {
		t.Error("black")
	}
}
