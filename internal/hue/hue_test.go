package hue

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"ihc-fw/internal/hue/huetest"
)

func pair(t *testing.T, sim *huetest.Bridge) Access {
	t.Helper()
	sim.Do(func() { sim.Pressed = true })
	a, err := Pair(context.Background(), sim.Host())
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// follower writes down how one point goes.
type follower struct {
	b  *Bridge
	mu sync.Mutex
	at map[string]string
}

// start connects with short times. log(id) is the history of a point, "+" on and "-" off.
func start(t *testing.T, sim *huetest.Bridge, change func(*Times)) (*Bridge, func(id string) string) {
	t.Helper()
	b := New(pair(t, sim))
	b.T = Times{Grace: 400 * time.Millisecond, Read: time.Hour, Press: 20 * time.Millisecond, Hold: 300 * time.Millisecond,
		Turned: 50 * time.Millisecond, Retry: []time.Duration{20 * time.Millisecond}}
	if change != nil {
		change(&b.T)
	}
	f := &follower{b: b, at: map[string]string{}}
	b.Changed = func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		b.mu.Lock()
		defer b.mu.Unlock()
		for id, p := range b.known {
			s := map[bool]string{true: "+", false: "-"}[p.On]
			if !strings.HasSuffix(f.at[id], s) && (p.On || f.at[id] != "") {
				f.at[id] += s
			}
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { b.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done; sim.Close() })
	wait(t, "connection", func() bool { return b.isUp() && sim.Streams() == 1 })
	return b, func(id string) string {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.at[id]
	}
}

func wait(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !ok(); time.Sleep(2 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("no %s", what)
		}
	}
}

func on(b *Bridge, id string) bool { p, _ := b.Point(id); return p.On }

func TestPair(t *testing.T) {
	sim := huetest.New()
	defer sim.Close()
	ctx := context.Background()
	if _, err := Pair(ctx, sim.Host()); !errors.Is(err, ErrButton) {
		t.Fatalf("without the button: %v", err)
	}
	a := pair(t, sim)
	if a.Key != huetest.Key || a.ID != sim.ID || a.Name != "Test bridge" || len(a.Cert) != 64 {
		t.Errorf("got %+v", a)
	}
	a.Cert = strings.Repeat("0", 64) // another device at the address
	if _, err := a.read(ctx, a.client(nil)); !errors.Is(err, ErrOther) {
		t.Errorf("another certificate: %v", err)
	}
	if _, err := Pair(ctx, "127.0.0.1:1"); !errors.Is(err, ErrNone) {
		t.Errorf("nobody there: %v", err)
	}
	for in, want := range map[string]string{" https://10.0.0.5/ ": "10.0.0.5", "hue.local:443": "hue.local:443", "a/b": "", "": "", "x@y": "", "a:b": ""} {
		if got, err := CleanHost(in); got != want || (err == nil) != (want != "") {
			t.Errorf("CleanHost(%q) = %q, %v", in, got, err)
		}
	}
}

