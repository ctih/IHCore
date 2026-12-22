package app

import (
	"testing"
	"time"

	"ihc-fw/internal/netcfg"
)

func TestRetryDue(t *testing.T) {
	t0 := time.Date(2026, 12, 20, 3, 0, 0, 0, time.UTC)
	m := func(n float64) time.Time { return t0.Add(time.Duration(n * float64(time.Minute))) }
	cases := []struct {
		name               string
		now, down, lastTry time.Time
		tries              int
		want               bool
	}{
		{"never seen down", m(10), time.Time{}, time.Time{}, 0, false},
		{"down 1 min: grace", m(1), m(0), time.Time{}, 0, false},
		{"down 2 min: first try", m(2), m(0), time.Time{}, 0, true},
		{"1 try, 3 min later", m(5), m(0), m(2), 1, false},
		{"1 try, 4 min later", m(6), m(0), m(2), 1, true},
		{"2 tries, 7 min later", m(13), m(0), m(6), 2, false},
		{"2 tries, 8 min later", m(14), m(0), m(6), 2, true},
		{"3 tries, 14 min later (cap 15)", m(28), m(0), m(14), 3, false},
		{"3 tries, 15 min later", m(29), m(0), m(14), 3, true},
		{"9 tries, 15 min later", m(200), m(0), m(185), 9, true},
		{"9 tries, 10 min later", m(195), m(0), m(185), 9, false},
	}
	for _, c := range cases {
		if got := retryDue(c.now, c.down, c.lastTry, c.tries, wifiDownGrace); got != c.want {
			t.Errorf("%s: retryDue = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestLinkDecideWired(t *testing.T) {
	t0 := time.Unix(1000, 0)
	at := func(s int) time.Time { return t0.Add(time.Duration(s) * time.Second) }
	tr := &linkTrack{}
	obs := func(idx int, up, carrier bool) netcfg.LinkObs {
		return netcfg.LinkObs{Present: true, Index: idx, AdminUp: up, Carrier: carrier}
	}

	// A newly plugged USB Ethernet adapter: apply once.
	if got := linkDecide(tr, linkIn{obs: obs(7, false, false)}, at(0)); got != linkApply {
		t.Fatalf("new adapter: %q, want apply", got)
	}
	// Applied, DHCP daemon running: nothing to do.
	if got := linkDecide(tr, linkIn{obs: obs(7, true, true), dhcpUp: true}, at(3)); got != linkNone {
		t.Fatalf("serving: %q", got)
	}
	// Cable out and back in: renew.
	linkDecide(tr, linkIn{obs: obs(7, true, false), dhcpUp: true}, at(6))
	if got := linkDecide(tr, linkIn{obs: obs(7, true, true), dhcpUp: true}, at(9)); got != linkDHCPRenew {
		t.Fatalf("carrier back: %q, want renew", got)
	}
	// The daemon died: restart it, at most every 30 s.
	if got := linkDecide(tr, linkIn{obs: obs(7, true, true)}, at(40)); got != linkDHCPStart {
		t.Fatalf("no daemon: %q, want start", got)
	}
	if got := linkDecide(tr, linkIn{obs: obs(7, true, true)}, at(43)); got != linkNone {
		t.Fatalf("no daemon within 30 s: %q", got)
	}
	// Static: never DHCP.
	if got := linkDecide(tr, linkIn{obs: obs(7, true, true), static: true}, at(100)); got != linkNone {
		t.Fatalf("static: %q", got)
	}
	// Re-plugged: new ifindex → apply again.
	if got := linkDecide(tr, linkIn{obs: obs(9, false, false)}, at(110)); got != linkApply {
		t.Fatalf("re-plugged: %q, want apply", got)
	}
	// Unplugged.
	if got := linkDecide(tr, linkIn{}, at(120)); got != linkNone || tr.index != 0 {
		t.Fatalf("unplugged: %q %+v", got, *tr)
	}
}

func TestLinkDecideWiFiReplug(t *testing.T) {
	t0 := time.Unix(1000, 0)
	at := func(s int) time.Time { return t0.Add(time.Duration(s) * time.Second) }
	tr := &linkTrack{index: 4, applied: true, up: true}
	o := netcfg.LinkObs{Present: true, Index: 8, AdminUp: true}

	// Re-plugged dongle, not associated yet: wait for the supplicant.
	if got := linkDecide(tr, linkIn{obs: o, wifi: true}, at(0)); got != linkNone {
		t.Fatalf("settling: %q", got)
	}
	// It re-associates on its own: start DHCP for this incarnation at once.
	if got := linkDecide(tr, linkIn{obs: o, wifi: true, assoc: true}, at(9)); got != linkDHCPStart {
		t.Fatalf("re-associated: %q, want dhcp-start", got)
	}
	o.HasIPv4 = true
	if got := linkDecide(tr, linkIn{obs: o, wifi: true, assoc: true, dhcpUp: true}, at(12)); got != linkNone {
		t.Fatalf("usable: %q", got)
	}
	// Roamed / re-associated later: renew.
	linkDecide(tr, linkIn{obs: o, wifi: true, dhcpUp: true}, at(20))
	if got := linkDecide(tr, linkIn{obs: o, wifi: true, assoc: true, dhcpUp: true}, at(23)); got != linkDHCPRenew {
		t.Fatalf("re-associated: %q, want renew", got)
	}
}

func TestLinkDecideWiFiReconnect(t *testing.T) {
	t0 := time.Unix(1000, 0)
	at := func(s int) time.Time { return t0.Add(time.Duration(s) * time.Second) }

	// A re-plugged dongle that does not re-associate: reconnect after 20 s.
	tr := &linkTrack{}
	o := netcfg.LinkObs{Present: true, Index: 8, AdminUp: true}
	linkDecide(tr, linkIn{obs: o, wifi: true}, at(0))
	if got := linkDecide(tr, linkIn{obs: o, wifi: true}, at(20)); got != linkApply {
		t.Fatalf("no association after settle: %q, want apply", got)
	}
	// Still down: next attempt only after 4 min.
	if got := linkDecide(tr, linkIn{obs: o, wifi: true}, at(200)); got != linkNone {
		t.Fatalf("within backoff: %q", got)
	}
	if got := linkDecide(tr, linkIn{obs: o, wifi: true}, at(260)); got != linkApply {
		t.Fatalf("after backoff: %q, want apply", got)
	}

	// An established link that drops: 2 min grace (the old watchdog).
	tr = &linkTrack{index: 8, applied: true, up: true}
	if got := linkDecide(tr, linkIn{obs: o, wifi: true}, at(0)); got != linkNone {
		t.Fatalf("just dropped: %q", got)
	}
	if got := linkDecide(tr, linkIn{obs: o, wifi: true}, at(119)); got != linkNone {
		t.Fatalf("within grace: %q", got)
	}
	if got := linkDecide(tr, linkIn{obs: o, wifi: true}, at(120)); got != linkApply {
		t.Fatalf("after grace: %q, want apply", got)
	}

	// Associated, DHCP client running but no lease for 2 min: reconnect too.
	tr = &linkTrack{index: 8, applied: true, up: true}
	linkDecide(tr, linkIn{obs: o, wifi: true, assoc: true, dhcpUp: true}, at(0))
	if got := linkDecide(tr, linkIn{obs: o, wifi: true, assoc: true, dhcpUp: true}, at(120)); got != linkApply {
		t.Fatalf("no lease for 2 min: %q, want apply", got)
	}
}
