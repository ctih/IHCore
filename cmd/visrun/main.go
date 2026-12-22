// Command visrun loads a real IHC project, builds the native logic engine from
// it, and simulates input presses to show the function-block logic computing
// outputs — no controller or hardware involved.
//
// Usage:
//
//	visrun <project.gz|.xml>            # auto-scan: find inputs that drive outputs
//	visrun <project.gz|.xml> <id>      # verbosely pulse one input (decimal id)
package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"ihc-fw/internal/engine"
	"ihc-fw/internal/project"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: visrun <project.gz|.xml> [input-id]")
		os.Exit(2)
	}
	p, err := loadProject(os.Args[1])
	if err != nil {
		fmt.Printf("load ERROR: %v\n", err)
		os.Exit(1)
	}
	names := map[int]string{}
	var inputs, outputs []int
	for _, r := range p.Resources {
		names[r.ID] = r.FriendlyName()
		if r.Kind == "dataline_input" {
			inputs = append(inputs, r.ID)
		}
		if r.Kind == "dataline_output" {
			outputs = append(outputs, r.ID)
		}
	}
	fmt.Printf("project: %d resources, %d links, %d programs; %d wired inputs, %d wired outputs\n\n",
		len(p.Resources), len(p.Links), len(p.Programs), len(inputs), len(outputs))

	if len(os.Args) > 2 {
		id, _ := strconv.Atoi(os.Args[2])
		verbosePulse(p, names, id)
		return
	}
	autoScan(p, names, inputs, outputs)
}

func loadProject(path string) (*project.Project, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if strings.HasSuffix(strings.ToLower(path), ".gz") {
		return project.ParseGzip(f)
	}
	return project.Parse(f)
}

// outputsOn returns the set of wired-output ids currently ON.
func outputsOn(e *engine.Engine, outputs []int) map[int]bool {
	on := map[int]bool{}
	for _, id := range outputs {
		if r := e.Get(id); r != nil && r.Value() == engine.On {
			on[id] = true
		}
	}
	return on
}

// autoScan presses each wired input (on a fresh engine) and reports which ones
// drive a wired output to change — i.e. real input→logic→output chains.
func autoScan(p *project.Project, names map[int]string, inputs, outputs []int) {
	fmt.Println("auto-scan: pressing each wired input, looking for wired-output changes...")
	hits := 0
	for _, in := range inputs {
		e := engine.BuildFromProject(p)
		before := outputsOn(e, outputs)
		e.Request(in, engine.On)
		e.Request(in, engine.Off)
		after := outputsOn(e, outputs)

		var changed []int
		for _, o := range outputs {
			if before[o] != after[o] {
				changed = append(changed, o)
			}
		}
		if len(changed) == 0 {
			continue
		}
		hits++
		if hits <= 12 {
			fmt.Printf("\ninput  %d  %s\n", in, names[in])
			for _, o := range changed {
				state := "OFF"
				if after[o] {
					state = "ON"
				}
				fmt.Printf("   ->  output %d  %s  => %s\n", o, names[o], state)
			}
		}
	}
	fmt.Printf("\n%d of %d wired inputs drive at least one wired output through the real logic.\n", hits, len(inputs))
}

// verbosePulse pulses one input twice and logs every resource change, to show a
// single chain (e.g. a toggle) in detail.
func verbosePulse(p *project.Project, names map[int]string, id int) {
	e := engine.BuildFromProject(p)
	var log []string
	for _, r := range p.Resources {
		rid, rname := r.ID, names[r.ID]
		res := e.Get(r.ID)
		if res == nil {
			continue
		}
		res.OnChange(func(rr *engine.Resource) {
			log = append(log, fmt.Sprintf("    %d %-45s = %d", rid, trunc(rname, 45), rr.Value()))
		})
	}
	if e.Get(id) == nil {
		fmt.Printf("no resource with id %d\n", id)
		return
	}
	for press := 1; press <= 2; press++ {
		log = log[:0]
		e.Request(id, engine.On)
		e.Request(id, engine.Off)
		fmt.Printf("press %d of input %d (%s): %d resource changes\n", press, id, names[id], len(log))
		for _, l := range log {
			fmt.Println(l)
		}
		fmt.Println()
	}
}

func trunc(s string, n int) string {
	if len(s) > n {
		return s[:n-1] + "…"
	}
	return s
}
