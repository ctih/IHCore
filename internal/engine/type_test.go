package engine

import (
	"testing"
	"time"
)

// TestStaircaseTimer models the classic "trappeautomat": a push button turns a
// light ON and starts a countdown timer; when the timer reaches zero the light
// turns OFF. Verifies the timer counts in simulated time and the reaches-zero
// event fires.
func TestStaircaseTimer(t *testing.T) {
	e := New()
	button := e.NewResource(1, Boolean, Off)
	lamp := e.NewResource(2, Boolean, Off)
	timer := e.NewResource(3, Timer, Value(2000)) // 2 s initial duration

	// Button ON edge: lamp ON + start countdown from the initial value.
	button.AddEvent(Event{Method: 10, Action: MultiAction{Actions: []Action{
		SimpleAction{Target: lamp, Method: 10},   // lamp ON
		SimpleAction{Target: timer, Method: 190}, // countdown from initial
	}}})
	// Timer reaches zero: lamp OFF.
	timer.AddEvent(Event{Method: 10, Action: SimpleAction{Target: lamp, Method: 20}})

	e.Request(button.ID, On)
	e.Request(button.ID, Off)
	if lamp.Value() != On {
		t.Fatalf("after press: lamp=%d (want on)", lamp.Value())
	}
	if !timer.timerTest(210, nil) {
		t.Fatal("timer should be counting down after press")
	}

	// Halfway: still on.
	e.Advance(1 * time.Second)
	if lamp.Value() != On {
		t.Fatalf("at 1s: lamp=%d (want still on)", lamp.Value())
	}
	if timer.Value() != 1000 {
		t.Fatalf("at 1s: timer=%d ms (want 1000)", timer.Value())
	}

	// Past expiry: timer hits zero, lamp off, timer no longer counting.
	e.Advance(1 * time.Second)
	if lamp.Value() != Off {
		t.Fatalf("at 2s: lamp=%d (want off)", lamp.Value())
	}
	if timer.Value() != 0 || !timer.timerTest(220, nil) {
		t.Fatalf("at 2s: timer=%d counting? (want 0 and not counting)", timer.Value())
	}
}

// TestPulseTimerCountup checks countup and a >= comparison condition: a timer
// counts up and a condition fires once it passes a threshold operand.
func TestTimerCountupThreshold(t *testing.T) {
	e := New()
	start := e.NewResource(1, Boolean, Off)
	timer := e.NewResource(2, Timer, Value(0))
	threshold := e.NewResource(3, Timer, Value(500)) // operand constant = 500 ms
	flag := e.NewResource(4, Flag, Off)

	start.AddEvent(Event{Method: 10, Action: SimpleAction{Target: timer, Method: 200}}) // countup
	// Each timer touch: if value >= threshold, set flag ON.
	timer.AddEvent(Event{Method: 155, Action: ConditionalAction{
		Cond: SimpleCondition{Resource: timer, Method: 70, Operand: threshold}, // >=
		True: SimpleAction{Target: flag, Method: 10},
	}})

	e.Request(start.ID, On)
	e.Advance(300 * time.Millisecond)
	if flag.Value() != Off {
		t.Fatalf("at 300ms: flag=%d (want off, below threshold)", flag.Value())
	}
	e.Advance(300 * time.Millisecond) // now 600ms >= 500
	if flag.Value() != On {
		t.Fatalf("at 600ms: flag=%d (want on, crossed threshold)", flag.Value())
	}
}

// TestEnumSwitch exercises the enum method table: a selector enum drives a
// behaviour chosen by its value. Two constant enum operands represent modes;
// setting the selector to "mode B" (via assign-operand) fires a switches-to
// event that turns a lamp on; switching back off fires equals/differs tests.
func TestEnumSwitch(t *testing.T) {
	e := New()
	trigger := e.NewResource(1, Boolean, Off)
	selector := e.NewResource(2, Enum, Value(100)) // starts at mode A (id 100)
	modeA := e.NewResource(3, Enum, Value(100))    // constant operand
	modeB := e.NewResource(4, Enum, Value(200))    // constant operand
	lamp := e.NewResource(5, Boolean, Off)

	// Pressing trigger sets selector := modeB.
	trigger.AddEvent(Event{Method: 10, Action: SimpleAction{Target: selector, Method: 30, Operand: modeB}})
	// When selector switches TO modeB, lamp ON.
	selector.AddEvent(Event{Method: 30, Operand: modeB, Action: SimpleAction{Target: lamp, Method: 10}})

	// equality tests before switching
	if !selector.evaluateTest(30, modeA) || selector.evaluateTest(30, modeB) {
		t.Fatal("selector should equal modeA, not modeB, initially")
	}

	e.Request(trigger.ID, On)
	if selector.Value() != 200 {
		t.Fatalf("selector=%d (want 200 = modeB)", selector.Value())
	}
	if lamp.Value() != On {
		t.Fatalf("lamp=%d (want on after switch to modeB)", lamp.Value())
	}
	if !selector.evaluateTest(40, modeA) || !selector.evaluateTest(30, modeB) {
		t.Fatal("after switch selector should differ from modeA and equal modeB")
	}
}

// TestSceneRecall checks the scene action table: a button triggers a scene
// recall, which propagates the RECALL command to a linked driver listener.
func TestSceneRecall(t *testing.T) {
	e := New()
	button := e.NewResource(1, Boolean, Off)
	scene := e.NewResource(2, Scene, SceneStore)

	var recalled Value
	var calls int
	scene.OnChange(func(r *Resource) { recalled = r.Value(); calls++ })

	button.AddEvent(Event{Method: 10, Action: SimpleAction{Target: scene, Method: 10}}) // recall

	e.Request(button.ID, On)
	if scene.Value() != SceneRecall || recalled != SceneRecall {
		t.Fatalf("scene=%d listener=%d (want recall=%d)", scene.Value(), recalled, SceneRecall)
	}
	if calls != 1 {
		t.Fatalf("scene driver should have been notified once, got %d", calls)
	}
}
