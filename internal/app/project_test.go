package app

import (
	"bytes"
	"compress/gzip"
	"os"
	"strings"
	"testing"

	"ihc-fw/internal/config"
)

const sampleVis = `<?xml version="1.0" encoding="ISO-8859-1"?>` +
	`<utcs_project version_major="3" version_minor="0">` +
	`<groups><group id="_0x10" name="Stue" icon="_0x15" note="Stue">` +
	`<product_dataline id="_0x20" position="Loft">` +
	`<outputs>` +
	`<dataline_output id="_0x1eff5b" name="Udgang" address_dataline="0x21"/>` +
	`<dataline_output id="_0x1eff5c" address_dataline="0x22"/>` +
	`</outputs></product_dataline></group></groups></utcs_project>`

func TestPatchName_replace(t *testing.T) {
	out, err := patchName(sampleVis, 0x1eff5b, "Stue lys")
	if err != nil {
		t.Fatalf("patch: %v", err)
	}
	if !contains(out, `id="_0x1eff5b" name="Stue lys" address_dataline="0x21"`) {
		t.Fatalf("name not replaced in place:\n%s", out)
	}
	// Other elements untouched.
	if !contains(out, `id="_0x1eff5c" address_dataline="0x22"`) {
		t.Fatalf("sibling element changed:\n%s", out)
	}
}

func TestPatchName_insertWhenMissing(t *testing.T) {
	out, err := patchName(sampleVis, 0x1eff5c, "Ny udgang")
	if err != nil {
		t.Fatalf("patch: %v", err)
	}
	if !contains(out, `<dataline_output name="Ny udgang" id="_0x1eff5c"`) {
		t.Fatalf("name not inserted:\n%s", out)
	}
}

func TestPatchName_escapesAndNonASCII(t *testing.T) {
	out, err := patchName(sampleVis, 0x1eff5b, `Bad <&"> Café`)
	if err != nil {
		t.Fatalf("patch: %v", err)
	}
	// < & " escaped; é is one byte, as in the rest of the file.
	if !contains(out, `name="Bad &lt;&amp;&quot;&gt; Caf`+"\xe9\"") {
		t.Fatalf("escaping wrong:\n%q", out)
	}
	out, err = patchName(sampleVis, 0x1eff5b, "5 \u20ac")
	if err != nil || !contains(out, `name="5 &#8364;"`) {
		t.Errorf("a letter that ISO-8859-1 does not have: %v %q", err, out)
	}
	out, err = patchName(strings.Replace(sampleVis, "ISO-8859-1", "UTF-8", 1), 0x1eff5b, "Caf\u00e9")
	if err != nil || !contains(out, `name="Caf&#233;"`) {
		t.Errorf("another encoding: %v %q", err, out)
	}
}

func TestPatchName_notFound(t *testing.T) {
	if _, err := patchName(sampleVis, 0x999999, "x"); err == nil {
		t.Fatal("expected not-found error")
	}
}

func TestPatchName_refusesNonResource(t *testing.T) {
	// _0x20 is a product
	if _, err := patchName(sampleVis, 0x20, "x"); err == nil {
		t.Fatal("expected refusal to rename a product")
	}
}

func TestPatchName_room(t *testing.T) {
	want := strings.Replace(sampleVis, `name="Stue" icon="_0x15" note="Stue"`, "name=\"K\xf8kken\" icon=\"_0x15\" note=\"K\xf8kken\"", 1)
	if out, err := patchName(sampleVis, 0x10, "K\u00f8kken"); err != nil || out != want {
		t.Errorf("%v %q", err, out)
	}
	own := strings.Replace(sampleVis, `note="Stue"`, `note="mod haven"`, 1)
	if out, err := patchName(own, 0x10, "Hall"); err != nil || out != strings.Replace(own, `name="Stue"`, `name="Hall"`, 1) {
		t.Errorf("own note: %v %q", err, out)
	}
	for _, bad := range []string{"", "a\x01", "a\uffff"} {
		if _, err := patchName(sampleVis, 0x10, bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

// A room is renamed in the project file; the page shows it at once, all else after a
// restart.
func TestProjectRename(t *testing.T) {
	doc := strings.Replace(sampleVis, "</groups>", `<group id="_0x11" name="Stue" note="Stue"><product_dataline id="_0x21" position="Loft"><dataline_output id="_0x1eff5d" name="Udgang" address_dataline="0x23"/></product_dataline><functionblock id="_0x22" name="Lys"><programs><program_simple id="_0x23"><events><event id="_0x24"><resource_timer id="_0x25" name="x"/></event></events></program_simple></programs></functionblock></group></groups>`, 1)
	p, err := parseProject(doc)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	a := &App{cfg: config.Default(), proj: p, storage: dir}
	var gz bytes.Buffer
	w := gzip.NewWriter(&gz)
	w.Write([]byte(doc))
	w.Close()
	if err := os.WriteFile(a.projectFile(), gz.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if v := a.projectView().(projView); len(v.Rooms) != 2 || v.Changed || v.Rooms[1].ID != 0x11 || len(v.Rooms[1].Products) != 2 {
		t.Fatalf("two rooms with the same name: %+v", v)
	}
	long := strings.Repeat("\u00f8", 130)
	for id, name := range map[int]string{0x11: " K\u00f8kken\n", 0x1eff5b: long} {
		if err := a.projectRename(id, name); err != nil {
			t.Fatal(err)
		}
	}
	if a.projectRename(0x10, "  ") == nil || a.projectRename(0x20, "x") == nil {
		t.Error("accepted")
	}
	v := a.projectView().(projView)
	if !v.Changed || v.Rooms[0].Name != "Stue" || v.Rooms[1].Name != "K\u00f8kken" || v.Rooms[0].Products[0].Resources[0].Name != long[:240] {
		t.Errorf("%+v", v)
	}
	raw, err := a.projectRaw()
	if err != nil {
		t.Fatal(err)
	}
	if p, err = parseProject(raw); err != nil {
		t.Fatal(err)
	}
	if r := p.Resources; r[0].Room != "Stue" || r[0].Name != long[:240] || r[2].Room != "K\u00f8kken" || r[2].Group != 0x11 {
		t.Errorf("%+v", r)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
