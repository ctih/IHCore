//go:build linux

package netcfg

import (
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

// eth0 is applied by a SINGLE worker goroutine so that rapid enable/disable toggles
// can never run out of order (Go does not run queued goroutines in call order) and
// strand the hardware in a state that disagrees with the saved config / UI. Each
// ApplyEth0 records the latest desired state and wakes the worker; the worker always
// converges to that latest value, coalescing a burst of toggles into one final apply.
// eth0State is the desired onboard-port state the worker converges to: whether the
// port is disabled and, when enabled, its address config (DHCP or static).
type eth0State struct {
	disable                   bool
	mode                      string // dhcp | static
	ip, netmask, gateway, dns string
}

var (
	eth0Mu      sync.Mutex
	eth0Want    eth0State // latest desired state
	eth0Pending bool      // a new desired state is waiting to be applied
	eth0Running bool      // the worker goroutine is active
)

const (
	confPath   = "/tmp/ihc_wpa_supplicant.conf"
	wpaBin     = "/usr/sbin/wpa_supplicant" // stock v0.6.9 (fallback)
	wpaPassBin = "/usr/sbin/wpa_passphrase"
	iwBin      = "/sbin/iwconfig"
	iwlistBin  = "/sbin/iwlist"
)

// Apply brings a legacy single-WiFi Config up (kept for compatibility). It is a
// no-op when WiFi is disabled/SSID-less or already associated with an address +
// default route. Per-adapter config now goes through ApplyAdapter.
func Apply(cfg Config) error {
	ApplyEth0(cfg.DisableEth0, "", "", "", "", "") // legacy path: DHCP default
	if !cfg.Enabled || cfg.SSID == "" {
		return nil
	}
	ifc := cfg.iface()
	if st, err := ReadStatus(ifc); err == nil && st.SSID == cfg.SSID && st.IP != "" && st.HasDefaultRoute {
		return nil // already up on the right network
	}
	return applyWiFi(ifc, cfg.SSID, cfg.PSK, cfg.Mode, cfg.IP, cfg.Netmask, cfg.Gateway, cfg.DNS)
}

// ApplyEth0 brings the onboard wired port up or down and, when up, configures its
// address: DHCP (via the stock ifplugd link-watch daemon) or a static IP. It is the
// eth0 counterpart of ApplyAdapter, kept separate because eth0 also needs PHY power
// management. It shares the LAN subnet with wlan0, so when down it is kept down so
// local traffic can't leak out the dead interface.
//
// The stock system runs ifplugd (a link-watch daemon, `ifplugd -I -d 1 -i eth0`)
// that holds eth0 administratively up to detect a cable and DHCP it. It re-ups
// eth0 within ~1s of an `ifconfig down`, so "disabled" never sticks unless we
// also stop ifplugd. ifplugd is started once at boot by the stock rc (not
// respawned by init), and ihcd re-runs ApplyEth0 every boot, so stopping it here
// stays enforced. Enabling restores the stock watcher so the port behaves as
// before.
func ApplyEth0(disable bool, mode, ip, netmask, gateway, dns string) {
	eth0Mu.Lock()
	eth0Want = eth0State{
		disable: disable,
		mode:    strings.ToLower(strings.TrimSpace(mode)),
		ip:      ip, netmask: netmask, gateway: gateway, dns: dns,
	}
	eth0Pending = true
	if eth0Running {
		eth0Mu.Unlock() // worker is live; it will pick up the new desired state
		return
	}
	eth0Running = true
	eth0Mu.Unlock()
	go eth0Worker()
}

// eth0Worker applies the latest desired eth0 state until none is pending. Running in
// a single goroutine guarantees applies are serialized AND ordered (the last
// ApplyEth0 before the queue drains wins), so the port always ends in the state the
// config/UI shows.
func eth0Worker() {
	for {
		eth0Mu.Lock()
		if !eth0Pending {
			eth0Running = false
			eth0Mu.Unlock()
			return
		}
		want := eth0Want
		eth0Pending = false
		eth0Mu.Unlock()
		applyEth0Now(want)
	}
}

func applyEth0Now(st eth0State) {
	if st.disable {
		// Stop ifplugd and WAIT until it has fully exited. On exit ifplugd runs its
		// link-down action ("ifconfig eth0 down"); if that fires while we are powering
		// the PHY down it takes the netdev out of "running" and every MDIO write then
		// returns EINVAL (the intermittent "power-down write never accepted" failure
		// that left the LED on). With ifplugd gone first, the port stays up for the
		// write. Then power the PHY down (LED off) and take the port admin-down.
		stopIfplugd()
		_, _ = runTool("ifconfig", "eth0", "up")
		_ = phyPowerDown("eth0") // logs its own detailed outcome
		_, _ = runTool("ifconfig", "eth0", "down")
		return
	}
	// Bring the port back. The PHY power-down bit phyPowerDown set persists across
	// an ifconfig up/down on this controller (macb open does NOT clear it), so we
	// must explicitly power the PHY back up over MDIO, else the port stays dark and
	// never links even though the interface is admin-up.
	_, _ = runTool("ifconfig", "eth0", "up")
	_ = phyPowerUp("eth0") // logs its own outcome
	if st.mode == "static" {
		// A static address must not be overridden by ifplugd's DHCP-on-cable, so stop
		// the link-watch daemon first, then set the address.
		stopIfplugd()
		if err := applyStatic("eth0", Config{IP: st.ip, Netmask: st.netmask, Gateway: st.gateway, DNS: st.dns}); err != nil {
			log.Printf("eth0: static config failed: %v", err)
		}
		return
	}
	// DHCP: restore the stock link-watch daemon (ifplugd runs udhcpc on cable).
	if !ifplugdRunning() {
		_, _ = runTool("ifplugd", "-I", "-d", "1", "-i", "eth0")
	}
}

// stopIfplugd kills the ifplugd link-watch daemon and waits for it to fully exit,
// including its on-exit "ifconfig eth0 down", so subsequent eth0/MDIO work is not
// disturbed by a late interface-down from a dying ifplugd.
func stopIfplugd() {
	_, _ = runTool("killall", "ifplugd")
	for i := 0; i < 30; i++ { // up to ~3s
		if !ifplugdRunning() {
			time.Sleep(200 * time.Millisecond) // let its exit action's ifconfig finish
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// ifplugdRunning reports whether an ifplugd link-watch daemon is already running.
func ifplugdRunning() bool {
	out, err := runTool("pidof", "ifplugd")
	return err == nil && len(strings.TrimSpace(string(out))) > 0
}

// MII management ioctls + the BMCR power-down bit (IEEE 802.3 PHY register 0).
const (
	siocGMIIPHY   = 0x8947 // get the PHY address of an interface
	siocGMIIREG   = 0x8948 // read one PHY register
	siocSMIIREG   = 0x8949 // write one PHY register
	miiRegBMCR    = 0x00   // basic mode control register
	miiRegBMSR    = 0x01   // basic mode status register
	bmcrPowerDown = 0x0800 // BMCR bit 11: PHY power-down
	bmcrANEnable  = 0x1000 // BMCR bit 12: auto-negotiation enable
	bmcrANRestart = 0x0200 // BMCR bit 9: restart auto-negotiation
	bmsrLinkUp    = 0x0004 // BMSR bit 2: link status
)

// miiIfreq overlays struct mii_ioctl_data on struct ifreq's ifr_ifru union.
type miiIfreq struct {
	name   [16]byte
	phyID  uint16
	regNum uint16
	valIn  uint16
	valOut uint16
	_      [8]byte
}

func miiIoctl(fd int, req uintptr, r *miiIfreq) error {
	_, _, e := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), req, uintptr(unsafe.Pointer(r)))
	if e != 0 {
		return e
	}
	return nil
}

// phyPowerDown sets the PHY power-down bit on iface over MDIO, turning off the
// port's link LED. The interface must be running (macb exposes MDIO only then);
// SIOCGMIIPHY is retried because MDIO becomes reachable a moment after "up".
//
// At cold boot phylib runs auto-negotiation for a few seconds and rewrites BMCR,
// which clears a single power-down write (this is why a one-shot write sticks on
// a warm system but not at boot). So we re-assert the bit until a read confirms
// it stayed set across a short gap — i.e. autoneg has settled and stopped
// touching BMCR. Best-effort and cosmetic; the error is for optional logging.
func phyPowerDown(iface string) error {
	fd, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_DGRAM, 0)
	if err != nil {
		return err
	}
	defer syscall.Close(fd)
	mk := func() miiIfreq { var r miiIfreq; copy(r.name[:], iface); return r }

	phy := mk()
	for i := 0; i < 15; i++ {
		if err = miiIoctl(fd, siocGMIIPHY, &phy); err == nil {
			break
		}
		time.Sleep(200 * time.Millisecond)
		phy = mk()
	}
	if err != nil {
		return fmt.Errorf("SIOCGMIIPHY %s: %w", iface, err)
	}
	readReg := func(reg uint16) (uint16, error) {
		r := mk()
		r.phyID, r.regNum = phy.phyID, reg
		e := miiIoctl(fd, siocGMIIREG, &r)
		return r.valOut, e
	}
	writeReg := func(reg, v uint16) error {
		r := mk()
		r.phyID, r.regNum, r.valIn = phy.phyID, reg, v
		return miiIoctl(fd, siocSMIIREG, &r)
	}
	linkUp := func() bool {
		_, _ = readReg(miiRegBMSR) // BMSR link bit latches low; first read clears it
		b, e := readReg(miiRegBMSR)
		return e == nil && b&bmsrLinkUp != 0
	}

	// Wait, READ-ONLY, for auto-negotiation to bring the link up before touching
	// BMCR. Writing the power-down bit mid-autoneg keeps dropping the link and
	// makes phylib restart autoneg forever (the cold-boot deadlock); once the link
	// is up and phylib has settled into its running state, a single power-down
	// write persists (it even survives a later ifconfig down/up). If no cable ever
	// links there is no lit LED to kill, but we still write once as a best effort.
	linked := false
	deadline := time.Now().Add(12 * time.Second)
	for time.Now().Before(deadline) {
		if linkUp() {
			linked = true
			break
		}
		time.Sleep(300 * time.Millisecond)
	}
	time.Sleep(1 * time.Second) // let phylib fully settle in PHY_RUNNING

	// Ensure the netdev is running right before the MDIO write: the link-wait above
	// takes time during which a dying ifplugd could have downed the interface, and a
	// write to a non-running netdev returns EINVAL. Idempotent if already up.
	_, _ = runTool("ifconfig", iface, "up")

	// Write a FIXED power-down value rather than read-modify-write. The kernel's
	// SIOCSMIIREG handler, when the auto-neg-enable bit is CLEAR, validates the
	// forced speed/duplex bits and rejects an invalid combination with EINVAL. A
	// read of the BMCR can glitch to a value with auto-neg clear (seen during live
	// toggling), so base|powerdown then intermittently tripped that EINVAL path and
	// the disable silently failed — leaving the PHY (and LED) on while the UI showed
	// off. bmcrDown keeps auto-neg ENABLED alongside the power-down bit, so the
	// kernel skips the force-speed validation; the power-down bit still powers the
	// PHY down. A short retry absorbs the transient macb MDIO EINVAL at cold boot.
	const bmcrDown = bmcrANEnable | bmcrPowerDown // 0x1800: autoneg on + power-down
	var lastErr error
	for i := 0; i < 20; i++ {
		if werr := writeReg(miiRegBMCR, bmcrDown); werr == nil {
			log.Printf("eth0: PHY powered down (wrote 0x%04x, linked=%v, try %d)", bmcrDown, linked, i+1)
			return nil
		} else {
			lastErr = werr
		}
		time.Sleep(1 * time.Second)
	}
	log.Printf("eth0: PHY power-down write never accepted (linked=%v): %v", linked, lastErr)
	return lastErr
}

// phyPowerUp clears the PHY power-down bit on iface and restarts auto-negotiation,
// reviving the port (and its link LED) after phyPowerDown. The caller must have
// brought the interface up (macb exposes MDIO only when running). We write a clean
// "powered up, auto-negotiating" BMCR unconditionally rather than read-modify-write:
// a still-powered-down PHY reads back unreliably (often 0x0000), which would corrupt
// the value. A short retry absorbs the transient EINVAL the macb MDIO can return.
func phyPowerUp(iface string) error {
	fd, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_DGRAM, 0)
	if err != nil {
		return err
	}
	defer syscall.Close(fd)
	mk := func() miiIfreq { var r miiIfreq; copy(r.name[:], iface); return r }

	phy := mk()
	for i := 0; i < 15; i++ {
		if err = miiIoctl(fd, siocGMIIPHY, &phy); err == nil {
			break
		}
		time.Sleep(200 * time.Millisecond)
		phy = mk()
	}
	if err != nil {
		return fmt.Errorf("SIOCGMIIPHY %s: %w", iface, err)
	}
	readReg := func(reg uint16) (uint16, error) {
		r := mk()
		r.phyID, r.regNum = phy.phyID, reg
		e := miiIoctl(fd, siocGMIIREG, &r)
		return r.valOut, e
	}
	writeReg := func(reg, v uint16) error {
		r := mk()
		r.phyID, r.regNum, r.valIn = phy.phyID, reg, v
		return miiIoctl(fd, siocSMIIREG, &r)
	}
	linkUp := func() bool {
		_, _ = readReg(miiRegBMSR) // BMSR link bit latches low; first read clears it
		b, e := readReg(miiRegBMSR)
		return e == nil && b&bmsrLinkUp != 0
	}

	const bmcrUp = bmcrANEnable | bmcrANRestart // clears power-down; kicks a fresh autoneg
	writeUp := func() error {                   // retry absorbs a transient macb MDIO EINVAL
		var lastErr error
		for i := 0; i < 10; i++ {
			if werr := writeReg(miiRegBMCR, bmcrUp); werr == nil {
				return nil
			} else {
				lastErr = werr
			}
			time.Sleep(500 * time.Millisecond)
		}
		return lastErr
	}

	// Wake the PHY out of deep power-down and CONFIRM it woke by reading BMCR back,
	// rather than guessing a fixed settle delay (that was flaky — the port then only
	// came up on a second enable click). Coming out of power-down the PHY takes a
	// variable moment to stabilise; once awake its registers read reliably. A glitchy
	// read of a still-powered-down PHY returns 0x0000, so we require the auto-neg bit
	// set AND the power-down bit clear before trusting it. Each loop re-issues the
	// power-up write, so a write that did not take is simply retried.
	awake := false
	for i := 0; i < 15 && !awake; i++ { // up to ~6s
		if werr := writeUp(); werr != nil {
			continue // writeUp already waited between its own retries
		}
		time.Sleep(300 * time.Millisecond)
		if b, e := readReg(miiRegBMCR); e == nil && b&bmcrANEnable != 0 && b&bmcrPowerDown == 0 {
			awake = true
		}
	}
	if !awake {
		log.Printf("eth0: PHY power-up not confirmed awake (wrote 0x%04x best-effort)", bmcrUp)
	}

	// The power-up write already restarted auto-negotiation; wait for the link to
	// come up (~2-4s typical), re-kicking autoneg once midway as insurance. Bounded
	// so a disconnected cable does not hang. The PHY stays powered up regardless, so
	// the LED will light as soon as a cable is present.
	for i := 0; i < 20; i++ { // 20 * 400ms = 8s
		if linkUp() {
			log.Printf("eth0: PHY powered up, link up")
			return nil
		}
		if i == 10 {
			_ = writeUp() // one extra autoneg restart ~4s in
		}
		time.Sleep(400 * time.Millisecond)
	}
	log.Printf("eth0: PHY powered up, no link yet (cable unplugged?)")
	return nil
}

