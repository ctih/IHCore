package project

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// This file checks a project before it replaces the one in use. The editor on the web page
// writes the file itself, so a mistake there must not reach the logic, and a project that
// IHC Visual cannot open any more would be as bad.
//
// Every project carries a list of its element types and their attributes (the DTD). The
// check holds the project against that list and against the rules that the list cannot
// express: ids, links, scenes and addresses. It reads the text itself, because the general
// XML reader takes the controller many times longer.

// Problem is something wrong with a project.
type Problem struct {
	Code  string `json:"code"`            // see the constants
	ID    int    `json:"id,omitempty"`    // the element
	Where string `json:"where,omitempty"` // room / product / resource
	What  string `json:"what,omitempty"`  // the tag, attribute or address
}

func (p Problem) Error() string {
	s := p.Code
	for _, x := range []string{p.What, p.Where} {
		if x != "" {
			s += ": " + x
		}
	}
	if p.ID != 0 {
		s += fmt.Sprintf(" (_0x%x)", p.ID)
	}
	return s
}

// The codes of a Problem. The web page has a text for each.
const (
	BadFile    = "file"     // not readable as a project
	BadTag     = "tag"      // an element type the project does not declare
	BadPlace   = "place"    // an element where it cannot be
	BadAttr    = "attr"     // an attribute is missing, unknown or has a value it cannot have
	BadID      = "id"       // not an id, or one of the wrong type
	DupID      = "dup"      // two elements with one id
	BadCount   = "count"    // the highest id given out is lower than one in use
	BadLink    = "link"     // half a link, or one between things that cannot be linked
	BadRef     = "ref"      // it names an element that is not there
	BadScene   = "scene"    // a scene value without its output
	BadAddress = "address"  // an address that does not exist
	DupAddress = "address2" // two outputs, or two wireless products, with one address
	BadBlock   = "block"    // a function block without one of its parts
	BadMethod  = "method"   // an event, condition or action that its resource does not have
	BadValue   = "value"    // a value that is not in its list of values
)

// maxProblems is where the check stops: what comes after that is of no use to anyone.
const maxProblems = 50

// idTypes are the last two hex digits of an id, which tell the type of the element.
var idTypes = map[string]int{
	"action": 0xca, "actions": 0x66, "airlink_dimmer_decrease": 0x60, "airlink_dimmer_increase": 0x5f,
	"airlink_dimming": 0x5d, "airlink_input": 0x5c, "airlink_relay": 0x5e, "case_action": 0x66,
	"condition": 0xc9, "conditions": 0x65, "dataline_input": 0x5a, "dataline_input_modules": 0x35,
	"dataline_output": 0x5b, "dataline_output_modules": 0x36, "dimmer_setting_dimming_rate": 0x73,
	"dimmer_setting_fade_rate_down": 0x70, "dimmer_setting_fade_rate_up": 0x6f, "dimmer_setting_load_mode": 0x74,
	"dimmer_setting_maximum_value": 0x72, "dimmer_setting_minimum_value": 0x71, "dimmer_settings": 0x6e,
	"documentation_modules": 0x34, "enum_definition": 0x47, "enum_definitions": 0x46, "enum_value": 0x48,
	"event": 0xc8, "event_power": 0xc8, "events": 0x64, "functionblock": 0x28, "group": 0x32, "groups": 0x31,
	"inputs": 0x23, "internalsettings": 0x29, "light_indication": 0x1d, "link_from_resource": 0x2d,
	"link_to_resource": 0x2c, "outputs": 0x24, "product_airlink": 0x54, "product_dataline": 0x53,
	"product_rs485_led_dimmer": 0x58, "program_case": 0x21, "program_simple": 0x1e, "program_sub": 0x1f,
	"programs": 0x26, "resource_counter": 0x0c, "resource_date": 0x0e, "resource_enum": 0x0f, "resource_flag": 0x0a,
	"resource_humidity_level": 0x27, "resource_input": 0x11, "resource_integer": 0x0b, "resource_light": 0x16,
	"resource_light_level": 0x13, "resource_output": 0x12, "resource_scene": 0x4a, "resource_temperature": 0x14,
	"resource_time": 0x0d, "resource_timer": 0x10, "resource_timertime": 0x17, "resource_weekday": 0x09,
	"rs485_led_dimmer_channel": 0x7b, "rs485_led_dimmer_error_state_loadfailure": 0x7f,
	"rs485_led_dimmer_error_state_overcurrent": 0x7c, "rs485_led_dimmer_error_state_overheating": 0x7e,
	"rs485_led_dimmer_error_state_overvoltage": 0x7d, "scene_dimmer": 0x4c, "scene_link": 0x4b, "scene_relay": 0x4d,
	"scenes": 0x49, "settings": 0x25,
}