func TestDevices(t *testing.T) {
	sim := huetest.New()
	b, _ := start(t, sim, nil)
	var got []string
	for _, d := range b.State().Devices {
		s := fmt.Sprintf("%s/%s %d%% low=%v:", d.Room, d.Name, d.Battery, d.Low)
		for _, p := range d.Points {
			s += fmt.Sprintf(" %s%d=%d", p.Kind, p.Number, p.Value)
			if !p.Valid || p.On {
				t.Errorf("%s is %+v", p.ID, p)
			}
		}
		got = append(got, s)
	}
	want := []string{"/Camera -1% low=false: motion0=0", "/Dial 60% low=false: button1=0 turn1=0 turn2=0", "/Doorbell -1% low=false: button0=0",
		"Hall/Front door 100% low=false: contact0=0 tamper0=0", "Hall/Hall sensor 80% low=false: light0=10 motion0=0 temperature0=2050",
		"Hall/Hall switch 15% low=true: button1=0 button2=0 button3=0 button4=0", "Hall/Stairs -1% low=false: motion0=0"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if p, known := b.Point("nothing"); !known || p.Valid {
		t.Error("a sensor that does not exist counts")
	}
}

func TestMotion(t *testing.T) {
	sim := huetest.New()
	b, log := start(t, sim, func(x *Times) { x.Read = 30 * time.Millisecond })
	for _, id := range []string{"m1", "cm1", "am1"} {
		sim.Move(id, true)
		wait(t, "motion", func() bool { return on(b, id) })
	}
	// It stays on however old the message is, and reading it again changes nothing.
	time.Sleep(2 * b.T.Grace)
	if !on(b, "m1") || log("m1") != "+" {
		t.Errorf("motion ended by itself: %s", log("m1"))
	}
	since, _ := b.Point("m1")
	sim.Move("m1", false)
	wait(t, "end", func() bool { return log("m1") == "+-" })
	if p, _ := b.Point("m1"); !p.Since.After(since.Since) {
		t.Errorf("since %v and %v", since.Since, p.Since)
	}
	if n := b.State().News["m1"]; len(n) != 2 || !n[0].On || n[1].On {
		t.Errorf("news: %v", n)
	}
	sim.Door("c1", true)
	wait(t, "open door", func() bool { return on(b, "c1") })
	sim.Change("x1", map[string]any{"tamper_reports": []any{map[string]any{"changed": "2026-01-01T00:00:00Z", "source": "battery_door", "state": "tampered"}}})
	wait(t, "tampering", func() bool { return on(b, "x1") })
	sim.Change("m1", map[string]any{"enabled": false})
	wait(t, "switching off", func() bool { p, _ := b.Point("m1"); return !p.Valid })
}

func TestOldMessage(t *testing.T) {
	sim := huetest.New()
	b, log := start(t, sim, nil)
	sim.Move("m1", true)
	wait(t, "motion", func() bool { return on(b, "m1") })
	sim.Tell("update", map[string]any{"id": "m1", "type": "motion", "motion": map[string]any{"motion": false,
		"motion_report": map[string]any{"changed": "2020-01-01T00:00:00Z", "motion": false}}})
	sim.Door("c1", true)
	wait(t, "door", func() bool { return on(b, "c1") })
	if log("m1") != "+" {
		t.Errorf("an old message counted: %s", log("m1"))
	}
}

func TestButtons(t *testing.T) {
	sim := huetest.New()
	_, log := start(t, sim, nil)
	is := func(what, id, want string) {
		t.Helper()
		wait(t, what+", have "+log(id), func() bool { return log(id) == want })
		time.Sleep(60 * time.Millisecond)
		if log(id) != want {
			t.Fatalf("%s: %s, want %s", what, log(id), want)
		}
	}
	sim.Press("b1", "initial_press")
	sim.Press("b1", "short_release")
	is("short press", "b1", "+-")
	sim.Press("b1", "initial_press")
	for range 5 { // longer than Hold altogether
		time.Sleep(100 * time.Millisecond)
		sim.Press("b1", "repeat")
	}
	is("held", "b1", "+-+")
	sim.Press("b1", "long_release")
	is("released", "b1", "+-+-")
	sim.Press("b2", "short_release")
	is("only the end is told", "b2", "+-")
	sim.Press("b3", "initial_press")
	is("pressed", "b3", "+")
	is("the release got lost", "b3", "+-")
	sim.Press("bb1", "initial_press")
	is("doorbell", "bb1", "+")
	sim.Drop()
	is("the bridge is gone while a button is held", "bb1", "+-")
}

func TestKnob(t *testing.T) {
	sim := huetest.New()
	_, log := start(t, sim, nil)
	for range 6 {
		sim.Turn("r1", true, 20)
		time.Sleep(20 * time.Millisecond)
	}
	wait(t, "turning", func() bool { return log("r1/up") == "+" })
	sim.Turn("r1", false, 20)
	wait(t, "turning back", func() bool { return log("r1/up") == "+-" && log("r1/down") == "+" })
	wait(t, "end", func() bool { return log("r1/down") == "+-" })
}

func TestLost(t *testing.T) {
	sim := huetest.New()
	b, log := start(t, sim, func(x *Times) { x.Retry = []time.Duration{100 * time.Millisecond} })
	sim.Move("m1", true)
	wait(t, "motion", func() bool { return on(b, "m1") })
	sim.Press("b1", "initial_press")
	sim.Press("b1", "short_release")
	wait(t, "press", func() bool { return log("b1") == "+-" })

	// for a moment: nothing happens, and the old press does not count again
	sim.Drop()
	wait(t, "loss", func() bool { return !b.isUp() })
	wait(t, "return", b.isUp)
	if log("m1") != "+" || log("b1") != "+-" {
		t.Errorf("after a moment: %s %s", log("m1"), log("b1"))
	}
	// what happened meanwhile is noticed
	sim.Do(func() { sim.Deaf = true })
	sim.Drop()
	sim.Move("m1", false)
	sim.Move("cm1", true)
	wait(t, "news", func() bool { return log("m1") == "+-" && on(b, "cm1") })
	sim.Do(func() { sim.Deaf = false })

	// for long: no light stays on for ever
	sim.Do(func() { sim.NoKey = true })
	at := time.Now()
	sim.Drop()
	wait(t, "end of motion", func() bool { return !on(b, "cm1") })
	if d := time.Since(at); d < b.T.Grace {
		t.Errorf("motion ended after %v", d)
	}
	if s := b.State(); s.Up || !errors.Is(s.Err, ErrKey) {
		t.Errorf("state: %v %v", s.Up, s.Err)
	}
	sim.Do(func() { sim.NoKey = false })
	wait(t, "motion again", func() bool { return on(b, "cm1") })
	// answers that say "later"
	sim.Do(func() { sim.Busy = 3 })
	sim.Drop()
	wait(t, "loss", func() bool { return !b.isUp() })
	wait(t, "return", b.isUp)
	if sim.Do(func() {}); sim.Most > 3 {
		t.Errorf("%d requests at the same time", sim.Most)
	}
}

func TestSensorAway(t *testing.T) {
	sim := huetest.New()
	b, _ := start(t, sim, nil)
	sim.Move("m1", true)
	wait(t, "motion", func() bool { return on(b, "m1") })
	at := time.Now()
	sim.Change("hall-sensor-zigbee", map[string]any{"status": "connectivity_issue"})
	wait(t, "end", func() bool { return !on(b, "m1") })
	if time.Since(at) < b.T.Grace {
		t.Error("too early")
	}
	sim.Change("hall-sensor-zigbee", map[string]any{"status": "connected"})
	wait(t, "motion again", func() bool { return on(b, "m1") })
	sim.Remove("hall-sensor")
	wait(t, "removal", func() bool { p, known := b.Point("m1"); return known && !p.On && !p.Valid })
}

// As on a bridge that has taken over the devices of an older one: those that it has not
// heard yet are there, with their last state.
func TestNotHeardYet(t *testing.T) {
	sim := huetest.New()
	sim.Move("m1", true)
	sim.Set("hall-sensor-zigbee", map[string]any{"status": "pending_discovery"})
	b, _ := start(t, sim, nil)
	wait(t, "end", func() bool { p, known := b.Point("m1"); return known && !p.On && !p.Valid })
	for _, d := range b.State().Devices {
		if d.Reachable != (d.ID != "hall-sensor") {
			t.Errorf("%s reachable: %v", d.ID, d.Reachable)
		}
	}
}

// A press can come before the bridge knows that the switch is back.
func TestPressWhileAway(t *testing.T) {
	sim := huetest.New()
	b, _ := start(t, sim, nil)
	sim.Change("dimmer-zigbee", map[string]any{"status": "connectivity_issue"})
	wait(t, "loss", func() bool { p, _ := b.Point("b1"); return !p.Valid })
	sim.Press("b1", "initial_press")
	wait(t, "press", func() bool { return on(b, "b1") })
	sim.Press("b1", "short_release")
	wait(t, "release", func() bool { return !on(b, "b1") })
}

// A stream that is open but silent is noticed by reading.
func TestSilentStream(t *testing.T) {
	sim := huetest.New()
	b, _ := start(t, sim, func(x *Times) { x.Read = 40 * time.Millisecond })
	sim.Do(func() { sim.Deaf = true })
	for i := range 8 {
		was := on(b, "m1")
		sim.Move("m1", !was)
		wait(t, fmt.Sprint("change ", i), func() bool { return on(b, "m1") != was })
	}
	sim.Do(func() { sim.Deaf = false })
	wait(t, "connection", func() bool { return b.isUp() && sim.Streams() == 1 })
}

func TestNeverThere(t *testing.T) {
	sim := huetest.New()
	a := pair(t, sim)
	sim.Close()
	b := New(a)
	b.T.Grace, b.T.Retry = 100*time.Millisecond, []time.Duration{10 * time.Millisecond}
	told := make(chan bool, 100)
	b.Changed = func() {
		if _, known := b.Point("m1"); known {
			told <- true
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go b.Run(ctx)
	if _, known := b.Point("m1"); known {
		t.Error("known at once")
	}
	select {
	case <-told:
	case <-time.After(5 * time.Second):
		t.Error("nobody is told that the bridge is not there")
	}
}
