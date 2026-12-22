package app

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"time"

	"ihc-fw/internal/engine"
)

// Remembering states over a restart or power cut: the values the project marks for
// backup (toggles, counters, settings of function blocks), what scenes store and the
// last state of wireless outputs. The wired outputs are remembered by the I/O board.

const (
	statesFile = "states.json"
	statesPoll = 5 * time.Second // how soon a change is written …
	statesGap  = time.Minute     // … and how often at most, to spare the flash
)

type savedStates struct {
	ID1    int                  `json:"id1"` // the project they belong to
	ID2    int                  `json:"id2"`
	Values map[int]engine.Value `json:"values"`
}

// loadStates puts the saved values back. Call it before the engine starts.
func (a *App) loadStates() {
	b, err := os.ReadFile(filepath.Join(a.storage, statesFile))
	if os.IsNotExist(err) {
		return
	}
	var s savedStates
	if err == nil {
		err = json.Unmarshal(b, &s)
	}
	switch {
	case err != nil:
		log.Printf("saved states: %v", err)
	case s.ID1 != a.proj.ID1 || s.ID2 != a.proj.ID2:
		log.Printf("saved states: from another project, not used")
	default:
		a.rt.Eng.Restore(s.Values)
		log.Printf("saved states: %d values restored", len(s.Values))
	}
}

// keepStates writes changed values until stop is closed.
func (a *App) keepStates(stop chan struct{}) {
	var last time.Time
	for sleepOrStop(statesPoll, stop) {
		if time.Since(last) >= statesGap && a.saveStates() {
			last = time.Now()
		}
	}
}

// saveStates writes the values if one changed since the last time. It reports
// whether it wrote.
func (a *App) saveStates() bool {
	got := make(chan map[int]engine.Value, 1)
	a.rt.Loop.Submit(func() {
		if a.rt.Eng.TakeDirty() {
			got <- a.rt.Eng.Saved()
		} else {
			got <- nil
		}
	})
	var m map[int]engine.Value
	select {
	case m = <-got:
	case <-time.After(2 * time.Second):
	}
	if m == nil {
		return false
	}
	b, err := json.Marshal(savedStates{a.proj.ID1, a.proj.ID2, m})
	if err == nil {
		err = writeSync(filepath.Join(a.storage, statesFile), b)
	}
	if err != nil {
		log.Printf("saved states: %v", err)
		a.rt.Loop.Submit(a.rt.Eng.MarkDirty) // try again later
	}
	return true
}

// writeSync replaces a file so that a power cut leaves the old or the new one.
func writeSync(name string, b []byte) error {
	tmp := name + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, name)
	}
	if d, derr := os.Open(filepath.Dir(name)); derr == nil {
		_ = d.Sync()
		d.Close()
	}
	return err
}
