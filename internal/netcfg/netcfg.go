// Package netcfg brings the controller's WiFi/network up from the firmware's own
// configuration, replacing the stock init scripts and the hand-run shell. The
// bring-up (proven by hand on the box) associates wlan0 with wpa_supplicant using
// the wext backend the 8188eu driver needs, then gets an address via busybox
// udhcpc (with an embedded event script) or a static config. OS-touching code is
// in netcfg_linux.go; this file holds the platform-neutral types and the pure,
// unit-tested helpers.
package netcfg

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

//go:embed udhcpc.script
var udhcpcScript []byte

// HasIPv4 reports whether iface currently holds an IPv4 address. It reads the
// kernel's address list directly (no ifconfig), so it is cheap enough for the
// WiFi link watchdog's periodic check. A missing interface reports false.
func HasIPv4(iface string) bool {
	in, err := net.InterfaceByName(iface)
	if err != nil {
		return false
	}
	addrs, err := in.Addrs()
	if err != nil {
		return false
	}
	for _, ad := range addrs {
		if ipn, ok := ad.(*net.IPNet); ok && ipn.IP.To4() != nil {
			return true
		}
	}
	return false
}

// Config is the network configuration projected from the app config.
type Config struct {
	Enabled     bool
	SSID        string
	PSK         string
	Mode        string // "dhcp" (default) or "static"
	IP          string
	Netmask     string
	Gateway     string
	DNS         string
	DisableEth0 bool
	Iface       string // default "wlan0"
}

func (c Config) iface() string {
	if c.Iface == "" {
		return "wlan0"
	}
	return c.Iface
}

// Status is a snapshot of the wireless interface for the web UI.
type Status struct {
	Iface           string `json:"iface"`
	Up              bool   `json:"up"`
	SSID            string `json:"ssid"`
	AccessPoint     string `json:"access_point"`
	SignalDBm       int    `json:"signal_dbm"`
	IP              string `json:"ip"`
	HasDefaultRoute bool   `json:"has_default_route"`
}

// buildWPAConf renders a wpa_supplicant.conf for an SSID and a ready-made psk
// line (either a hashed `psk=<hex>` from wpa_passphrase or a quoted
// `psk="passphrase"` fallback). Kept as a pure function so it is unit-testable;
// the hashing (which needs wpa_passphrase on the controller) happens in the
// linux-only Apply. The hashed form is what associates reliably with the 8188eu
// driver here (plaintext did not), so we match the proven hand-run config.
func buildWPAConf(ssid, pskLine string) string {
	esc := func(s string) string {
		s = strings.ReplaceAll(s, `\`, `\\`)
		return strings.ReplaceAll(s, `"`, `\"`)
	}
	var b strings.Builder
	b.WriteString("ctrl_interface=/var/run/wpa_supplicant\n")
	b.WriteString("update_config=1\n")
	b.WriteString("network={\n")
	fmt.Fprintf(&b, "\tssid=\"%s\"\n", esc(ssid))
	fmt.Fprintf(&b, "\t%s\n", pskLine)
	b.WriteString("}\n")
	return b.String()
}

// buildWPAConfWPA3 renders a WPA2/WPA3 transition-mode wpa_supplicant.conf for
// the nl80211 backend (new kernels): the network accepts SAE (WPA3) as well as
// PSK/PSK-SHA256 (WPA2), with management-frame protection optional, so
// wpa_supplicant picks WPA3 when the AP offers it and WPA2 otherwise. SAE needs
// the plaintext passphrase (sae_password); WPA2 keeps using the hashed psk line.
// sae_pwe=2 allows both the hunting-and-pecking and hash-to-element SAE methods.
// The SSID is written as hex (any byte is safe); the passphrase raw inside the
// quotes, since wpa_supplicant takes everything up to the line's last quote,
// with no escape sequences.
func buildWPAConfWPA3(ssid, pskLine, passphrase string) string {
	var b strings.Builder
	b.WriteString("ctrl_interface=/var/run/wpa_supplicant\n")
	b.WriteString("update_config=1\n")
	b.WriteString("sae_pwe=2\n")
	b.WriteString("network={\n")
	fmt.Fprintf(&b, "\tssid=%x\n", ssid)
	fmt.Fprintf(&b, "\t%s\n", pskLine)
	fmt.Fprintf(&b, "\tsae_password=\"%s\"\n", passphrase)
	b.WriteString("\tkey_mgmt=SAE WPA-PSK WPA-PSK-SHA256\n")
	b.WriteString("\tieee80211w=1\n")
	b.WriteString("}\n")
	return b.String()
}

// wpa3Passphrase reports whether a stored WiFi secret can be used for WPA3-SAE:
// a passphrase (8-63 printable characters, no newline). A 64-hex raw PSK has no
// passphrase behind it, so only WPA2 is possible with it.
func wpa3Passphrase(psk string) bool {
	if len(psk) < 8 || len(psk) > 63 || strings.ContainsAny(psk, "\r\n") {
		return false
	}
	return true
}

// parseKernelMajor returns the major version from /proc/sys/kernel/osrelease
// text ("6.18.69" -> 6, "2.6.38.8" -> 2), or 0 if it cannot be parsed.
func parseKernelMajor(release string) int {
	s := strings.TrimSpace(release)
	if i := strings.IndexByte(s, '.'); i >= 0 {
		s = s[:i]
	}
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0
		}
		n = n*10 + int(c-'0')
	}
	return n
}

