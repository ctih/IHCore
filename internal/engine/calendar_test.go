package engine

import (
	"testing"
	"time"
)

// hms encodes an hour:minute:second as seconds of day (Time resource value).
func hms(h, m, s int) Value { return Value(h*3600 + m*60 + s) }

// TestTimeScheduleFires checks the time scheduler: a Time resource configured
// for 07:00 with an "equals system time" event turns a lamp on exactly when the
// wall clock crosses 07:00, and again the next day.
func TestTimeScheduleFires(t *testing.T) {
	e := New()
	clock := e.NewResource(1, Time, hms(7, 0, 0)) // fire at 07:00
	lamp := e.NewResource(2, Boolean, Off)
	clock.AddEvent(Event{Method: 10, Action: SimpleAction{Target: lamp, Method: 10}}) // on fire -> lamp ON

	// Start at 06:30; lamp off.
	e.SetWallClock(time.Date(2026, 1, 5, 6, 30, 0, 0, time.UTC))
	e.Advance(20 * time.Minute) // to 06:50
	if lamp.Value() != Off {
		t.Fatalf("06:50: lamp=%d (want off)", lamp.Value())
	}
	// Cross 07:00.
	e.Advance(20 * time.Minute) // to 07:10
	if lamp.Value() != On {
		t.Fatalf("07:10: lamp=%d (want on, scheduler fired)", lamp.Value())
	}

	// Reset lamp, jump ~a day: it should fire again at the next 07:00.
	lamp.value, lamp.prev = Off, Off
	e.Advance(24 * time.Hour)
	if lamp.Value() != On {
		t.Fatalf("next day: lamp=%d (want on again)", lamp.Value())
	}
}

// TestTimeConditionVsSystem checks a time-of-day gate: a motion sensor turns on
// a lamp only when the system time is at/after a "dark" threshold (18:00).
func TestTimeConditionVsSystem(t *testing.T) {
	e := New()
	sensor := e.NewResource(1, Boolean, Off)
	dark := e.NewResource(2, Time, hms(18, 0, 0))
	lamp := e.NewResource(3, Boolean, Off)

	sensor.AddEvent(Event{Method: 10, Action: ConditionalAction{
		Cond: SimpleCondition{Resource: dark, Method: 65}, // system time >= value (18:00)
		True: SimpleAction{Target: lamp, Method: 10},
	}})

	// Daytime: motion does nothing.
	e.SetWallClock(time.Date(2026, 6, 1, 14, 0, 0, 0, time.UTC))
	e.Request(sensor.ID, On)
	e.Request(sensor.ID, Off)
	if lamp.Value() != Off {
		t.Fatalf("14:00: lamp=%d (want off, daytime)", lamp.Value())
	}

	// Evening: motion turns the lamp on.
	e.SetWallClock(time.Date(2026, 6, 1, 19, 0, 0, 0, time.UTC))
	e.Request(sensor.ID, On)
	if lamp.Value() != On {
		t.Fatalf("19:00: lamp=%d (want on, after dark)", lamp.Value())
	}
}

// TestWeekdaySchedule checks a weekday-gated time schedule: a 06:30 wake trigger
// only turns the heating on when today is a weekday the condition allows. Here
// the time schedule fires every day but is gated to Monday–Friday (weekday <=
// Friday, number 4).
func TestWeekdayGate(t *testing.T) {
	e := New()
	wake := e.NewResource(1, Time, hms(6, 30, 0))
	friday := e.NewResource(2, Weekday, Value(4)) // operand constant = Friday (number 4)
	heat := e.NewResource(3, Boolean, Off)

	// On the 06:30 fire: if today's weekday <= Friday (Mon–Fri), heat ON.
	wake.AddEvent(Event{Method: 10, Action: ConditionalAction{
		Cond: SimpleCondition{Resource: friday, Method: 75}, // system weekday <= value(Fri)
		True: SimpleAction{Target: heat, Method: 10},
	}})

	// 2026-01-05 is a Monday. Start just before 06:30.
	e.SetWallClock(time.Date(2026, 1, 5, 6, 0, 0, 0, time.UTC)) // Monday
	e.Advance(1 * time.Hour)
	if heat.Value() != On {
		t.Fatalf("Monday 06:30: heat=%d (want on, weekday)", heat.Value())
	}

	// Jump to Saturday 06:00, reset, advance past 06:30: weekday 5 (Sat) > Fri → gate blocks.
	heat.value, heat.prev = Off, Off
	e.SetWallClock(time.Date(2026, 1, 10, 6, 0, 0, 0, time.UTC)) // Saturday
	e.Advance(1 * time.Hour)
	if heat.Value() != Off {
		t.Fatalf("Saturday 06:30: heat=%d (want off, weekend)", heat.Value())
	}
}

// TestDateCondition checks an annual date comparison: a flag is set when the
// system date is on/after a seasonal start date (month/day), ignoring the year.
func TestDateCondition(t *testing.T) {
	e := New()
	trigger := e.NewResource(1, Boolean, Off)
	seasonStart := e.NewResource(2, Date, Value(10*100+1)) // Oct 1 (month*100+day)
	flag := e.NewResource(3, Boolean, Off)

	trigger.AddEvent(Event{Method: 10, Action: ConditionalAction{
		Cond: SimpleCondition{Resource: seasonStart, Method: 65}, // system date >= value
		True: SimpleAction{Target: flag, Method: 10},
	}})

	// September: before the season.
	e.SetWallClock(time.Date(2026, 9, 15, 12, 0, 0, 0, time.UTC))
	e.Request(trigger.ID, On)
	e.Request(trigger.ID, Off)
	if flag.Value() != Off {
		t.Fatalf("Sep 15: flag=%d (want off, before Oct 1)", flag.Value())
	}

	// November: in season.
	e.SetWallClock(time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC))
	e.Request(trigger.ID, On)
	if flag.Value() != On {
		t.Fatalf("Nov 2: flag=%d (want on, after Oct 1)", flag.Value())
	}
}