// applyWiFi associates a wlan interface with an SSID and then gets an address via
// DHCP or static. Shared by Apply and ApplyAdapter.
//
// On a new kernel (cfg80211 driver + a system wpa_supplicant with nl80211) it
// first connects in WPA2/WPA3 transition mode over nl80211, so WPA3-SAE is used
// whenever the AP offers it. If that is not possible or does not connect, it uses
// the proven path: hashed PSK via wpa_passphrase on the wext backend (the only
// one the stock 2.6.38 kernel's 8188eu driver supports; WPA2 only).
func applyWiFi(ifc, ssid, psk, mode, ip, netmask, gateway, dns string) error {
	if ssid == "" {
		return fmt.Errorf("no WiFi network selected for %s", ifc)
	}
	pskLine := pskLineFor(ssid, psk)
	connected := false
	if wpa3Capable(ifc) && wpa3Passphrase(psk) {
		err := associateWiFi(ifc, ssid, buildWPAConfWPA3(ssid, pskLine, psk), startSupplicantNL80211)
		if err == nil {
			connected = true
			log.Printf("wifi: %s connected (nl80211, %s)", ifc, WiFiSecurity(ifc))
		} else {
			log.Printf("wifi: %s: WPA2/WPA3 (nl80211) did not connect (%v) — trying WPA2 (wext)", ifc, err)
		}
	}
	if !connected {
		if err := associateWiFi(ifc, ssid, buildWPAConf(ssid, pskLine), startSupplicant); err != nil {
			return err
		}
	}
	if strings.ToLower(mode) == "static" {
		StopDHCP(ifc)
		return applyStatic(ifc, Config{IP: ip, Netmask: netmask, Gateway: gateway, DNS: dns})
	}
	return StartDHCP(ifc)
}

