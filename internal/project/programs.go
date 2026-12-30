package project

import (
	"encoding/xml"
	"strings"
)

// This file adds parsing of function-block PROGRAMS (the executable logic) to
// the project model. A program_simple has trigger events and an ordered action
// group; actions may be plain actions or program_sub if/else blocks (conditions
// + true-branch + false-branch). Events/conditions/actions reference resources
// directly by id via link1 (and an optional operand via link2); method is a
// per-resource-type integer code (see memory ihc-logic-engine).
//
// Conditions/actions may also DEFINE inline operand resources (a resource_timer
// with a duration, a resource_enum constant) as children, referenced by link2;
// these are collected into the project's Resources too, so the engine can
// resolve operands.

// EventDef: when ResourceID's assignment satisfies Method (optionally vs operand
// OperandID, e.g. a timer reaching a duration), run the program.
type EventDef struct {
	ID         int // of the line itself
	ResourceID int
	OperandID  int
	Method     int
}

// CondDef tests ResourceID (optionally vs operand OperandID) with Method.
type CondDef struct {
	ResourceID int
	OperandID  int
	Method     int
}

// CondGroup combines tests and nested groups: all must hold, or with Or any.
type CondGroup struct {
	Or     bool
	Conds  []CondDef
	Groups []CondGroup
}

// SimpleActionDef applies Method to TargetID (optional operand OperandID).
type SimpleActionDef struct {
	ID        int // of the line itself
	TargetID  int
	OperandID int
	Method    int
}

// SubProgram is an if/else: if Cond holds run True, else run False.
type SubProgram struct {
	Cond  CondGroup
	True  []ActionNode
	False []ActionNode
}

// CaseProgram is a switch: run the first case whose value resource equals the
// variable, else Default.
type CaseProgram struct {
	VariableID int
	Cases      []CaseDef
	Default    []ActionNode
}

// CaseDef is one branch of a CaseProgram.
type CaseDef struct {
	ValueID int
	Actions []ActionNode
}

// ActionNode is one step in an action group: a Simple action, a Sub block or a
// Case block.
type ActionNode struct {
	Simple *SimpleActionDef
	Sub    *SubProgram
	Case   *CaseProgram
}

// Program is one event-triggered function-block program.
type Program struct {
	PowerUp bool // also runs once when the controller starts
	Events  []EventDef
	Actions []ActionNode
}

func attrOf(se xml.StartElement, name string) string {
	for _, a := range se.Attr {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}

// collectRes consumes the current element's subtree (start tag already read),
// recording any inline resource definition it contains into p.Resources with the
// given room/product context.
func collectRes(dec *xml.Decoder, p *Project, room, product string) error {
	depth := 1
	for depth > 0 {
		tok, err := dec.Token()
		if err != nil {
			return err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			if isResourceTag(t.Name.Local) {
				// Program-internal resources (timers, enum constants) have no
				// hardware address, so serial is 0.
				p.Resources = append(p.Resources, newResource(t, room, product, 0))
			}
		case xml.EndElement:
			depth--
		}
	}
	return nil
}

// parseProgramSimple reads a <program_simple> subtree (start tag already
// consumed) into a Program, collecting any inline resources.
func parseProgramSimple(dec *xml.Decoder, p *Project, room, product string) (Program, error) {
	var prog Program
	for {
		tok, err := dec.Token()
		if err != nil {
			return prog, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "events":
				ev, powerUp, err := parseEvents(dec, p, room, product)
				if err != nil {
					return prog, err
				}
				prog.Events, prog.PowerUp = ev, powerUp
			case "actions":
				acts, err := parseActions(dec, p, room, product, "actions")
				if err != nil {
					return prog, err
				}
				prog.Actions = acts
			default:
				if err := collectRes(dec, p, room, product); err != nil {
					return prog, err
				}
			}
		case xml.EndElement:
			if t.Name.Local == "program_simple" {
				return prog, nil
			}
		}
	}
}

func parseEvents(dec *xml.Decoder, p *Project, room, product string) (out []EventDef, powerUp bool, err error) {
	for {
		tok, err := dec.Token()
		if err != nil {
			return out, powerUp, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "event":
				out = append(out, EventDef{
					ID:         parseHexID(attrOf(t, "id")),
					ResourceID: parseHexID(attrOf(t, "link1")),
					OperandID:  parseHexID(attrOf(t, "link2")),
					Method:     parseHexID(attrOf(t, "method")),
				})
			case "event_power":
				powerUp = true
			}
			if err := collectRes(dec, p, room, product); err != nil {
				return out, powerUp, err
			}
		case xml.EndElement:
			if t.Name.Local == "events" {
				return out, powerUp, nil
			}
		}
	}
}