// SecurityLabel turns wpa_supplicant's STATUS key_mgmt ("SAE", "WPA2-PSK",
// "WPA2-PSK-SHA256", "WPA-PSK", "NONE") into a label for the UI; "" if unknown.
func SecurityLabel(keyMgmt string) string {
	switch k := strings.ToUpper(strings.TrimSpace(keyMgmt)); {
	case k == "":
		return ""
	case strings.Contains(k, "SAE"):
		return "WPA3-SAE"
	case strings.HasPrefix(k, "WPA2"):
		return "WPA2-PSK"
	case strings.HasPrefix(k, "WPA"):
		return "WPA-PSK"
	case k == "NONE":
		return "open"
	default:
		return k
	}
}

// renderUDHCPCScript returns the embedded udhcpc event script. Pure — unit-tested.
func renderUDHCPCScript() []byte { return udhcpcScript }

// ---- multi-adapter ----------------------------------------------------------

// Adapter is a snapshot of one network interface for the web UI, with the live
// state merged with any persisted per-adapter configuration.
type Adapter struct {
	Name         string `json:"name"`
	Type         string `json:"type"` // wifi | wired | gadget | loopback | other
	Up           bool   `json:"up"`
	Carrier      bool   `json:"carrier"` // link detected (cable/association)
	MAC          string `json:"mac"`
	IP           string `json:"ip"`
	Netmask      string `json:"netmask"`
	Speed        int    `json:"speed"` // Mbit/s, 0 if unknown
	Mode         string `json:"mode"`  // configured: dhcp | static
	Enabled      bool   `json:"enabled"`
	Gateway      string `json:"gateway"`      // stored static gateway (for the form)
	DNS          string `json:"dns"`          // stored static DNS (for the form)
	System       bool   `json:"system"`       // locked (usb0 gadget lifeline, loopback)
	Configurable bool   `json:"configurable"` // the Adapters tab may set DHCP/static
	ToggleOnly   bool   `json:"toggle_only"`  // eth0: enable/disable only (known-bad onboard port)
	HasRoute     bool   `json:"has_route"`    // owns the default route

	// WiFi (wlan*) only:
	Wifi          bool   `json:"wifi"`                   // render WiFi config (SSID + scan + connect)
	SSID          string `json:"ssid"`                   // configured / associated SSID
	SignalDBm     int    `json:"signal_dbm"`             // associated signal (negative dBm); 0 if not associated
	PSKSet        bool   `json:"psk_set"`                // a password is stored (secret never sent)
	Present       bool   `json:"present"`                // the interface actually exists (false = placeholder row)
	AccessPoint   string `json:"access_point,omitempty"` // associated BSSID
	RoamEnabled   bool   `json:"roam_enabled"`
	RoamThreshold int    `json:"roam_threshold"`       // dBm
	RoamGain      int    `json:"roam_gain"`            // dB
	Supplicant    string `json:"supplicant,omitempty"` // wpa_supplicant in use, e.g. "v2.11 (ihc)"
	Security      string `json:"security,omitempty"`   // link security in use: WPA3-SAE / WPA2-PSK / …
}

