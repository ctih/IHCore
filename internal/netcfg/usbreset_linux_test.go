package netcfg

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResetUSB(t *testing.T) {
	root := t.TempDir()
	net := filepath.Join(root, "net")
	for _, p := range []string{
		"usb/1-1/1-1.3/1-1.3:1.0", "platform/eth",
		"net/wlan0/phy80211", "net/wlan1" /* old kernel: no cfg80211 */, "net/wlan2/phy80211",
	} {
		if err := os.MkdirAll(filepath.Join(root, p), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	auth := filepath.Join(root, "usb/1-1/1-1.3/authorized")
	if err := os.WriteFile(auth, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	for ifc, dev := range map[string]string{"wlan0": "usb/1-1/1-1.3/1-1.3:1.0", "wlan1": "usb/1-1/1-1.3/1-1.3:1.0", "wlan2": "platform/eth"} {
		if err := os.Symlink(filepath.Join(root, dev), filepath.Join(net, ifc, "device")); err != nil {
			t.Fatal(err)
		}
	}
	for _, ifc := range []string{"wlan1", "wlan2", "wlan9", "", "a/b"} {
		if err := resetUSB(net, ifc, 0); err == nil {
			t.Errorf("%q: accepted", ifc)
		}
	}
	if b, _ := os.ReadFile(auth); string(b) != "x" {
		t.Error("written although refused")
	}
	if err := resetUSB(net, "wlan0", 0); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(auth); string(b) != "1" {
		t.Errorf("authorized = %q", b)
	}
}
