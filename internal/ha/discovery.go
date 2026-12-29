// Package ha builds Home Assistant MQTT auto-discovery messages and the topic
// layout the bridge uses. See:
// https://www.home-assistant.io/integrations/mqtt/#mqtt-discovery
package ha

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// Components.
const (
	Switch       = "switch"        // controllable boolean (IHC output/relay)
	BinarySensor = "binary_sensor" // read-only boolean (IHC input)
	Light        = "light"         // lamp, dimmable or not
	Sensor       = "sensor"        // number
)

// ControllerID identifies the controller as a device in Home Assistant. All other
// devices say that they are reached through it.
const ControllerID = "ihc_visual_3_controller"

// StatusTopic says whether the controller is there. The broker itself says "offline"
// when the connection breaks.
const (
	StatusTopic = "ihc/status"
	Online      = "online"
	Offline     = "offline"
)

// HomeStatusTopic is where Home Assistant itself says "online" and "offline".
const HomeStatusTopic = "homeassistant/status"

// StateTopic is where the bridge publishes a resource's current state.
func StateTopic(id int) string { return fmt.Sprintf("ihc/%d/state", id) }

// CommandTopic is where HA sends commands for a controllable resource.
func CommandTopic(id int) string { return fmt.Sprintf("ihc/%d/set", id) }

// CommandWildcard is the single subscription that catches all command topics.
const CommandWildcard = "ihc/+/set"

// ParseCommandID extracts the resource id from a command topic "ihc/<id>/set".
func ParseCommandID(topic string) (int, bool) {
	parts := strings.Split(topic, "/")
	if len(parts) != 3 || parts[0] != "ihc" || parts[2] != "set" {
		return 0, false
	}
	id, err := strconv.Atoi(parts[1])
	if err != nil {
		return 0, false
	}
	return id, true
}

// DiscoveryTopic is the retained config topic HA watches to create an entity.
func DiscoveryTopic(prefix, component string, id int) string {
	return fmt.Sprintf("%s/%s/ihc_%d/config", prefix, component, id)
}

// Entity is one resource of the project as Home Assistant sees it. The entities of a
// room are together in one device, which has the name of the room.
type Entity struct {
	ID        int
	Name      string // within the room
	Room      string
	Component string
	Class     string // device_class, "" = none
	Icon      string // "" = the usual one
	Dimmable  bool   // a Light with a level
	Inverted  bool   // a BinarySensor that reports while the resource is off
}

// ControllerTopic is where the controller itself is announced.
func ControllerTopic(prefix string) string {
	return fmt.Sprintf("%s/%s/%s/config", prefix, BinarySensor, ControllerID)
}

// ControllerPayload announces the controller, with an entity that says whether it is
// connected.
func ControllerPayload(name, software, version string) []byte {
	return marshal(map[string]any{
		"name":    "Connection",
		"uniq_id": ControllerID + "_connection",
		"stat_t":  StatusTopic,
		"pl_on":   Online,
		"pl_off":  Offline,
		"dev_cla": "connectivity",
		"ent_cat": "diagnostic",
		"o":       origin(software, version),
		"dev": map[string]any{
			"ids": []string{ControllerID}, "name": name, "mf": "LK", "mdl": "IHC Visual Controller", "sw": version,
		},
	})
}

func origin(software, version string) map[string]string {
	return map[string]string{"name": software, "sw": version}
}

// DeviceID is the identifier of the entity's device: its room, or the controller if it
// is in none.
func (e Entity) DeviceID() string {
	room := strings.ToLower(strings.Join(strings.Fields(e.Room), " "))
	if room == "" {
		return ControllerID
	}
	return "ihc_v3_room_" + room
}

// Payload builds the discovery config of the entity. controller is the name of the
// controller in Home Assistant. The area is a suggestion: Home Assistant follows it when
// it sees the device for the first time.
func (e Entity) Payload(controller, software, version string) []byte {
	dev := map[string]any{"ids": []string{e.DeviceID()}, "mf": "LK"}
	if room := strings.TrimSpace(e.Room); room != "" {
		dev["name"], dev["suggested_area"] = room, room
		dev["mdl"], dev["via_device"] = "IHC Visual", ControllerID
	} else {
		dev["name"] = controller
	}
	name := e.Name
	if name == "" {
		name = fmt.Sprintf("IHC %d", e.ID)
	}
	cfg := map[string]any{
		"name":    name,
		"uniq_id": fmt.Sprintf("ihc_%d", e.ID),
		"stat_t":  StateTopic(e.ID),
		"avty_t":  StatusTopic,
		"dev":     dev,
		"o":       origin(software, version),
	}
	if e.Class != "" {
		cfg["dev_cla"] = e.Class
	}
	if e.Icon != "" {
		cfg["ic"] = e.Icon
	}
	if e.Component == Light || e.Component == Switch {
		cfg["cmd_t"] = CommandTopic(e.ID)
	}
	switch {
	case e.Component == Sensor:
		cfg["stat_cla"] = "measurement"
		if u := units[e.Class]; u != "" {
			cfg["unit_of_meas"] = u
		}
	case e.Dimmable:
		cfg["schema"] = "json"
		cfg["brightness"] = true
		cfg["brightness_scale"] = 100
	case e.Inverted:
		cfg["pl_on"], cfg["pl_off"] = "OFF", "ON"
	default:
		cfg["pl_on"], cfg["pl_off"] = "ON", "OFF"
	}
	return marshal(cfg)
}

var units = map[string]string{"temperature": "°C", "humidity": "%", "illuminance": "lx"}

func marshal(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

// DiscoveryPayload builds the HA discovery config JSON for one resource of which only
// the number is known (ihcbridge, which sits next to the stock software).
func DiscoveryPayload(component string, id int, deviceName string) []byte {
	cfg := map[string]any{
		"name":    fmt.Sprintf("IHC %d", id),
		"uniq_id": fmt.Sprintf("ihc_%d", id),
		"stat_t":  StateTopic(id),
		"pl_on":   "ON",
		"pl_off":  "OFF",
		"dev": map[string]any{
			"ids":  []string{"ihc_controller"},
			"name": deviceName,
			"mf":   "LK",
			"mdl":  "IHC Visual Controller",
		},
	}
	if component == Switch {
		cfg["cmd_t"] = CommandTopic(id)
	}
	return marshal(cfg)
}

type lightState struct {
	State      string `json:"state"`
	Brightness *int   `json:"brightness,omitempty"`
}

// LightState renders a light level (0..100) for a dimmable Light.
func LightState(level int) string {
	s := lightState{State: BoolState(level > 0)}
	if level > 0 {
		s.Brightness = &level
	}
	b, _ := json.Marshal(s)
	return string(b)
}

// LightCommand reads the light level out of a command for a dimmable Light. "On"
// without a brightness is full light.
func LightCommand(payload []byte) (level int, ok bool) {
	var s lightState
	if err := json.Unmarshal(payload, &s); err != nil {
		return 0, false
	}
	switch {
	case s.State == "OFF":
		return 0, true
	case s.Brightness != nil:
		return min(max(*s.Brightness, 0), 100), true
	}
	return 100, s.State == "ON"
}

// Decimal renders a number in hundredths: 2150 is "21.5".
func Decimal(hundredths int64) string {
	return strconv.FormatFloat(float64(hundredths)/100, 'f', -1, 64)
}

// BoolState renders a boolean as the HA payload_on/off string.
func BoolState(on bool) string {
	if on {
		return "ON"
	}
	return "OFF"
}
