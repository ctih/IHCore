// Package config loads the IHC firmware configuration from a simple key=value
// file, and writes it back when the web UI changes a setting. The operator never
// has to hand-edit it (though they still can): the running daemon is the source of
// truth and persists edits to durable storage.
package config

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"ihc-fw/internal/brand"
)

type Config struct {
	// Open API (stock controller app, southbound) — legacy, not surfaced in UI.
	OpenAPIEndpoint string
	OpenAPIUser     string
	OpenAPIPass     string

	// MQTT broker (northbound, e.g. Home Assistant Mosquitto)
	MQTTEnabled bool // connect, if there is a host
	MQTTAsk     bool // off because the settings were found in the internal memory: the web page tells
	MQTTHost    string
	MQTTPort    int
	MQTTUser    string
	MQTTPass    string
	MQTTTLS     bool

	// Home Assistant discovery
	HADiscoveryPrefix string
	HADeviceName      string
	HAAll             bool   // send everything and not only the usual devices (set up before 0.7.0)
	HADevices         string // what the user decided: resource ids to send, and with a minus not to

	RoomNames string // other names for the rooms of the project, as JSON {"room":"name"}

	// Matter (see internal/matter)
	MatterEnabled bool
	MatterDevices string // what the user decided: resource ids to offer, and with a minus not to

	// Holiday calendar (fetched from an online source; see internal/holiday)
	HolidayEnabled bool
	HolidayCountry string // ISO 3166-1 alpha-2, e.g. DK / SE / DE / NO

	// Controller web server (native firmware control plane; see internal/web)
	WebEnabled      bool
	WebAddr         string // listen address, e.g. ":80" (default) or "0.0.0.0:8080"
	WebUser         string // HTTP Basic Auth user for WiFi/LAN access
	WebPass         string // HTTP Basic Auth password for WiFi/LAN access; "" = not chosen yet
	WebLanguage     string // default UI language: "en" or "da"
	WebTrustedCIDRs string // comma-separated extra no-auth CIDRs (USB+loopback are automatic)

	// Network / WiFi (brought up by the firmware itself; see internal/netcfg)
	WiFiEnabled    bool
	WiFiSSID       string
	WiFiPSK        string
	WiFiMode       string // "dhcp" or "static"
	WiFiIP         string // static mode only
	WiFiNetmask    string
	WiFiGateway    string
	WiFiDNS        string
	NetDisableEth0 bool   // switch the built-in network port off
	NetName        string // the controller's name, sent to the router with DHCP

	// Updates (see internal/update)
	UpdateCheck bool   // look for a new version once a day
	UpdateBeta  bool   // offer beta versions too
	UpdateURL   string // where the releases are; "" = GitHub

	// Time sync (SNTP; see internal/ntp). Once Java is gone nothing else keeps
	// the clock in step, so the daemon syncs it itself.
	NTPEnabled bool
	NTPServers string // comma-separated host list; blank = built-in pool

	// Status LEDs (front-panel GPIO LEDs; see internal/led). Each holds a
	// "function" name: off/on/blink/heartbeat/health/wireless_alarm/
	// wireless_activity/identify.
	LEDGreen        string
	LEDRed          string
	LEDBlue         string
	LEDOfflineHours int // a wireless dimmer that has not answered this long counts as disconnected

	// Wired I/O
	IOSingle bool // send only the output that changes, not the picture of all

	// Diagnostics
	IODebug bool // record I/O events for the web "I/O activity" view

	// SetupDone: the first-start guide of the web page has been completed.
	SetupDone bool
}

// ValidName reports whether s can be a computer's name in a network (one DNS label).
func ValidName(s string) bool {
	if s == "" || len(s) > 63 || s[0] == '-' || s[len(s)-1] == '-' {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-') {
			return false
		}
	}
	return true
}

// Default returns the settings of a controller nobody has set up yet: no password,
// and the web page starts with the guide. The daemon uses it when there is no
// config file.
func Default() *Config {
	return &Config{
		OpenAPIEndpoint:   "https://192.168.1.10/ws/OpenAPIService",
		MQTTEnabled:       true,
		MQTTPort:          1883,
		HADiscoveryPrefix: "homeassistant",
		HADeviceName:      "IHC Controller",
		HolidayCountry:    "DK",
		WebEnabled:        true,
		WebAddr:           ":80",   // stock Java isn't running under custom fw, so :80 is free and easy to find
		WebUser:           "admin", // used only for WiFi/LAN; USB needs no login
		WebLanguage:       "en",
		WiFiMode:          "dhcp",
		NetName:           brand.Name,
		NTPEnabled:        true,
		LEDGreen:          "heartbeat",
		LEDRed:            "wireless_alarm",
		LEDBlue:           "wireless_activity",
		LEDOfflineHours:   24,
		UpdateCheck:       true,
	}
}

