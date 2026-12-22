//go:build linux

package netcfg

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// IHCSupplicant is where deploy/install-wpa-supplicant.sh puts the firmware's
// own wpa_supplicant (v2.11, static musl, wext BSSID-first patch — see
// docs/wpa_supplicant/). The rootfs has too little free space for it, so it
// lives on the user partition. When it is present and executable it is used
// instead of the stock v0.6.9; if it fails to start, the stock one is used.
const IHCSupplicant = "/mnt/fsuser-1/ihc/bin/wpa_supplicant"

var (
	supMu       sync.Mutex
	supVersions = map[string]string{} // binary path -> "v2.11"
	supFallback string                // why the ihc build was not used last time
	supNL80211  = map[string]bool{}   // binary path -> built with the nl80211 driver
)

// kernelMajor is the running kernel's major version (2 on the stock 2.6.38).
func kernelMajor() int {
	b, err := os.ReadFile("/proc/sys/kernel/osrelease")
	if err != nil {
		return 0
	}
	return parseKernelMajor(string(b))
}

// supplicantHasNL80211 reports (cached) whether bin lists the nl80211 driver in
// its `-h` help ("  nl80211 = Linux nl80211/cfg80211").
func supplicantHasNL80211(bin string) bool {
	supMu.Lock()
	v, ok := supNL80211[bin]
	supMu.Unlock()
	if ok {
		return v
	}
	if isExecutable(bin) {
		out, _ := runDirect(bin, "-h") // -h exits non-zero on some builds; only the text matters
		v = strings.Contains(string(out), "nl80211 =")
	}
	supMu.Lock()
	supNL80211[bin] = v
	supMu.Unlock()
	return v
}

// wpa3Capable reports whether ifc can use the WPA2/WPA3 (nl80211) path: a new
// kernel (the 2.6.38 stock kernel's 8188eu driver only works over wext), a
// cfg80211 device, and a system wpa_supplicant built with nl80211 (the new Linux
// rootfs has v2.11 with nl80211 + SAE; the stock rootfs has v0.6.9).
func wpa3Capable(ifc string) bool {
	if kernelMajor() < 5 {
		return false
	}
	if _, err := os.Stat("/sys/class/net/" + ifc + "/phy80211"); err != nil {
		return false
	}
	return supplicantHasNL80211(wpaBin)
}

// startSupplicantNL80211 starts the system wpa_supplicant on the nl80211 backend
// (WPA3-capable), used on new kernels.
func startSupplicantNL80211(ifc string) error {
	if out, err := runDirect(wpaBin, "-B", "-i", ifc, "-D", "nl80211", "-c", confPath); err != nil {
		return fmt.Errorf("wpa_supplicant (nl80211): %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// WiFiSecurity returns the link security wpa_supplicant negotiated on iface
// ("WPA3-SAE", "WPA2-PSK", …), or "" when not connected / no supplicant answers.
func WiFiSecurity(iface string) string {
	r, err := WPARequest(iface, "STATUS")
	if err != nil {
		return ""
	}
	state, km := "", ""
	for _, ln := range strings.Split(r, "\n") {
		if v, ok := strings.CutPrefix(ln, "wpa_state="); ok {
			state = strings.TrimSpace(v)
		}
		if v, ok := strings.CutPrefix(ln, "key_mgmt="); ok {
			km = v
		}
	}
	if state != "COMPLETED" {
		return ""
	}
	return SecurityLabel(km)
}

// startSupplicant starts wpa_supplicant in the background for ifc, preferring
// the firmware's build and falling back to the stock one.
func startSupplicant(ifc string) error {
	args := []string{"-B", "-i", ifc, "-D", "wext", "-c", confPath}
	if isExecutable(IHCSupplicant) {
		out, err := runDirect(IHCSupplicant, args...)
		if err == nil {
			setFallback("")
			return nil
		}
		setFallback(fmt.Sprintf("%v (%s)", err, strings.TrimSpace(string(out))))
		_, _ = runTool("killall", "wpa_supplicant")
	}
	if out, err := runDirect(wpaBin, args...); err != nil {
		return fmt.Errorf("wpa_supplicant: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func setFallback(s string) {
	supMu.Lock()
	supFallback = s
	supMu.Unlock()
}

func isExecutable(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.Mode().IsRegular() && fi.Mode()&0o111 != 0
}

// SupplicantInfo describes the wpa_supplicant that is running now (or, when
// none runs, the one that would be started), e.g. "v2.11 (ihc)" or
// "v0.6.9 (stock)".
func SupplicantInfo() string {
	bin := runningSupplicant()
	if bin == "" {
		bin = wpaBin
		if isExecutable(IHCSupplicant) {
			bin = IHCSupplicant
		}
	}
	supMu.Lock()
	v, ok := supVersions[bin]
	fb := supFallback
	supMu.Unlock()
	if !ok {
		out, _ := runDirect(bin, "-v")
		v = parseSupplicantVersion(out)
		supMu.Lock()
		supVersions[bin] = v
		supMu.Unlock()
	}
	if v == "" {
		v = "unknown"
	}
	kind := "stock"
	switch {
	case bin == IHCSupplicant:
		kind = "ihc"
	case kernelMajor() >= 5:
		kind = "system" // the new build's rootfs wpa_supplicant, not LK's v0.6.9
	}
	s := v + " (" + kind + ")"
	if kind == "stock" && fb != "" {
		s += " — ihc build failed to start: " + fb
	}
	return s
}

// runningSupplicant returns argv[0] of a running wpa_supplicant, or "".
func runningSupplicant() string {
	dirs, _ := filepath.Glob("/proc/[0-9]*/cmdline")
	for _, d := range dirs {
		b, err := os.ReadFile(d)
		if err != nil || len(b) == 0 {
			continue
		}
		argv0 := string(b)
		if i := bytes.IndexByte(b, 0); i >= 0 {
			argv0 = string(b[:i])
		}
		if filepath.Base(argv0) == "wpa_supplicant" {
			return argv0
		}
	}
	return ""
}