// parents tells where an element can be. Types that are not listed can be anywhere.
var parents = map[string][]string{
	"modified": {"utcs_project"}, "customer_info": {"utcs_project"}, "installer_info": {"utcs_project"},
	"project_info": {"utcs_project"}, "enum_definitions": {"utcs_project"}, "groups": {"utcs_project"},
	"documentation_modules": {"utcs_project"},
	"enum_definition":       {"enum_definitions"}, "enum_value": {"enum_definition"},
	"group": {"groups", "group"}, "functionblock": {"group"},
	"product_dataline": {"group"}, "product_airlink": {"group"}, "product_rs485_led_dimmer": {"group"},
	"rs485_led_dimmer_channel": {"product_rs485_led_dimmer"},
	"dataline_input":           {"product_dataline", "settings"}, "dataline_output": {"product_dataline"},
	"inputs": {"functionblock"}, "outputs": {"functionblock"}, "internalsettings": {"functionblock"}, "programs": {"functionblock"},
	"program_simple": {"programs"}, "events": {"program_simple"}, "event": {"events"}, "event_power": {"events"},
	"conditions": {"program_sub", "conditions"}, "condition": {"conditions"},
	"program_sub": {"actions", "case_action"}, "program_case": {"actions", "case_action"}, "case_action": {"program_case"},
	"action":     {"actions", "case_action"},
	"scene_link": {"resource_scene"}, "scene_relay": {"scenes"}, "scene_dimmer": {"scenes"},
}

// partner is the other half of each kind of link.
var partner = map[string][]string{
	"link_to_resource":   {"link_from_resource"},
	"link_from_resource": {"link_to_resource"},
	"scene_link":         {"scene_relay", "scene_dimmer"},
	"scene_relay":        {"scene_link"},
	"scene_dimmer":       {"scene_link"},
}

// maxPoint is the highest address of an input or output on the data lines.
const maxPoint = 128

// visAttr is one attribute as it is in the file.
type visAttr struct{ name, value string }

type visAttrDef struct {
	name     string
	required bool
	ref      bool     // names another element
	values   []string // the only values it can have, nil for any
}

type visEl struct {
	tag   string
	id    int
	up    *visEl
	attrs []visAttr
	parts int // of a function block, one bit each
}

func (e *visEl) attr(name string) (string, bool) {
	for i := range e.attrs {
		if e.attrs[i].name == name {
			return e.attrs[i].value, true
		}
	}
	return "", false
}

type checker struct {
	doc  string
	dtd  map[string][]visAttrDef
	els  []*visEl
	byID map[int]*visEl
	out  []Problem

	// room for the next elements and attributes: asking for each of them alone takes the
	// controller a third of the time
	elRoom   []visEl
	attrRoom []visAttr

	block bool // the file is a function block, not a project
}

// BlockHead is what a function block file (.ifb) says about itself.
type BlockHead struct{ Name, Version, Note string }

// ReadBlock checks that a file is a function block. References to things that are not in
// it are no fault: some of the original blocks have such.
func ReadBlock(doc string) (BlockHead, error) {
	c := &checker{doc: doc, byID: map[int]*visEl{}, block: true}
	if err := c.read(); err != nil {
		return BlockHead{}, fmt.Errorf("not a function block: %w", err)
	}
	for _, p := range c.out {
		if p.Code == BadBlock || p.Code == BadTag || p.Code == DupID {
			return BlockHead{}, fmt.Errorf("not a usable function block: %w", p)
		}
	}
	text := func(name string) string {
		v, _ := c.els[0].attr(name)
		return strings.TrimSpace(plainText(v, isLatin1Doc(doc)))
	}
	return BlockHead{Name: text("name"), Version: text("master_version"), Note: text("note")}, nil
}

