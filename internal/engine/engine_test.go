package engine

import "testing"

// TestToggle models the common "Kip tænd sluk" function block: a push button
// linked to a function-block input "Kip"; on each ON edge of Kip the block
// toggles its output "Udgang", which is linked to a physical lamp. A real push
// is an ON edge then an OFF edge (press + release); only the ON edge toggles.
func TestToggle(t *testing.T) {
	e := New()
	button := e.NewResource(1, Boolean, Off)
	kip := e.NewResource(2, Boolean, Off)
	out := e.NewResource(3, Boolean, Off)
	lamp := e.NewResource(4, Boolean, Off)

	e.Link(button.ID, kip.ID) // button -> Kip
	e.Link(out.ID, lamp.ID)   // Udgang -> physical lamp

	// On Kip -> ON, toggle the output.
	kip.AddEvent(Event{Method: 10, Action: SimpleAction{Target: out, Method: 35}})

	var lampOn bool
	var lampChanges int
	lamp.OnChange(func(r *Resource) { lampOn = r.Value() == On; lampChanges++ })

	press := func() { e.Request(button.ID, On); e.Request(button.ID, Off) }

	press()
	if out.Value() != On || lamp.Value() != On || !lampOn {
		t.Fatalf("after press 1: out=%d lamp=%d lampOn=%v (want on)", out.Value(), lamp.Value(), lampOn)
	}
	press()
	if out.Value() != Off || lamp.Value() != Off || lampOn {
		t.Fatalf("after press 2: out=%d lamp=%d lampOn=%v (want off)", out.Value(), lamp.Value(), lampOn)
	}
	press()
	if out.Value() != On || lamp.Value() != On {
		t.Fatalf("after press 3: out=%d lamp=%d (want on)", out.Value(), lamp.Value())
	}
	if lampChanges != 3 {
		t.Fatalf("lamp should have changed exactly 3 times, got %d", lampChanges)
	}
}

// TestLinkCycle ensures the link-token wave protection terminates on a cyclic
// link graph instead of looping forever.
func TestLinkCycle(t *testing.T) {
	e := New()
	a := e.NewResource(10, Boolean, Off)
	b := e.NewResource(11, Boolean, Off)
	e.Link(a.ID, b.ID)
	e.Link(b.ID, a.ID) // cycle

	done := make(chan struct{})
	go func() { e.Request(a.ID, On); close(done) }()
	<-done // if propagation looped forever, the test would hang (and time out)

	if a.Value() != On || b.Value() != On {
		t.Fatalf("cycle: a=%d b=%d (want both on)", a.Value(), b.Value())
	}
}

// TestConditionalAction exercises SimpleCondition + ConditionalAction: a motion
// sensor turns on a lamp only while an "enable" flag is ON.
func TestConditionalAction(t *testing.T) {
	e := New()
	sensor := e.NewResource(20, Boolean, Off)
	enable := e.NewResource(21, Flag, Off)
	lamp := e.NewResource(22, Boolean, Off)

	sensor.AddEvent(Event{
		Method: 10, // on sensor -> ON
		Action: ConditionalAction{
			Cond: SimpleCondition{Resource: enable, Method: 10}, // enable isON
			True: SimpleAction{Target: lamp, Method: 10},        // lamp ON
		},
	})

	// Disabled: motion does nothing.
	e.Request(sensor.ID, On)
	if lamp.Value() != Off {
		t.Fatalf("disabled: lamp=%d (want off)", lamp.Value())
	}
	e.Request(sensor.ID, Off)

	// Enabled: motion turns the lamp on.
	e.Request(enable.ID, On)
	e.Request(sensor.ID, On)
	if lamp.Value() != On {
		t.Fatalf("enabled: lamp=%d (want on)", lamp.Value())
	}
}