// parseConditions reads a <conditions type="and|or"> group (start tag se already
// consumed), which may hold further groups.
func parseConditions(dec *xml.Decoder, se xml.StartElement, p *Project, room, product string) (CondGroup, error) {
	g := CondGroup{Or: strings.EqualFold(strings.TrimSpace(attrOf(se, "type")), "or")}
	for {
		tok, err := dec.Token()
		if err != nil {
			return g, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if t.Name.Local == "conditions" {
				sub, err := parseConditions(dec, t, p, room, product)
				if err != nil {
					return g, err
				}
				g.Groups = append(g.Groups, sub)
				continue
			}
			if t.Name.Local == "condition" {
				g.Conds = append(g.Conds, CondDef{
					ResourceID: parseHexID(attrOf(t, "link1")),
					OperandID:  parseHexID(attrOf(t, "link2")),
					Method:     parseHexID(attrOf(t, "method")),
				})
			}
			if err := collectRes(dec, p, room, product); err != nil {
				return g, err
			}
		case xml.EndElement: // nested groups are consumed whole, so this is ours
			return g, nil
		}
	}
}

// parseActions reads an action group up to the end tag named end (<actions>, or a
// <case_action>; start tag already consumed) into an ordered list of ActionNode,
// collecting inline operand resources.
func parseActions(dec *xml.Decoder, p *Project, room, product, end string) ([]ActionNode, error) {
	var out []ActionNode
	for {
		tok, err := dec.Token()
		if err != nil {
			return out, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "action":
				out = append(out, ActionNode{Simple: &SimpleActionDef{
					ID:        parseHexID(attrOf(t, "id")),
					TargetID:  parseHexID(attrOf(t, "link1")),
					OperandID: parseHexID(attrOf(t, "link2")),
					Method:    parseHexID(attrOf(t, "method")),
				}})
				if err := collectRes(dec, p, room, product); err != nil {
					return out, err
				}
			case "program_sub":
				sub, err := parseProgramSub(dec, p, room, product)
				if err != nil {
					return out, err
				}
				out = append(out, ActionNode{Sub: &sub})
			case "program_case":
				c, err := parseProgramCase(dec, t, p, room, product)
				if err != nil {
					return out, err
				}
				out = append(out, ActionNode{Case: &c})
			default:
				if isResourceTag(t.Name.Local) { // the value of a case
					p.Resources = append(p.Resources, newResource(t, room, product, 0))
				}
				if err := collectRes(dec, p, room, product); err != nil {
					return out, err
				}
			}
		case xml.EndElement:
			if t.Name.Local == end {
				return out, nil
			}
		}
	}
}

// parseProgramSub reads a <program_sub> subtree into a SubProgram. The TRUE
// branch is the <actions type="_0x1"> block; the other <actions> is FALSE.
func parseProgramSub(dec *xml.Decoder, p *Project, room, product string) (SubProgram, error) {
	var sub SubProgram
	for {
		tok, err := dec.Token()
		if err != nil {
			return sub, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "conditions":
				c, err := parseConditions(dec, t, p, room, product)
				if err != nil {
					return sub, err
				}
				sub.Cond = c
			case "actions":
				isTrue := parseHexID(attrOf(t, "type")) == 1
				acts, err := parseActions(dec, p, room, product, "actions")
				if err != nil {
					return sub, err
				}
				if isTrue {
					sub.True = acts
				} else {
					sub.False = acts
				}
			default:
				if err := collectRes(dec, p, room, product); err != nil {
					return sub, err
				}
			}
		case xml.EndElement:
			if t.Name.Local == "program_sub" {
				return sub, nil
			}
		}
	}
}

// parseProgramCase reads a <program_case> subtree (start tag se already consumed):
// <case_action> branches and one <actions> group for "none of them".
func parseProgramCase(dec *xml.Decoder, se xml.StartElement, p *Project, room, product string) (CaseProgram, error) {
	c := CaseProgram{VariableID: parseHexID(attrOf(se, "link"))}
	for {
		tok, err := dec.Token()
		if err != nil {
			return c, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "case_action", "actions":
				acts, err := parseActions(dec, p, room, product, t.Name.Local)
				if err != nil {
					return c, err
				}
				if t.Name.Local == "actions" {
					c.Default = acts
				} else {
					c.Cases = append(c.Cases, CaseDef{ValueID: parseHexID(attrOf(t, "value")), Actions: acts})
				}
			default:
				if err := collectRes(dec, p, room, product); err != nil {
					return c, err
				}
			}
		case xml.EndElement:
			if t.Name.Local == "program_case" {
				return c, nil
			}
		}
	}
}
