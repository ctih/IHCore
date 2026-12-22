package app

import (
	"fmt"
	"log"
	"sort"
	"strings"
	"sync"
	"time"

	"ihc-fw/internal/netcfg"
	"ihc-fw/internal/web"
)

// WiFi roaming.
//
// The controller's wpa_supplicant (stock 0.6.9, or the firmware's 2.11 build;
// both wext) chooses an access point only when it (re)connects and never moves
// afterwards, so a box that came up while
// the nearest AP was briefly unavailable stays on a far one indefinitely. With
// the ihc driver build the scan reports every AP's real signal, so a fresh
// connect picks the strongest. The roamer watches the link and, when it stays
// weak while a clearly stronger AP of the same network is visible, reconnects.
//
// Measured on the box: steering to a chosen BSSID (pinning, or REASSOCIATE in
// place) is unreliable with the rtl8188eu wext driver — with 0.6.9 and with
// 2.11 alike (2.11 ROAM, or DISCONNECT + BSSID pin + RECONNECT, leaves the
// driver in an assoc/disassoc loop that only an interface bounce clears) —
// while a clean reconnect
// (interface bounce + supplicant restart, see netcfg.applyWiFi) completes in
// about 3 s and lands on the strongest AP. Roaming therefore reconnects rather
// than steers, with a short outage, and only when the gain is large.

const (
	roamTick       = 30 * time.Second // link sampling period
	roamWindow     = 6                // samples in the smoothing window (3 min)
	roamScanEvery  = 10 * time.Minute // at most one roam-check scan per 10 min
	roamCooldown   = 20 * time.Minute // at least 20 min between automatic roams
	roamMinPresent = -110             // ignore nonsense samples below this
)

// (Reconnecting a WiFi link that is down is the link supervisor's job, see
// linkwatch.go; the roamer only moves a working link to a stronger AP.)

// RoamEvent records one reconnect (automatic roam or manual) for the UI.
type RoamEvent struct {
	Time      time.Time `json:"time"`
	Auto      bool      `json:"auto"`
	From      string    `json:"from"`
	FromDBm   int       `json:"from_dbm"`
	Target    string    `json:"target,omitempty"` // the stronger AP the scan found (auto)
	TargetDBm int       `json:"target_dbm,omitempty"`
	To        string    `json:"to"` // the AP connected to afterwards
	ToDBm     int       `json:"to_dbm"`
	Error     string    `json:"error,omitempty"`
}

type roamIface struct {
	samples  []int
	lastScan time.Time
	lastRoam time.Time
	last     *RoamEvent
	note     string // last decision, e.g. "no stronger access point"
	busy     bool
}

type roamer struct {
	mu sync.Mutex
	st map[string]*roamIface
}

func (r *roamer) get(iface string) *roamIface {
	if r.st == nil {
		r.st = map[string]*roamIface{}
	}
	s := r.st[iface]
	if s == nil {
		s = &roamIface{}
		r.st[iface] = s
	}
	return s
}

func median(xs []int) int {
	c := append([]int(nil), xs...)
	sort.Ints(c)
	return c[len(c)/2]
}

func isWlan(iface string) bool {
	return strings.HasPrefix(iface, "wlan") || strings.HasPrefix(iface, "wifi") || strings.HasPrefix(iface, "ra")
}

// startRoamer runs the roaming check loop until stop is closed.
func (a *App) startRoamer(stop <-chan struct{}) {
	t := time.NewTicker(roamTick)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
		}
		for _, c := range a.netAdapters.All() {
			if isWlan(c.Iface) {
				a.roamCheck(c)
			}
		}
	}
}

// roamCheck samples one wlan adapter and roams if the policy says so.
func (a *App) roamCheck(c netcfg.AdapterConfig) {
	on, threshold, gain := c.Roam()
	st, _ := netcfg.ReadStatus(c.Iface)

	a.roam.mu.Lock()
	s := a.roam.get(c.Iface)
	if !on || !c.Enabled || c.SSID == "" || s.busy || st.AccessPoint == "" ||
		st.SignalDBm >= 0 || st.SignalDBm < roamMinPresent {
		s.samples = s.samples[:0] // not associated/disabled: start a fresh window later
		a.roam.mu.Unlock()
		return
	}
	s.samples = append(s.samples, st.SignalDBm)
	if len(s.samples) > roamWindow {
		s.samples = s.samples[len(s.samples)-roamWindow:]
	}
	if len(s.samples) < roamWindow {
		a.roam.mu.Unlock()
		return
	}
	avg := median(s.samples)
	now := time.Now()
	if avg >= threshold || now.Sub(s.lastScan) < roamScanEvery || now.Sub(s.lastRoam) < roamCooldown {
		a.roam.mu.Unlock()
		return
	}
	s.lastScan = now
	a.roam.mu.Unlock()

	aps, err := netcfg.ScanAPs(c.Iface)
	if err != nil {
		log.Printf("roam: %s: scan failed: %v", c.Iface, err)
		return
	}
	target, ok := netcfg.RoamTarget(aps, c.SSID, st.AccessPoint, avg, gain)
	if !ok {
		note := fmt.Sprintf("weak link (%d dBm) but no access point %d dB stronger", avg, gain)
		a.roam.mu.Lock()
		s.note = note
		a.roam.mu.Unlock()
		log.Printf("roam: %s: %s", c.Iface, note)
		return
	}
	log.Printf("roam: %s: link %d dBm on %s, %s is %d dBm — reconnecting", c.Iface, avg, st.AccessPoint, target.BSSID, target.SignalDBm)
	a.reconnectWiFi(c.Iface, true, &target, avg)
}

