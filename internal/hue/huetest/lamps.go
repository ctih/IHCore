package huetest

import (
	"encoding/json"
	"io"
	"math"
	"net/http"
	"time"
)

// Put is a command the bridge got.
type Put struct {
	At   time.Time
	ID   string
	Body map[string]any
}

// ramp is a slow change of a lamp. As on a real bridge, its end is told at the beginning.
type ramp struct {
	from, to float64
	start    time.Time
	takes    time.Duration
}

func (r ramp) at(now time.Time) float64 {
	if r.takes <= 0 {
		return r.to
	}
	return r.from + (r.to-r.from)*min(float64(now.Sub(r.start))/float64(r.takes), 1)
}

func ids(kind string, of ...string) []obj {
	var l []obj
	for _, id := range of {
		l = append(l, obj{"rid": id, "rtype": kind})
	}
	return l
}

func (b *Bridge) addLamps() {
	b.AddDevice("ceiling", "Ceiling", "Hue color lamp", "LCA001", -1, obj{"id": "la1", "type": "light",
		"metadata": obj{"name": "Ceiling", "archetype": "sultan_bulb"}, "on": obj{"on": false}, "dimming": obj{"brightness": 40.32, "min_dim_level": 0.2},
		"color_temperature": obj{"mirek": 366, "mirek_valid": true, "mirek_schema": obj{"mirek_minimum": 153, "mirek_maximum": 500}},
		"color":             obj{"xy": obj{"x": 0.4572, "y": 0.4099}, "gamut_type": "C"},
		"effects_v2":        obj{"action": obj{"effect_values": []string{"no_effect", "candle", "fire"}}, "status": obj{"effect": "no_effect"}}})
	b.AddDevice("spot", "Spot", "Hue white lamp", "LWA001", -1, obj{"id": "la2", "type": "light",
		"metadata": obj{"name": "Spot", "archetype": "spot_bulb"}, "on": obj{"on": false}, "dimming": obj{"brightness": 100.0, "min_dim_level": 2.0}})
	b.AddDevice("fan", "Fan", "Hue smart plug", "LOM001", -1, obj{"id": "pl1", "type": "light",
		"metadata": obj{"name": "Fan", "archetype": "plug"}, "on": obj{"on": false}})
	b.all = append(b.all,
		obj{"id": "room2", "type": "room", "metadata": obj{"name": "Den", "archetype": "den"}, "children": ids("device", "ceiling", "spot")},
		obj{"id": "zone1", "type": "zone", "metadata": obj{"name": "Reading", "archetype": "reading"}, "children": ids("light", "la1")},
		obj{"id": "home1", "type": "bridge_home", "children": ids("room", "room1", "room2")},
		obj{"id": "gl2", "type": "grouped_light", "owner": obj{"rid": "room2", "rtype": "room"}, "on": obj{"on": false}, "dimming": obj{"brightness": 0.0}, "color": obj{}, "color_temperature": obj{}},
		obj{"id": "glz", "type": "grouped_light", "owner": obj{"rid": "zone1", "rtype": "zone"}, "on": obj{"on": false}, "dimming": obj{"brightness": 0.0}},
		obj{"id": "glh", "type": "grouped_light", "owner": obj{"rid": "home1", "rtype": "bridge_home"}, "on": obj{"on": false}, "dimming": obj{"brightness": 0.0}},
		obj{"id": "glp", "type": "grouped_light", "owner": obj{"rid": "secret", "rtype": "private_group"}, "on": obj{"on": false}},
		obj{"id": "sc1", "type": "scene", "metadata": obj{"name": "Cosy"}, "group": obj{"rid": "room2", "rtype": "room"}, "status": obj{"active": "inactive"}},
		obj{"id": "sm1", "type": "smart_scene", "metadata": obj{"name": "All day"}, "group": obj{"rid": "room2", "rtype": "room"}, "state": "inactive"})
}

var groups = map[string][]string{"gl2": {"la1", "la2"}, "glz": {"la1"}, "glh": {"la1", "la2", "pl1"}}

func (b *Bridge) find(id string) obj {
	for _, r := range b.all {
		if r["id"] == id {
			return r
		}
	}
	return nil
}

func number(m any, k string) (float64, bool) {
	o, _ := m.(obj)
	v, ok := o[k].(float64)
	return v, ok
}

