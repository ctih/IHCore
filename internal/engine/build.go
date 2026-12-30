package engine

import (
	"strings"

	"ihc-fw/internal/project"
)

// kindFor maps a project resource tag to an engine Kind. Boolean is the default
// (physical I/O and function in/outputs are on/off); timer/integer/enum get
// their own kinds (method tables added incrementally).
func kindFor(tag string) Kind {
	switch {
	case strings.Contains(tag, "flag"):
		return Flag
	case strings.Contains(tag, "timer"): // must precede "time" (resource_timertime)
		return Timer
	case strings.Contains(tag, "light_level"), tag == "airlink_dimming":
		return LightLevel
	case tag == "resource_temperature", tag == "resource_humidity_level", tag == "resource_floating_point":
		return Decimal
	case tag == "resource_light": // lux
		return Integer
	case strings.Contains(tag, "counter"):
		return Counter
	case strings.Contains(tag, "integer"):
		return Integer
	case strings.Contains(tag, "enum"):
		return Enum
	case strings.Contains(tag, "scene"):
		return Scene
	case strings.Contains(tag, "weekday"):
		return Weekday
	case strings.Contains(tag, "date"):
		return Date
	case strings.Contains(tag, "time"): // resource_time (timer/timertime matched above)
		return Time
	case strings.Contains(tag, "holiday"):
		return Holiday // BinaryResource driven by the holiday calendar
	default:
		return Boolean
	}
}

// BuildFromProject constructs an engine from a parsed project: a runtime
// resource per project resource, "follow" links from the link_from/link_to
// pairing, and event→action rules compiled from the function-block programs.
func BuildFromProject(p *project.Project) *Engine {
	e := New()
	for _, r := range p.Resources {
		n := e.NewResource(r.ID, kindFor(r.Kind), Value(r.Init))
		wired, radio := strings.HasPrefix(r.Kind, "dataline_"), strings.HasPrefix(r.Kind, "airlink_")
		switch {
		case wired: // the I/O board remembers its outputs by itself
			n.physical = true
			n.pushStart = strings.Contains(r.Kind, "output") && !r.Backup
		case radio: // wireless outputs keep their state but do not report it
			n.physical = true
			n.backup = project.IsRelayTag(r.Kind) || r.Kind == "airlink_dimming"
		default:
			n.backup = r.Backup && r.Kind != "resource_timer" // stock does not keep running timers either
		}
	}
	for level, ind := range p.Indications {
		e.Get(level).indicator = e.Get(ind)
	}
	for _, d := range p.LEDDimmers {
		if r := e.Get(d.Level); r != nil {
			r.ownScenes = true
		}
	}
	for _, s := range p.Scenes {
		if t := e.Get(s.Target); t != nil && e.Get(s.Scene) != nil {
			e.scenes[s.Scene] = append(e.scenes[s.Scene], &sceneItem{id: s.ID, target: t, value: Value(s.Value)})
		}
	}

	// Pair link_from_resource (on the source) with link_to_resource (on the
	// target): from.Target == to.ID. Edge is source(from.Owner) -> target(to.Owner).
	linkTo := make(map[int]project.Link)
	for _, l := range p.Links {
		if l.Kind == "link_to_resource" {
			linkTo[l.ID] = l
		}
	}
	for _, l := range p.Links {
		if l.Kind == "link_from_resource" {
			if to, ok := linkTo[l.Target]; ok {
				e.Link(l.Owner, to.Owner)
			}
		}
	}

	for _, prog := range p.Programs {
		act := e.compileActions(prog.Actions)
		for _, ev := range prog.Events {
			if r := e.Get(ev.ResourceID); r != nil {
				r.AddEvent(Event{ID: ev.ID, Method: ev.Method, Operand: e.Get(ev.OperandID), Action: act})
			}
		}
		if prog.PowerUp {
			e.powerUp = append(e.powerUp, act)
		}
	}
	return e
}

func (e *Engine) compileActions(nodes []project.ActionNode) Action {
	var acts []Action
	for _, n := range nodes {
		switch {
		case n.Simple != nil:
			t := e.Get(n.Simple.TargetID)
			if t == nil {
				continue
			}
			acts = append(acts, SimpleAction{
				ID: n.Simple.ID, Target: t, Method: n.Simple.Method, Operand: e.Get(n.Simple.OperandID),
			})
		case n.Sub != nil:
			acts = append(acts, ConditionalAction{
				Cond:  e.compileCond(n.Sub.Cond),
				True:  e.compileActions(n.Sub.True),
				False: e.compileActions(n.Sub.False),
			})
		case n.Case != nil:
			v := e.Get(n.Case.VariableID)
			if v == nil {
				continue
			}
			c := CaseAction{Variable: v, Default: e.compileActions(n.Case.Default)}
			for _, b := range n.Case.Cases {
				if val := e.Get(b.ValueID); val != nil {
					c.Cases = append(c.Cases, CaseBranch{Value: val, Action: e.compileActions(b.Actions)})
				}
			}
			acts = append(acts, c)
		}
	}
	if len(acts) == 1 {
		return acts[0]
	}
	return MultiAction{Actions: acts}
}

func (e *Engine) compileCond(g project.CondGroup) Condition {
	c := LogicalCondition{And: !g.Or}
	for _, d := range g.Conds {
		if r := e.Get(d.ResourceID); r != nil {
			c.Children = append(c.Children, SimpleCondition{Resource: r, Method: d.Method, Operand: e.Get(d.OperandID)})
		}
	}
	for _, sub := range g.Groups {
		c.Children = append(c.Children, e.compileCond(sub))
	}
	return c
}