// Check returns what is wrong with a project, in its order in the file, at most 50 things.
func Check(doc string) []Problem {
	c := &checker{doc: doc, byID: map[int]*visEl{}}
	if err := c.read(); err != nil {
		return append(c.out, Problem{Code: BadFile, What: err.Error()})
	}
	c.links()
	c.addresses()
	return c.out
}

// CheckChange is Check for a project that replaces another: what was wrong before is no
// reason to refuse the new one, or nothing could be changed in it any more. old gives what
// was wrong before, and is only asked if there is something wrong.
func CheckChange(doc string, old func() []Problem) (bad, known []Problem) {
	list := Check(doc)
	if len(list) == 0 {
		return nil, nil
	}
	key := func(p Problem) Problem {
		p.Where = "" // names may have changed
		switch p.Code {
		case DupAddress:
			p.ID = 0 // whichever of them comes second
		case BadCount:
			p.ID, p.What = 0, ""
		}
		return p
	}
	was := map[Problem]bool{}
	for _, p := range old() {
		was[key(p)] = true
	}
	for _, p := range list {
		if p.Code != BadFile && was[key(p)] {
			known = append(known, p)
		} else {
			bad = append(bad, p)
		}
	}
	return bad, known
}

func (c *checker) add(code string, e *visEl, what string) {
	if len(c.out) >= maxProblems {
		return
	}
	p := Problem{Code: code, What: what}
	if e != nil {
		p.ID, p.Where = e.id, c.where(e)
	}
	c.out = append(c.out, p)
}

// where names the room, the product or function block, and the resource an element is in.
func (c *checker) where(e *visEl) string {
	var names []string
	for ; e != nil; e = e.up {
		if e.tag != "group" && !isProductTag(e.tag) && !isResourceTag(e.tag) && e.tag != "program_simple" {
			continue
		}
		name, _ := e.attr("position")
		if name == "" {
			name, _ = e.attr("name")
		}
		if name = strings.TrimSpace(plainText(name, isLatin1Doc(c.doc))); name != "" {
			names = append(names, name)
		}
	}
	slices.Reverse(names)
	return strings.Join(names, " / ")
}

func isLatin1Doc(doc string) bool {
	head, _, ok := strings.Cut(doc[:min(len(doc), 200)], "?>")
	return ok && strings.Contains(strings.ToUpper(head), `ENCODING="ISO-8859-1"`)
}

// plainText turns an attribute value as it is in the file into normal text.
func plainText(s string, latin1 bool) string {
	if latin1 {
		r := make([]rune, len(s))
		for i := range r {
			r[i] = rune(s[i])
		}
		s = string(r)
	}
	return strings.NewReplacer("&lt;", "<", "&gt;", ">", "&quot;", `"`, "&apos;", "'", "&amp;", "&").Replace(s)
}

// newEl returns an element with room for its attributes.
func (c *checker) newEl(up *visEl) *visEl {
	if len(c.elRoom) == 0 {
		c.elRoom = make([]visEl, 256)
	}
	if len(c.attrRoom) < 32 { // more than any element has; if not, append finds its own
		c.attrRoom = make([]visAttr, 1024)
	}
	e := &c.elRoom[0]
	c.elRoom = c.elRoom[1:]
	e.up, e.attrs = up, c.attrRoom[:0:32]
	return e
}

func isSpace(b byte) bool { return b == ' ' || b == '\t' || b == '\r' || b == '\n' }

func isNameByte(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == '_' || b == '-' || b == '.' || b == ':' || b >= 0x80
}

