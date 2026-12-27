package main

import (
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ihc-fw/internal/update"
)

// list is GitHub's answer for these versions and counts.
func list(counts map[string]int) string {
	var l []string
	for v, n := range counts {
		l = append(l, fmt.Sprintf(`{"tag_name":"v%s","draft":false,"assets":[{"name":"ihcore.img.xz","download_count":900},{"name":%q,"download_count":%d}]}`, v, update.ActiveName, n))
	}
	return "[" + strings.Join(l, ",") + "]"
}

func TestReadReleases(t *testing.T) {
	two := list(map[string]int{"0.6.2": 7}) + "\n" + list(map[string]int{"0.7.0-beta.1": 2}) // two pages
	draft := `[{"tag_name":"v0.9.0","draft":true,"assets":[{"name":"` + update.ActiveName + `","download_count":5}]},
		{"tag_name":"test","assets":[{"name":"` + update.ActiveName + `","download_count":5}]},
		{"tag_name":"v0.6.1","assets":[{"name":"ihcore.img.xz","download_count":5}]}]`
	got, err := readReleases(strings.NewReader(two + draft))
	if err != nil || len(got.Downloads) != 2 || got.Downloads["0.6.2"] != 7 || got.Downloads["0.7.0-beta.1"] != 2 {
		t.Errorf("%v %v", got, err)
	}
	for _, bad := range []string{"", "x", `{"message":"rate limit"}`, two + "["} {
		if _, err := readReleases(strings.NewReader(bad)); err == nil {
			t.Errorf("accepted: %q", bad)
		}
	}
}

// Ten controllers, each fetching the file of its version once a day.
func TestCount(t *testing.T) {
	dir := t.TempDir()
	start := time.Date(2027, 1, 1, 4, 23, 0, 0, time.UTC)
	n := map[string]int{"0.6.2": 0}
	read := func(name string) string { b, _ := os.ReadFile(filepath.Join(dir, name)); return string(b) }
	var e estimate
	for d := range 40 {
		var err error
		// the job does not run at the same minute every day
		at := start.Add(time.Duration(d)*day + time.Duration(d%3)*20*time.Minute)
		if e, err = run(dir, strings.NewReader(list(n)), at); err != nil {
			t.Fatal(err)
		}
		switch {
		case d == 0:
			if e.Known || !strings.Contains(read("active.svg"), "counting") || !strings.Contains(read("README.md"), "just begun") {
				t.Errorf("first day: %+v", e)
			}
		case e.Total != 10:
			t.Errorf("day %d: %+v", d, e)
		}
		if d < 20 {
			n["0.6.2"] += 10
		} else { // seven of them have been updated
			n["0.6.2"] += 3
			n["0.7.0"] += 7
		}
	}
	if e.Versions["0.6.2"] != 3 || e.Versions["0.7.0"] != 7 || e.Days < 6.5 || e.Days > 7.5 {
		t.Errorf("at the end: %+v", e)
	}
	if p := read("README.md"); !strings.Contains(p, "**10**") || strings.Index(p, "| 0.7.0 | 7 |") > strings.Index(p, "| 0.6.2 | 3 |") || !strings.Contains(p, "| 0.7.0 | 7 |") {
		t.Errorf("page:\n%s", p)
	}
	svg := read("active.svg")
	if !strings.Contains(svg, "active controllers: 10") || strings.Contains(svg, "%!") {
		t.Errorf("badge: %s", svg)
	}
	for d := xml.NewDecoder(strings.NewReader(svg)); ; {
		if _, err := d.Token(); err == io.EOF {
			break
		} else if err != nil {
			t.Fatalf("badge: %v", err)
		}
	}
	if c := strings.Count(read("counts.json"), `"time"`); c > 32 {
		t.Errorf("%d snapshots are kept", c)
	}
}

func TestCountOdd(t *testing.T) {
	t0 := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	at := func(h int, n map[string]int) snapshot {
		return snapshot{Time: t0.Add(time.Duration(h) * time.Hour), Downloads: n}
	}
	if count(nil).Known || count([]snapshot{at(0, nil), at(3, map[string]int{"1.0.0": 5})}).Known {
		t.Error("a number after three hours")
	}
	// a release was made anew: its count began again
	e := count([]snapshot{at(0, map[string]int{"1.0.0": 50}), at(24, map[string]int{"1.0.0": 5})})
	if !e.Known || e.Total != 0 || len(e.Versions) != 0 {
		t.Errorf("%+v", e)
	}
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "counts.json"), []byte("[{"), 0o644)
	if _, err := run(dir, strings.NewReader("[]"), t0); err == nil {
		t.Error("damaged counts are overwritten")
	}
}

// Every release gets a few downloads of all its files from automatic programs.
func TestOthers(t *testing.T) {
	dir := t.TempDir()
	start := time.Date(2027, 1, 1, 4, 23, 0, 0, time.UTC)
	rel := func(v string, active, first, others int) string {
		f := ""
		if first >= 0 {
			f = fmt.Sprintf(`{"name":%q,"download_count":%d},`, update.FirstName, first+others)
		}
		return fmt.Sprintf(`[{"tag_name":"v%s","assets":[%s{"name":%q,"download_count":%d},{"name":%q,"download_count":%d}]}]`,
			v, f, update.ActiveName, active+others, update.SourcesName, others)
	}
	read := func(name string) string { b, _ := os.ReadFile(filepath.Join(dir, name)); return string(b) }
	step := func(d int, l ...string) estimate {
		t.Helper()
		e, err := run(dir, strings.NewReader(strings.Join(l, "\n")), start.Add(time.Duration(d)*day))
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	// a snapshot from before the others were known
	os.WriteFile(filepath.Join(dir, "counts.json"), []byte(`[{"time":"2026-12-31T04:23:00Z","downloads":{"0.6.2":4}}]`), 0o644)
	if e := step(0, rel("0.6.2", 4, -1, 2)); e.Total != 2 || !strings.Contains(read("installs.svg"), "installs: counting") {
		t.Errorf("first: %+v", e)
	}
	step(1, rel("0.6.2", 6, -1, 2), rel("0.7.0", 0, 0, 3))
	if s := read("installs.svg"); !strings.Contains(s, "installs: 0<") {
		t.Error("automatic downloads are installations:", s)
	}
	if e := step(2, rel("0.6.2", 6, -1, 2), rel("0.7.0", 2, 5, 3)); e.Versions["0.7.0"] != 1 || e.Total != 2 {
		t.Errorf("%+v", e) // two controllers for two days, one with the new version now
	}
	if p := read("README.md"); !strings.Contains(p, "**5** in all, 5 of them") {
		t.Error(p)
	}
	step(9, rel("0.7.0", 9, 5, 3), rel("0.8.0", 9, 2, 1))
	if p := read("README.md"); !strings.Contains(p, "**7** in all, 2 of them") {
		t.Error(p)
	}
	step(10, rel("0.8.0", 9, 2, 1)) // 0.7.0 was deleted
	if s := read("installs.svg"); !strings.Contains(s, "installs: 7<") {
		t.Error(s)
	}
}

// The release and the daily job name the file and this program themselves.
func TestWorkflows(t *testing.T) {
	for file, want := range map[string]string{"image.yml": update.ActiveName, "./image.yml": update.FirstName, "../workflows/image.yml": update.SourcesName, "active.yml": "./cmd/activecount", "./active.yml": "installs.svg"} {
		b, err := os.ReadFile(filepath.Join("..", "..", ".github", "workflows", file))
		if err != nil || !strings.Contains(string(b), want) {
			t.Errorf("%s does not have %s: %v", file, want, err)
		}
	}
}
