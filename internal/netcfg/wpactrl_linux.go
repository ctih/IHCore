package netcfg

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
)

// wpaCtrlDir is the ctrl_interface directory buildWPAConf writes into the conf.
const wpaCtrlDir = "/var/run/wpa_supplicant"

var wpaSeq atomic.Uint32

// WPARequest sends one control command to the running wpa_supplicant for iface
// over its unix datagram control socket and returns the reply. This is the same
// protocol wpa_cli speaks (the box has no wpa_cli). It works with the v0.6.9
// wpa_supplicant on the controller.
func WPARequest(iface, cmd string) (string, error) {
	dst := filepath.Join(wpaCtrlDir, iface)
	local := fmt.Sprintf("/tmp/ihc_wpa_ctrl_%d-%d", os.Getpid(), wpaSeq.Add(1))
	_ = os.Remove(local)
	la := &net.UnixAddr{Name: local, Net: "unixgram"}
	ra := &net.UnixAddr{Name: dst, Net: "unixgram"}
	c, err := net.DialUnix("unixgram", la, ra)
	if err != nil {
		return "", fmt.Errorf("wpa_supplicant control socket %s: %w", dst, err)
	}
	defer func() {
		c.Close()
		_ = os.Remove(local)
	}()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := c.Write([]byte(cmd)); err != nil {
		return "", fmt.Errorf("wpa %s: %w", firstWord(cmd), err)
	}
	buf := make([]byte, 8192)
	for {
		n, err := c.Read(buf)
		if err != nil {
			return "", fmt.Errorf("wpa %s: %w", firstWord(cmd), err)
		}
		r := string(buf[:n])
		if strings.HasPrefix(r, "<") { // unsolicited event (only when attached) — skip
			continue
		}
		return r, nil
	}
}

func firstWord(s string) string {
	if i := strings.IndexByte(s, ' '); i >= 0 {
		return s[:i]
	}
	return s
}

// WPAState returns wpa_supplicant's wpa_state for iface (e.g. COMPLETED,
// SCANNING, 4WAY_HANDSHAKE), or "" if no supplicant answers.
func WPAState(iface string) string { return wpaState(iface) }

// wpaState returns wpa_supplicant's wpa_state for iface (e.g. COMPLETED,
// SCANNING, 4WAY_HANDSHAKE), or "" if the control socket can't be reached.
func wpaState(iface string) string {
	r, err := WPARequest(iface, "STATUS")
	if err != nil {
		return ""
	}
	for _, ln := range strings.Split(r, "\n") {
		if v, ok := strings.CutPrefix(ln, "wpa_state="); ok {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