// read goes through the file and checks each element by itself.
func (c *checker) read() error {
	s, i := c.doc, 0
	latin1 := isLatin1Doc(s)
	if !latin1 && !utf8.ValidString(s) {
		return fmt.Errorf("letters that do not fit its encoding")
	}
	line := func() int { return 1 + strings.Count(s[:min(i, len(s))], "\n") }
	bad := func(what string) error { return fmt.Errorf("%s in line %d", what, line()) }

	var up *visEl
	var root *visEl
	for {
		j := strings.IndexByte(s[i:], '<')
		if j < 0 {
			if strings.TrimSpace(s[i:]) != "" {
				return bad("text after the end")
			}
			break
		}
		if strings.TrimSpace(s[i:i+j]) != "" {
			return bad("text between the elements")
		}
		i += j
		switch rest := s[i:]; {
		case strings.HasPrefix(rest, "<?"):
			n := strings.Index(rest, "?>")
			if n < 0 {
				return bad("an open declaration")
			}
			i += n + 2
		case strings.HasPrefix(rest, "<!--"):
			n := strings.Index(rest, "-->")
			if n < 0 {
				return bad("an open comment")
			}
			i += n + 3
		case strings.HasPrefix(rest, "<!DOCTYPE"):
			n := strings.Index(rest, "]>")
			if n < 0 || c.dtd != nil || root != nil {
				return bad("a wrong list of types")
			}
			var err error
			if c.dtd, err = parseDTD(rest[:n]); err != nil {
				return bad(err.Error())
			}
			i += n + 2
		case strings.HasPrefix(rest, "</"):
			n := strings.IndexByte(rest, '>')
			if n < 0 || up == nil || strings.TrimSpace(rest[2:n]) != up.tag {
				return bad("an end without its beginning")
			}
			if up.tag == "functionblock" && up.parts != 1<<5-1 {
				c.add(BadBlock, up, "")
			}
			up = up.up
			i += n + 1
		default:
			e := c.newEl(up)
			k := i + 1
			for k < len(s) && isNameByte(s[k]) {
				k++
			}
			if e.tag = s[i+1 : k]; e.tag == "" {
				return bad("a wrong element")
			}
			for {
				from := k
				for k < len(s) && isSpace(s[k]) {
					k++
				}
				if k >= len(s) {
					return bad("an open element")
				}
				if s[k] == '>' || s[k] == '/' {
					break
				}
				n := k
				for k < len(s) && isNameByte(s[k]) {
					k++
				}
				name := s[n:k]
				if name == "" || from == n || !strings.HasPrefix(s[k:], `="`) {
					return bad("a wrong attribute")
				}
				k += 2
				q := strings.IndexByte(s[k:], '"')
				if q < 0 || !validValue(s[k:k+q]) {
					return bad("a wrong value of " + name)
				}
				if _, twice := e.attr(name); twice {
					return bad("two values of " + name)
				}
				e.attrs = append(e.attrs, visAttr{name, s[k : k+q]})
				k += q + 1
			}
			n := min(len(e.attrs), 32)
			e.attrs, c.attrRoom = e.attrs[:len(e.attrs):len(e.attrs)], c.attrRoom[n:]
			empty := s[k] == '/'
			if empty {
				k++
			}
			if k >= len(s) || s[k] != '>' {
				return bad("a wrong element")
			}
			if up == nil {
				if root != nil || e.tag != "utcs_project" && !c.block || e.tag != "functionblock" && c.block {
					return bad("not what was expected")
				}
				if c.dtd == nil {
					return bad("no list of types")
				}
				root = e
			}
			c.element(e)
			if !empty {
				up = e
			} else if e.tag == "functionblock" {
				c.add(BadBlock, e, "")
			}
			i = k + 1
		}
	}
	if root == nil || up != nil {
		return bad("the end is missing")
	}
	if !c.block {
		c.count(root)
	}
	return nil
}

// validValue reports whether an attribute value is well formed.
func validValue(s string) bool {
	for i := 0; i < len(s); i++ {
		switch b := s[i]; {
		case b == '<', b < 0x20 && b != '\t' && b != '\n' && b != '\r':
			return false
		case b == '&':
			n := strings.IndexByte(s[i:], ';')
			if n < 2 {
				return false
			}
			switch ent := s[i+1 : i+n]; ent {
			case "amp", "lt", "gt", "quot", "apos":
			default:
				num, base := strings.TrimPrefix(ent, "#"), 10
				if num == ent {
					return false
				}
				if h := strings.TrimPrefix(num, "x"); h != num {
					num, base = h, 16
				}
				v, err := strconv.ParseUint(num, base, 32)
				if err != nil || v < 0x20 && v != 9 && v != 10 && v != 13 || !utf8.ValidRune(rune(v)) {
					return false
				}
			}
			i += n
		}
	}
	return true
}

