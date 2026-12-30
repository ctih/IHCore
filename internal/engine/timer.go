package engine

import (
	"sort"
	"time"
)

// Timer method semantics, transcribed from the decompiled TimerResource:
// a timer holds a count in milliseconds; while counting it advances (down or up)
// as simulated time passes (see Advance). The count flows through the normal
// execution path on every tick, so events (reaches-zero, reaches-operand,
// touched) and link propagation fire as the value changes — this is what makes
// staircase off-delays, pulse timers and the like work.
//
// Action codes:  190 countdown-from-initial, 210 countdown-from-current,
//                200 countup-from-current, 220 stop, 10 zero, 25 assign-initial,
//                30 assign-operand, 90 increment-by-operand, 100 decrement-by-operand.
// Event codes:   10 reaches-zero, 30 reaches-operand (crossed), 155 touched.
// Condition codes: 10 at-zero, 50 >, 60 <, 70 >=, 80 <=, 200 counting-up,
//                210 counting-down, 220 not-counting.

// timerAction applies a timer action method (mirrors performActionAndExecute).
func (r *Resource) timerAction(e *Engine, method int, operand *Resource) {
	switch method {
	case 190: // activate countdown with initial value
		r.timerStart(e, int64(r.init))
		r.tDown = true
		r.timerAssign(e, int64(r.init))
	case 210: // activate countdown from current value
		if r.value == 0 {
			return
		}
		r.timerStart(e, int64(r.value))
		r.tDown = true
	case 200: // activate countup from current value
		r.timerStart(e, int64(r.value))
		r.tDown = false
	case 25: // assign initial value
		r.timerAssign(e, int64(r.init))
	case 30: // assign operand's value
		if operand != nil {
			r.timerAssign(e, int64(operand.value))
		}
	case 10: // assign zero
		r.timerAssign(e, 0)
	case 90: // increment by operand's value
		if operand != nil {
			r.timerAssign(e, int64(r.value)+int64(operand.value))
		}
	case 100: // decrement by operand's value (floored at zero)
		if operand != nil {
			v := int64(r.value) - int64(operand.value)
			if v < 0 {
				v = 0
			}
			r.timerAssign(e, v)
		}
	case 220: // stop counting (compute the value frozen at this instant)
		wasCounting, wasDown := r.tCounting, r.tDown
		end := e.now
		r.timerStop(e)
		if !wasCounting {
			return
		}
		elapsed := end - r.tStartOff
		fin := r.tStartVal + elapsed
		if wasDown {
			fin = r.tStartVal - elapsed
		}
		r.timerAssign(e, fin)
	}
}

// timerStart begins counting from startFrom ms at the current simulated time.
func (r *Resource) timerStart(e *Engine, startFrom int64) {
	r.tCounting = true
	r.tStartOff = e.now
	r.tStartVal = startFrom
	e.timers[r.ID] = r
}

// timerStop removes the timer from the ticker queue, marking it stopped for this
// execution (so a reaches-zero event can still see it).
func (r *Resource) timerStop(e *Engine) {
	r.tStopped = true
	r.tCounting = false
	delete(e.timers, r.ID)
}

// timerAssign sets an explicit timer value (mirrors the non-tick branch of
// assignRuntimeValueAndExecute): rebaseline the count, clamp a sub-half-period
// countdown to zero, and stop when a running countdown hits zero.
func (r *Resource) timerAssign(e *Engine, millis int64) {
	r.tStopped = false
	r.tStartVal = millis
	if r.tCounting {
		r.tStartOff = e.now
	}
	if r.tCounting && r.tDown && millis < e.half {
		millis = 0
	}
	if millis <= 0 {
		millis = 0
		if r.tCounting && r.tDown {
			r.timerStop(e)
		}
	}
	r.assignAndExecute(e, Value(millis))
}

// timerTick recomputes a counting timer's value from elapsed simulated time and
// runs it through the execution path (mirrors the tick branch of
// assignRuntimeValueAndExecute).
func (r *Resource) timerTick(e *Engine) {
	r.tStopped = false
	if !r.tCounting {
		return
	}
	elapsed := e.now - r.tStartOff
	cur := r.tStartVal + elapsed
	if r.tDown {
		cur = r.tStartVal - elapsed
	}
	if r.tDown && cur < e.half {
		cur = 0
	}
	if cur <= 0 {
		cur = 0
		if r.tDown {
			r.timerStop(e)
		}
	}
	r.assignAndExecute(e, Value(cur))
}

