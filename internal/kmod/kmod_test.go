package kmod

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestVersionIDAndCompat(t *testing.T) {
	if got := versionID(ModInfo{SrcVersion: "09776CF399953E4B18320DE"}, "abc"); got != "09776CF399953E4B18320DE" {
		t.Errorf("srcversion id = %q", got)
	}
	if got := versionID(ModInfo{}, "732d336497707b0183de1ee627ac958c"); got != "md5-732d33649770" {
		t.Errorf("md5 id = %q", got)
	}
	if got := versionID(ModInfo{SrcVersion: "../x"}, "0123456789abcdef"); got != "md5-0123456789ab" {
		t.Errorf("unsafe srcversion must fall back to md5, got %q", got)
	}
	for _, bad := range []string{"", "../a", "a/b", "a.ko", "x y"} {
		if validVersionID(bad) {
			t.Errorf("validVersionID(%q) = true", bad)
		}
	}
	if !vermagicCompatible("2.6.38.8 preempt mod_unload modversions ARMv5", "2.6.38.8") {
		t.Error("matching vermagic rejected")
	}
	if vermagicCompatible("2.6.38 preempt", "2.6.38.8") || vermagicCompatible("2.6.38.88 x", "2.6.38.8") {
		t.Error("other kernel accepted")
	}
}

func TestParseModulesAlias(t *testing.T) {
	in := []byte("# Aliases extracted from modules themselves.\n" +
		"alias usb:v148Fp5370d*dc*dsc*dp*ic*isc*ip*in* rt2800usb\n" +
		"alias usb:v148Fp3070d*dc*dsc*dp*ic*isc*ip*in* rt2800usb\n" +
		"alias net-pf-10 ipv6\n" +
		"alias sdio:c*v02D0d4329* brcmfmac\n" +
		"alias usb:v04B4pBD17d*dc*dsc*dp*ic*isc*ip*in* brcmfmac\n" +
		"garbage line\n")
	al := parseModulesAlias(in)
	if st := al["rt2800usb"]; st.ids != 2 || len(st.buses) != 1 || st.buses[0] != "usb" {
		t.Errorf("rt2800usb = %+v", st)
	}
	if _, ok := al["ipv6"]; ok {
		t.Error("protocol alias net-pf-10 counted as hardware")
	}
	if st := al["brcmfmac"]; st.ids != 2 || strings.Join(st.buses, ",") != "sdio,usb" {
		t.Errorf("brcmfmac = %+v", st)
	}
}

func TestOtherKernelHelpers(t *testing.T) {
	if got := otherKernel("2.6.38.8 preempt mod_unload modversions ARMv5", "6.18.69"); got != "2.6.38.8" {
		t.Errorf("otherKernel = %q", got)
	}
	if got := otherKernel("6.18.69 mod_unload ARMv5 p2v8", "6.18.69"); got != "" {
		t.Errorf("same kernel flagged: %q", got)
	}
	if got := otherKernel("", "6.18.69"); got != "" {
		t.Errorf("unknown vermagic flagged: %q", got)
	}
	if got := releaseOfModPath("/lib/modules/2.6.38.8/kernel/drivers/net/wireless/rtl8188eu/8188eu.ko"); got != "2.6.38.8" {
		t.Errorf("releaseOfModPath = %q", got)
	}
	if got := releaseOfModPath("/mnt/fsuser-1/x.ko"); got != "" {
		t.Errorf("releaseOfModPath outside /lib/modules = %q", got)
	}
	for _, ok := range []string{"rt2800usb", "nfs", "usb_f_ecm", "ath9k-htc"} {
		if !validModName(ok) {
			t.Errorf("validModName(%q) = false", ok)
		}
	}
	for _, bad := range []string{"", "../x", "a b", "x;reboot", "a/b"} {
		if validModName(bad) {
			t.Errorf("validModName(%q) = true", bad)
		}
	}
}

