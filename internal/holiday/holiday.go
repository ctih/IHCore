// Package holiday fetches a public-holiday calendar from an online source and
// caches it on the controller, so function-block "holiday" logic (heating,
// lighting, alarm schedules) can react to real public holidays. It replaces the
// stock firmware's dead online-ICS feed (http://www.lk.dk/holidays.ics) with a
// live JSON API, and keeps the original offline-cache idea: once fetched, the
// calendar is stored as storage/holidays.json and used without the network.
//
// Source: Nager.Date (https://date.nager.at) — free, no API key, HTTPS, flat
// JSON. The controller reaches OUT over normal modern TLS (unlike its own legacy
// web server). Only public, nationwide holidays set the holiday flag; bank,
// school and optional days are ignored.
package holiday

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"

	"ihc-fw/internal/certs"
)

// APIBase is the Nager.Date public-holidays endpoint (/{year}/{countryCode}).
const APIBase = "https://date.nager.at/api/v3/PublicHolidays"

// dateLayout is the API's date format and our cache key format.
const dateLayout = "2006-01-02"

// SupportedCountries are the countries offered by default (the web UI may set
// any valid ISO 3166-1 alpha-2 code Nager.Date supports).
var SupportedCountries = []string{"DK", "SE", "DE", "NO"}

// apiEntry is one holiday as returned by Nager.Date.
type apiEntry struct {
	Date        string   `json:"date"`
	LocalName   string   `json:"localName"`
	Name        string   `json:"name"`
	CountryCode string   `json:"countryCode"`
	Global      bool     `json:"global"`
	Types       []string `json:"types"`
}

// isPublicNationwide reports whether an entry is a true public, nationwide
// holiday (the only kind that sets the flag).
func (e apiEntry) isPublicNationwide() bool {
	if !e.Global {
		return false
	}
	for _, t := range e.Types {
		if t == "Public" {
			return true
		}
	}
	return false
}

// Calendar is the cached holiday set for one country: a map of date (YYYY-MM-DD)
// to the holiday's local name, plus provenance.
type Calendar struct {
	Country   string            `json:"country"`
	UpdatedAt time.Time         `json:"updated_at"`
	Source    string            `json:"source"`
	Years     []int             `json:"years"`
	Days      map[string]string `json:"days"` // "2026-12-25" -> "Juledag / 1. juledag"
}

// IsHoliday reports whether the given day (its local calendar date) is a public
// holiday.
func (c *Calendar) IsHoliday(t time.Time) bool {
	if c == nil {
		return false
	}
	_, ok := c.Days[t.Format(dateLayout)]
	return ok
}

// Name returns the holiday's local name for the given day, or "" if not a holiday.
func (c *Calendar) Name(t time.Time) string {
	if c == nil {
		return ""
	}
	return c.Days[t.Format(dateLayout)]
}

// NormalizeCountry upper-cases and validates a 2-letter country code.
func NormalizeCountry(country string) (string, error) {
	cc := strings.ToUpper(strings.TrimSpace(country))
	if len(cc) != 2 || cc < "AA" || cc > "ZZ" {
		return "", fmt.Errorf("invalid country code %q (want ISO 3166-1 alpha-2, e.g. DK)", country)
	}
	return cc, nil
}

// defaultClient is used when the caller passes nil. It verifies TLS against the
// firmware's embedded CA bundle (the bare rootfs has no system CA store), and a
// timeout keeps a flaky internet connection from hanging the controller.
func defaultClient() *http.Client { return certs.HTTPClient(20 * time.Second) }

// fetchYear retrieves one year of public holidays for a country from Nager.Date.
func fetchYear(ctx context.Context, client *http.Client, country string, year int) ([]apiEntry, error) {
	if client == nil {
		client = defaultClient()
	}
	url := fmt.Sprintf("%s/%d/%s", APIBase, year, country)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "ihc-fw-holiday/1.0")
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch %s: %w", url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetch %s: HTTP %d", url, resp.StatusCode)
	}
	var entries []apiEntry
	if err := json.NewDecoder(resp.Body).Decode(&entries); err != nil {
		return nil, fmt.Errorf("decode %s: %w", url, err)
	}
	return entries, nil
}

// Update fetches the given years of public holidays for a country and returns a
// Calendar holding only public, nationwide days. Years with no network result
// cause an error (nothing is returned), so a caller can keep the old cache.
func Update(ctx context.Context, client *http.Client, country string, years []int) (*Calendar, error) {
	cc, err := NormalizeCountry(country)
	if err != nil {
		return nil, err
	}
	cal := &Calendar{
		Country:   cc,
		UpdatedAt: time.Now().UTC(),
		Source:    APIBase,
		Days:      map[string]string{},
	}
	for _, y := range years {
		entries, err := fetchYear(ctx, client, cc, y)
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			if e.isPublicNationwide() {
				cal.Days[e.Date] = e.LocalName
			}
		}
		cal.Years = append(cal.Years, y)
	}
	sort.Ints(cal.Years)
	return cal, nil
}

// Save writes the calendar to path as pretty JSON (atomic via a temp file).
func (c *Calendar) Save(path string) error {
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Load reads a cached calendar from path.
func Load(path string) (*Calendar, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var c Calendar
	if err := json.Unmarshal(data, &c); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	if c.Days == nil {
		c.Days = map[string]string{}
	}
	return &c, nil
}

// CurrentAndNextYears returns [thisYear, nextYear] — enough to cover a holiday
// that falls near a year boundary and to stay valid through a cache refresh.
func CurrentAndNextYears(now time.Time) []int {
	y := now.Year()
	return []int{y, y + 1}
}
