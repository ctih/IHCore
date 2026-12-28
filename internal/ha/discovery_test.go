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
	common := Entity{ID: 0x123456, Name: "Ceiling", Room: "Hall  \u00c6"}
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
		"fan": {with(func(e *Entity) { e.Component, e.Icon = Switch, "mdi:fan" }),
			map[string]any{"cmd_t": "ihc/1193046/set", "pl_on": "ON", "pl_off": "OFF", "ic": "mdi:fan"}},
		"motion": {with(func(e *Entity) { e.Component, e.Class = BinarySensor, "motion" }),
			map[string]any{"pl_on": "ON", "pl_off": "OFF", "dev_cla": "motion"}},
		"door": {with(func(e *Entity) { e.Component, e.Class, e.Inverted = BinarySensor, "door", true }),
			map[string]any{"pl_on": "OFF", "pl_off": "ON", "dev_cla": "door"}},
		"temperature": {with(func(e *Entity) { e.Component, e.Class = Sensor, "temperature" }),
			map[string]any{"stat_cla": "measurement", "unit_of_meas": "°C", "dev_cla": "temperature"}},
	} {
		cfg, dev := decode(t, c.e.Payload("House", "X", "1.2"))
		if cfg["name"] != "Ceiling" {
			t.Errorf("%s: name %v", name, cfg["name"])
		}
		if want := map[string]any{"ids": []any{"ihc_v3_room_hall \u00e6"}, "name": "Hall  \u00c6", "mf": "LK", "mdl": "IHC Visual",
			"suggested_area": "Hall  \u00c6", "via_device": "ihc_visual_3_controller"}; !reflect.DeepEqual(dev, want) {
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
	cfg, dev := decode(t, Entity{ID: 26, Component: Light}.Payload("House", "X", ""))
	if want := map[string]any{"ids": []any{ControllerID}, "name": "House", "mf": "LK"}; !reflect.DeepEqual(dev, want) || cfg["name"] != "IHC 26" {
		t.Errorf("without a room and a name: %v %v", cfg["name"], dev)
	}
	if _, dev = decode(t, ControllerPayload("House", "X", "1")); dev["ids"].([]any)[0] != ControllerID || dev["name"] != "House" {
		t.Errorf("controller: %v", dev)
	}
	if a, b := Decimal(2150), Decimal(-5); a != "21.5" || b != "-0.05" {
		t.Error(a, b)
	}
}