// parseSupplicantVersion extracts "v2.11" from `wpa_supplicant -v` output
// ("wpa_supplicant v2.11\nCopyright ..."); "" if absent.
func parseSupplicantVersion(out []byte) string {
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) >= 2 && f[0] == "wpa_supplicant" && strings.HasPrefix(f[1], "v") {
			return f[1]
		}
	}
	return ""
}

// WiFiNetwork is one nearby access point from a scan.
type WiFiNetwork struct {
	SSID      string `json:"ssid"`
	SignalDBm int    `json:"signal_dbm"` // negative dBm, 0 if unknown
	Secured   bool   `json:"secured"`
}

// onboardPort is the known-bad onboard wired port. It is governed by the WiFi/
// Network settings (the "disable onboard port" toggle) and shares wlan0's subnet,
// so the Adapters tab shows it but does not independently reconfigure it.
const onboardPort = "eth0"

// AdapterConfig is the persisted per-adapter configuration (storage/netadapters.json).
// For a wlan interface it also carries the per-adapter WiFi credentials (the user
// chose per-adapter WiFi config).
type AdapterConfig struct {
	Iface   string `json:"iface"`
	Enabled bool   `json:"enabled"`
	Mode    string `json:"mode"` // dhcp | static
	IP      string `json:"ip"`
	Netmask string `json:"netmask"`
	Gateway string `json:"gateway"`
	DNS     string `json:"dns"`
	SSID    string `json:"ssid,omitempty"` // wlan only
	PSK     string `json:"psk,omitempty"`  // wlan only (stored on the controller's own flash)

	// WiFi roaming (wlan only). Zero values mean the defaults, so existing stores
	// get roaming on with DefaultRoamThreshold / DefaultRoamGain.
	RoamOff       bool `json:"roam_off,omitempty"`       // disable automatic roaming
	RoamThreshold int  `json:"roam_threshold,omitempty"` // dBm; roam only while weaker than this
	RoamGain      int  `json:"roam_gain,omitempty"`      // dB; another AP must be this much stronger
}

// Roaming defaults: look for a better access point only while the link is
// weaker than -70 dBm, and move only to one at least 10 dB stronger.
const (
	DefaultRoamThreshold = -70
	DefaultRoamGain      = 10
)

// Roam returns the effective roaming settings (defaults filled in).
func (c AdapterConfig) Roam() (enabled bool, threshold, gain int) {
	threshold, gain = c.RoamThreshold, c.RoamGain
	if threshold == 0 {
		threshold = DefaultRoamThreshold
	}
	if gain <= 0 {
		gain = DefaultRoamGain
	}
	return !c.RoamOff, threshold, gain
}

// AccessPoint is one BSS (radio) from a scan: several can share one SSID in a
// multi-AP network, which is what roaming chooses between.
type AccessPoint struct {
	BSSID     string `json:"bssid"`
	SSID      string `json:"ssid"`
	Channel   int    `json:"channel"`
	SignalDBm int    `json:"signal_dbm"` // negative dBm, 0 if unknown
	Secured   bool   `json:"secured"`
	Current   bool   `json:"current"` // the AP the adapter is associated with
}

var (
	reIwAddr    = regexp.MustCompile(`Address:\s*([0-9A-Fa-f]{2}(?::[0-9A-Fa-f]{2}){5})`)
	reIwChannel = regexp.MustCompile(`Channel[:= ]\s*(\d+)`)
)