// associateWiFi writes conf, (re)starts wpa_supplicant with start and waits until
// the link is up (keys installed).
func associateWiFi(ifc, ssid, conf string, start func(string) error) error {
	if err := os.WriteFile(confPath, []byte(conf), 0o600); err != nil {
		return fmt.Errorf("write wpa conf: %w", err)
	}
	_, _ = runTool("killall", "wpa_supplicant") // ignore "no such process"
	time.Sleep(time.Second)
	// Bounce the interface so the driver drops any half-open association. With
	// the 8188eu wext driver (any wpa_supplicant), re-associating without this often
	// loops on 4-way-handshake timeouts (deauth reason 15) for minutes; with it,
	// a reconnect completes in ~3 s (measured on the box). Down also clears the
	// interface's routes; DHCP/static below reinstalls them.
	_, _ = runTool("ifconfig", ifc, "down")
	time.Sleep(time.Second)
	if out, err := runTool("ifconfig", ifc, "up"); err != nil {
		return fmt.Errorf("ifconfig %s up: %w (%s)", ifc, err, strings.TrimSpace(string(out)))
	}
	if err := start(ifc); err != nil {
		return err
	}
	if !waitAssociated(ifc, 25*time.Second) {
		return fmt.Errorf("could not connect %s to %q — check the password", ifc, ssid)
	}
	return nil
}