// beforeGuide are the defaults from before the first-start guide existed. A file
// without "setup.done" is from that time and must keep meaning the same.
func beforeGuide() *Config {
	c := Default()
	c.WebPass, c.WebLanguage, c.NetDisableEth0, c.SetupDone = "admin", "da", true, true
	return c
}

// Load parses the config file. Unknown keys are ignored; missing keys keep their
// default.
func Load(path string) (*Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return Parse(b)
}

// Parse reads the content of a config file.
func Parse(b []byte) (*Config, error) {
	c := beforeGuide()
	if hasKey(b, "setup.done") {
		c = Default()
	}
	exclude := "" // before 0.7.0: the ids not to send, and everything else is sent
	sc := bufio.NewScanner(bytes.NewReader(b))
	line := 0
	for sc.Scan() {
		line++
		s := strings.TrimSpace(sc.Text())
		if s == "" || strings.HasPrefix(s, "#") || strings.HasPrefix(s, ";") {
			continue
		}
		eq := strings.IndexByte(s, '=')
		if eq < 0 {
			return nil, fmt.Errorf("line %d: missing '=': %q", line, s)
		}
		key := strings.TrimSpace(s[:eq])
		val := strings.TrimSpace(s[eq+1:])
		switch key {
		case "openapi.endpoint":
			c.OpenAPIEndpoint = val
		case "openapi.user":
			c.OpenAPIUser = val
		case "openapi.pass":
			c.OpenAPIPass = val
		case "mqtt.enabled":
			c.MQTTEnabled = parseBool(val)
		case "mqtt.ask":
			c.MQTTAsk = parseBool(val)
		case "mqtt.host":
			c.MQTTHost = val
		case "mqtt.port":
			if n, err := strconv.Atoi(val); err == nil {
				c.MQTTPort = n
			}
		case "mqtt.user":
			c.MQTTUser = val
		case "mqtt.pass":
			c.MQTTPass = val
		case "mqtt.tls":
			c.MQTTTLS = parseBool(val)
		case "ha.discovery_prefix":
			c.HADiscoveryPrefix = val
		case "ha.device_name":
			c.HADeviceName = val
		case "ha.exclude":
			exclude = val
		case "ha.all":
			c.HAAll = parseBool(val)
		case "ha.devices":
			c.HADevices = val
		case "room.names":
			c.RoomNames = val
		case "matter.enabled":
			c.MatterEnabled = parseBool(val)
		case "matter.devices":
			c.MatterDevices = val
		case "holiday.enabled":
			c.HolidayEnabled = parseBool(val)
		case "holiday.country":
			if val != "" {
				c.HolidayCountry = strings.ToUpper(val)
			}
		case "web.enabled":
			c.WebEnabled = parseBool(val)
		case "web.addr":
			if val != "" {
				c.WebAddr = val
			}
		case "web.user":
			c.WebUser = val
		case "web.pass":
			c.WebPass = val
		case "web.language":
			if val != "" {
				c.WebLanguage = strings.ToLower(val)
			}
		case "web.trusted_cidrs":
			c.WebTrustedCIDRs = val
		case "wifi.enabled":
			c.WiFiEnabled = parseBool(val)
		case "wifi.ssid":
			c.WiFiSSID = val
		case "wifi.psk":
			c.WiFiPSK = val
		case "wifi.mode":
			if val != "" {
				c.WiFiMode = strings.ToLower(val)
			}
		case "wifi.ip":
			c.WiFiIP = val
		case "wifi.netmask":
			c.WiFiNetmask = val
		case "wifi.gateway":
			c.WiFiGateway = val
		case "wifi.dns":
			c.WiFiDNS = val
		case "net.disable_eth0":
			c.NetDisableEth0 = parseBool(val)
		case "net.name":
			if ValidName(val) {
				c.NetName = val
			}
		case "update.check":
			c.UpdateCheck = parseBool(val)
		case "update.beta":
			c.UpdateBeta = parseBool(val)
		case "update.url":
			c.UpdateURL = val
		case "ntp.enabled":
			c.NTPEnabled = parseBool(val)
		case "ntp.servers":
			c.NTPServers = val
		case "led.green":
			if val != "" {
				c.LEDGreen = strings.ToLower(val)
			}
		case "led.red":
			if val != "" {
				c.LEDRed = strings.ToLower(val)
			}
		case "led.blue":
			if val != "" {
				c.LEDBlue = strings.ToLower(val)
			}
		case "led.offline_hours":
			if n, err := strconv.Atoi(val); err == nil {
				c.LEDOfflineHours = n
			}
		case "io.single":
			c.IOSingle = parseBool(val)
		case "io.debug":
			c.IODebug = parseBool(val)
		case "setup.done":
			c.SetupDone = parseBool(val)
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	// Home Assistant is already in use: nothing disappears there with the update.
	if !hasKey(b, "ha.devices") && (exclude != "" || c.HasMQTTHost()) {
		off := map[int]bool{}
		for _, s := range splitCSV(exclude) {
			if n, err := strconv.Atoi(s); err == nil && n > 0 {
				off[n] = false
			}
		}
		c.HAAll, c.HADevices = true, formatChoices(off)
	}
	return c, nil
}

// Bytes is the content of the config file. The format round-trips through Parse.
func (c *Config) Bytes() []byte {
	var b strings.Builder
	b.WriteString("# IHC firmware configuration — managed by the web UI.\n")
	b.WriteString("# Hand edits are fine but are overwritten when a setting is saved.\n\n")

	// one line per setting, whatever is in it
	line := strings.NewReplacer("\r", " ", "\n", " ")
	w := func(k, v string) { fmt.Fprintf(&b, "%s = %s\n", k, line.Replace(v)) }
	wb := func(k string, v bool) { w(k, strconv.FormatBool(v)) }

	b.WriteString("# Network / WiFi\n")
	wb("wifi.enabled", c.WiFiEnabled)
	w("wifi.ssid", c.WiFiSSID)
	w("wifi.psk", c.WiFiPSK)
	w("wifi.mode", c.WiFiMode)
	w("wifi.ip", c.WiFiIP)
	w("wifi.netmask", c.WiFiNetmask)
	w("wifi.gateway", c.WiFiGateway)
	w("wifi.dns", c.WiFiDNS)
	wb("net.disable_eth0", c.NetDisableEth0)
	w("net.name", c.NetName)

	b.WriteString("\n# Updates: look for a new version once a day (nothing about the controller is sent)\n")
	wb("update.check", c.UpdateCheck)
	wb("update.beta", c.UpdateBeta)
	w("update.url", c.UpdateURL)
	b.WriteString("\n# Time sync (SNTP)\n")
	wb("ntp.enabled", c.NTPEnabled)
	w("ntp.servers", c.NTPServers)

	b.WriteString("\n# Holiday calendar\n")
	wb("holiday.enabled", c.HolidayEnabled)
	w("holiday.country", c.HolidayCountry)

	b.WriteString("\n# Home Assistant / MQTT northbound\n")
	wb("mqtt.enabled", c.MQTTEnabled)
	wb("mqtt.ask", c.MQTTAsk)
	w("mqtt.host", c.MQTTHost)
	w("mqtt.port", strconv.Itoa(c.MQTTPort))
	w("mqtt.user", c.MQTTUser)
	w("mqtt.pass", c.MQTTPass)
	wb("mqtt.tls", c.MQTTTLS)
	w("ha.discovery_prefix", c.HADiscoveryPrefix)
	w("ha.device_name", c.HADeviceName)
	b.WriteString("# ids of devices to send besides the usual ones, with a minus not to send\n")
	wb("ha.all", c.HAAll)
	w("ha.devices", c.HADevices)

	b.WriteString("\n# Other names for the rooms of the project\n")
	w("room.names", c.RoomNames)

	b.WriteString("\n# Matter: ids of devices to offer besides the usual ones, with a minus not to offer\n")
	wb("matter.enabled", c.MatterEnabled)
	w("matter.devices", c.MatterDevices)

	b.WriteString("\n# Web control plane\n")
	wb("web.enabled", c.WebEnabled)
	w("web.addr", c.WebAddr)
	w("web.user", c.WebUser)
	w("web.pass", c.WebPass)
	w("web.language", c.WebLanguage)
	w("web.trusted_cidrs", c.WebTrustedCIDRs)

	b.WriteString("\n# Status LEDs\n")
	w("led.green", c.LEDGreen)
	w("led.red", c.LEDRed)
	w("led.blue", c.LEDBlue)
	w("led.offline_hours", strconv.Itoa(c.LEDOfflineHours))

	b.WriteString("\n# Wired I/O: send only the output that changes\n")
	wb("io.single", c.IOSingle)

	b.WriteString("\n# Diagnostics\n")
	wb("io.debug", c.IODebug)

	b.WriteString("\n# The first-start guide has been completed\n")
	wb("setup.done", c.SetupDone)

	b.WriteString("\n# Open API (legacy southbound)\n")
	w("openapi.endpoint", c.OpenAPIEndpoint)
	w("openapi.user", c.OpenAPIUser)
	w("openapi.pass", c.OpenAPIPass)
	return []byte(b.String())
}

// Save writes the config back to path atomically (temp file + rename), so a
// crash mid-write never leaves a truncated config.
func (c *Config) Save(path string) error {
	tmp := path + ".tmp"
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(tmp, c.Bytes(), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// hasKey reports whether the file sets key.
func hasKey(file []byte, key string) bool {
	for _, l := range strings.Split(string(file), "\n") {
		if k, _, ok := strings.Cut(l, "="); ok && strings.TrimSpace(k) == key {
			return true
		}
	}
	return false
}

func parseBool(s string) bool {
	switch strings.ToLower(s) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// HasOpenAPICreds reports whether the operator has filled in the Open API login.
func (c *Config) HasOpenAPICreds() bool {
	return c.OpenAPIUser != "" && c.OpenAPIPass != "" &&
		!strings.HasPrefix(c.OpenAPIUser, "<") && !strings.HasPrefix(c.OpenAPIPass, "<")
}

// HasMQTT reports whether to connect to an MQTT broker.
func (c *Config) HasMQTT() bool { return c.MQTTEnabled && c.HasMQTTHost() }

// HasMQTTHost reports whether a broker has been configured, in use or not.
func (c *Config) HasMQTTHost() bool {
	return c.MQTTHost != "" && !strings.HasPrefix(c.MQTTHost, "<")
}

// HasWiFi reports whether WiFi is enabled with an SSID to join.
func (c *Config) HasWiFi() bool {
	return c.WiFiEnabled && c.WiFiSSID != ""
}

// NTPServerList splits the configured server list; an empty list means the
// built-in pool (see ntp.DefaultServers).
func (c *Config) NTPServerList() []string { return splitCSV(c.NTPServers) }

// TrustedCIDRList splits the configured extra no-auth CIDRs.
func (c *Config) TrustedCIDRList() []string { return splitCSV(c.WebTrustedCIDRs) }

// HAChoices returns what the user decided about devices: send (true) or not.
func (c *Config) HAChoices() map[int]bool { return parseChoices(c.HADevices) }

// SetHAChoices stores them, sorted.
func (c *Config) SetHAChoices(m map[int]bool) { c.HADevices = formatChoices(m) }

// MatterChoices returns what the user decided about devices: offer (true) or not.
func (c *Config) MatterChoices() map[int]bool { return parseChoices(c.MatterDevices) }

// SetMatterChoices stores them, sorted.
func (c *Config) SetMatterChoices(m map[int]bool) { c.MatterDevices = formatChoices(m) }

func parseChoices(s string) map[int]bool {
	m := map[int]bool{}
	for _, s := range splitCSV(s) {
		if n, err := strconv.Atoi(s); err == nil && n != 0 {
			m[max(n, -n)] = n > 0
		}
	}
	return m
}

func formatChoices(m map[int]bool) string {
	ids := make([]int, 0, len(m))
	for id := range m {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	parts := make([]string, len(ids))
	for i, id := range ids {
		if !m[id] {
			id = -id
		}
		parts[i] = strconv.Itoa(id)
	}
	return strings.Join(parts, ",")
}

// Rooms returns the names the user gave to rooms, by their name in the project.
func (c *Config) Rooms() map[string]string {
	m := map[string]string{}
	_ = json.Unmarshal([]byte(c.RoomNames), &m)
	return m
}

// SetRooms stores them.
func (c *Config) SetRooms(m map[string]string) {
	c.RoomNames = ""
	if len(m) > 0 {
		b, _ := json.Marshal(m)
		c.RoomNames = string(b)
	}
}

func splitCSV(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