func parseDTD(s string) (map[string][]visAttrDef, error) {
	out := map[string][]visAttrDef{}
	for {
		_, rest, ok := strings.Cut(s, "<!")
		if !ok {
			return out, nil
		}
		if strings.HasPrefix(rest, "DOCTYPE") {
			s = rest
			continue
		}
		decl, after, ok := cutDecl(rest)
		if !ok {
			return nil, fmt.Errorf("an open type")
		}
		s = after
		switch f := strings.Fields(decl); {
		case len(f) >= 3 && f[0] == "ELEMENT":
			if _, ok := out[f[1]]; !ok {
				out[f[1]] = nil
			}
		case len(f) >= 2 && f[0] == "ATTLIST":
			tag := f[1]
			rest := strings.TrimSpace(decl[strings.Index(decl, tag)+len(tag):])
			for rest != "" {
				var d visAttrDef
				d.name, rest = word(rest)
				var typ, def string
				if strings.HasPrefix(rest, "(") {
					n := strings.IndexByte(rest, ')')
					if n < 0 {
						return nil, fmt.Errorf("a wrong type %s", tag)
					}
					for _, v := range strings.Split(rest[1:n], "|") {
						d.values = append(d.values, strings.TrimSpace(v))
					}
					rest = strings.TrimSpace(rest[n+1:])
				} else {
					typ, rest = word(rest)
				}
				d.ref = typ == "IDREF"
				if strings.HasPrefix(rest, `"`) {
					n := strings.IndexByte(rest[1:], '"')
					if n < 0 {
						return nil, fmt.Errorf("a wrong type %s", tag)
					}
					rest = strings.TrimSpace(rest[n+2:])
				} else {
					def, rest = word(rest)
					d.required = def == "#REQUIRED"
				}
				out[tag] = append(out[tag], d)
			}
		default:
			return nil, fmt.Errorf("an unknown type")
		}
	}
}

// cutDecl returns a declaration up to its end; a > in a default value is not the end.
func cutDecl(s string) (decl, rest string, ok bool) {
	quoted := false
	for i := 0; i < len(s); i++ {
		switch {
		case s[i] == '"':
			quoted = !quoted
		case s[i] == '>' && !quoted:
			return s[:i], s[i+1:], true
		}
	}
	return "", "", false
}

func word(s string) (first, rest string) {
	if i := strings.IndexFunc(s, func(r rune) bool { return r < 0x80 && isSpace(byte(r)) }); i >= 0 {
		return s[:i], strings.TrimSpace(s[i:])
	}
	return s, ""
}

// blockParts are what every function block consists of.
var blockParts = []string{Inputs, Outputs, Settings, Internal, "programs"}

func (c *checker) element(e *visEl) {
	id, hasID := e.attr("id")
	if hasID {
		n, ok := visID(id)
		if !ok {
			c.add(BadID, e, id)
		} else if e.id = n; c.byID[n] != nil {
			c.add(DupID, e, id)
		} else {
			c.byID[n] = e
			if t, ok := idTypes[e.tag]; ok && n&0xff != t {
				c.add(BadID, e, id)
			}
		}
	}
	c.els = append(c.els, e)

	defs, ok := c.dtd[e.tag]
	if !ok {
		c.add(BadTag, e, e.tag)
		return
	}
	if e.up != nil {
		if in, ok := parents[e.tag]; ok && !slices.Contains(in, e.up.tag) {
			c.add(BadPlace, e, e.tag)
		}
		if e.up.tag == "functionblock" {
			if n := slices.Index(blockParts, e.tag); n >= 0 {
				if e.up.parts&(1<<n) != 0 {
					c.add(BadPlace, e, e.tag) // twice
				}
				e.up.parts |= 1 << n
			}
		}
	}
	for _, a := range e.attrs {
		i := slices.IndexFunc(defs, func(d visAttrDef) bool { return d.name == a.name })
		if i < 0 || defs[i].values != nil && !slices.Contains(defs[i].values, a.value) {
			c.add(BadAttr, e, a.name)
		}
	}
	for _, d := range defs {
		if d.required {
			if _, ok := e.attr(d.name); !ok {
				c.add(BadAttr, e, d.name)
			}
		}
	}
}

// visID reads an id: _0x, the number of the element and two digits for its type.
func visID(s string) (int, bool) {
	hex, ok := strings.CutPrefix(s, "_0x")
	if !ok || len(hex) < 3 {
		return 0, false
	}
	n, err := strconv.ParseUint(hex, 16, 31) // the logic counts in 32 bits
	return int(n), err == nil
}

