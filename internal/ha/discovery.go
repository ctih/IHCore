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
	Light        = "light"         // dimmer (IHC light level)
)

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

// DiscoveryPayload builds the HA discovery config JSON for one resource.
func DiscoveryPayload(component string, id int, deviceName string) []byte {
	return DiscoveryPayloadNamed(component, id, "", deviceName)
}

// DiscoveryPayloadNamed is DiscoveryPayload with an explicit entity name (the
// project's friendly name); an empty name falls back to "IHC <id>".
func DiscoveryPayloadNamed(component string, id int, entityName, deviceName string) []byte {
	name := entityName
	if name == "" {
		name = fmt.Sprintf("IHC %d", id)
	}
	cfg := map[string]any{
		"name":    name,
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
	if component == Light {
		cfg["cmd_t"] = CommandTopic(id)
		cfg["schema"] = "json"
		cfg["brightness"] = true
		cfg["brightness_scale"] = 100
		cfg["sup_clrm"] = []string{"brightness"}
		delete(cfg, "pl_on")
		delete(cfg, "pl_off")
	}
	b, _ := json.Marshal(cfg)
	return b
}

type lightState struct {
	State      string `json:"state"`
	Brightness *int   `json:"brightness,omitempty"`
}

// LightState renders a light level (0..100) for a Light entity.
func LightState(level int) string {
	s := lightState{State: BoolState(level > 0)}
	if level > 0 {
		s.Brightness = &level
	}
	b, _ := json.Marshal(s)
	return string(b)
}

// LightCommand reads the light level out of a command for a Light entity. "On"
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

// BoolState renders a boolean as the HA payload_on/off string.
func BoolState(on bool) string {
	if on {
		return "ON"
	}
	return "OFF"
}