// ScanWiFi lists nearby networks on a wlan interface via `iwlist scanning`.
func ScanWiFi(iface string) ([]WiFiNetwork, error) {
	if iface == "" {
		iface = "wlan0"
	}
	if _, err := net.InterfaceByName(iface); err != nil {
		return nil, fmt.Errorf("no %s interface — plug in a USB WiFi adapter first", iface)
	}
	_, _ = runTool("ifconfig", iface, "up")
	out, err := runDirect(iwlistBin, iface, "scanning")
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if i := strings.IndexByte(msg, '\n'); i >= 0 {
			msg = msg[:i]
		}
		return nil, fmt.Errorf("scan failed: %v (%s)", err, msg)
	}
	return parseIwlistScan(out), nil
}

// ObserveLink snapshots an interface from the kernel and sysfs only.
func ObserveLink(name string) LinkObs {
	in, err := net.InterfaceByName(name)
	if err != nil {
		return LinkObs{}
	}
	return LinkObs{
		Present: true,
		Index:   in.Index,
		AdminUp: in.Flags&net.FlagUp != 0,
		Carrier: sysfsCarrier(name),
		HasIPv4: HasIPv4(name),
	}
}

func applyStatic(ifc string, cfg Config) error {
	args := []string{ifc, cfg.IP}
	if cfg.Netmask != "" {
		args = append(args, "netmask", cfg.Netmask)
	}
	if out, err := runTool("ifconfig", args...); err != nil {
		return fmt.Errorf("ifconfig static: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	if cfg.Gateway != "" {
		// Install the default route with a metric by interface type (wired preferred,
		// WiFi fallback) so a wired port and WiFi can coexist. Only this interface's
		// own default route is removed first.
		for i := 0; i < 5; i++ {
			if _, err := runTool("route", "del", "default", "dev", ifc); err != nil {
				break
			}
		}
		if out, err := runTool("route", "add", "default", "gw", cfg.Gateway, "metric", routeMetric(ifc), "dev", ifc); err != nil {
			return fmt.Errorf("route add default: %w (%s)", err, strings.TrimSpace(string(out)))
		}
	}
	if cfg.DNS != "" {
		var rc strings.Builder
		for _, d := range strings.Fields(strings.ReplaceAll(cfg.DNS, ",", " ")) {
			rc.WriteString("nameserver " + d + "\n")
		}
		_ = os.WriteFile("/etc/resolv.conf", []byte(rc.String()), 0o644)
	}
	return nil
}

// routeMetric returns the default-route metric for an interface: wired is the
// preferred default (0), WiFi is the fallback (100). This lets a wired port and
// WiFi both be up without fighting over the single default route — the kernel uses
// the lowest-metric one and fails over to the other if it goes away. Wired-preferred
// matches production (the controller is normally wired; WiFi is a backup).
func routeMetric(ifc string) string {
	if typ, _ := classifyAdapter(ifc); typ == "wifi" {
		return "100"
	}
	return "0"
}

var (
	reAP     = regexp.MustCompile(`Access Point: ([0-9A-Fa-f]{2}:[0-9A-Fa-f:]+)`)
	reESSID  = regexp.MustCompile(`ESSID:"([^"]*)"`)
	reSignal = regexp.MustCompile(`Signal level[=:](-?\d+)`)
	reInet   = regexp.MustCompile(`inet addr:([0-9.]+)`)
)

// waitAssociated waits until the link is usable: wpa_supplicant reports
// COMPLETED (keys installed after the 4-way handshake). If its control socket
// is unreachable, it falls back to the driver showing an access point.
func waitAssociated(ifc string, d time.Duration) bool {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		switch wpaState(ifc) {
		case "COMPLETED":
			return true
		case "":
			if out, _ := runDirect(iwBin, ifc); reAP.Match(out) {
				return true
			}
		}
		time.Sleep(time.Second)
	}
	return false
}

