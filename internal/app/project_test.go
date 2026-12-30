package app

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io/fs"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"ihc-fw/internal/project"
)

func sampleProject(t *testing.T) (*App, string) {
	t.Helper()
	b, err := os.ReadFile("../project/testdata/sample.xml")
	if err != nil {
		t.Fatal(err)
	}
	a, _ := newApp(t)
	if err := a.projectSave(string(b)); err != nil {
		t.Fatal(err)
	}
	a.startRev = a.nowRev
	return a, string(b)
}

// The first project can be made on the page: there is none before it.
func TestFirstProject(t *testing.T) {
	b, err := os.ReadFile("../project/testdata/empty.xml")
	if err != nil {
		t.Fatal(err)
	}
	a, _ := newApp(t)
	if _, _, err := a.projectGz(); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	if r, err := a.projectEdit("0123", b); err != nil || !r.Conflict {
		t.Errorf("%+v %v", r, err)
	}
	r, err := a.projectEdit("", b)
	if err != nil || !r.OK || !a.projectChanged() {
		t.Fatalf("%+v %v", r, err)
	}
	if raw, err := a.projectRaw(); err != nil || raw != string(b) {
		t.Errorf("not what was sent: %v", err)
	}
}

func TestProjectEdit(t *testing.T) {
	a, doc := sampleProject(t)
	_, base, err := a.projectGz()
	if err != nil || base == "" || a.projectChanged() {
		t.Fatalf("%q %v", base, err)
	}
	changed := strings.Replace(doc, `name="Hall"`, `name="Entry"`, 1)
	res, err := a.projectEdit(base, []byte(changed))
	if err != nil || !res.OK || res.Rev == base || !a.projectChanged() {
		t.Fatalf("%+v %v", res, err)
	}
	if raw, err := a.projectRaw(); err != nil || raw != changed {
		t.Fatalf("not what was sent: %v", err)
	}
	// from the project before: someone else was faster
	if r, err := a.projectEdit(base, []byte(doc)); err != nil || !r.Conflict || r.OK {
		t.Errorf("%+v %v", r, err)
	}
	// a mistake is named, and nothing is written
	bad := regexp.MustCompile(`(<dataline_output [^>]*address_dataline=)"_0x2"`).ReplaceAllString(changed, `$1"_0x1"`)
	r, err := a.projectEdit(res.Rev, []byte(bad))
	if err != nil || r.OK || len(r.Problems) != 1 || r.Problems[0].Code != project.DupAddress || r.Problems[0].Where == "" {
		t.Errorf("%+v %v", r, err)
	}
	for _, body := range []string{"", "<html>", `<utcs_project/>`} {
		if r, err := a.projectEdit(res.Rev, []byte(body)); err == nil && (r.OK || len(r.Problems) == 0) {
			t.Errorf("%q accepted", body)
		}
	}
	if raw, _ := a.projectRaw(); raw != changed {
		t.Error("a refused project was written")
	}
	// a project without anything to control
	none := regexp.MustCompile(`(?s)(<groups [^>]*>).*</groups>`).ReplaceAllString(changed, "$1</groups>")
	if r, err := a.projectEdit(res.Rev, []byte(none)); !errors.Is(err, errNothing) {
		t.Errorf("an empty project: %+v %v", r, err)
	}
	// the browser sends it compressed, and it is stored as it came
	var gz bytes.Buffer
	zw := gzip.NewWriter(&gz)
	_, _ = zw.Write([]byte(strings.Replace(doc, `name="Hall"`, `name="Lobby"`, 1)))
	_ = zw.Close()
	res, err = a.projectEdit(res.Rev, gz.Bytes())
	if err != nil || !res.OK {
		t.Fatalf("%+v %v", res, err)
	}
	if b, _ := os.ReadFile(a.projectFile()); !bytes.Equal(b, gz.Bytes()) {
		t.Error("not stored as it was sent")
	}
	if r, err := a.projectEdit(res.Rev, gz.Bytes()[:gz.Len()/2]); err == nil && r.OK {
		t.Error("half a file was accepted")
	}
	// back to what is running: no restart needed any more
	if r, err := a.projectEdit(res.Rev, []byte(doc)); err != nil || !r.OK || a.projectChanged() {
		t.Errorf("%+v %v", r, err)
	}
}

func TestProjectVersions(t *testing.T) {
	a, doc := sampleProject(t)
	at := time.Now().Add(-time.Hour)
	name := func(i int) string {
		return strings.Replace(doc, `name="Hall"`, `name="Hall `+string(rune('A'+i))+`"`, 1)
	}
	for i := range 14 {
		at = at.Add(time.Minute)
		if err := os.Chtimes(a.projectFile(), at, at); err != nil {
			t.Fatal(err)
		}
		_, rev, _ := a.projectGz()
		if r, err := a.projectEdit(rev, []byte(name(i))); err != nil || !r.OK {
			t.Fatalf("%+v %v", r, err)
		}
	}
	list := a.versions()
	if len(list) != keepVersions || list[0].Time.Unix() != at.Unix() || !list[0].Time.After(list[1].Time) {
		t.Fatalf("%+v", list)
	}
	read := func(id string) string {
		gz, err := a.projectVersion(id)
		if err != nil {
			t.Fatal(err)
		}
		s, err := gunzip(gz)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	if read(list[0].ID) != name(12) || read(list[9].ID) != name(3) {
		t.Error("not the last ones")
	}
	// going back keeps what was there, so one can go forward again
	if err := a.projectRestore(list[9].ID); err != nil {
		t.Fatal(err)
	}
	if raw, _ := a.projectRaw(); raw != name(3) {
		t.Error("not restored")
	}
	if l := a.versions(); len(l) != keepVersions || read(l[0].ID) != name(13) {
		t.Errorf("%+v", l)
	}
	for _, id := range []string{"", "1", "../ihcproject", "x"} {
		if _, err := a.projectVersion(id); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%q: %v", id, err)
		}
		if a.projectRestore(id) == nil {
			t.Errorf("%q restored", id)
		}
	}
	// a file that was damaged is not taken, and at the start the newest version is
	_ = os.WriteFile(a.versionFile("5"), []byte("x"), 0o644)
	if a.projectRestore("5") == nil {
		t.Error("a damaged version was restored")
	}
	if l := EarlierProjects(a.storage); len(l) != keepVersions+2 || l[0] != a.versionFile(a.versions()[0].ID) || !strings.HasSuffix(l[len(l)-1], ".bak") {
		t.Errorf("%v", l)
	}
}
