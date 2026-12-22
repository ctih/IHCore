package netcfg

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestParseSupplicantVersion(t *testing.T) {
	for in, want := range map[string]string{
		"wpa_supplicant v2.11\nCopyright (c) 2003-2024, Jouni Malinen\n": "v2.11",
		"wpa_supplicant v0.6.9\nCopyright (c) 2003-2009\n":               "v0.6.9",
		"Usage: something\n": "",
		"":                   "",
	} {
		if got := parseSupplicantVersion([]byte(in)); got != want {
			t.Errorf("parseSupplicantVersion(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSetOnboardEnabled(t *testing.T) {
	list := []Adapter{
		{Name: "wlan0", Enabled: true},
		{Name: "eth0", Enabled: true}, // Adapters() default; must be overridden
		{Name: "usb0", Enabled: true},
	}
	SetOnboardEnabled(list, false) // NetDisableEth0 == true
	for _, a := range list {
		switch a.Name {
		case "eth0":
			if a.Enabled {
				t.Error("eth0 should be disabled after SetOnboardEnabled(false)")
			}
		default:
			if !a.Enabled {
				t.Errorf("%s must be untouched", a.Name)
			}
		}
	}
	SetOnboardEnabled(list, true)
	for _, a := range list {
		if a.Name == "eth0" && !a.Enabled {
			t.Error("eth0 should be enabled after SetOnboardEnabled(true)")
		}
	}
}

func TestBuildWPAConf(t *testing.T) {
	c := buildWPAConf("Test Net 1", `psk=deadbeef`)
	for _, want := range []string{
		`ssid="Test Net 1"`, // internal space preserved
		"psk=deadbeef",      // ready-made psk line passed through
		"ctrl_interface=",
	} {
		if !strings.Contains(c, want) {
			t.Errorf("conf missing %q:\n%s", want, c)
		}
	}
}

func TestBuildWPAConfEscapesSSID(t *testing.T) {
	c := buildWPAConf(`net"x`, `psk="p"`)
	if !strings.Contains(c, `ssid="net\"x"`) {
		t.Errorf("SSID quote not escaped:\n%s", c)
	}
}

func TestBuildWPAConfWPA3(t *testing.T) {
	c := buildWPAConfWPA3(`Home "1"`, "psk=deadbeef", `pa"ss word`)
	for _, want := range []string{
		"ctrl_interface=/var/run/wpa_supplicant\n",
		"sae_pwe=2\n",
		"\tssid=486f6d6520223122\n",        // hex of `Home "1"`
		"\tpsk=deadbeef\n",                 // WPA2 keeps the hashed psk
		"\tsae_password=\"pa\"ss word\"\n", // raw: wpa_supplicant reads to the last quote
		"\tkey_mgmt=SAE WPA-PSK WPA-PSK-SHA256\n",
		"\tieee80211w=1\n",
	} {
		if !strings.Contains(c, want) {
			t.Errorf("WPA3 conf missing %q:\n%s", want, c)
		}
	}
}

func TestWPA3Passphrase(t *testing.T) {
	for in, want := range map[string]bool{
		"12345678":               true,
		"short":                  false,
		strings.Repeat("a", 63):  true,
		strings.Repeat("ab", 32): false, // 64 chars = raw hex PSK, no passphrase
		"line\nbreak":            false,
		"":                       false,
	} {
		if got := wpa3Passphrase(in); got != want {
			t.Errorf("wpa3Passphrase(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestParseKernelMajor(t *testing.T) {
	for in, want := range map[string]int{
		"6.18.69\n": 6, "2.6.38.8": 2, "10.1": 10, "": 0, "x.1": 0,
	} {
		if got := parseKernelMajor(in); got != want {
			t.Errorf("parseKernelMajor(%q) = %d, want %d", in, got, want)
		}
	}
}

func TestSecurityLabel(t *testing.T) {
	for in, want := range map[string]string{
		"SAE": "WPA3-SAE", "FT-SAE": "WPA3-SAE", "WPA2-PSK": "WPA2-PSK",
		"WPA2-PSK-SHA256": "WPA2-PSK", "WPA-PSK": "WPA-PSK", "NONE": "open", "": "",
	} {
		if got := SecurityLabel(in); got != want {
			t.Errorf("SecurityLabel(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestUDHCPCScript(t *testing.T) {
	s := string(renderUDHCPCScript())
	for _, want := range []string{"deconfig", "route add default gw", "nameserver"} {
		if !strings.Contains(s, want) {
			t.Errorf("udhcpc script missing %q:\n%s", want, s)
		}
	}
}

func TestClassifyAdapter(t *testing.T) {
	cases := []struct {
		name   string
		typ    string
		system bool
	}{
		{"eth0", "wired", false},
		{"eth1", "wired", false}, // the USB Ethernet dongle — configurable
		{"wlan0", "wifi", false}, // configurable (WiFi SSID/scan/connect)
		{"usb0", "gadget", true}, // the no-auth lifeline — locked
		{"rndis0", "gadget", true},
		{"lo", "loopback", true},
	}
	for _, c := range cases {
		typ, sys := classifyAdapter(c.name)
		if typ != c.typ || sys != c.system {
			t.Errorf("classifyAdapter(%q) = (%q,%v), want (%q,%v)", c.name, typ, sys, c.typ, c.system)
		}
	}
}

func TestParseIwlistScan(t *testing.T) {
	in := []byte(`wlan0     Scan completed :
          Cell 01 - Address: 00:11:22:33:44:55
                    ESSID:"Test Net 1"
                    Quality=70/100  Signal level=-55 dBm
                    Encryption key:on
                    IE: IEEE 802.11i/WPA2 Version 1
          Cell 02 - Address: 66:77:88:99:AA:BB
                    ESSID:"OpenCafe"
                    Signal level=-80 dBm
                    Encryption key:off
          Cell 03 - Address: CC:DD:EE:FF:00:11
                    ESSID:"Test Net 1"
                    Signal level=-70 dBm
                    Encryption key:on
          Cell 04 - Address: 22:33:44:55:66:77
                    ESSID:""
                    Signal level=-40 dBm
                    Encryption key:on
`)
	got := parseIwlistScan(in)
	// hidden ("") dropped; "Test Net 1" dedup'd to the stronger -55; 2 unique SSIDs.
	if len(got) != 2 {
		t.Fatalf("want 2 networks, got %d (%+v)", len(got), got)
	}
	if got[0].SSID != "Test Net 1" || got[0].SignalDBm != -55 || !got[0].Secured {
		t.Errorf("strongest wrong: %+v", got[0])
	}
	if got[1].SSID != "OpenCafe" || got[1].Secured {
		t.Errorf("second wrong: %+v", got[1])
	}
}

func TestParseIwlistAPsAndRoamTarget(t *testing.T) {
	in := []byte(`wlan0     Scan completed :
          Cell 01 - Address: 02:11:22:33:44:A1
                    ESSID:"Home"
                    Protocol:IEEE 802.11bgn
                    Frequency:2.437 GHz (Channel 6)
                    Quality=100/100  Signal level=-35 dBm
                    Encryption key:on
          Cell 02 - Address: 02:11:22:33:44:B2
                    ESSID:"Home"
                    Frequency:2.437 GHz (Channel 6)
                    Quality=0/100  Signal level=-82 dBm
                    Encryption key:on
          Cell 03 - Address: 02:11:22:33:44:C3
                    ESSID:"Home"
                    Frequency:2.462 GHz (Channel 11)
                    Quality=0/100  Signal level=-42 dBm
                    Encryption key:on
          Cell 04 - Address: 02:AA:BB:CC:DD:E4
                    ESSID:"Neighbour"
                    Channel:1
                    Signal level=-20 dBm
                    Encryption key:on
`)
	aps := parseIwlistAPs(in, "02:11:22:33:44:b2")
	if len(aps) != 4 {
		t.Fatalf("want 4 APs, got %d: %+v", len(aps), aps)
	}
	if aps[0].BSSID != "02:AA:BB:CC:DD:E4" || aps[0].Channel != 1 {
		t.Errorf("strongest first wrong: %+v", aps[0])
	}
	if aps[1].BSSID != "02:11:22:33:44:A1" || aps[1].Channel != 6 || aps[1].SignalDBm != -35 {
		t.Errorf("second wrong: %+v", aps[1])
	}
	var cur AccessPoint
	for _, ap := range aps {
		if ap.Current {
			cur = ap
		}
	}
	if cur.BSSID != "02:11:22:33:44:B2" || cur.Channel != 6 {
		t.Errorf("current not marked: %+v", cur)
	}

	// Far AP (-82 in the scan) → the -35 one of the same SSID; the stronger
	// neighbour network is never a target.
	if tg, ok := RoamTarget(aps, "Home", cur.BSSID, -75, 10); !ok || tg.BSSID != "02:11:22:33:44:A1" {
		t.Errorf("RoamTarget = %+v,%v; want the -35 dBm AP", tg, ok)
	}
	// On the best AP already: nothing to gain.
	if tg, ok := RoamTarget(aps, "Home", "02:11:22:33:44:A1", -35, 10); ok {
		t.Errorf("should not roam away from the best AP, got %+v", tg)
	}
	// Gain not met: current -42 vs best other -35 (7 dB < 10).
	if _, ok := RoamTarget(aps, "Home", "02:11:22:33:44:C3", -42, 10); ok {
		t.Error("7 dB improvement must not trigger a 10 dB gain")
	}
	// Current AP missing from the scan: fall back to the link's own signal.
	if tg, ok := RoamTarget(aps[:2], "Home", "AA:AA:AA:AA:AA:AA", -80, 10); !ok || tg.SignalDBm != -35 {
		t.Errorf("fallback ref failed: %+v,%v", tg, ok)
	}
}

func TestRoamDefaults(t *testing.T) {
	on, th, g := AdapterConfig{}.Roam()
	if !on || th != DefaultRoamThreshold || g != DefaultRoamGain {
		t.Errorf("defaults = %v,%d,%d", on, th, g)
	}
	on, th, g = AdapterConfig{RoamOff: true, RoamThreshold: -65, RoamGain: 6}.Roam()
	if on || th != -65 || g != 6 {
		t.Errorf("explicit = %v,%d,%d", on, th, g)
	}
}

func TestAdapterStoreRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "netadapters.json")
	s := LoadAdapterStore(path) // missing → empty
	if _, ok := s.Get("eth0"); ok {
		t.Fatal("fresh store should be empty")
	}

	// Seed only fills when absent.
	if err := s.Seed(AdapterConfig{Iface: "eth0", Enabled: false, Mode: "dhcp"}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	if err := s.Seed(AdapterConfig{Iface: "eth0", Enabled: true, Mode: "static"}); err != nil {
		t.Fatalf("seed2: %v", err)
	}
	if c, _ := s.Get("eth0"); c.Enabled || c.Mode != "dhcp" {
		t.Errorf("Seed overwrote existing config: %+v", c)
	}

	// Put replaces and persists.
	if err := s.Put(AdapterConfig{Iface: "eth1", Enabled: true, Mode: "static", IP: "10.0.0.5", Netmask: "255.255.255.0"}); err != nil {
		t.Fatalf("put: %v", err)
	}
	s2 := LoadAdapterStore(path)
	c, ok := s2.Get("eth1")
	if !ok || c.IP != "10.0.0.5" || c.Mode != "static" {
		t.Errorf("eth1 not persisted: %+v ok=%v", c, ok)
	}
	if all := s2.All(); len(all) != 2 || all[0].Iface != "eth0" || all[1].Iface != "eth1" {
		t.Errorf("All() = %+v, want eth0,eth1 ordered", all)
	}
}