// ScanAPs lists every access point (BSSID) a wlan interface can see, with the
// one it is associated with marked current. Unlike ScanWiFi it does not merge
// APs that share an SSID: roaming chooses between those.
func ScanAPs(iface string) ([]AccessPoint, error) {
	if iface == "" {
		iface = "wlan0"
	}
	if _, err := net.InterfaceByName(iface); err != nil {
		return nil, fmt.Errorf("no %s interface", iface)
	}
	out, err := runDirect(iwlistBin, iface, "scanning")
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if i := strings.IndexByte(msg, '\n'); i >= 0 {
			msg = msg[:i]
		}
		return nil, fmt.Errorf("scan failed: %v (%s)", err, msg)
	}
	st, _ := ReadStatus(iface)
	return parseIwlistAPs(out, st.AccessPoint), nil
}

// ReadStatus reads the current wireless/interface state for the UI.
func ReadStatus(iface string) (Status, error) {
	if iface == "" {
		iface = "wlan0"
	}
	st := Status{Iface: iface}

	iw, _ := runDirect(iwBin, iface)
	if m := reESSID.FindSubmatch(iw); m != nil {
		st.SSID = string(m[1])
	}
	if m := reAP.FindSubmatch(iw); m != nil {
		st.AccessPoint = string(m[1])
	}
	if m := reSignal.FindSubmatch(iw); m != nil {
		st.SignalDBm, _ = strconv.Atoi(string(m[1]))
	}

	ifo, _ := runTool("ifconfig", iface)
	st.Up = strings.Contains(string(ifo), "UP ") || strings.Contains(string(ifo), "RUNNING")
	if m := reInet.FindSubmatch(ifo); m != nil {
		st.IP = string(m[1])
	}

	st.HasDefaultRoute = hasDefaultRoute(iface)
	return st, nil
}