// Counting reports whether r is a timer that is running.
func (r *Resource) Counting() bool { return r.tCounting }

// timerTest evaluates a timer condition method.
func (r *Resource) timerTest(method int, operand *Resource) bool {
	switch method {
	case 210: // is counting down
		return r.tCounting && r.tDown
	case 200: // is counting up
		return r.tCounting && !r.tDown
	case 220: // is not counting
		return !r.tCounting
	case 10: // value at zero
		return r.value == 0
	case 50: // value > operand
		return operand != nil && int64(r.value) > int64(operand.value)
	case 70: // value >= operand
		return operand != nil && int64(r.value) >= int64(operand.value)
	case 60: // value < operand
		return operand != nil && int64(r.value) < int64(operand.value)
	case 80: // value <= operand
		return operand != nil && int64(r.value) <= int64(operand.value)
	}
	return false
}

// timerEvent reports whether a timer event trigger holds.
func (r *Resource) timerEvent(method int, operand *Resource) bool {
	switch method {
	case 10: // reaches zero (counting down, now at/below zero)
		return (r.tStopped || r.tCounting) && r.tDown && int64(r.value) <= 0
	case 30: // reaches operand's value (crossed between prev and current)
		if !(r.tCounting || r.tStopped) || operand == nil {
			return false
		}
		op := int64(operand.value)
		if r.tDown {
			return int64(r.prev) >= op && op >= int64(r.value)
		}
		return int64(r.prev) <= op && op <= int64(r.value)
	case 155: // touched
		return true
	}
	return false
}

// Advance steps simulated time forward by d, moving both the monotonic uptime
// (for timers) and the wall clock (for calendar scheduling). While timers are
// counting it steps in tick periods (100 ms) so timer events fire at the right
// granularity; otherwise it jumps straight to the next scheduled calendar fire,
// so advancing hours or days is cheap. This is how time-driven logic runs in
// simulation and in the native runtime's time loop.
func (e *Engine) Advance(d time.Duration) {
	remaining := int64(d / time.Millisecond)
	for remaining > 0 {
		step := remaining
		if len(e.timers) > 0 {
			if step > e.period { // step a tick at a time while timers count
				step = e.period
			}
		} else if ns, ok := e.nextScheduleDeltaMs(); ok && ns < step {
			if ns < 1 {
				ns = 1 // guarantee forward progress
			}
			step = ns
		}
		prevDay := e.wall.YearDay()
		prevYear := e.wall.Year()
		e.now += step
		e.setWall(e.wall.Add(time.Duration(step) * time.Millisecond))
		remaining -= step

		e.tickTimers()
		e.fireDueSchedules()
		e.drain()
		if e.wall.YearDay() != prevDay || e.wall.Year() != prevYear {
			e.fireDayHooks()
		}
	}
}

// tickTimers recomputes every counting timer, in id order for determinism.
func (e *Engine) tickTimers() {
	if len(e.timers) == 0 {
		return
	}
	ids := make([]int, 0, len(e.timers))
	for id := range e.timers {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	for _, id := range ids {
		t := e.timers[id]
		if t == nil || !t.tCounting {
			continue
		}
		t.timerTick(e)
	}
}

// nextScheduleDeltaMs returns the ms until the soonest scheduled calendar fire.
func (e *Engine) nextScheduleDeltaMs() (int64, bool) {
	best := int64(-1)
	for _, r := range e.scheduler {
		delta := int64(r.nextFire.Sub(e.wall) / time.Millisecond)
		if delta < 0 {
			delta = 0
		}
		if best < 0 || delta < best {
			best = delta
		}
	}
	if best < 0 {
		return 0, false
	}
	return best, true
}

// fireDueSchedules fires every scheduled calendar resource whose fire time the
// wall clock has reached, advancing each to its next occurrence.
func (e *Engine) fireDueSchedules() {
	for _, r := range e.scheduler {
		for !e.wall.Before(r.nextFire) { // wall >= nextFire
			r.fireSchedule(e)
			next := r.computeNextFire(r.nextFire)
			if !next.After(r.nextFire) { // safety: never stall
				next = r.nextFire.Add(24 * time.Hour)
			}
			r.nextFire = next
		}
	}
}

// Now returns the engine's simulated uptime in milliseconds.
func (e *Engine) Now() int64 { return e.now }
