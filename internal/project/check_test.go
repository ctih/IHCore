package project

import (
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func sampleDoc(t testing.TB) string {
	t.Helper()
	b, err := os.ReadFile("testdata/sample.xml")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestCheckSample(t *testing.T) {
	doc := sampleDoc(t)
	if l := Check(doc); len(l) != 0 {
		t.Fatalf("%v", l)
	}
	p, err := Parse(strings.NewReader(doc))
	if err != nil || len(p.Programs) < 30 || len(p.Links) < 20 {
		t.Fatalf("%v, %+v", err, p)
	}
}

// A new project from the editor.
func TestCheckEmpty(t *testing.T) {
	b, err := os.ReadFile("testdata/empty.xml")
	if err != nil {
		t.Fatal(err)
	}
	if l := Check(string(b)); len(l) != 0 {
		t.Fatalf("%v", l)
	}
	p, err := Parse(strings.NewReader(string(b)))
	if err != nil || p.Customer != "Test" || len(p.Resources) != 1 {
		t.Fatalf("%v, %+v", err, p)
	}
}

// Every rule: one mistake in a good project is found, and it is named.
func TestCheckRefuses(t *testing.T) {
	doc := sampleDoc(t)
	first := func(pattern string) string { // the text of the first match
		m := regexp.MustCompile(pattern).FindString(doc)
		if m == "" {
			t.Fatalf("%s is not in the sample", pattern)
		}
		return m
	}
	idOf := func(s string) string { return regexp.MustCompile(`_0x[0-9a-f]+`).FindString(s) }
	room := first(`<group id="[^"]*" name="Hall"`)
	out := first(`<dataline_output id="[^>]*>`)
	link := first(`<link_from_resource [^>]*/>`)
	relay := first(`<scene_dimmer [^>]*/>`)
	radio := first(`(?s)<product_airlink .*</product_airlink>`)
	last := first(`last_unique_id="[^"]*"`)
	inputs := first(`(?s)<inputs .*?</inputs>`)
	set := func(s, name, v string) string { // with another value of an attribute
		return regexp.MustCompile(` `+name+`="[^"]*"`).ReplaceAllString(s, " "+name+`="`+v+`"`)
	}
	event, start := first(`<event [^>]*method="_0x14"`), first(`<action [^>]*method="_0xbe"`)
	compared := first(`<condition [^>]*link2="[^>]*>`)
	branch, light := first(`<case_action [^>]*>`), first(`<resource_output [^>]*>`)
	for name, c := range map[string]struct{ code, old, new string }{
		"not a project":        {BadFile, "<utcs_project version_major", "<other version_major"},
		"cut off":              {BadFile, "</utcs_project>", ""},
		"half an element":      {BadFile, "</groups>", ""},
		"a broken value":       {BadFile, `name="Hall"`, `name="Hall & more"`},
		"text in between":      {BadFile, "</groups>", "</groups>text"},
		"an attribute twice":   {BadFile, `name="Hall"`, `name="Hall" name="Hall"`},
		"an unknown type":      {BadTag, "</groups>", `</groups><something id="_0x99"/>`},
		"a room in a block":    {BadPlace, inputs, inputs + `<group id="_0x732" name="x"/>`},
		"an unknown attribute": {BadAttr, room, room + ` colour="red"`},
		"a wrong value":        {BadAttr, out, strings.Replace(out, " address", ` type="lamp" address`, 1)},
		"no id":                {BadAttr, room, `<group name="Hall"`},
		"an id of no type":     {BadID, room, strings.Replace(room, idOf(room), "_0x5aff", 1)},
		"not an id":            {BadID, room, strings.Replace(room, idOf(room), "room", 1)},
		"an id twice":          {DupID, room, strings.Replace(room, idOf(room), idOf(first(`<group id="[^"]*" name="Bath`)), 1)},
		"a low count":          {BadCount, last, `last_unique_id="_0x5"`},
		"half a link":          {BadLink, link, ""},
		"a link to nothing":    {BadLink, link, regexp.MustCompile(` link="[^"]*"`).ReplaceAllString(link, ` link="_0x7ff2c"`)},
		"half a scene":         {BadLink, relay, ""},
		"an action on nothing": {BadRef, first(`<action [^>]*link1="[^"]*"`), regexp.MustCompile(`link1="[^"]*"`).ReplaceAllString(first(`<action [^>]*link1="[^"]*"`), `link1="_0x7ff12"`)},
		"a scene of another":   {BadScene, first(`scene_resource="[^"]*"/?>\s*<scene_dimmer`), regexp.MustCompile(`"[^"]*"`).ReplaceAllString(first(`scene_resource="[^"]*"/?>\s*<scene_dimmer`), `"`+idOf(out)+`"`)},
		"an address too high":  {BadAddress, `address_dataline="_0x1"`, `address_dataline="_0x81"`},
		"two on one output":    {DupAddress, first(`<dataline_output [^>]*address_dataline="_0x2"`), strings.Replace(first(`<dataline_output [^>]*address_dataline="_0x2"`), `"_0x2"`, `"_0x1"`, 1)},
		"one wireless twice":   {DupAddress, radio, radio + again(radio)},
		"a block without part": {BadBlock, inputs, ""},
		"no such event":        {BadMethod, event, set(event, "method", "_0x15")},
		"an action on another": {BadMethod, start, set(start, "link1", idOf(light))},
		"an action on none":    {BadMethod, start, start[:strings.Index(start, " link1=")] + ` method="_0xbe"`},
		"compared with none":   {BadMethod, compared, regexp.MustCompile(` link2="[^"]*"`).ReplaceAllString(compared, "")},
		"compared with a lamp": {BadMethod, compared, set(compared, "link2", idOf(light))},
		"a case of a lamp":     {BadMethod, branch, set(branch, "value", idOf(light))},
	} {
		if strings.Count(doc, c.old) == 0 || c.old == c.new {
			t.Fatalf("%s: nothing to change", name)
		}
		bad := strings.Replace(doc, c.old, c.new, 1)
		list := Check(bad)
		found := false
		for _, p := range list {
			found = found || p.Code == c.code
		}
		if !found {
			t.Errorf("%s: %v", name, list)
			continue
		}
		if refused, _ := CheckChange(bad, func() []Problem { return Check(doc) }); len(refused) == 0 {
			t.Errorf("%s: not refused", name)
		}
		// what was wrong before does not stop other changes, except in a file that cannot be read
		refused, known := CheckChange(strings.Replace(bad, `name="Bath`, `name="Big bath`, 1), func() []Problem { return Check(bad) })
		if c.code != BadFile && (len(refused) != 0 || len(known) == 0) || c.code == BadFile && len(refused) == 0 {
			t.Errorf("%s, known before: %v, %v", name, refused, known)
		}
	}
	if l := Check(strings.Replace(doc, `name="Hall"`, `name="Hall" colour="x"`, 1)); len(l) != 1 || l[0].Where != "Hall" || l[0].What != "colour" || l[0].ID == 0 {
		t.Errorf("the place is not named: %+v", l)
	}
}

// again gives every id in a piece of a project another number.
func again(s string) string {
	return regexp.MustCompile(`"_0x([0-9a-f]+)([0-9a-f]{2})"`).ReplaceAllStringFunc(s, func(m string) string {
		if len(m) > 12 { // the serial number
			return m
		}
		n, _ := strconv.ParseInt(m[4:len(m)-1], 16, 64)
		if n < 0x1000 { // an icon or an address
			return m
		}
		return `"_0x` + strconv.FormatInt(n+0x100000, 16) + `"`
	})
}

// The editor and the check have the same list of types.
func TestTypesOfTheEditor(t *testing.T) {
	b, err := os.ReadFile("../web/editor/vis.js")
	if err != nil {
		t.Fatal(err)
	}
	_, s, _ := strings.Cut(string(b), "export const TYPE = {")
	s, _, _ = strings.Cut(s, "}")
	n := 0
	for _, m := range regexp.MustCompile(`(\w+): 0x([0-9a-f]+)`).FindAllStringSubmatch(s, -1) {
		if v, _ := strconv.ParseInt(m[2], 16, 32); idTypes[m[1]] != int(v) {
			t.Errorf("%s: %s in the editor, %x here", m[1], m[2], idTypes[m[1]])
		}
		n++
	}
	if n != len(idTypes) {
		t.Errorf("%d types in the editor, %d here", n, len(idTypes))
	}
}

// The editor offers the events, conditions and actions that are known here, no others.
func TestMethodsOfTheEditor(t *testing.T) {
	b, err := os.ReadFile("../web/editor/methods.js")
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, l := range methodTable {
		if want := fmt.Sprintf("\n  %s: ['%s', '%s', '%s'],", l.class, l.events, l.conditions, l.actions); !strings.Contains(strings.ReplaceAll(s, "\r", ""), want) {
			t.Errorf("not in the editor: %s", want)
		}
	}
	for tag, class := range methodClass {
		if !strings.Contains(s, tag+": '"+class+"'") {
			t.Errorf("%s is not %s in the editor", tag, class)
		}
	}
	if !strings.Contains(s, "CASES = ['"+strings.Join(caseTypes, "', '")+"']") {
		t.Error("other types for a case")
	}
	if n := len(regexp.MustCompile(`(?m)^  \w+: \['`).FindAllString(s, -1)); n != len(methodTable) {
		t.Errorf("%d lines in the editor, %d here", n, len(methodTable))
	}
}

func BenchmarkCheck(b *testing.B) {
	doc := sampleDoc(b)
	for b.Loop() {
		Check(doc)
	}
}
