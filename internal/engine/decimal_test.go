package engine

import "testing"

func TestDecimal(t *testing.T) {
	e := New()
	temp, wanted := e.NewResource(1, Decimal, 2050), e.NewResource(2, Decimal, 2100)
	two, lamp := e.NewResource(3, Integer, 2), e.NewResource(4, Boolean, Off)
	for method, want := range map[int]bool{30: false, 40: true, 50: false, 60: true, 70: false, 80: true, 10: false} {
		if temp.evaluateTest(method, wanted) != want {
			t.Errorf("test %d", method)
		}
	}
	if temp.evaluateTest(50, two) || temp.evaluateTest(50, nil) {
		t.Error("compared with something else")
	}
	for _, c := range []struct {
		method  int
		operand *Resource
		want    Value
	}{{90, wanted, 4150}, {100, wanted, -50}, {110, two, 1025}, {120, two, 4100}, {110, wanted, 97}, {120, wanted, 43050}, {30, wanted, 2100}, {30, two, 2050}} {
		temp.value = 2050
		temp.performAction(e, c.method, c.operand)
		if temp.value != c.want {
			t.Errorf("action %d: %d, want %d", c.method, temp.value, c.want)
		}
	}
	// a thermostat: heat while it is colder than wanted
	temp.AddEvent(Event{Method: 150, Action: ConditionalAction{
		Cond: SimpleCondition{Resource: temp, Method: 60, Operand: wanted},
		True: SimpleAction{Target: lamp, Method: 10}, False: SimpleAction{Target: lamp, Method: 20}}})
	if e.Request(1, 1990); lamp.Value() != On {
		t.Error("too cold, no heat")
	}
	if e.Request(1, 2110); lamp.Value() != Off {
		t.Error("warm, still heating")
	}
	e.Link(1, 4) // different types do not follow each other
	if e.Request(1, 100); lamp.Value() != On {
		t.Errorf("lamp %d", lamp.Value())
	}
}

func TestRemoveObserver(t *testing.T) {
	e := New()
	r := e.NewResource(1, Boolean, Off)
	var a, b, c int
	r.OnChange(func(*Resource) { a++ })
	var remove func()
	remove = r.OnChange(func(*Resource) { b++; remove() }) // while the list is in use
	r.OnChange(func(*Resource) { c++ })
	e.Request(1, On)
	e.Request(1, Off)
	remove()
	if a != 2 || b != 1 || c != 2 || len(r.listeners) != 2 {
		t.Errorf("called %d, %d, %d times, %d left", a, b, c, len(r.listeners))
	}
}
