package config

import (
	"path/filepath"
	"testing"
)

func TestSaveLoadRoundTrip(t *testing.T) {
	c := Default()
	c.WiFiEnabled = true
	c.WiFiSSID = "Test Net 1" // internal space must survive
	c.WiFiPSK = "testpass123"
	c.WiFiMode = "static"
	c.WiFiIP = "192.168.1.50"
	c.WiFiNetmask = "255.255.255.0"
	c.WiFiGateway = "192.168.1.1"
	c.WiFiDNS = "1.1.1.1"
	c.NetDisableEth0 = true
	c.MQTTHost = "192.168.1.10"
	c.MQTTPort = 8883
	c.MQTTUser = "ha"
	c.MQTTPass = "s3cret"
	c.MQTTTLS = true
	c.HolidayEnabled = true
	c.HolidayCountry = "DK"
	c.WebUser = "operator"
	c.WebPass = "pw"
	c.WebLanguage = "da"
	c.WebTrustedCIDRs = "10.0.0.0/8, 172.16.0.0/12"
	c.NTPServers = "0.dk.pool.ntp.org,1.dk.pool.ntp.org"
	c.LEDGreen = "health"
	c.LEDRed = "off"
	c.LEDBlue = "wireless_pairing"
	c.LEDOfflineHours = 12
	c.IODebug = true
	c.IOSingle = true

	path := filepath.Join(t.TempDir(), "ihc.conf")
	if err := c.Save(path); err != nil {
		t.Fatalf("Save: %v", err)
	}
	got, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if *got != *c {
		t.Fatalf("round-trip mismatch:\n got  %+v\n want %+v", got, c)
	}
}

func TestDefaults(t *testing.T) {
	c := Default()
	if c.WebAddr != ":80" || !c.NTPEnabled || c.WiFiMode != "dhcp" ||
		!c.NetDisableEth0 || c.WebUser != "admin" || c.WebLanguage != "da" {
		t.Fatalf("unexpected defaults: %+v", c)
	}
	if c.LEDGreen != "heartbeat" || c.LEDRed != "wireless_alarm" ||
		c.LEDBlue != "wireless_activity" || c.LEDOfflineHours != 24 {
		t.Fatalf("unexpected LED defaults: %+v", c)
	}
}

func TestHelpers(t *testing.T) {
	c := Default()
	if c.HasWiFi() {
		t.Error("HasWiFi true with no SSID")
	}
	c.WiFiEnabled, c.WiFiSSID = true, "net"
	if !c.HasWiFi() {
		t.Error("HasWiFi false when enabled with SSID")
	}
	c.NTPServers = " a , , b "
	if got := c.NTPServerList(); len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Errorf("NTPServerList = %v", got)
	}
}
