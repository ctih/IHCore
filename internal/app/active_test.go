package app

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"ihc-fw/internal/config"
	"ihc-fw/internal/update"
)

func TestActiveWait(t *testing.T) {
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	const first = 10 * time.Minute
	for _, c := range []struct {
		last time.Time
		want time.Duration
	}{
		{time.Time{}, first},
		{now.Add(-48 * time.Hour), first},
		{now.Add(-24 * time.Hour), first},
		{now.Add(-time.Hour), 23 * time.Hour},
		{now, 24 * time.Hour},
		{now.Add(time.Hour), first}, // the clock was wrong
	} {
		if got := activeWait(c.last, now, first); got != c.want {
			t.Errorf("last %v: %v, want %v", c.last, got, c.want)
		}
	}
}

func TestSayActive(t *testing.T) {
	var asked []string
	code := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.String())
		for h := range r.Header {
			if h != "User-Agent" && h != "Accept-Encoding" {
				t.Errorf("the request has %s: %q", h, r.Header[h])
			}
		}
		if ua := r.UserAgent(); ua != "IHCore" {
			t.Errorf("User-Agent %q", ua)
		}
		w.WriteHeader(code)
	}))
	defer srv.Close()
	// looking for updates is off: that makes no difference
	a := &App{cfg: &config.Config{UpdateURL: srv.URL}, storage: t.TempDir(), version: "0.6.2"}

	code = http.StatusInternalServerError
	if w := a.sayActive(); w != updateRetry {
		t.Errorf("after an error: again in %v", w)
	}
	code = http.StatusNotFound
	if w := a.sayActive(); w != activeEvery {
		t.Errorf("not published: again in %v", w)
	}
	if _, err := os.Stat(a.activeFile()); err == nil {
		t.Error("remembered although it was not counted")
	}
	code = http.StatusOK
	if w := a.sayActive(); w != activeEvery {
		t.Errorf("counted: again in %v", w)
	}
	if b, err := os.ReadFile(a.activeFile()); err != nil || !strings.Contains(string(b), `"last"`) {
		t.Errorf("not remembered: %s %v", b, err)
	}
	for _, u := range asked {
		if u != "/download/v0.6.2/"+update.ActiveName {
			t.Errorf("asked for %s", u)
		}
	}
	if len(asked) != 3 {
		t.Errorf("%d requests", len(asked))
	}

	// a new installation is counted once
	asked = nil
	for _, c := range []struct {
		code int
		want time.Duration
	}{{http.StatusInternalServerError, firstRetry}, {http.StatusNotFound, activeEvery}, {http.StatusOK, 0}} {
		if _, err := os.Stat(a.firstFile()); err == nil {
			t.Error("remembered although it was not counted")
		}
		code = c.code
		if w := a.sayFirst(); w != c.want {
			t.Errorf("answer %d: again in %v", c.code, w)
		}
	}
	a.firstLoop(nil) // ends at once, without a request
	if len(asked) != 3 || asked[2] != "/download/v0.6.2/"+update.FirstName {
		t.Errorf("first start: asked for %q", asked)
	}

	// a developer's version does not ask at all, and the loop ends by itself
	a.version = "0.6.2-dev"
	a.activeLoop(nil)
	os.Remove(a.firstFile())
	a.firstLoop(nil)
	a.sayFirst()
	if a.sayActive(); len(asked) != 3 {
		t.Error("a developer's version is counted")
	}
}