func hasDefaultRoute(iface string) bool {
	b, err := os.ReadFile("/proc/net/route")
	if err != nil {
		return false
	}
	lines := strings.Split(string(b), "\n")
	for _, line := range lines[min(1, len(lines)):] {
		f := strings.Fields(line)
		if len(f) >= 2 && f[0] == iface && f[1] == "00000000" {
			return true
		}
	}
	return false
}

// pskLineFor returns the wpa_supplicant psk line: a hashed `psk=<hex>` produced
// by wpa_passphrase (which associates reliably here), falling back to a quoted
// plaintext passphrase if wpa_passphrase is unavailable.
func pskLineFor(ssid, psk string) string {
	if out, err := runDirect(wpaPassBin, ssid, psk); err == nil {
		for _, ln := range strings.Split(string(out), "\n") {
			s := strings.TrimSpace(ln)
			if strings.HasPrefix(s, "psk=") { // the hashed line, not "#psk="
				return s
			}
		}
	}
	return fmt.Sprintf("psk=%q", psk)
}

// Adapters enumerates every network interface with its live state, overlaid with
// any persisted per-adapter configuration (or sensible defaults for an unconfigured
// adapter, so a freshly added wired dongle shows as enabled+dhcp).
func Adapters(store *AdapterStore) []Adapter {
	ifs, err := net.Interfaces()
	if err != nil {
		return nil
	}
	out := make([]Adapter, 0, len(ifs))
	for _, in := range ifs {
		typ, system := classifyAdapter(in.Name)
		a := Adapter{
			Name:    in.Name,
			Type:    typ,
			System:  system,
			MAC:     in.HardwareAddr.String(),
			Up:      in.Flags&net.FlagUp != 0,
			Carrier: sysfsCarrier(in.Name),
			Speed:   sysfsSpeed(in.Name),
		}
		if addrs, err := in.Addrs(); err == nil {
			for _, ad := range addrs {
				ipn, ok := ad.(*net.IPNet)
				if !ok {
					continue
				}
				if ip4 := ipn.IP.To4(); ip4 != nil {
					a.IP = ip4.String()
					a.Netmask = net.IP(ipn.Mask).String()
					break
				}
			}
		}
		a.HasRoute = hasDefaultRoute(in.Name)
		a.Configurable = typ == "wired" && in.Name != onboardPort
		a.ToggleOnly = in.Name == onboardPort
		if c, ok := store.Get(in.Name); ok {
			a.Enabled, a.Mode = c.Enabled, c.Mode
			a.Gateway, a.DNS = c.Gateway, c.DNS
		} else {
			a.Enabled, a.Mode = true, "dhcp" // unconfigured default
		}
		if a.Mode == "" {
			a.Mode = "dhcp"
		}
		if typ == "wifi" {
			a.Wifi, a.Present = true, true
			if st, err := ReadStatus(in.Name); err == nil && st.SSID != "" {
				a.SSID = st.SSID // currently associated
				a.SignalDBm = st.SignalDBm
				a.AccessPoint = st.AccessPoint
			}
			c, ok := store.Get(in.Name)
			if ok {
				if a.SSID == "" {
					a.SSID = c.SSID
				}
				a.PSKSet = c.PSK != ""
			}
			a.RoamEnabled, a.RoamThreshold, a.RoamGain = c.Roam()
			a.Supplicant = SupplicantInfo()
			a.Security = WiFiSecurity(in.Name)
		}
		out = append(out, a)
	}
	// Always show a WiFi row even with no dongle plugged in, so WiFi stays
	// configurable; the placeholder carries the stored SSID and is marked absent.
	if !anyWifi(out) {
		ph := Adapter{Name: "wlan0", Type: "wifi", Wifi: true, Present: false, Mode: "dhcp"}
		if c, ok := store.Get("wlan0"); ok {
			ph.SSID, ph.PSKSet, ph.Enabled = c.SSID, c.PSK != "", c.Enabled
			if c.Mode != "" {
				ph.Mode = c.Mode
			}
		}
		out = append(out, ph)
	}
	sort.SliceStable(out, func(i, j int) bool { return adapterRank(out[i]) < adapterRank(out[j]) })
	return out
}

