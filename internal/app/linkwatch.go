package app

import (
	"log"
	"net"
	"strings"
	"time"

	"ihc-fw/internal/netcfg"
)

// Link supervisor: the one place that keeps every adapter usable.
//
// It samples each adapter cheaply (kernel + sysfs, the supplicant's state for
// WiFi) every few seconds and:
//   - applies the stored config (or the default enabled+DHCP for an
//     unconfigured wired adapter) to a new incarnation of a wired interface —
//     a hot-plugged or re-plugged USB adapter keeps its name but gets a new
//     ifindex and comes up without an address;
//   - keeps a udhcpc daemon (netcfg.StartDHCP, it renews the lease) running for
//     every DHCP adapter that is up, and asks it to renew when the link comes
//     back (cable re-plugged, WiFi re-associated);
//   - reconnects a WiFi adapter that stays unusable (not associated, or no
//     address): after linkWiFiSettle for a re-plugged dongle that did not
//     re-associate by itself, after wifiDownGrace otherwise, then again with a
//     doubling wait up to wifiRetryMax. Without that a failed boot-time
//     bring-up (AP away, driver or AP refusing the handshake) was never
//     retried and the controller stayed offline.

const (
	linkTick       = 3 * time.Second
	linkWiFiSettle = 20 * time.Second
	wifiDownGrace  = 2 * time.Minute
	wifiRetryMax   = 15 * time.Minute
	usbResetEvery  = 30 * time.Minute // at most one USB reset per WiFi adapter per 30 min
	dhcpStartEvery = 30 * time.Second // at most one udhcpc (re)start per adapter per 30 s
)

const (
	linkNone      = ""
	linkApply     = "apply" // wired: apply config; WiFi: full reconnect
	linkDHCPStart = "dhcp-start"
	linkDHCPRenew = "dhcp-renew"
)

// linkTrack is the supervisor's memory of one interface name.
type linkTrack struct {
	index     int       // ifindex of the incarnation being tracked
	seen      time.Time // when this incarnation was first observed
	applied   bool      // its config has been applied (boot, UI or supervisor)
	up        bool      // wired: carrier; WiFi: associated — at the previous sample
	lastStart time.Time // last udhcpc start by the supervisor
	downSince time.Time // WiFi: first sample that found the link unusable
	lastFix   time.Time // WiFi: last reconnect started
	fixes     int       // WiFi: reconnects since the link was last usable
}

// linkIn is one sample of an enabled adapter.
type linkIn struct {
	obs    netcfg.LinkObs
	wifi   bool
	static bool
	assoc  bool // WiFi: the supplicant has a completed association
	dhcpUp bool // a udhcpc daemon serves this incarnation
}

// retryDue reports whether to reconnect now: the link has been unusable since
// downSince, the last of tries reconnects started at lastTry; the first comes
// after grace, the next ones after 4, 8, then 15 minutes.
func retryDue(now, downSince, lastTry time.Time, tries int, grace time.Duration) bool {
	if downSince.IsZero() || now.Sub(downSince) < grace {
		return false
	}
	if tries == 0 || lastTry.IsZero() {
		return true
	}
	wait := wifiRetryMax
	if tries < 4 {
		if w := wifiDownGrace << tries; w < wifiRetryMax {
			wait = w
		}
	}
	return now.Sub(lastTry) >= wait
}

func (t *linkTrack) dhcpStart(now time.Time) string {
	if !t.lastStart.IsZero() && now.Sub(t.lastStart) < dhcpStartEvery {
		return linkNone
	}
	t.lastStart = now
	return linkDHCPStart
}

// linkDecide updates t with one sample and returns the action to take now.
func linkDecide(t *linkTrack, in linkIn, now time.Time) string {
	o := in.obs
	if !o.Present {
		*t = linkTrack{}
		return linkNone
	}
	if o.Index != t.index { // first sight, or the adapter was re-plugged
		*t = linkTrack{index: o.Index, seen: now}
	}
	if in.wifi {
		return wifiDecide(t, in, now)
	}
	rising := o.Carrier && !t.up
	t.up = o.Carrier
	if !t.applied {
		// Apply brings it up and gets an address, so a carrier seen next is
		// not "the link came back".
		t.applied, t.lastStart, t.up = true, now, true
		return linkApply
	}
	switch {
	case in.static || !o.AdminUp:
		return linkNone
	case !in.dhcpUp:
		return t.dhcpStart(now)
	case rising:
		return linkDHCPRenew
	}
	return linkNone
}

func wifiDecide(t *linkTrack, in linkIn, now time.Time) string {
	rising := in.assoc && !t.up
	t.up = in.assoc
	usable := in.assoc && in.obs.HasIPv4
	if usable {
		t.applied = true
		t.downSince, t.lastFix, t.fixes = time.Time{}, time.Time{}, 0
	}
	if in.assoc && !in.static && in.obs.AdminUp {
		if !in.dhcpUp {
			if a := t.dhcpStart(now); a != linkNone {
				return a
			}
		} else if rising {
			return linkDHCPRenew
		}
	}
	if usable {
		return linkNone
	}
	if t.downSince.IsZero() {
		t.downSince = now
	}
	grace := wifiDownGrace
	if !t.applied {
		grace = linkWiFiSettle // re-plugged: the supplicant had its chance
	}
	if !retryDue(now, t.downSince, t.lastFix, t.fixes, grace) {
		return linkNone
	}
	t.applied, t.up = true, true // the reconnect runs DHCP itself
	t.fixes++
	t.lastFix = now
	return linkApply
}

