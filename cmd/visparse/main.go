// Command visparse parses an IHC project file (ihcproject.gz or the raw
// utcs_project .xml) with internal/project and prints the resource model: meta,
// counts by kind, link count, and sample friendly names. With a second arg it
// writes an id -> {name,kind,room,product} JSON map (what the HA bridge needs
// for friendly entity names).
//
// Usage: visparse <project.gz|.xml> [out.json]
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"

	"ihc-fw/internal/project"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: visparse <project.gz|.xml> [out.json]")
		os.Exit(2)
	}
	path := os.Args[1]

	f, err := os.Open(path)
	if err != nil {
		fmt.Printf("open ERROR: %v\n", err)
		os.Exit(1)
	}
	defer f.Close()

	var p *project.Project
	if strings.HasSuffix(strings.ToLower(path), ".gz") {
		p, err = project.ParseGzip(f)
	} else {
		p, err = project.Parse(f)
	}
	if err != nil {
		fmt.Printf("parse ERROR: %v\n", err)
		os.Exit(1)
	}

	fmt.Printf("project: visual %d.%d  customer=%q installer=%q\n",
		p.VisualMajor, p.VisualMinor, p.Customer, p.Installer)
	fmt.Printf("resources: %d   links: %d\n\n", len(p.Resources), len(p.Links))

	// Counts by kind.
	counts := map[string]int{}
	for _, r := range p.Resources {
		counts[r.Kind]++
	}
	kinds := make([]string, 0, len(counts))
	for k := range counts {
		kinds = append(kinds, k)
	}
	sort.Slice(kinds, func(i, j int) bool { return counts[kinds[i]] > counts[kinds[j]] })
	fmt.Println("resources by kind:")
	for _, k := range kinds {
		fmt.Printf("  %5d  %s\n", counts[k], k)
	}

	// Sample friendly names for the HA-relevant physical I/O.
	sampleKind(p, "dataline_output", 8)
	sampleKind(p, "dataline_input", 6)
	sampleKind(p, "resource_output", 4)

	// Optional JSON map.
	if len(os.Args) > 2 {
		type entry struct {
			Name     string `json:"name"`
			Kind     string `json:"kind"`
			Room     string `json:"room"`
			Product  string `json:"product"`
			Friendly string `json:"friendly"`
		}
		m := make(map[string]entry, len(p.Resources))
		for _, r := range p.Resources {
			m[fmt.Sprintf("%d", r.ID)] = entry{r.Name, r.Kind, r.Room, r.Product, r.FriendlyName()}
		}
		b, _ := json.MarshalIndent(m, "", "  ")
		if err := os.WriteFile(os.Args[2], b, 0o644); err != nil {
			fmt.Printf("write json ERROR: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("\nwrote %d entries to %s\n", len(m), os.Args[2])
	}
}

func sampleKind(p *project.Project, kind string, n int) {
	fmt.Printf("\nsample %s (friendly names):\n", kind)
	shown := 0
	for _, r := range p.Resources {
		if r.Kind != kind {
			continue
		}
		fmt.Printf("  id=%-9d %s\n", r.ID, r.FriendlyName())
		if shown++; shown >= n {
			break
		}
	}
	if shown == 0 {
		fmt.Println("  (none)")
	}
}
