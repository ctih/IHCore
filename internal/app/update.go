package app

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"math/rand/v2"
	"os"
	"strings"
	"time"

	"ihc-fw/internal/flashinst"
	"ihc-fw/internal/update"
)

// Updates: ihcd looks for a new version once a day and shows it. It never installs one
// by itself: the lights do not work while the controller restarts.

const (
	updateEvery = 24 * time.Hour
	updateRetry = time.Hour // after an error
)

type updates struct {
	checking bool
	checked  time.Time
	err      error
	latest   *update.Manifest
}

// updateView is what the web page gets.
type updateView struct {
	Version  string                `json:"version"`
	Auto     bool                  `json:"auto"`
	Beta     bool                  `json:"beta"` // beta versions are offered too
	Checking bool                  `json:"checking"`
	Checked  *time.Time            `json:"checked,omitempty"`
	Error    string                `json:"error,omitempty"` // none, signature, or a text
	Latest   *update.Manifest      `json:"latest,omitempty"`
	New      bool                  `json:"new"`   // Latest is newer than what runs
	UBoot    bool                  `json:"uboot"` // its U-Boot is another one: needs a newly written stick
	Flash    bool                  `json:"flash"`
	NoSpare  bool                  `json:"no_spare"`
	OnSpare  bool                  `json:"on_spare"`          // the installed system did not start, the spare runs
	Blocked  string                `json:"blocked,omitempty"` // why it can't be installed here
	Last     flashinst.UpdateState `json:"last"`
	CanBack  bool                  `json:"can_back"`
	Job      *flashinst.Job        `json:"job,omitempty"`
}

func (a *App) updateView() any {
	a.mu.Lock()
	v := updateView{Version: a.version, Auto: a.cfg.UpdateCheck, Beta: a.cfg.UpdateBeta, Checking: a.upd.checking, Latest: a.upd.latest}
	if t := a.upd.checked; !t.IsZero() {
		v.Checked = &t
	}
	err := a.upd.err
	a.mu.Unlock()
	switch {
	case errors.Is(err, update.ErrNone):
		v.Error = "none"
	case errors.Is(err, update.ErrSignature):
		v.Error = "signature"
	case err != nil:
		v.Error = err.Error()
	}
	v.New = v.Latest != nil && update.Newer(v.Latest.Version, v.Version)
	if old := bootedUBoot(); v.Latest != nil && old != "" && (v.New || v.Latest.Version == v.Version) {
		v.UBoot = v.Latest.UBoot != old
	}
	v.OnSpare = a.flash.Sys.BootedFrom != nil && a.flash.Sys.BootedFrom() == "spare"
	if j := a.flash.Job(); j != nil && j.Kind == "update" {
		v.Job = j
	}
	if v.Job != nil && v.Job.State == "running" {
		return v // the rest reads files that are being changed
	}
	v.Last, v.CanBack = a.flash.LastUpdate(), a.flash.CanGoBack()
	v.Flash, v.NoSpare, err = a.flash.UpdatePossible()
	if err != nil {
		v.Blocked = err.Error()
	}
	return v
}

// bootedUBoot is the version of the U-Boot that started the box.
func bootedUBoot() string {
	b, _ := os.ReadFile("/proc/cmdline")
	for _, f := range strings.Fields(string(b)) {
		if v, ok := strings.CutPrefix(f, "ihcuboot="); ok {
			return v
		}
	}
	return ""
}

func (a *App) updateClient() *update.Client {
	a.mu.Lock()
	defer a.mu.Unlock()
	return &update.Client{URL: a.cfg.UpdateURL, Keys: update.Keys()}
}

// checkUpdate asks once. What was found before stays when there is no answer.
func (a *App) checkUpdate() error {
	a.mu.Lock()
	if a.upd.checking {
		a.mu.Unlock()
		return nil
	}
	a.upd.checking = true
	beta := a.cfg.UpdateBeta
	a.mu.Unlock()
	m, err := a.updateClient().Latest(context.Background(), beta)
	a.mu.Lock()
	for a.cfg.UpdateBeta != beta { // switched meanwhile: that answer is not wanted
		beta = !beta
		a.mu.Unlock()
		m, err = a.updateClient().Latest(context.Background(), beta)
		a.mu.Lock()
	}
	defer a.mu.Unlock()
	a.upd.checking, a.upd.checked, a.upd.err = false, time.Now(), err
	if err != nil {
		log.Printf("update: %v", err)
	}
	if m.Version == "" {
		return err
	}
	if a.upd.latest == nil || a.upd.latest.Version != m.Version {
		log.Printf("update: the newest version is %s, this is %s", m.Version, a.version)
	}
	a.upd.latest = &m
	return err
}

func (a *App) updateLoop(stop <-chan struct{}) {
	// Not all controllers at the same time, and not while everything else starts.
	wait := 5*time.Minute + rand.N(30*time.Minute)
	for {
		select {
		case <-stop:
			return
		case <-time.After(wait):
		}
		a.mu.Lock()
		on := a.cfg.UpdateCheck
		a.mu.Unlock()
		if wait = updateEvery; on {
			if err := a.checkUpdate(); err != nil && !errors.Is(err, update.ErrNone) {
				wait = updateRetry
			}
		}
	}
}

// updateDo is one command from the web page.
func (a *App) updateDo(body []byte) error {
	var r struct {
		Action  string `json:"action"`  // check, install, back, auto, beta, cancel
		Version string `json:"version"` // install: the one the user has seen
		NoSpare bool   `json:"no_spare"`
		On      bool   `json:"on"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return err
	}
	switch r.Action {
	case "check":
		_ = a.checkUpdate() // the view says how it went
		return nil
	case "auto":
		a.mu.Lock()
		defer a.mu.Unlock()
		a.cfg.UpdateCheck = r.On
		if a.cfgPath == "" {
			return nil
		}
		return a.cfg.Save(a.cfgPath)
	case "beta":
		a.mu.Lock()
		a.cfg.UpdateBeta = r.On
		if l := a.upd.latest; l != nil && !r.On && update.IsBeta(l.Version) {
			a.upd.latest = nil // no longer offered
		}
		var err error
		if a.cfgPath != "" {
			err = a.cfg.Save(a.cfgPath)
		}
		a.mu.Unlock()
		if err == nil {
			_ = a.checkUpdate()
		}
		return err
	case "install":
		a.mu.Lock()
		m := a.upd.latest
		a.mu.Unlock()
		if m == nil || m.Version != r.Version {
			return errors.New("there is another version now: look again")
		}
		c := a.updateClient()
		return a.flash.Update(*m, func(ctx context.Context, dst string, p func(done, total int64)) error {
			return c.Download(ctx, *m, dst, p)
		}, r.NoSpare)
	case "back":
		return a.flash.GoBack()
	case "cancel":
		return a.flash.Cancel()
	}
	return errors.New("unknown action")
}
