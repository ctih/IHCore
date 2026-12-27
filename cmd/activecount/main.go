// activecount estimates how many controllers are in use. Every controller fetches a small
// file of its own version once a day (update.ActiveName) and GitHub counts the downloads.
// Once a day a GitHub job (.github/workflows/active.yml) gives the counts to this program,
// which compares them with those of a week before. See docs/active.md.
//
//	gh api --paginate "repos/<owner>/<name>/releases?per_page=100" | activecount <directory>
//
// New installations fetch another file, once (update.FirstName): all its downloads together
// are the number of installations.
//
// Some programs on the internet fetch every file of every new release. They fetch the list
// of sources too, which no controller does, so its downloads are taken off.
//
// The directory keeps counts.json from one day to the next and gets the badges for the
// README, active.svg and installs.svg, and a README.md with the numbers for each version.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"ihc-fw/internal/brand"
	"ihc-fw/internal/update"
)

const (
	day    = 24 * time.Hour
	window = 7 * day
	least  = 20 * time.Hour // too little time before that to say anything
	keep   = 30 * day
)

// snapshot is what GitHub had counted at a time, for each version.
type snapshot struct {
	Time      time.Time      `json:"time"`
	Downloads map[string]int `json:"downloads"`
	First     map[string]int `json:"first,omitempty"`  // the file for new installations
	Others    map[string]int `json:"others,omitempty"` // downloads that are not by controllers
}

// installs is the number of installations so far.
func (s snapshot) installs() int {
	sum := 0
	for v, n := range s.First {
		sum += max(0, n-s.Others[v])
	}
	return sum
}

// readReleases reads GitHub's lists of releases, one after the other.
func readReleases(r io.Reader) (snapshot, error) {
	out := snapshot{Downloads: map[string]int{}, First: map[string]int{}, Others: map[string]int{}}
	d := json.NewDecoder(r)
	lists := 0
	for {
		var list []struct {
			Tag    string `json:"tag_name"`
			Draft  bool   `json:"draft"`
			Assets []struct {
				Name  string `json:"name"`
				Count int    `json:"download_count"`
			} `json:"assets"`
		}
		err := d.Decode(&list)
		if errors.Is(err, io.EOF) && lists > 0 {
			return out, nil
		}
		if err != nil {
			return out, fmt.Errorf("list of releases: %w", err)
		}
		lists++
		for _, rel := range list {
			v := strings.TrimPrefix(rel.Tag, "v")
			if rel.Draft || !update.Released(v) {
				continue
			}
			for _, a := range rel.Assets {
				switch a.Name {
				case update.ActiveName:
					out.Downloads[v] = a.Count
				case update.FirstName:
					out.First[v] = a.Count
				case update.SourcesName:
					out.Others[v] = a.Count
				}
			}
		}
	}
}

// estimate is the number of controllers for each version and together: downloads per day
// between the last snapshot and the one closest to a week before it.
type estimate struct {
	Known    bool
	Total    int
	Versions map[string]int
	Days     float64
}

func count(s []snapshot) estimate {
	if len(s) == 0 {
		return estimate{}
	}
	now := s[len(s)-1]
	var from *snapshot
	for i := range s[:len(s)-1] {
		age := now.Time.Sub(s[i].Time)
		if age < least {
			continue
		}
		if from == nil || (age-window).Abs() < (now.Time.Sub(from.Time)-window).Abs() {
			from = &s[i]
		}
	}
	if from == nil {
		return estimate{}
	}
	e := estimate{Known: true, Versions: map[string]int{}, Days: now.Time.Sub(from.Time).Hours() / 24}
	sum := 0.0
	for v, n := range now.Downloads {
		// a version that was not out then had none
		more, others := n-from.Downloads[v], now.Others[v]-from.Others[v]
		if _, out := from.Downloads[v]; out && from.Others == nil {
			others = 0 // the first snapshots do not have them
		}
		if per := float64(more-max(0, others)) / e.Days; per > 0 {
			sum += per
			if r := int(math.Round(per)); r > 0 {
				e.Versions[v] = r
			}
		}
	}
	e.Total = int(math.Round(sum))
	return e
}