// count checks the number from which IHC Visual takes the next id.
func (c *checker) count(root *visEl) {
	last, _ := root.attr("last_unique_id")
	top := root
	for _, e := range c.els {
		if e.id > top.id {
			top = e
		}
	}
	if top.id>>8 > parseHexID(last) {
		c.add(BadCount, top, last)
	}
}

func (c *checker) links() {
	for _, e := range c.els {
		defs := c.dtd[e.tag]
		for _, d := range defs {
			if !d.ref {
				continue
			}
			v, ok := e.attr(d.name)
			if !ok {
				continue
			}
			id, valid := visID(v)
			if c.byID[id] == nil || !valid {
				code := BadRef
				if partner[e.tag] != nil {
					code = BadLink
				}
				c.add(code, e, d.name)
			}
		}
		c.program(e)
		other := partner[e.tag]
		if other == nil {
			continue
		}
		o := c.target(e)
		if o == nil {
			continue // reported above
		}
		if !slices.Contains(other, o.tag) || c.target(o) != e || e.up == nil || o.up == nil {
			c.add(BadLink, e, "")
			continue
		}
		switch e.tag {
		case "link_from_resource":
			if !Linkable(e.up.tag, o.up.tag) {
				c.add(BadLink, e, e.up.tag+" > "+o.up.tag)
			}
		case "scene_relay", "scene_dimmer":
			v, _ := e.up.attr("scene_resource")
			id, _ := visID(v)
			out := c.byID[id]
			if out == nil || out.up != e.up.up || (e.tag == "scene_dimmer") != (out.tag == "airlink_dimming") {
				c.add(BadScene, e, "")
			}
		}
	}
}

func (c *checker) target(e *visEl) *visEl {
	v, _ := e.attr("link")
	id, _ := visID(v)
	return c.byID[id]
}

// Linkable reports whether the value of one resource can follow that of another: they must
// be of the same kind, the source something that has a value by itself.
func Linkable(from, to string) bool {
	switch {
	case !isResourceTag(from) || !isResourceTag(to):
		return false
	case to == "dataline_input" || to == "airlink_input" || to == "light_indication" ||
		strings.HasPrefix(to, "rs485_led_dimmer_error_state_"):
		return false // these come from the wires
	case to == "airlink_dimmer_increase" || to == "airlink_dimmer_decrease":
		return linkKind(from) == "on"
	}
	return linkKind(from) == linkKind(to) && linkKind(from) != ""
}

func linkKind(tag string) string {
	switch tag {
	case "dataline_input", "airlink_input", "dataline_output", "airlink_relay", "light_indication",
		"resource_input", "resource_output", "resource_flag":
		return "on"
	case "airlink_dimming", "resource_light_level":
		return "level"
	case "resource_scene":
		return ""
	case "resource_timer", "resource_timertime":
		return "timer"
	}
	if strings.HasPrefix(tag, "rs485_led_dimmer_error_state_") {
		return "on"
	}
	return tag
}

func (c *checker) addresses() {
	points := map[int]*visEl{}
	radios := map[string]*visEl{}
	for _, e := range c.els {
		switch e.tag {
		case "dataline_input", "dataline_output":
			v, _ := e.attr("address_dataline")
			if v == "" {
				continue
			}
			n, err := strconv.ParseUint(strings.TrimPrefix(v, "_0x"), 16, 31)
			switch {
			case err != nil || !strings.HasPrefix(v, "_0x") || n > maxPoint:
				c.add(BadAddress, e, v)
			case n > 0 && e.tag == "dataline_output": // several things may listen to one input
				if points[int(n)] != nil {
					c.add(DupAddress, e, strconv.Itoa(int(n)))
				}
				points[int(n)] = e
			}
		case "product_airlink":
			v, _ := e.attr("serialnumber")
			if n, err := strconv.ParseUint(strings.TrimPrefix(v, "_0x"), 16, 64); v != "" && (err != nil || n >= 1<<48) {
				c.add(BadAddress, e, v)
			} else if n != 0 {
				v = strings.ToLower(v)
				if radios[v] != nil {
					c.add(DupAddress, e, strings.TrimPrefix(v, "_0x"))
				}
				radios[v] = e
			}
		}
	}
}
