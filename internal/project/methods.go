package project

import (
	"slices"
	"strconv"
	"strings"
)

// This file knows which events, conditions and actions there are for each type of resource,
// by the numbers that a program has in its method attribute. The check uses it, and the
// editor on the web page offers the same list, with texts, in internal/web/editor/methods.js.
// A test in internal/engine tries every one of them.

// methodTable has a line for each kind of resource: the numbers of its events, conditions
// and actions. After a number: = it needs something of the same kind to compare with or to
// take over, # it needs a whole number, - the logic knows it but the editor does not offer it.
var methodTable = []struct{ class, events, conditions, actions string }{
	{"input", "10 20 30= 40= 150 155", "10 20 30= 40=", "10 20 30= 35- 40="},
	{"switch", "10 20 30= 40= 150 155", "10 20 30= 40=", "10 20 30= 35 40="},
	{"counter", "10 30= 150 155", "10 30= 40= 50= 60= 70= 80=", "10 30= 84 87 90= 100= 110=- 120=-"},
	{"integer", "10 30= 150 155", "10 30= 40= 50= 60= 70= 80=", "10 30= 84- 87- 90= 100= 110= 120="},
	{"level", "10- 30= 150 155", "10- 30= 40= 50= 60= 70= 80=", "10- 30= 84- 87- 90= 100= 110=- 120=-"},
	{"light", "10- 30=- 150 155", "10- 30= 40= 50= 60= 70= 80=", "10- 30= 84- 87- 90= 100= 110=- 120=-"},
	{"decimal", "150 155", "30= 40= 50= 60= 70= 80=", "30= 90= 100= 110=- 120=-"},
	{"enum", "30= 150 155", "30= 40=", "30="},
	{"timer", "10 30= 155", "10 50= 60= 70= 80= 200 210 220", "10 25 30= 90= 100= 190 200 210 220"},
	{"timertime", "155", "10- 50= 60= 70= 80=", "10- 25- 30= 90= 100="},
	{"scene", "", "", "10 20 50 60 70"},
	{"time", "10 30= 150 155", "10 30= 45 50= 55 60= 65 70= 75 80=", "10 30= 90= 100="},
	{"date", "10 30= 150 155", "15 30= 45 50= 55 60= 65 70= 75 80=", "10 30="},
	{"weekday", "5 150 155", "10 30= 45 50= 55 60= 65 70= 75 80=", "10 30="},
}

// methodClass is the line of a type in the table. Types that are not here can't be in a program.
var methodClass = map[string]string{
	"resource_input": "input", "resource_output": "switch", "resource_flag": "switch",
	"resource_counter": "counter", "resource_integer": "integer", "resource_light_level": "level",
	"resource_light": "light", "resource_temperature": "decimal", "resource_humidity_level": "decimal",
	"resource_enum": "enum", "resource_timer": "timer", "resource_timertime": "timertime",
	"resource_scene": "scene", "resource_time": "time", "resource_date": "date", "resource_weekday": "weekday",
}

// caseTypes are the types that a "case" can choose by.
var caseTypes = []string{"resource_enum", "resource_integer", "resource_counter", "resource_weekday"}

// Method is an event, a condition or an action that a type of resource has.
type Method struct {
	Num     int
	Operand bool // it needs something to compare with or to take over
	Offered bool // the editor offers it
}

// Methods returns the events ("event"), conditions ("condition") or actions ("action") of a
// type, nil if it has none.
func Methods(what, tag string) []Method { return methods[what+" "+tag] }

var methods = func() map[string][]Method {
	out := map[string][]Method{}
	for tag, class := range methodClass {
		for _, line := range methodTable {
			if line.class != class {
				continue
			}
			for what, list := range map[string]string{"event": line.events, "condition": line.conditions, "action": line.actions} {
				for _, f := range strings.Fields(list) {
					n, err := strconv.Atoi(strings.TrimRight(f, "=-"))
					if err != nil {
						panic(f)
					}
					out[what+" "+tag] = append(out[what+" "+tag], Method{n, strings.Contains(f, "="), !strings.Contains(f, "-")})
				}
			}
		}
	}
	return out
}()

// OperandFits reports whether a resource can be compared with, or take over, another one.
func OperandFits(tag, operand string) bool { return operandKind(tag) == operandKind(operand) }

func operandKind(tag string) string {
	switch tag {
	case "resource_input", "resource_output", "resource_flag":
		return "on"
	case "resource_counter", "resource_integer":
		return "number"
	case "resource_timer", "resource_timertime":
		return "timer"
	}
	return tag
}

// program checks what an event, a condition, an action or a case does.
func (c *checker) program(e *visEl) {
	at := func(name string) *visEl {
		v, _ := e.attr(name)
		id, _ := visID(v)
		return c.byID[id]
	}
	switch e.tag {
	case "event", "condition", "action":
		r, op := at("link1"), at("link2")
		if _, named := e.attr("link1"); r == nil {
			if !named { // one that is named but missing has been reported
				c.add(BadMethod, e, "")
			}
			return
		}
		list := Methods(e.tag, r.tag)
		if list == nil && methodClass[r.tag] == "" {
			return // a type from another version of IHC Visual
		}
		v, _ := e.attr("method")
		num := parseHexID(v)
		i := slices.IndexFunc(list, func(m Method) bool { return m.Num == num })
		if i < 0 {
			c.add(BadMethod, e, strconv.Itoa(num))
			return
		}
		if _, named := e.attr("link2"); list[i].Operand && op == nil && !named {
			c.add(BadMethod, e, strconv.Itoa(num))
		}
		if op != nil && list[i].Operand && !(OperandFits(r.tag, op.tag) && sameList(r, op)) {
			c.add(BadMethod, e, r.tag+" / "+op.tag)
		}
	case "case_action":
		v, val := at("variable"), at("value")
		if v == nil || val == nil || e.up == nil {
			return
		}
		if on, _ := e.up.attr("link"); !slices.Contains(caseTypes, v.tag) || v.tag != val.tag || !sameList(v, val) || on != "" && c.target(e.up) != v {
			c.add(BadMethod, e, v.tag+" / "+val.tag)
		}
	case "resource_enum":
		def, val := at("typedef"), at("inivalue")
		if def != nil && val != nil && (def.tag != "enum_definition" || val.up != def) {
			c.add(BadValue, e, "")
		}
	}
}

// sameList reports whether two resources have the same list of values, or none.
func sameList(a, b *visEl) bool {
	x, _ := a.attr("typedef")
	y, _ := b.attr("typedef")
	return x == y
}