// linkWatch runs the supervisor until stop is closed. It starts after the boot
// apply pass, so adapters with a stored config are treated as already applied.
func (a *App) linkWatch(stop <-chan struct{}) {
	tracks := map[string]*linkTrack{}
	a.usbReset = map[string]time.Time{}
	first := true
	tick := time.NewTicker(linkTick)
	defer tick.Stop()
	for {
		now := time.Now()
		present := map[string]bool{}
		ifs, _ := net.Interfaces()
		for _, ni := range ifs {
			name := ni.Name
			typ, system := netcfg.AdapterKind(name)
			if system || name == "eth0" { // eth0: ApplyEth0/ifplugd own it
				continue
			}
			present[name] = true
			cfg, stored := a.netAdapters.Get(name)
			if !stored {
				cfg = netcfg.AdapterConfig{Iface: name, Enabled: true, Mode: "dhcp"}
			}
			wifi := typ == "wifi"
			in := linkIn{obs: netcfg.ObserveLink(name), wifi: wifi, static: strings.EqualFold(cfg.Mode, "static")}
			if wifi {
				st := netcfg.WPAState(name)
				in.assoc = st == "COMPLETED" || (st == "" && in.obs.Carrier)
			}
			t := tracks[name]
			if t == nil {
				t = &linkTrack{}
				tracks[name] = t
				if first { // present at start: the boot pass applied stored configs
					up := in.obs.Carrier
					if wifi {
						up = in.assoc
					}
					*t = linkTrack{index: in.obs.Index, seen: now, applied: stored || in.obs.HasIPv4, up: up, lastStart: now}
				}
			}
			if !cfg.Enabled || (wifi && cfg.SSID == "") {
				// Not ours to bring up; remember the incarnation so enabling it in
				// the UI (which applies it) is not followed by a second apply here.
				*t = linkTrack{index: in.obs.Index, seen: now, applied: true, up: in.obs.Carrier}
				continue
			}
			if wifi && a.wifiBusy(name) {
				continue // a reconnect is running; judge the link afterwards
			}
			in.dhcpUp = netcfg.DHCPServing(name)
			a.linkAct(cfg, wifi, linkDecide(t, in, now), t)
		}
		for name := range tracks {
			if !present[name] {
				delete(tracks, name)
			}
		}
		first = false
		select {
		case <-stop:
			return
		case <-tick.C:
		}
	}
}

// wifiBusy reports whether a WiFi reconnect of iface is running.
func (a *App) wifiBusy(iface string) bool {
	a.roam.mu.Lock()
	defer a.roam.mu.Unlock()
	return a.roam.get(iface).busy
}

func (a *App) linkAct(cfg netcfg.AdapterConfig, wifi bool, act string, t *linkTrack) {
	ifc := cfg.Iface
	switch act {
	case linkApply:
		if wifi {
			down := time.Since(t.downSince).Round(time.Second)
			log.Printf("wifi: %s not usable for %s — reconnecting (attempt %d)", ifc, down, t.fixes)
			// The adapter itself may hang (seen after a restart). A reset makes it a
			// new incarnation, which connects or is reconnected after linkWiFiSettle.
			if last := a.usbReset[ifc]; last.IsZero() || time.Since(last) > usbResetEvery {
				a.usbReset[ifc] = time.Now()
				if err := netcfg.ResetUSB(ifc); err == nil {
					log.Printf("wifi: %s: USB adapter reset", ifc)
					return
				}
			}
			_, _ = a.reconnectWiFi(ifc, true, nil, 0)
			return // reconnectWiFi publishes the change
		}
		log.Printf("network: %s appeared — applying its config (%s)", ifc, cfg.Mode)
		a.wifiMu.Lock()
		err := netcfg.ApplyAdapter(cfg)
		a.wifiMu.Unlock()
		if err != nil {
			log.Printf("network: adapter %s: %v", ifc, err)
		} else {
			log.Printf("network: adapter %s applied (%s)", ifc, cfg.Mode)
		}
	case linkDHCPStart:
		log.Printf("network: %s has no DHCP client — starting it", ifc)
		a.wifiMu.Lock()
		err := netcfg.StartDHCP(ifc)
		a.wifiMu.Unlock()
		if err != nil {
			log.Printf("network: %s: %v", ifc, err)
		} else {
			log.Printf("network: %s got an address via DHCP", ifc)
		}
	case linkDHCPRenew:
		log.Printf("network: %s link is back — renewing its DHCP lease", ifc)
		if err := netcfg.RenewDHCP(ifc); err != nil {
			log.Printf("network: %s: %v", ifc, err)
		}
	default:
		return
	}
	if a.web != nil {
		a.web.Publish("network", nil)
	}
}