func anyWifi(as []Adapter) bool {
	for _, a := range as {
		if a.Wifi {
			return true
		}
	}
	return false
}

// adapterRank orders the UI list: wired first (the configurable ones), then wifi,
// then the gadget lifeline, then loopback; ties broken by name.
func adapterRank(a Adapter) string {
	order := map[string]int{"wired": 0, "wifi": 1, "gadget": 2, "loopback": 3}
	return fmt.Sprintf("%d%s", order[a.Type], a.Name)
}

// ApplyAdapter applies one adapter's config: a wlan interface associates with its
// WiFi network then gets an address; a wired adapter goes up/down with DHCP or a
// static config. System interfaces (usb gadget lifeline, loopback) are refused, and
// eth0 is handled by its own enable toggle at the app level (ApplyEth0).
func ApplyAdapter(cfg AdapterConfig) error {
	typ, system := classifyAdapter(cfg.Iface)
	if system {
		return fmt.Errorf("adapter %s is system-managed and cannot be reconfigured", cfg.Iface)
	}
	if cfg.Iface == onboardPort {
		return fmt.Errorf("%s is the onboard port — toggle it on its own row", onboardPort)
	}
	if typ == "wifi" {
		if !cfg.Enabled {
			StopDHCP(cfg.Iface)
			_, _ = runTool("killall", "wpa_supplicant")
			_, _ = runTool("ifconfig", cfg.Iface, "down")
			return nil
		}
		return applyWiFi(cfg.Iface, cfg.SSID, cfg.PSK, cfg.Mode, cfg.IP, cfg.Netmask, cfg.Gateway, cfg.DNS)
	}
	if !cfg.Enabled {
		StopDHCP(cfg.Iface)
		_, _ = runTool("ifconfig", cfg.Iface, "down")
		return nil
	}
	if out, err := runTool("ifconfig", cfg.Iface, "up"); err != nil {
		return fmt.Errorf("ifconfig %s up: %w (%s)", cfg.Iface, err, strings.TrimSpace(string(out)))
	}
	if strings.ToLower(cfg.Mode) == "static" {
		StopDHCP(cfg.Iface)
		return applyStatic(cfg.Iface, Config{IP: cfg.IP, Netmask: cfg.Netmask, Gateway: cfg.Gateway, DNS: cfg.DNS})
	}
	return StartDHCP(cfg.Iface)
}

func sysfsCarrier(name string) bool {
	b, err := os.ReadFile("/sys/class/net/" + name + "/carrier")
	return err == nil && strings.TrimSpace(string(b)) == "1"
}

func sysfsSpeed(name string) int {
	b, err := os.ReadFile("/sys/class/net/" + name + "/speed")
	if err != nil {
		return 0
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || n < 0 {
		return 0
	}
	return n
}

func runDirect(bin string, args ...string) ([]byte, error) {
	return exec.Command(bin, args...).CombinedOutput()
}

// runTool runs a tool that may be a standalone binary on PATH or a busybox applet
// that is not — try the direct form first, then "busybox <applet>".
func runTool(name string, args ...string) ([]byte, error) {
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil && errors.Is(err, exec.ErrNotFound) {
		bbArgs := append([]string{filepath.Base(name)}, args...)
		return exec.Command("busybox", bbArgs...).CombinedOutput()
	}
	return out, err
}
