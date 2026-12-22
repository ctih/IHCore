package app

import "testing"

const sampleVis = `<?xml version="1.0" encoding="ISO-8859-1"?>` +
	`<utcs_project version_major="3" version_minor="0">` +
	`<groups><group id="_0x10" name="Stue">` +
	`<product_dataline id="_0x20" position="Loft">` +
	`<outputs>` +
	`<dataline_output id="_0x1eff5b" name="Udgang" address_dataline="0x21"/>` +
	`<dataline_output id="_0x1eff5c" address_dataline="0x22"/>` +
	`</outputs></product_dataline></group></groups></utcs_project>`

func TestPatchResourceName_replace(t *testing.T) {
	out, err := patchResourceName(sampleVis, 0x1eff5b, "Stue lys")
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

func TestPatchResourceName_insertWhenMissing(t *testing.T) {
	out, err := patchResourceName(sampleVis, 0x1eff5c, "Ny udgang")
	if err != nil {
		t.Fatalf("patch: %v", err)
	}
	if !contains(out, `<dataline_output name="Ny udgang" id="_0x1eff5c"`) {
		t.Fatalf("name not inserted:\n%s", out)
	}
}

func TestPatchResourceName_escapesAndNonASCII(t *testing.T) {
	out, err := patchResourceName(sampleVis, 0x1eff5b, `Bad <&"> Café`)
	if err != nil {
		t.Fatalf("patch: %v", err)
	}
	// < & " escaped; é (U+00E9) emitted as a numeric reference; output ASCII.
	if !contains(out, `name="Bad &lt;&amp;&quot;&gt; Caf&#233;"`) {
		t.Fatalf("escaping wrong:\n%s", out)
	}
	for i := 0; i < len(out); i++ {
		if out[i] >= 0x80 {
			t.Fatalf("non-ASCII byte produced at %d", i)
		}
	}
}

func TestPatchResourceName_notFound(t *testing.T) {
	if _, err := patchResourceName(sampleVis, 0x999999, "x"); err == nil {
		t.Fatal("expected not-found error")
	}
}

func TestPatchResourceName_refusesNonResource(t *testing.T) {
	// _0x10 is a <group> (room), _0x20 a product — neither is renameable here.
	if _, err := patchResourceName(sampleVis, 0x10, "x"); err == nil {
		t.Fatal("expected refusal to rename a group")
	}
	if _, err := patchResourceName(sampleVis, 0x20, "x"); err == nil {
		t.Fatal("expected refusal to rename a product")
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
