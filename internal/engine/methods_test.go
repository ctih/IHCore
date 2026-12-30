package engine

import (
	"testing"
	"time"

	"ihc-fw/internal/project"
)

// Every event, condition and action that a program can have must do something: the editor
// offers them, and the check of a project lets them pass.
func TestEveryMethod(t *testing.T) {
	// three values of each type, the first the lowest
	values := map[string][3]Value{
		"resource_timer": {0, 60000, 120000}, "resource_timertime": {0, 60000, 120000},
		"resource_time": {3600, 43200, 80000}, "resource_date": {101, 617, 1224}, "resource_weekday": {0, 2, 6},
	}
	noon := time.Date(2026, 6, 17, 12, 0, 0, 0, time.UTC) // a Wednesday
	for _, tag := range []string{
		"resource_input", "resource_output", "resource_flag", "resource_counter", "resource_integer", "resource_light_level",
		"resource_light", "resource_temperature", "resource_humidity_level", "resource_enum", "resource_timer", "resource_timertime",
		"resource_scene", "resource_time", "resource_date", "resource_weekday",
	} {
		v, ok := values[tag]
		if !ok {
			v = [3]Value{0, 20, 50}
		}
		if k := kindFor(tag); k == Boolean || k == Flag {
			v = [3]Value{Off, On, On}
		}
		// try sets up a resource with a value and something to compare it with.
		try := func(a, b Value) (*Engine, *Resource, *Resource) {
			e := New()
			r, op := e.NewResource(1, kindFor(tag), a), e.NewResource(2, kindFor(tag), b)
			e.SetWallClock(noon)
			return e, r, op
		}
		pairs := [][2]Value{{v[0], v[1]}, {v[1], v[0]}, {v[1], v[1]}, {v[1], v[2]}, {v[2], v[1]}, {v[0], v[0]}}
		for _, m := range project.Methods("condition", tag) {
			yes, no := 0, 0
			for _, p := range pairs {
				for _, count := range []int{0, 210, 200} { // a timer that stands still, counts down or up
					if count != 0 && kindFor(tag) != Timer {
						continue
					}
					e, r, op := try(p[0], p[1])
					if count != 0 {
						r.performAction(e, count, nil)
					}
					if !m.Operand {
						op = nil
					}
					if r.evaluateTest(m.Num, op) {
						yes++
					} else {
						no++
					}
				}
			}
			if yes == 0 || no == 0 {
				t.Errorf("%s, condition %d: %d times true, %d times false", tag, m.Num, yes, no)
			}
		}
		for _, m := range project.Methods("action", tag) {
			changed := false
			for _, p := range pairs {
				e, r, op := try(p[0], p[1])
				r.init = v[2]
				if !m.Operand {
					op = nil
				}
				count := r.tCounting
				if m.Num == 220 {
					r.performAction(e, 200, nil)
					count = r.tCounting
				}
				r.performAction(e, m.Num, op)
				changed = changed || r.value != p[0] || r.tCounting != count
			}
			if !changed {
				t.Errorf("%s, action %d does nothing", tag, m.Num)
			}
		}
		for _, m := range project.Methods("event", tag) {
			fired := 0
			for _, p := range pairs {
				e, r, op := try(p[0], p[1])
				if !m.Operand {
					op = nil
				}
				r.AddEvent(Event{Method: m.Num, Operand: op, Action: count(&fired)})
				if kindFor(tag) == Timer {
					r.performAction(e, 210, nil)
					e.Advance(3 * time.Minute)
				}
				e.Request(1, p[1])
				e.Request(1, p[0])
				e.Advance(25 * time.Hour)
				if isSchedulerTrigger(r.Kind, m.Num) {
					e.SetWallClock(noon.AddDate(0, 0, -1))
					e.Advance(366 * 24 * time.Hour)
				}
			}
			if fired == 0 {
				t.Errorf("%s, event %d never comes", tag, m.Num)
			}
		}
	}
	if project.Methods("event", "resource_scene") != nil || project.Methods("action", "dataline_output") != nil {
		t.Error("methods for what has none")
	}
}

type counting struct{ n *int }

func count(n *int) Action            { return counting{n} }
func (c counting) Execute(e *Engine) { *c.n++ }
