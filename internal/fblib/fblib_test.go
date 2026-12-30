package fblib

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const block = `<?xml version="1.0" encoding="ISO-8859-1"?>
<!DOCTYPE functionblock [
<!ELEMENT functionblock ANY><!ATTLIST functionblock id ID #REQUIRED name CDATA "" master_version CDATA "" note CDATA "">
<!ELEMENT inputs ANY><!ATTLIST inputs id ID #REQUIRED><!ELEMENT outputs ANY><!ATTLIST outputs id ID #REQUIRED>
<!ELEMENT settings ANY><!ATTLIST settings id ID #REQUIRED><!ELEMENT internalsettings ANY><!ATTLIST internalsettings id ID #REQUIRED>
<!ELEMENT programs ANY><!ATTLIST programs id ID #REQUIRED>
]>
<functionblock id="_0x128" name="T` + "\xe6" + `nd" master_version="b" note="x &amp; y"><inputs id="_0x223"/><outputs id="_0x324"/><settings id="_0x425"/><internalsettings id="_0x529"/><programs id="_0x626"/></functionblock>`

func TestLibrary(t *testing.T) {
	l := &Library{Dir: filepath.Join(t.TempDir(), "blocks")}
	if len(l.List()) != 0 {
		t.Fatal("not empty")
	}
	for _, name := range []string{"", "../..", strings.Repeat("x", 130)} {
		if l.Add(name, []byte(block)) == nil {
			t.Errorf("%q accepted", name)
		}
	}
	for _, bad := range []string{"", "<html/>", strings.Replace(block, `<programs id="_0x626"/>`, "", 1), strings.Replace(block, "_0x223", "_0x324", 1), strings.TrimSuffix(block, ">")} {
		if l.Add("bad.ifb", []byte(bad)) == nil {
			t.Errorf("accepted: %.60q", bad)
		}
	}
	for _, name := range []string{`..\1. Lys\a 100%.ifb`, "b.ifb", "b.ifb"} {
		if err := l.Add(name, []byte(block)); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 { // the second time from memory
		list := l.List()
		if len(list) != 2 || list[1].Folder != "1. Lys" || list[0].Folder != "" || list[1].Name != "T\u00e6nd" || list[1].Version != "b" || list[1].Note != "x & y" {
			t.Fatalf("%+v", list)
		}
		if b, err := l.Get(list[1].ID); err != nil || string(b) != block {
			t.Errorf("%v", err)
		}
	}
	for _, id := range []string{"", "..", "../blocks/b.ifb.gz", `..\x.gz`, "none.ifb.gz"} {
		if _, err := l.Get(id); err == nil {
			t.Errorf("%q given", id)
		}
		if l.Remove(id) == nil {
			t.Errorf("%q removed", id)
		}
	}
	if err := l.Remove(l.List()[0].ID); err != nil || len(l.List()) != 1 {
		t.Error("not removed")
	}
	if e, _ := os.ReadDir(l.Dir); len(e) != 1 {
		t.Errorf("%v", e)
	}
}
