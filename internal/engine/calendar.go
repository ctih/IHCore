package engine

import "time"

// Calendar resources (Time, Date, Weekday), transcribed from the decompiled
// TimeResource / DateResource / WeekdayResource + SystemTimeScheduler.
//
// Value encoding (engine units):
//   Time    → seconds of day (0..86399)                 (TimeValue.getTimeInSeconds)
//   Date    → month*100 + day   (annual; year ignored)  (DateValue month/day)
//   Weekday → MONDAY=0 .. SUNDAY=6                       (WeekdayValue numbering)
//
// Two trigger paths:
//   - Conditions compare the resource value against the SYSTEM clock (methods
//     10/15/45/55/65/75) or against an OPERAND resource (30/50/60/70/80).
//   - A resource carrying its scheduler-trigger EVENT (Time 10, Date 10,
//     Weekday 5) is registered with the engine scheduler and fires when the wall
//     clock next reaches its value (SystemTimeScheduler.wakyWaky).

// ihcWeekday converts a Go time to the IHC weekday number (MONDAY=0 .. SUNDAY=6).
func ihcWeekday(t time.Time) int { return (int(t.Weekday()) + 6) % 7 }

// secondsOfDay is the wall clock's time of day in seconds.
func secondsOfDay(t time.Time) int { return t.Hour()*3600 + t.Minute()*60 + t.Second() }

// monthDayKey encodes a calendar date as month*100+day (ordering preserved
// within a year), matching how DateResource compares month/day in the current year.
func monthDayKey(t time.Time) int { return int(t.Month())*100 + t.Day() }

// isSchedulerTrigger reports whether an event method on a calendar kind is the
// one the time scheduler fires (equals-system-time/date 10, equals-weekday 5).
func isSchedulerTrigger(k Kind, method int) bool {
	switch k {
	case Time, Date:
		return method == 10
	case Weekday:
		return method == 5
	}
	return false
}

// calAction applies a Time/Date/Weekday action method.
func (r *Resource) calAction(e *Engine, method int, operand *Resource) {
	switch r.Kind {
	case Time:
		switch method {
		case 10: // assign from system time
			r.assignAndExecute(e, Value(secondsOfDay(e.wall)))
		case 30: // assign operand's value
			if operand != nil {
				r.assignAndExecute(e, operand.value)
			}
		case 90: // increment by operand (wrap within a day)
			if operand != nil {
				r.assignAndExecute(e, Value(wrapDay(int64(r.value)+int64(operand.value))))
			}
		case 100: // decrement by operand (wrap within a day)
			if operand != nil {
				r.assignAndExecute(e, Value(wrapDay(int64(r.value)-int64(operand.value))))
			}
			// 200 (set the RTC from this value) is intentionally not supported:
			// firmware logic does not move the system clock.
		}
	case Date:
		switch method {
		case 10: // assign from system date (month/day)
			r.assignAndExecute(e, Value(monthDayKey(e.wall)))
		case 30:
			if operand != nil {
				r.assignAndExecute(e, operand.value)
			}
		}
	case Weekday:
		switch method {
		case 10: // assign from system weekday
			r.assignAndExecute(e, Value(ihcWeekday(e.wall)))
		case 30:
			if operand != nil {
				r.assignAndExecute(e, operand.value)
			}
		}
	}
}

func wrapDay(sec int64) int64 {
	sec %= 86400
	if sec < 0 {
		sec += 86400
	}
	return sec
}

// calTest evaluates a Time/Date/Weekday condition method.
func (r *Resource) calTest(method int, operand *Resource) bool {
	v := int64(r.value)
	var op int64
	if operand != nil {
		op = int64(operand.value)
	}
	// System-clock comparisons depend on the kind's "now".
	var sys int64
	switch r.Kind {
	case Time:
		sys = int64(secondsOfDay(r.eng.wall))
	case Date:
		sys = int64(monthDayKey(r.eng.wall))
	case Weekday:
		sys = int64(ihcWeekday(r.eng.wall))
	}

	switch method {
	// vs system clock
	case 10: // system == value (Time/Weekday; Date uses 15)
		if r.Kind == Date {
			return false
		}
		return sys == v
	case 15: // system == value (Date)
		return r.Kind == Date && sys == v
	case 45: // system > value
		return sys > v
	case 55: // system < value
		return sys < v
	case 65: // system >= value
		return sys >= v
	case 75: // system <= value
		return sys <= v
	// vs operand
	case 30: // value == operand
		return operand != nil && v == op
	case 50: // value > operand
		return operand != nil && v > op
	case 60: // value < operand
		return operand != nil && v < op
	case 70: // value >= operand
		return operand != nil && v >= op
	case 80: // value <= operand
		return operand != nil && v <= op
	}
	return false
}

// calEvent reports a Time/Date/Weekday event trigger in the NORMAL (non-
// scheduler) path. The equals-system methods (Time/Date 10, Weekday 5) fire only
// via the scheduler (fireSchedule), so they are false here.
func (r *Resource) calEvent(method int, operand *Resource) bool {
	switch method {
	case 10, 5: // equals-system — scheduler only
		return false
	case 150: // value changed
		return r.value != r.prev
	case 155: // touched
		return true
	case 30: // switches to operand's value (Time/Date)
		return (r.Kind == Time || r.Kind == Date) && r.value != r.prev && operand != nil && r.value == operand.value
	}
	return false
}

// computeNextFire returns the next wall-clock instant strictly after ref at which
// this calendar resource's scheduled event fires.
func (r *Resource) computeNextFire(ref time.Time) time.Time {
	loc := ref.Location()
	switch r.Kind {
	case Time:
		sec := int(r.value)
		fire := time.Date(ref.Year(), ref.Month(), ref.Day(), sec/3600, (sec%3600)/60, sec%60, 0, loc)
		if !fire.After(ref) {
			fire = fire.AddDate(0, 0, 1)
		}
		return fire
	case Weekday:
		// Next midnight whose weekday matches; today counts as +7 days (its
		// midnight has passed), per calculateEventTimeForWeekday.
		d := int(r.value) - ihcWeekday(ref)
		for d <= 0 {
			d += 7
		}
		midnight := time.Date(ref.Year(), ref.Month(), ref.Day(), 0, 0, 0, 0, loc)
		return midnight.AddDate(0, 0, d)
	case Date:
		month := int(r.value) / 100
		day := int(r.value) % 100
		fire := time.Date(ref.Year(), time.Month(month), day, 0, 0, 0, 0, loc)
		if !fire.After(ref) {
			fire = fire.AddDate(1, 0, 0)
		}
		return fire
	}
	return ref
}

// fireSchedule runs this calendar resource's scheduler-triggered events (only
// those whose method is the kind's trigger), mirroring wakyWaky(): the value is
// not reassigned and other event methods do not fire.
func (r *Resource) fireSchedule(e *Engine) {
	for i := range r.events {
		if ev := &r.events[i]; isSchedulerTrigger(r.Kind, ev.Method) {
			ev.run(e)
		}
	}
}
