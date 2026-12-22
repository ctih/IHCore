package holiday

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"sync"

	"ihc-fw/internal/engine"
)

// CacheFile is the on-controller cache name (under the storage dir).
const CacheFile = "holidays.json"

// Controller keeps an engine's Holiday resources in sync with a cached holiday
// calendar: it applies the flag at startup and re-applies on each day change,
// and can refresh the cache from the online source — the operation the web UI
// triggers. Its own state is mutex-guarded so the web handler and the engine
// day-hook can run on different goroutines; the engine itself is only touched
// on the engine goroutine (see UseLoop).
type Controller struct {
	eng     *engine.Engine
	submit  func(func()) // runs a job on the engine goroutine; nil = call directly
	dir     string
	client  *http.Client
	mu      sync.RWMutex
	country string
	cal     *Calendar
}

// NewController builds a holiday controller for an engine. storageDir is where
// holidays.json lives; client may be nil (a sane default is used).
func NewController(eng *engine.Engine, storageDir, country string, client *http.Client) *Controller {
	cc, err := NormalizeCountry(country)
	if err != nil {
		cc = "DK"
	}
	return &Controller{eng: eng, dir: storageDir, client: client, country: cc}
}

func (c *Controller) cachePath() string { return filepath.Join(c.dir, CacheFile) }

// UseLoop makes the controller do its engine work through submit (the runtime
// loop's Submit): the engine is single-goroutine, while Start, Refresh and Apply
// are called from the app's and web server's goroutines. Call before Start.
// Without it the engine is called directly (tests, single-threaded use).
func (c *Controller) UseLoop(submit func(func())) { c.submit = submit }

func (c *Controller) onEngine(fn func()) {
	if c.submit != nil {
		c.submit(fn)
		return
	}
	fn()
}

// Start loads the cached calendar (if present), applies the flag for today, and
// registers a day-change hook so the flag updates at every local midnight. It
// does NOT fetch from the network — call Refresh for that (at boot or from the
// web UI), so startup never blocks on the internet.
func (c *Controller) Start() {
	if cal, err := Load(c.cachePath()); err == nil {
		c.mu.Lock()
		c.cal = cal
		if cal.Country != "" {
			c.country = cal.Country
		}
		c.mu.Unlock()
	}
	c.onEngine(func() {
		// The day hook fires on the engine goroutine, so it applies directly.
		c.eng.OnDayChange(func(*engine.Engine) { c.applyOnEngine() })
		c.applyOnEngine()
	})
}

// Apply sets every Holiday resource ON or OFF according to whether the engine's
// wall-clock day is a public holiday in the cached calendar. Safe from any
// goroutine; with UseLoop the change is queued onto the engine goroutine.
func (c *Controller) Apply() { c.onEngine(c.applyOnEngine) }

func (c *Controller) applyOnEngine() {
	c.mu.RLock()
	cal := c.cal
	c.mu.RUnlock()

	v := engine.Off
	if cal.IsHoliday(c.eng.WallClock()) {
		v = engine.On
	}
	for _, id := range c.eng.IDsOfKind(engine.Holiday) {
		c.eng.Request(id, v)
	}
}

// Refresh fetches the current and next year from the online source, replaces the
// on-disk cache, and re-applies the flag. Safe to call from the web UI.
func (c *Controller) Refresh(ctx context.Context) (*Calendar, error) {
	c.mu.RLock()
	country := c.country
	c.mu.RUnlock()

	cal, err := Update(ctx, c.client, country, CurrentAndNextYears(c.eng.WallClock()))
	if err != nil {
		return nil, err
	}
	if err := cal.Save(c.cachePath()); err != nil {
		return nil, err
	}
	c.mu.Lock()
	c.cal = cal
	c.mu.Unlock()
	c.Apply()
	return cal, nil
}

// SetCountry changes the country used by the next Refresh.
func (c *Controller) SetCountry(country string) error {
	cc, err := NormalizeCountry(country)
	if err != nil {
		return err
	}
	c.mu.Lock()
	c.country = cc
	c.mu.Unlock()
	return nil
}

// Calendar returns the current cached calendar (may be nil if never fetched).
func (c *Controller) Calendar() *Calendar {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.cal
}

// Handler returns the holiday web-UI endpoints to mount on the controller's web
// server (not yet built — this is the hook the UI will call):
//
//	GET  <prefix>/        -> the cached calendar as JSON (country, days, updated_at)
//	POST <prefix>/update  -> fetch from the online source and re-apply the flag;
//	                         optional ?country=DK|SE|DE|NO to switch country first
//
// Update is POST because it causes an outbound fetch and changes stored state.
func (c *Controller) Handler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("/update", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "use POST", http.StatusMethodNotAllowed)
			return
		}
		if cc := r.URL.Query().Get("country"); cc != "" {
			if err := c.SetCountry(cc); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
		}
		cal, err := c.Refresh(r.Context())
		if err != nil {
			http.Error(w, "holiday refresh failed: "+err.Error(), http.StatusBadGateway)
			return
		}
		writeJSON(w, cal)
	})

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		cal := c.Calendar()
		if cal == nil {
			http.Error(w, "no holiday calendar cached yet", http.StatusNotFound)
			return
		}
		writeJSON(w, cal)
	})

	return mux
}

// SupportedCountriesCSV is a convenience for the web UI's country picker.
func SupportedCountriesCSV() string { return strings.Join(SupportedCountries, ",") }

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(v)
}