func TestParseProcModules(t *testing.T) {
	// Real-ish /proc/modules sample: usbnet used by cdc_ether; a leaf with "-".
	in := []byte("cdc_ether 4824 0 - Live 0xbf008000\n" +
		"usbnet 18901 1 cdc_ether, Live 0xbf000000\n" +
		"ihc_hello 952 0 - Live 0xbf020000\n" +
		"\n")
	got := parseProcModules(in)
	if len(got) != 3 {
		t.Fatalf("want 3 modules, got %d (%+v)", len(got), got)
	}
	by := loadedByName(got)
	un, ok := by["usbnet"]
	if !ok {
		t.Fatal("usbnet not parsed")
	}
	if un.Size != 18901 || un.RefCount != 1 {
		t.Errorf("usbnet size/refcount = %d/%d, want 18901/1", un.Size, un.RefCount)
	}
	if len(un.UsedBy) != 1 || un.UsedBy[0] != "cdc_ether" {
		t.Errorf("usbnet usedby = %v, want [cdc_ether]", un.UsedBy)
	}
	if ce := by["cdc_ether"]; len(ce.UsedBy) != 0 {
		t.Errorf("cdc_ether usedby = %v, want empty", ce.UsedBy)
	}
}

func TestParseModInfoData(t *testing.T) {
	// A .modinfo section is NUL-separated key=value pairs. Two parm entries with a
	// repeated name must count once; a parm with type metadata is not double-counted.
	in := []byte("version=v4.3.0.9_15178\x00" +
		"srcversion=09776CF2A3B1E4D5\x00" +
		"vermagic=2.6.38.8 preempt mod_unload modversions ARMv5 \x00" +
		"description=Realtek 802.11n USB wireless\x00" +
		"author=Realtek/lwfinger\x00" +
		"license=GPL\x00" +
		"depends=cfg80211\x00" +
		"alias=usb:v0BDAp8179\x00" +
		"parm=rtw_ips_mode:The default IPS mode (int)\x00" +
		"parmtype=rtw_ips_mode:int\x00" +
		"parm=rtw_debug:Debug level (int)\x00")
	mi := parseModInfoData(in)
	if mi.Version != "v4.3.0.9_15178" {
		t.Errorf("version = %q", mi.Version)
	}
	if mi.SrcVersion != "09776CF2A3B1E4D5" {
		t.Errorf("srcversion = %q", mi.SrcVersion)
	}
	if mi.Info != "Realtek 802.11n USB wireless" {
		t.Errorf("info = %q", mi.Info)
	}
	if mi.License != "GPL" {
		t.Errorf("license = %q", mi.License)
	}
	if len(mi.Depends) != 1 || mi.Depends[0] != "cfg80211" {
		t.Errorf("depends = %v", mi.Depends)
	}
	if mi.Params != 2 {
		t.Errorf("params = %d, want 2", mi.Params)
	}
}

func TestBusyReason(t *testing.T) {
	mods := parseProcModules([]byte("cdc_ether 4824 0 - Live 0xbf008000\n" +
		"usbnet 18901 1 cdc_ether, Live 0xbf000000\n" +
		"held 100 2 - Live 0xbf030000\n"))
	by := loadedByName(mods)
	if r := busyReason(by["cdc_ether"]); r != "" {
		t.Errorf("cdc_ether should be unloadable, got %q", r)
	}
	if r := busyReason(by["usbnet"]); !strings.Contains(r, "in use by cdc_ether") {
		t.Errorf("usbnet reason = %q, want it to name cdc_ether", r)
	}
	if r := busyReason(by["held"]); !strings.Contains(r, "2 reference") {
		t.Errorf("held reason = %q, want a refcount explanation", r)
	}
}

