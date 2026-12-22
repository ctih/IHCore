package netcfg

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ErrNotUSB: the adapter is not a USB device that can be reset.
var ErrNotUSB = errors.New("not a USB adapter")

// ResetUSB logically unplugs the USB device behind a network interface and
// plugs it in again, so that its driver loads the firmware anew. An RTL8188EU
// stick that kept its power over a restart sometimes receives but no longer
// sends; reconnecting does not help then, this does.
//
// Only with cfg80211 drivers (new kernel): the old one's driver does not
// survive an unplug.
func ResetUSB(iface string) error { return resetUSB("/sys/class/net", iface, 2*time.Second) }

func resetUSB(sysNet, iface string, off time.Duration) error {
	if iface == "" || strings.ContainsAny(iface, "/.") {
		return ErrNotUSB
	}
	if _, err := os.Stat(filepath.Join(sysNet, iface, "phy80211")); err != nil {
		return ErrNotUSB
	}
	dev, err := filepath.EvalSymlinks(filepath.Join(sysNet, iface, "device")) // …/1-1.3/1-1.3:1.0
	if err != nil {
		return ErrNotUSB
	}
	auth := filepath.Join(filepath.Dir(dev), "authorized")
	if _, err := os.Stat(auth); err != nil || !strings.HasPrefix(filepath.Base(dev), filepath.Base(filepath.Dir(dev))+":") {
		return ErrNotUSB
	}
	if err := os.WriteFile(auth, []byte("0"), 0); err != nil {
		return err
	}
	time.Sleep(off)
	return os.WriteFile(auth, []byte("1"), 0)
}
