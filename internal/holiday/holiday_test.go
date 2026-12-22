package holiday

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"ihc-fw/internal/engine"
)

// sampleJSON mimics the Nager.Date response: a public holiday, a nationwide
// holiday, and a non-public (Bank) day plus a non-global (regional) day that
// must be filtered out.
const sampleJSON = `[
 {"date":"2026-01-01","localName":"Nytårsdag","name":"New Year's Day","countryCode":"DK","fixed":false,"global":true,"counties":null,"launchYear":null,"types":["Public"]},
 {"date":"2026-12-25","localName":"Juledag / 1. juledag","name":"Christmas Day","countryCode":"DK","fixed":false,"global":true,"counties":null,"launchYear":null,"types":["Public"]},
 {"date":"2026-05-15","localName":"Banklukkedag","name":"Bank closing day","countryCode":"DK","fixed":false,"global":true,"counties":null,"launchYear":null,"types":["Bank"]},
 {"date":"2026-07-01","localName":"Regional dag","name":"Regional day","countryCode":"DK","fixed":false,"global":false,"counties":["DK-85"],"launchYear":null,"types":["Public"]}
]`

// fakeServer returns an httptest server that serves sampleJSON for any year.
func fakeServer(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(sampleJSON))
	}))
}

// withBase temporarily points APIBase at the test server. (APIBase is a var in
// tests via this helper rewriting the package-level const? It's a const, so we
// instead fetch through Update with a custom client that rewrites the host.)
// Simpler: use a RoundTripper that redirects to the test server.
type redirectTransport struct{ target string }

func (rt redirectTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	u := req.URL
	u.Scheme = "http"
	u.Host = rt.target
	return http.DefaultTransport.RoundTrip(req)
}

func TestUpdateFiltersAndCaches(t *testing.T) {
	srv := fakeServer(t)
	defer srv.Close()
	client := &http.Client{Transport: redirectTransport{target: srvHost(srv)}}

	cal, err := Update(context.Background(), client, "dk", []int{2026})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if cal.Country != "DK" {
		t.Fatalf("country = %q, want DK (normalized)", cal.Country)
	}
	// Only the two public, nationwide days survive.
	if len(cal.Days) != 2 {
		t.Fatalf("days = %d, want 2 (bank + regional filtered out): %v", len(cal.Days), cal.Days)
	}
	jan1 := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	may15 := time.Date(2026, 5, 15, 10, 0, 0, 0, time.UTC)
	if !cal.IsHoliday(jan1) {
		t.Error("Jan 1 should be a holiday")
	}
	if cal.IsHoliday(may15) {
		t.Error("May 15 (Bank) should NOT be a holiday")
	}
	if got := cal.Name(jan1); got != "Nytårsdag" {
		t.Errorf("Jan 1 name = %q, want Nytårsdag", got)
	}

	// Save + load round-trips.
	dir := t.TempDir()
	path := filepath.Join(dir, CacheFile)
	if err := cal.Save(path); err != nil {
		t.Fatalf("Save: %v", err)
	}
	loaded, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !loaded.IsHoliday(jan1) || loaded.Country != "DK" {
		t.Fatalf("loaded calendar wrong: %+v", loaded)
	}
}

// TestControllerFlagAcrossMidnight checks the end-to-end wiring: a cached
// calendar on disk, a Holiday resource in the engine, and the day-change hook
// flipping the holiday flag (and driving linked logic) as the clock crosses into
// and out of a holiday.
func TestControllerFlagAcrossMidnight(t *testing.T) {
	srv := fakeServer(t)
	defer srv.Close()

	// Build a cache file with Jan 1 as the only holiday for simplicity.
	dir := t.TempDir()
	cal := &Calendar{Country: "DK", Days: map[string]string{"2026-01-01": "Nytårsdag"}}
	if err := cal.Save(filepath.Join(dir, CacheFile)); err != nil {
		t.Fatal(err)
	}

	// Engine: a holiday resource linked to "holiday mode" logic (a lamp that is
	// ON only while it is a holiday).
	e := engine.New()
	hol := e.NewResource(1, engine.Holiday, engine.Off)
	lamp := e.NewResource(2, engine.Boolean, engine.Off)
	hol.AddEvent(engine.Event{Method: 10, Action: engine.SimpleAction{Target: lamp, Method: 10}}) // holiday ON -> lamp ON
	hol.AddEvent(engine.Event{Method: 20, Action: engine.SimpleAction{Target: lamp, Method: 20}}) // holiday OFF -> lamp OFF

	// Start on Dec 31 (not a holiday).
	e.SetWallClock(time.Date(2025, 12, 31, 23, 0, 0, 0, time.UTC))
	ctrl := NewController(e, dir, "DK", nil)
	ctrl.Start()
	if hol.Value() != engine.Off || lamp.Value() != engine.Off {
		t.Fatalf("Dec 31: holiday=%d lamp=%d (want both off)", hol.Value(), lamp.Value())
	}

	// Cross into Jan 1 -> holiday flag + lamp turn on via the day hook.
	e.Advance(2 * time.Hour)
	if hol.Value() != engine.On || lamp.Value() != engine.On {
		t.Fatalf("Jan 1: holiday=%d lamp=%d (want both on)", hol.Value(), lamp.Value())
	}

	// Cross into Jan 2 -> back off.
	e.Advance(24 * time.Hour)
	if hol.Value() != engine.Off || lamp.Value() != engine.Off {
		t.Fatalf("Jan 2: holiday=%d lamp=%d (want both off)", hol.Value(), lamp.Value())
	}
}

// srvHost extracts host:port from an httptest server URL (http://host:port).
func srvHost(s *httptest.Server) string { return s.URL[len("http://"):] }