// parseIwlistAPs parses `iwlist <if> scanning` into one entry per BSSID (no SSID
// dedup), marking the one equal to current, strongest first.
func parseIwlistAPs(b []byte, current string) []AccessPoint {
	var out []AccessPoint
	var cur *AccessPoint
	flush := func() {
		if cur != nil && cur.BSSID != "" {
			cur.Current = current != "" && strings.EqualFold(cur.BSSID, current)
			out = append(out, *cur)
		}
		cur = nil
	}
	for _, ln := range strings.Split(string(b), "\n") {
		if reIwCell.MatchString(ln) {
			flush()
			cur = &AccessPoint{}
		}
		if cur == nil {
			continue
		}
		if m := reIwAddr.FindStringSubmatch(ln); m != nil {
			cur.BSSID = strings.ToUpper(m[1])
		}
		if m := reIwESSID.FindStringSubmatch(ln); m != nil {
			cur.SSID = m[1]
		}
		if cur.Channel == 0 {
			if m := reIwChannel.FindStringSubmatch(ln); m != nil {
				cur.Channel = atoiSafe(m[1])
			}
		}
		if m := reIwSignal.FindStringSubmatch(ln); m != nil {
			cur.SignalDBm = atoiSafe(m[1])
		}
		if m := reIwEnc.FindStringSubmatch(ln); m != nil {
			cur.Secured = m[1] == "on"
		}
	}
	flush()
	rank := func(d int) int {
		if d == 0 {
			return -1 << 30
		}
		return d
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && rank(out[j].SignalDBm) > rank(out[j-1].SignalDBm); j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// RoamTarget decides whether to roam. Given a scan, the network name, the
// current BSSID and the link's own (smoothed) signal, it returns the strongest
// other AP of the same SSID if that AP is at least gain dB stronger than the
// current one. The current AP's level from the same scan is preferred over
// curDBm, so both sides of the comparison are measured the same way.
func RoamTarget(aps []AccessPoint, ssid, current string, curDBm, gain int) (AccessPoint, bool) {
	ref := curDBm
	for _, ap := range aps {
		if strings.EqualFold(ap.BSSID, current) && ap.SignalDBm < 0 {
			ref = ap.SignalDBm
		}
	}
	var best AccessPoint
	found := false
	for _, ap := range aps {
		if ap.SSID != ssid || strings.EqualFold(ap.BSSID, current) || ap.SignalDBm >= 0 {
			continue
		}
		if !found || ap.SignalDBm > best.SignalDBm {
			best, found = ap, true
		}
	}
	if !found || ref >= 0 || best.SignalDBm < ref+gain {
		return AccessPoint{}, false
	}
	return best, true
}

// classifyAdapter maps an interface name to a type and whether the firmware treats
// it as system-managed (locked from the Adapters UI). The USB gadget (usb*/rndis*)
// is the no-auth lifeline to a host and must never be reconfigured; lo is the
// loopback. wlan* is configurable (WiFi SSID/scan/connect, not locked).
func classifyAdapter(name string) (typ string, system bool) {
	switch {
	case name == "lo":
		return "loopback", true
	case strings.HasPrefix(name, "wlan"), strings.HasPrefix(name, "wifi"), strings.HasPrefix(name, "ra"):
		return "wifi", false
	case strings.HasPrefix(name, "usb"), strings.HasPrefix(name, "rndis"):
		return "gadget", true
	default:
		return "wired", false
	}
}

// AdapterKind is the exported classifyAdapter: an interface's type ("wired",
// "wifi", "gadget", "loopback") and whether it is system-managed.
func AdapterKind(name string) (typ string, system bool) { return classifyAdapter(name) }

// LinkObs is a cheap snapshot of one interface (no external tools), taken every
// few seconds by the app's link supervisor. Index is the kernel ifindex: a
// re-plugged USB adapter comes back under the same name with a new index.
type LinkObs struct {
	Present bool
	Index   int
	AdminUp bool
	Carrier bool
	HasIPv4 bool
}

// SetOnboardEnabled fixes up the onboard eth0 row's Enabled flag in a list from
// Adapters(). eth0 is the one adapter whose enable state is NOT in the adapter
// store — it is the global NetDisableEth0 setting — so Adapters() cannot know it
// and defaults the row to enabled. The app calls this with !NetDisableEth0 after
// Adapters() so the UI toggle reflects (and sticks to) the real state.
func SetOnboardEnabled(list []Adapter, enabled bool) {
	for i := range list {
		if list[i].Name == onboardPort {
			list[i].Enabled = enabled
		}
	}
}

// reIwESSID/reIwSignal/reIwEnc parse `iwlist <if> scanning` cells.
var (
	reIwCell   = regexp.MustCompile(`^\s*Cell `)
	reIwESSID  = regexp.MustCompile(`ESSID:"([^"]*)"`)
	reIwSignal = regexp.MustCompile(`Signal level[=:]\s*(-?\d+)\s*dBm`)
	reIwEnc    = regexp.MustCompile(`Encryption key:(on|off)`)
)

func atoiSafe(s string) int { n, _ := strconv.Atoi(strings.TrimSpace(s)); return n }

// parseIwlistScan parses `iwlist <if> scanning` output into networks, dedup'd by
// SSID (strongest signal kept), hidden/empty SSIDs dropped, strongest first.
func parseIwlistScan(b []byte) []WiFiNetwork {
	best := map[string]WiFiNetwork{}
	var cur *WiFiNetwork
	flush := func() {
		if cur != nil && cur.SSID != "" {
			if prev, ok := best[cur.SSID]; !ok || cur.SignalDBm < 0 && cur.SignalDBm > prev.SignalDBm {
				best[cur.SSID] = *cur
			}
		}
		cur = nil
	}
	for _, ln := range strings.Split(string(b), "\n") {
		if reIwCell.MatchString(ln) {
			flush()
			cur = &WiFiNetwork{}
		}
		if cur == nil {
			continue
		}
		if m := reIwESSID.FindStringSubmatch(ln); m != nil {
			cur.SSID = m[1]
		}
		if m := reIwSignal.FindStringSubmatch(ln); m != nil {
			cur.SignalDBm = atoiSafe(m[1])
		}
		if m := reIwEnc.FindStringSubmatch(ln); m != nil {
			cur.Secured = m[1] == "on"
		}
	}
	flush()
	out := make([]WiFiNetwork, 0, len(best))
	for _, n := range best {
		out = append(out, n)
	}
	// strongest (closest to 0) first; unknown (0) last
	sortWiFi(out)
	return out
}

func sortWiFi(ns []WiFiNetwork) {
	rank := func(d int) int {
		if d == 0 {
			return -1 << 30 // unknown signal sinks to the bottom
		}
		return d
	}
	for i := 1; i < len(ns); i++ {
		for j := i; j > 0 && rank(ns[j].SignalDBm) > rank(ns[j-1].SignalDBm); j-- {
			ns[j], ns[j-1] = ns[j-1], ns[j]
		}
	}
}

// AdapterStore is a small persistent registry of per-adapter configs, saved
// atomically (temp file + rename), matching the wireless/driver registries.
type AdapterStore struct {
	mu   sync.Mutex
	path string
	cfgs map[string]AdapterConfig
}

// LoadAdapterStore reads the registry; a missing file yields an empty store.
func LoadAdapterStore(path string) *AdapterStore {
	s := &AdapterStore{path: path, cfgs: map[string]AdapterConfig{}}
	if b, err := os.ReadFile(path); err == nil {
		var list []AdapterConfig
		if json.Unmarshal(b, &list) == nil {
			for _, c := range list {
				if c.Iface != "" {
					s.cfgs[c.Iface] = c
				}
			}
		}
	}
	return s
}

// Get returns the stored config for an interface, if any.
func (s *AdapterStore) Get(iface string) (AdapterConfig, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.cfgs[iface]
	return c, ok
}

// Has reports whether a config is stored for the interface.
func (s *AdapterStore) Has(iface string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.cfgs[iface]
	return ok
}

// All returns the stored configs, ordered by interface name.
func (s *AdapterStore) All() []AdapterConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]AdapterConfig, 0, len(s.cfgs))
	for _, c := range s.cfgs {
		out = append(out, c)
	}
	sortAdapterConfigs(out)
	return out
}

// Put stores or replaces a config and persists the registry.
func (s *AdapterStore) Put(cfg AdapterConfig) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfgs[cfg.Iface] = cfg
	return s.saveLocked()
}

// Seed stores a config only if none exists yet for that interface (first-run
// defaults), persisting if it added anything.
func (s *AdapterStore) Seed(cfg AdapterConfig) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.cfgs[cfg.Iface]; ok {
		return nil
	}
	s.cfgs[cfg.Iface] = cfg
	return s.saveLocked()
}

func (s *AdapterStore) saveLocked() error {
	if s.path == "" {
		return nil
	}
	list := make([]AdapterConfig, 0, len(s.cfgs))
	for _, c := range s.cfgs {
		list = append(list, c)
	}
	sortAdapterConfigs(list)
	b, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func sortAdapterConfigs(list []AdapterConfig) {
	// simple insertion sort by Iface — lists are tiny
	for i := 1; i < len(list); i++ {
		for j := i; j > 0 && list[j].Iface < list[j-1].Iface; j-- {
			list[j], list[j-1] = list[j-1], list[j]
		}
	}
}