func TestLinkNeededBy(t *testing.T) {
	views := []DriverView{
		{Name: "usbnet"},
		{Name: "cdc_ether", Depends: []string{"usbnet"}},
		{Name: "old_eth", Depends: []string{"usbnet"}, Archived: true}, // removed: doesn't count
		{Name: "8188eu"},
	}
	linkNeededBy(views)
	if got := views[0].NeededBy; len(got) != 1 || got[0] != "cdc_ether" {
		t.Errorf("usbnet needed_by = %v, want [cdc_ether]", got)
	}
	if len(views[3].NeededBy) != 0 {
		t.Errorf("8188eu needed_by = %v, want none", views[3].NeededBy)
	}
}

func TestBootDepsLockToggle(t *testing.T) {
	views := []DriverView{
		{Name: "usbnet", Autoload: true},
		{Name: "cdc_ether", Autoload: true, Depends: []string{"usbnet"}},
		{Name: "8188eu", Autoload: true},
	}
	linkNeededBy(views)
	linkBootDeps(views)
	// usbnet can't stop loading at boot while cdc_ether does.
	if r := bootConflict(views, "usbnet", false); !strings.Contains(r, "cdc_ether loads at boot") {
		t.Errorf("usbnet off: %q", r)
	}
	if r := bootConflict(views, "cdc_ether", false); r != "" {
		t.Errorf("cdc_ether off should be allowed, got %q", r)
	}
	if r := bootConflict(views, "8188eu", false); r != "" {
		t.Errorf("8188eu off should be allowed, got %q", r)
	}

	// Once cdc_ether is off, usbnet may go off; then cdc_ether can't come back on first.
	views[1].Autoload, views[0].Autoload = false, false
	linkBootDeps(views)
	if r := bootConflict(views, "usbnet", false); r != "" {
		t.Errorf("usbnet off after cdc_ether off: %q", r)
	}
	if r := bootConflict(views, "cdc_ether", true); !strings.Contains(r, "turn on load at boot for usbnet first") {
		t.Errorf("cdc_ether on with usbnet off: %q", r)
	}
	if r := bootConflict(views, "usbnet", true); r != "" {
		t.Errorf("usbnet on should be allowed, got %q", r)
	}
}

func TestBootOrderDependenciesFirst(t *testing.T) {
	// Installed in the "wrong" order: the dependant has the lower Order.
	ents := []Entry{
		{Name: "cdc_ether", Order: 0},
		{Name: "rndis_host", Order: 1},
		{Name: "usbnet", Order: 2},
		{Name: "loop_a", Order: 3},
		{Name: "loop_b", Order: 4},
	}
	deps := map[string][]string{
		"cdc_ether":  {"usbnet"},
		"rndis_host": {"cdc_ether", "usbnet"},
		"loop_a":     {"loop_b"}, // a cycle must not hang or drop entries
		"loop_b":     {"loop_a"},
	}
	got := bootOrder(ents, deps)
	pos := map[string]int{}
	for i, e := range got {
		pos[e.Name] = i
	}
	if len(got) != len(ents) {
		t.Fatalf("bootOrder dropped entries: %v", got)
	}
	if !(pos["usbnet"] < pos["cdc_ether"] && pos["cdc_ether"] < pos["rndis_host"]) {
		t.Errorf("dependencies not first: %v", pos)
	}
}

func TestSanitizeFileAndModuleName(t *testing.T) {
	cases := []struct{ in, file, mod string }{
		{"usbnet.ko", "usbnet.ko", "usbnet"},
		{"cdc_ether.ko", "cdc_ether.ko", "cdc_ether"},
		{"/tmp/../etc/evil", "evil.ko", "evil"}, // basename only — path stripped
		{`C:\windows\rtl-8153.ko`, "rtl-8153.ko", "rtl_8153"},
		{"...hidden", "hidden.ko", "hidden"},
		{"", "driver.ko", "driver"},
		{"a b;c|d.ko", "abcd.ko", "abcd"},
	}
	for _, c := range cases {
		if f := sanitizeFile(c.in); f != c.file {
			t.Errorf("sanitizeFile(%q) = %q, want %q", c.in, f, c.file)
		}
		if m := moduleName(c.in); m != c.mod {
			t.Errorf("moduleName(%q) = %q, want %q", c.in, m, c.mod)
		}
	}
}

func TestManifestRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "drivers.json")
	m := loadManifest(path) // missing file → empty, no error
	if len(m.listLocked()) != 0 {
		t.Fatal("fresh manifest should be empty")
	}
	m.mu.Lock()
	o1 := m.nextOrderLocked()
	m.putLocked(Entry{Name: "usbnet", File: "usbnet.ko", Autoload: true, Order: o1})
	o2 := m.nextOrderLocked()
	m.putLocked(Entry{Name: "cdc_ether", File: "cdc_ether.ko", Autoload: true, Order: o2})
	if err := m.saveLocked(); err != nil {
		t.Fatalf("save: %v", err)
	}
	m.mu.Unlock()
	if o1 != 0 || o2 != 1 {
		t.Errorf("orders = %d,%d, want 0,1", o1, o2)
	}

	// Reload from disk and verify persistence + order.
	m2 := loadManifest(path)
	ents := m2.listLocked()
	if len(ents) != 2 {
		t.Fatalf("reloaded %d entries, want 2", len(ents))
	}
	if _, i := m2.getLocked("usbnet"); i < 0 {
		t.Error("usbnet missing after reload")
	}

	// put replaces by name (no duplicate).
	m2.mu.Lock()
	m2.putLocked(Entry{Name: "usbnet", File: "usbnet.ko", Autoload: false, Order: 0})
	e, _ := m2.getLocked("usbnet")
	m2.removeLocked("cdc_ether")
	left := len(m2.listLocked())
	m2.mu.Unlock()
	if e.Autoload {
		t.Error("putLocked did not replace usbnet (autoload still true)")
	}
	if left != 1 {
		t.Errorf("after remove, %d entries left, want 1", left)
	}
}

func TestMergeViews(t *testing.T) {
	entries := []Entry{
		{Name: "cdc_ether", File: "cdc_ether.ko", Autoload: true, Order: 1, Size: 4824},
		{Name: "usbnet", File: "usbnet.ko", Autoload: true, Order: 0, Size: 18901},
		{Name: "baddrv", File: "baddrv.ko", Order: 2, Quarantined: true,
			LastError: "hung the controller at boot; quarantined and disabled"},
	}
	mods := []LoadedMod{
		{Name: "usbnet", Size: 18901, RefCount: 1, UsedBy: []string{"cdc_ether"}},
		{Name: "cdc_ether", Size: 4824, RefCount: 0},
		{Name: "leds_gpio", Size: 2000}, // built-in / unmanaged loaded module
	}
	v := mergeViews(entries, mods)
	if len(v) != 4 {
		t.Fatalf("want 4 rows, got %d (%+v)", len(v), v)
	}
	// Managed drivers first, in install order: usbnet(0), cdc_ether(1), baddrv(2).
	if v[0].Name != "usbnet" || v[1].Name != "cdc_ether" || v[2].Name != "baddrv" {
		t.Errorf("order = %s,%s,%s; want usbnet,cdc_ether,baddrv", v[0].Name, v[1].Name, v[2].Name)
	}
	if v[0].Status != "loaded" || !v[0].Loaded || !v[0].Managed {
		t.Errorf("usbnet view = %+v, want loaded/managed", v[0])
	}
	if len(v[0].UsedBy) != 1 || v[0].UsedBy[0] != "cdc_ether" {
		t.Errorf("usbnet usedby = %v, want [cdc_ether]", v[0].UsedBy)
	}
	if v[2].Status != "quarantined" || v[2].Loaded {
		t.Errorf("baddrv view = %+v, want quarantined/not-loaded", v[2])
	}
	// The unmanaged loaded module comes last.
	last := v[3]
	if last.Name != "leds_gpio" || last.Managed || last.Status != "unmanaged" {
		t.Errorf("last row = %+v, want unmanaged leds_gpio", last)
	}
}
