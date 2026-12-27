package app

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"math/rand/v2"
	"os"
	"path/filepath"
	"time"

	"ihc-fw/internal/update"
)

// The number of active controllers: once a day, and not more often after restarts, this
// one fetches a small file of its own version from GitHub, which counts the downloads.
// It has no switch and does not depend on the one for looking for updates; the web page
// and docs/active.md say so.

const (
	activeEvery = 24 * time.Hour
	firstAfter  = 2 * time.Minute  // time for the network and the clock
	firstRetry  = 10 * time.Minute // a new controller may have to get its network settings first
)

// activeState is active.json: when this controller was counted last.
type activeState struct {
	Last time.Time `json:"last"`
}

func (a *App) activeFile() string { return filepath.Join(a.storage, "active.json") }

// activeWait is the time until the controller is due again, at least first. A time in
// the future is from a clock that was wrong.
func activeWait(last, now time.Time, first time.Duration) time.Duration {
	left := last.Add(activeEvery).Sub(now)
	if left > activeEvery {
		left = 0
	}
	return max(first, left)
}

func (a *App) activeLoop(stop <-chan struct{}) {
	if !update.Released(a.version) {
		return // a version of a developer's
	}
	var s activeState
	if b, err := os.ReadFile(a.activeFile()); err == nil {
		_ = json.Unmarshal(b, &s) // damaged: as if never counted
	}
	wait := activeWait(s.Last, time.Now(), 5*time.Minute+rand.N(30*time.Minute))
	for {
		select {
		case <-stop:
			return
		case <-time.After(wait):
		}
		wait = a.sayActive()
	}
}

// sayActive fetches the file once and returns when to do it again.
func (a *App) sayActive() time.Duration {
	err := a.updateClient().Say(context.Background(), a.version, update.ActiveName)
	switch {
	case errors.Is(err, update.ErrNone): // this version is not published
		return activeEvery
	case err != nil:
		log.Printf("active: %v", err)
		return updateRetry
	}
	b, _ := json.Marshal(activeState{Last: time.Now().UTC()})
	if err := os.WriteFile(a.activeFile(), b, 0o644); err != nil {
		log.Printf("active: %v", err)
	}
	return activeEvery
}

// firstFile is there once this installation has been counted. It stays with the settings:
// an update and the installation to the internal flash keep it, a newly written USB stick
// does not have it.
func (a *App) firstFile() string { return filepath.Join(a.storage, "counted.json") }

// firstLoop counts a new installation, once.
func (a *App) firstLoop(stop <-chan struct{}) {
	if !update.Released(a.version) {
		return
	}
	for wait := firstAfter; ; {
		if _, err := os.Stat(a.firstFile()); err == nil {
			return
		}
		select {
		case <-stop:
			return
		case <-time.After(wait):
		}
		wait = a.sayFirst()
	}
}

// sayFirst fetches the file for new installations and returns when to look again.
func (a *App) sayFirst() time.Duration {
	err := a.updateClient().Say(context.Background(), a.version, update.FirstName)
	switch {
	case errors.Is(err, update.ErrNone): // this version is not published
		return activeEvery
	case err != nil:
		return firstRetry // often without a network at first: not worth a line in the log
	}
	b, _ := json.Marshal(struct {
		First time.Time `json:"first"`
	}{time.Now().UTC()})
	if err := os.WriteFile(a.firstFile(), b, 0o644); err != nil {
		log.Printf("first start: %v", err)
		return activeEvery // not again and again
	}
	return 0
}