// reconnectWiFi reconnects a wlan adapter from its stored config; the
// supplicant then picks the strongest AP. auto/target/fromDBm describe why.
func (a *App) reconnectWiFi(iface string, auto bool, target *netcfg.AccessPoint, fromDBm int) (*RoamEvent, error) {
	a.roam.mu.Lock()
	s := a.roam.get(iface)
	if s.busy {
		a.roam.mu.Unlock()
		return nil, fmt.Errorf("a reconnect of %s is already running", iface)
	}
	s.busy = true
	a.roam.mu.Unlock()

	a.wifiMu.Lock()
	defer a.wifiMu.Unlock()

	cfg, ok := a.netAdapters.Get(iface)
	before, _ := netcfg.ReadStatus(iface)
	ev := &RoamEvent{Time: time.Now(), Auto: auto, From: before.AccessPoint, FromDBm: before.SignalDBm}
	if fromDBm != 0 {
		ev.FromDBm = fromDBm
	}
	if target != nil {
		ev.Target, ev.TargetDBm = target.BSSID, target.SignalDBm
	}
	var err error
	if !ok || cfg.SSID == "" || !cfg.Enabled {
		err = fmt.Errorf("%s has no enabled WiFi network configured", iface)
	} else if err = netcfg.ApplyAdapter(cfg); err != nil {
		log.Printf("roam: %s: reconnect failed (%v), retrying once", iface, err)
		time.Sleep(5 * time.Second)
		err = netcfg.ApplyAdapter(cfg)
	}
	after, _ := netcfg.ReadStatus(iface)
	ev.To, ev.ToDBm = after.AccessPoint, after.SignalDBm
	if err != nil {
		ev.Error = err.Error()
		log.Printf("roam: %s: reconnect failed: %v", iface, err)
	} else {
		log.Printf("roam: %s: connected to %s (%d dBm), was %s (%d dBm)", iface, ev.To, ev.ToDBm, ev.From, ev.FromDBm)
	}

	a.roam.mu.Lock()
	s.busy = false
	s.last = ev
	s.lastRoam = time.Now()
	s.samples = s.samples[:0]
	s.note = ""
	a.roam.mu.Unlock()
	if a.web != nil {
		a.web.Publish("network", nil)
	}
	return ev, err
}

// wifiAPs scans one wlan adapter (every BSSID) and reports the roaming state.
func (a *App) wifiAPs(iface string) (any, error) {
	if iface == "" {
		iface = "wlan0"
	}
	aps, err := netcfg.ScanAPs(iface)
	if err != nil {
		return nil, err
	}
	cfg, _ := a.netAdapters.Get(iface)
	return map[string]any{"aps": aps, "ssid": cfg.SSID, "roam": a.roamView(iface, cfg)}, nil
}

func (a *App) roamView(iface string, cfg netcfg.AdapterConfig) map[string]any {
	on, threshold, gain := cfg.Roam()
	a.roam.mu.Lock()
	defer a.roam.mu.Unlock()
	s := a.roam.get(iface)
	v := map[string]any{
		"enabled": on, "threshold": threshold, "gain": gain,
		"busy": s.busy, "note": s.note, "last": s.last,
	}
	if len(s.samples) > 0 {
		v["signal_median"] = median(s.samples)
	}
	return v
}

// wifiRoam saves roaming settings and/or starts a manual reconnect.
func (a *App) wifiRoam(iface string, p web.RoamPatch) (any, error) {
	if iface == "" {
		iface = "wlan0"
	}
	if !isWlan(iface) {
		return nil, fmt.Errorf("%s is not a WiFi adapter", iface)
	}
	cfg, ok := a.netAdapters.Get(iface)
	if !ok {
		return nil, fmt.Errorf("%s has no WiFi configuration yet — connect it first", iface)
	}
	if p.Enabled != nil || p.Threshold != nil || p.Gain != nil {
		if p.Enabled != nil {
			cfg.RoamOff = !*p.Enabled
		}
		if p.Threshold != nil {
			if *p.Threshold < -90 || *p.Threshold > -40 {
				return nil, fmt.Errorf("threshold must be between -90 and -40 dBm")
			}
			cfg.RoamThreshold = *p.Threshold
		}
		if p.Gain != nil {
			if *p.Gain < 3 || *p.Gain > 30 {
				return nil, fmt.Errorf("minimum improvement must be between 3 and 30 dB")
			}
			cfg.RoamGain = *p.Gain
		}
		if err := a.netAdapters.Put(cfg); err != nil {
			return nil, fmt.Errorf("save: %w", err)
		}
	}
	if p.Reconnect {
		// Async: the reconnect drops the link for a few seconds, possibly the very
		// one serving this request. The UI polls the state / gets a "network" event.
		go func() { _, _ = a.reconnectWiFi(iface, false, nil, 0) }()
		v := a.roamView(iface, cfg)
		v["busy"] = true
		return v, nil
	}
	return a.roamView(iface, cfg), nil
}
