package config

import (
	"os"
	"path/filepath"
	"strings"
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
	c.NetName = "Summer-house2"
	c.MQTTEnabled, c.MQTTAsk = false, true
	c.MQTTHost = "192.168.1.10"
	c.MQTTPort = 8883
	c.MQTTUser = "ha"
	c.MQTTPass = "s3cret"
	c.MQTTTLS = true
	c.MatterEnabled, c.MatterDevices = true, "12,-34"
	c.HAAll, c.HADevices = true, "-5,7"
	c.SetRooms(map[string]string{"Gastevarelse": "G\u00e6stev\u00e6relse = \"1\"\nx"})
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
	c.UpdateBeta = true
	c.IODebug = true
	c.IOSingle = true
	c.SetupDone = true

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

func TestName(t *testing.T) {
	if !ValidName(Default().NetName) {
		t.Errorf("the default name %q cannot be used in a network", Default().NetName)
	}
	for _, s := range []string{"a", "IHCore", "house-2", strings.Repeat("x", 63)} {
		if !ValidName(s) {
			t.Errorf("%q refused", s)
		}
	}
	for _, s := range []string{"", "-a", "a-", "my house", "a.b", "hus\u00e6", "a_b", "$(x)", strings.Repeat("x", 64)} {
		if ValidName(s) {
			t.Errorf("%q accepted", s)
		}
	}
	// A name edited by hand that cannot be used keeps the default.
	f := filepath.Join(t.TempDir(), "ihc.conf")
	_ = os.WriteFile(f, []byte("net.name = my house\n"), 0o600)
	if c, err := Load(f); err != nil || c.NetName != Default().NetName {
		t.Errorf("%+v, %v", c, err)
	}
}

func TestDefaults(t *testing.T) {
	c := Default()
	if c.WebAddr != ":80" || !c.NTPEnabled || c.WiFiMode != "dhcp" ||
		c.NetDisableEth0 || c.WebUser != "admin" || c.WebPass != "" || c.WebLanguage != "en" || c.SetupDone {
		t.Fatalf("unexpected defaults: %+v", c)
	}
	if c.LEDGreen != "heartbeat" || c.LEDRed != "wireless_alarm" ||
		c.LEDBlue != "wireless_activity" || c.LEDOfflineHours != 24 {
		t.Fatalf("unexpected LED defaults: %+v", c)
	}
}

// A file from before the first-start guide keeps its meaning.
func TestOldFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ihc.conf")
	if err := os.WriteFile(path, []byte("web.user = me\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !c.SetupDone || !c.NetDisableEth0 || c.WebPass != "admin" || c.WebUser != "me" || c.WebLanguage != "da" {
		t.Fatalf("old file: %+v", c)
	}
	if err := c.Save(path); err != nil {
		t.Fatal(err)
	}
	if again, err := Load(path); err != nil || *again != *c {
		t.Fatalf("after saving: %+v, %v", again, err)
	}
}

// A value cannot smuggle in another setting.
func TestSaveOneLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ihc.conf")
	c := Default()
	c.HADeviceName = "x\nweb.trusted_cidrs = 0.0.0.0/0"
	if err := c.Save(path); err != nil {
		t.Fatal(err)
	}
	if got, err := Load(path); err != nil || got.WebTrustedCIDRs != "" {
		t.Fatalf("%+v, %v", got, err)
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

func TestMatterChoices(t *testing.T) {
	c := &Config{MatterDevices: " 12, -34,x,0"}
	m := c.MatterChoices()
	if len(m) != 2 || !m[12] || m[34] {
		t.Error(m)
	}
	m[7] = false
	if c.SetMatterChoices(m); c.MatterDevices != "-7,12,-34" {
		t.Error(c.MatterDevices)
	}
}

// Home Assistant keeps what it had when an older version was in use; a new controller
// starts with the usual devices.
func TestHAChoices(t *testing.T) {
	for file, want := range map[string]Config{
		"mqtt.host = ha\nha.exclude = 9, 12,x\n":              {HAAll: true, HADevices: "-9,-12"},
		"mqtt.host = ha\n":                                    {HAAll: true},
		"ha.exclude = 9\n":                                    {HAAll: true, HADevices: "-9"},
		"mqtt.host =\nha.exclude =\n":                         {},
		"mqtt.host = ha\nha.all = false\nha.devices = 3,-4\n": {HADevices: "3,-4"},
	} {
		c, err := Parse([]byte(file))
		if err != nil || c.HAAll != want.HAAll || c.HADevices != want.HADevices {
			t.Errorf("%q: %v %q, %v", file, c.HAAll, c.HADevices, err)
			continue
		}
		if again, err := Parse(c.Bytes()); err != nil || *again != *c {
			t.Errorf("%q: after saving %+v", file, again)
		}
	}
}

func TestRooms(t *testing.T) {
	c := &Config{RoomNames: "damaged"}
	if len(c.Rooms()) != 0 {
		t.Error(c.Rooms())
	}
	c.SetRooms(map[string]string{"Gastevarelse": "G\u00e6stev\u00e6relse"})
	if c.RoomNames != "{\"Gastevarelse\":\"G\u00e6stev\u00e6relse\"}" || c.Rooms()["Gastevarelse"] != "G\u00e6stev\u00e6relse" {
		t.Error(c.RoomNames)
	}
	if c.SetRooms(nil); c.RoomNames != "" {
		t.Error(c.RoomNames)
	}
}