// command is what PUT does. A lamp that cannot be reached takes it without doing it.
func (b *Bridge) command(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var body obj
	id, kind := r.PathValue("id"), r.PathValue("kind")
	b.mu.Lock()
	res := b.find(id)
	if res == nil || res["type"] != kind || json.Unmarshal(raw, &body) != nil {
		b.mu.Unlock()
		w.WriteHeader(http.StatusNotFound)
		return
	}
	b.puts = append(b.puts, Put{time.Now(), id, body})
	targets, tell := []string{id}, []obj{}
	switch kind {
	case "scene", "smart_scene":
		targets, body = groups["gl2"], obj{"on": obj{"on": true}, "dimming": obj{"brightness": 55.0}}
	case "grouped_light":
		targets = groups[id]
	}
	for _, t := range targets {
		if l := b.find(t); b.find(l["owner"].(obj)["rid"].(string) + "-zigbee")["status"] == "connected" {
			tell = append(tell, b.change(l, body))
		}
	}
	tell = append(tell, b.regroup()...)
	b.mu.Unlock()
	b.Tell("update", tell...)
	write(w, obj{"data": []obj{{"rid": id, "rtype": kind}}, "errors": []any{}})
}

func (b *Bridge) change(l, body obj) obj {
	id, now := l["id"].(string), time.Now()
	d := obj{"id": id, "type": "light"}
	if on, ok := body["on"].(obj); ok {
		l["on"], d["on"] = on, on
	}
	if v, ok := number(body["dimming"], "brightness"); ok && l["dimming"] != nil && l["on"].(obj)["on"] == true {
		old, _ := number(l["dimming"], "brightness")
		if r, ok := b.ramps[id]; ok {
			old = r.at(now)
		}
		ms, _ := number(body["dynamics"], "duration")
		b.ramps[id] = ramp{old, v, now, time.Duration(ms) * time.Millisecond}
		told := obj{"brightness": math.Round(v*2.54) / 2.54} // the lamps have 254 steps
		l["dimming"], d["dimming"] = told, told
	}
	if v, ok := body["color"].(obj); ok && l["color"] != nil {
		ct := obj{"mirek": nil, "mirek_valid": false}
		l["color"], l["color_temperature"], d["color"], d["color_temperature"] = v, ct, v, ct
	}
	if v, ok := number(body["color_temperature"], "mirek"); ok && l["color_temperature"] != nil {
		ct := obj{"mirek": v, "mirek_valid": true}
		l["color_temperature"], d["color_temperature"] = ct, ct
	}
	if v, ok := body["effects_v2"].(obj); ok && l["effects_v2"] != nil {
		st := obj{"status": v["action"]}
		l["effects_v2"], d["effects_v2"] = st, st
	}
	return d
}

// regroup works out the state of the rooms anew.
func (b *Bridge) regroup() (tell []obj) {
	for id, of := range groups {
		on, sum, n := false, 0.0, 0.0
		for _, x := range of {
			l := b.find(x)
			if l["on"].(obj)["on"] == true {
				on = true
				if v, ok := number(l["dimming"], "brightness"); ok {
					sum, n = sum+v, n+1
				}
			}
		}
		g := b.find(id)
		g["on"], g["dimming"] = obj{"on": on}, obj{"brightness": sum / max(n, 1)}
		tell = append(tell, obj{"id": id, "type": "grouped_light", "on": g["on"], "dimming": g["dimming"]})
	}
	return tell
}

// Switch is somebody with the Hue app.
func (b *Bridge) Switch(id string, on bool, level float64) {
	b.mu.Lock()
	body := obj{"on": obj{"on": on}}
	if level > 0 {
		body["dimming"] = obj{"brightness": level}
	}
	tell := append([]obj{b.change(b.find(id), body)}, b.regroup()...)
	b.mu.Unlock()
	b.Tell("update", tell...)
}

// Light returns whether a lamp is on, and how bright it really is now.
func (b *Bridge) Light(id string) (on bool, level float64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	l := b.find(id)
	level, _ = number(l["dimming"], "brightness")
	if r, ok := b.ramps[id]; ok {
		level = r.at(time.Now())
	}
	return l["on"].(obj)["on"] == true, level
}

// Puts returns the commands since the last call.
func (b *Bridge) Puts() []Put {
	b.mu.Lock()
	defer b.mu.Unlock()
	p := b.puts
	b.puts = nil
	return p
}