// badge draws the two-part label known from other projects.
func badge(label, value string) string {
	const char, pad = 6.6, 12
	w := func(s string) int { return int(float64(len([]rune(s)))*char) + pad }
	a, b := w(label), w(value)
	return fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="20" role="img" aria-label="%s: %s">
<title>%[2]s: %[3]s</title>
<clipPath id="r"><rect width="%[1]d" height="20" rx="3"/></clipPath>
<g clip-path="url(#r)"><rect width="%[4]d" height="20" fill="#555"/><rect x="%[4]d" width="%[5]d" height="20" fill="#1a7f37"/></g>
<g fill="#fff" text-anchor="middle" font-family="Verdana,Geneva,DejaVu Sans,sans-serif" font-size="11">
<text x="%[6]d" y="14" textLength="%[7]d">%[2]s</text><text x="%[8]d" y="14" textLength="%[9]d">%[3]s</text></g></svg>
`, a+b, label, value, a, b, a/2, a-pad, a+b/2, b-pad)
}

func page(e estimate, s []snapshot, now time.Time) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Active controllers\n\n")
	if !e.Known {
		fmt.Fprintf(&b, "Counting has just begun. There is a number after one day.\n")
	} else {
		fmt.Fprintf(&b, "About **%d** controllers run %s, on average over the last %.0f days.\n\n", e.Total, brand.Name, math.Max(1, math.Round(e.Days)))
		var vs []string
		for v := range e.Versions {
			vs = append(vs, v)
		}
		sort.Slice(vs, func(i, j int) bool { return update.Newer(vs[i], vs[j]) })
		if len(vs) > 0 {
			fmt.Fprintf(&b, "| Version | Controllers |\n|---|---|\n")
			for _, v := range vs {
				fmt.Fprintf(&b, "| %s | %d |\n", v, e.Versions[v])
			}
			fmt.Fprintln(&b)
		}
	}
	last := s[len(s)-1]
	fmt.Fprintf(&b, "\n# Installations\n\n")
	if len(last.First) == 0 {
		fmt.Fprintf(&b, "Counted from the next version on.\n")
	} else {
		week := last.installs()
		for _, x := range s { // the newest one that is a week old
			if now.Sub(x.Time) >= window-day/2 {
				week = last.installs() - x.installs()
			}
		}
		fmt.Fprintf(&b, "**%d** in all, %d of them in the last 7 days.\n", last.installs(), max(0, week))
	}
	fmt.Fprintf(&b, "\nWritten by a daily job, last on %s. How it is counted, and what is not:\n[docs/active.md](../main/docs/active.md).\n", now.Format("2 January 2006"))
	return b.String()
}

func run(dir string, in io.Reader, now time.Time) (estimate, error) {
	got, err := readReleases(in)
	if err != nil {
		return estimate{}, err
	}
	var s []snapshot
	file := filepath.Join(dir, "counts.json")
	b, err := os.ReadFile(file)
	if err == nil {
		err = json.Unmarshal(b, &s) // damaged: stop, a person has to look
	}
	if err != nil && !os.IsNotExist(err) {
		return estimate{}, fmt.Errorf("%s: %w", file, err)
	}
	var kept []snapshot
	for _, x := range s {
		if age := now.Sub(x.Time); age > 0 && age <= keep {
			kept = append(kept, x)
		}
	}
	got.Time = now.UTC().Truncate(time.Second)
	if len(kept) > 0 { // a release that was deleted still had its installations
		old := kept[len(kept)-1]
		for v, n := range old.First {
			if _, ok := got.First[v]; !ok {
				got.First[v], got.Others[v] = n, old.Others[v]
			}
		}
	}
	kept = append(kept, got)
	e := count(kept)
	value := "counting"
	if e.Known {
		value = fmt.Sprint(e.Total)
	}
	installs := "counting"
	if len(got.First) > 0 {
		installs = fmt.Sprint(got.installs())
	}
	b, _ = json.MarshalIndent(kept, "", " ")
	for name, text := range map[string]string{
		"counts.json": string(b) + "\n", "active.svg": badge("active controllers", value), "README.md": page(e, kept, now),
		"installs.svg": badge("installs", installs),
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			return e, err
		}
	}
	return e, nil
}

func main() {
	if len(os.Args) != 2 {
		log.Fatal("usage: activecount <directory>   (GitHub's list of releases on standard input)")
	}
	e, err := run(os.Args[1], os.Stdin, time.Now())
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("known %v, %d controllers, %v\n", e.Known, e.Total, e.Versions)
}
