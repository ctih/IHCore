package ha

import (
	"encoding/json"
	"reflect"
	"testing"
)

func decode(t *testing.T, b []byte) (cfg, dev map[string]any) {
	t.Helper()
	if err := json.Unmarshal(b, &cfg); err != nil {
		t.Fatal(err)
	}
	dev, _ = cfg["dev"].(map[string]any)
	return cfg, dev
}

func TestEntityPayload(t *testing.T) {
	common := Entity{ID: 0x123456, HexID: "_0x123456", Name: "Hall / Ceiling", Room: "Hall", Model: "Lamp outlet"}
	with := func(f func(*Entity)) Entity { e := common; f(&e); return e }
	for name, c := range map[string]struct {
		e    Entity
		want map[string]any // besides what all have
	}{
		"dimmer": {with(func(e *Entity) { e.Component, e.Dimmable = Light, true }),
			map[string]any{"cmd_t": "ihc/1193046/set", "schema": "json", "brightness": true, "brightness_scale": 100.0}},
		"lamp": {with(func(e *Entity) { e.Component = Light }),
			map[string]any{"cmd_t": "ihc/1193046/set", "pl_on": "ON", "pl_off": "OFF"}},
		"outlet": {with(func(e *Entity) { e.Component, e.Class = Switch, "outlet" }),
			map[string]any{"cmd_t": "ihc/1193046/set", "pl_on": "ON", "pl_off": "OFF", "dev_cla": "outlet"}},
		"motion": {with(func(e *Entity) { e.Component, e.Class = BinarySensor, "motion" }),
			map[string]any{"pl_on": "ON", "pl_off": "OFF", "dev_cla": "motion"}},
		"door": {with(func(e *Entity) { e.Component, e.Class, e.Inverted = BinarySensor, "door", true }),
			map[string]any{"pl_on": "OFF", "pl_off": "ON", "dev_cla": "door"}},
		"temperature": {with(func(e *Entity) { e.Component, e.Class = Sensor, "temperature" }),
			map[string]any{"stat_cla": "measurement", "unit_of_meas": "°C", "dev_cla": "temperature"}},
	} {
		cfg, dev := decode(t, c.e.Payload("X", "1.2"))
		if v, ok := cfg["name"]; !ok || v != nil {
			t.Errorf("%s: name %v", name, v)
		}
		if want := map[string]any{"ids": []any{"ihc_v3_0x123456"}, "name": "Hall / Ceiling", "mf": "LK", "mdl": "Lamp outlet",
			"suggested_area": "Hall", "via_device": "ihc_visual_3_controller"}; !reflect.DeepEqual(dev, want) {
			t.Errorf("%s: device %v", name, dev)
		}
		for k, v := range map[string]any{"uniq_id": "ihc_1193046", "stat_t": "ihc/1193046/state", "avty_t": "ihc/status",
			"o": map[string]any{"name": "X", "sw": "1.2"}} {
			if !reflect.DeepEqual(cfg[k], v) {
				t.Errorf("%s: %s = %v", name, k, cfg[k])
			}
			delete(cfg, k)
		}
		delete(cfg, "name")
		delete(cfg, "dev")
		if !reflect.DeepEqual(cfg, c.want) {
			t.Errorf("%s: %v, want %v", name, cfg, c.want)
		}
	}
	_, dev := decode(t, Entity{ID: 26, Component: Light}.Payload("X", ""))
	if _, ok := dev["suggested_area"]; ok || dev["name"] != "IHC 26" || dev["ids"].([]any)[0] != "ihc_v3_0x1a" {
		t.Errorf("without a room, a name and an id in the project: %v", dev)
	}
	if _, dev = decode(t, ControllerPayload("House", "X", "1")); dev["ids"].([]any)[0] != ControllerID || dev["name"] != "House" {
		t.Errorf("controller: %v", dev)
	}
	if a, b := Decimal(2150), Decimal(-5); a != "21.5" || b != "-0.05" {
		t.Error(a, b)
	}
}
