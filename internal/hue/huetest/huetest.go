// Package huetest is a simulated Hue Bridge for tests.
package huetest

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"time"
)

// Key is the key the simulated bridge gives.
const Key = "test-key"

// Bridge is a simulated bridge. Its device types are those the controller knows; names
// and ids are invented.
type Bridge struct {
	Server *httptest.Server

	mu      sync.Mutex
	all     []map[string]any
	streams map[chan string]bool
	Pressed bool // the button on it
	Deaf    bool // changes are not told
	NoKey   bool // it has forgotten the controller
	Busy    int  // answers "too many requests" this often
	Reads   int
	open    int
	Most    int // requests at the same time
	ID      string
	Clock   func() time.Time
	puts    []Put
	ramps   map[string]ramp
}

// New starts a bridge with one device of every kind.
func New() *Bridge {
	b := &Bridge{streams: map[chan string]bool{}, ID: "001788fffe000001", Clock: time.Now, ramps: map[string]ramp{}}
	b.addLamps()
	b.AddDevice("hall-sensor", "Hall sensor", "Hue motion sensor", "SML001", 80,
		res("motion", "m1", "motion", b.motion(false)), res("temperature", "t1", "temperature", obj{"temperature": 20.5, "temperature_valid": true}),
		res("light_level", "l1", "light", obj{"light_level": 10001, "light_level_valid": true}))
	b.AddDevice("dimmer", "Hall switch", "Hue dimmer switch", "RWL022", 15,
		button("b1", 1), button("b2", 2), button("b3", 3), button("b4", 4))
	b.AddDevice("dial", "Dial", "Hue tap dial switch", "RDM002", 60,
		button("d1", 1), res("relative_rotary", "r1", "relative_rotary", obj{}))
	b.AddDevice("door", "Front door", "Hue secure contact sensor", "SOC001", 100,
		res("contact", "c1", "contact_report", obj{"changed": b.now(), "state": "contact"}), res("tamper", "x1", "tamper_reports", []any{}))
	b.AddDevice("bell", "Doorbell", "Hue secure doorbell", "CDB001", -1, button("bb1", 0))
	b.AddDevice("camera", "Camera", "Hue secure camera", "CAM001", -1, res("camera_motion", "cm1", "motion", b.motion(false)))
	b.Set("bb1", obj{"type": "bell_button"})
	b.all = append(b.all,
		obj{"id": "room1", "type": "room", "metadata": obj{"name": "Hall", "archetype": "hallway"}, "children": []obj{
			{"rid": "hall-sensor", "rtype": "device"}, {"rid": "dimmer", "rtype": "device"}, {"rid": "door", "rtype": "device"}}},
		obj{"id": "area1", "type": "motion_area_configuration", "name": "Stairs", "group": obj{"rid": "room1", "rtype": "room"}, "enabled": true, "health": "healthy"},
		obj{"id": "am1", "type": "convenience_area_motion", "owner": obj{"rid": "area1", "rtype": "motion_area_configuration"}, "enabled": true, "motion": b.motion(false)},
		// things that are not used, with fields of the same name and another meaning
		obj{"id": "scene1", "type": "scene", "metadata": obj{"name": "Read"}, "status": obj{"active": "inactive"}, "actions": []obj{{"action": obj{"on": obj{"on": true}}}}},
		obj{"id": "lamp1", "type": "light", "owner": obj{"rid": "lamp", "rtype": "device"}, "on": obj{"on": false}, "motion": "none", "temperature": 3})
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/0/config", func(w http.ResponseWriter, _ *http.Request) {
		write(w, obj{"name": "Test bridge", "bridgeid": strings.ToUpper(b.ID), "modelid": "BSB002", "swversion": "1970084010", "apiversion": "1.70.0"})
	})
	mux.HandleFunc("POST /api", b.pair)
	mux.HandleFunc("GET /clip/v2/resource", b.keyed(b.read))
	mux.HandleFunc("PUT /clip/v2/resource/{kind}/{id}", b.keyed(b.command))
	mux.HandleFunc("GET /eventstream/clip/v2", b.keyed(b.stream))
	b.Server = httptest.NewTLSServer(mux)
	return b
}

type obj = map[string]any

func (b *Bridge) now() string { return b.Clock().UTC().Format("2006-01-02T15:04:05.000Z") }

func (b *Bridge) motion(on bool) obj {
	return obj{"motion": on, "motion_valid": true, "motion_report": obj{"changed": b.now(), "motion": on}}
}

func res(kind, id, field string, v any) obj {
	return obj{"id": id, "type": kind, "enabled": true, field: v}
}

func button(id string, n int) obj {
	return obj{"id": id, "type": "button", "metadata": obj{"control_id": n}, "button": obj{"repeat_interval": 800, "event_values": []string{"initial_press"}}}
}

// Host is the bridge's address.
func (b *Bridge) Host() string { return strings.TrimPrefix(b.Server.URL, "https://") }

// Close stops the bridge.
func (b *Bridge) Close() {
	b.Drop()
	b.Server.CloseClientConnections()
	b.Server.Close()
}

// AddDevice adds a device with its parts. battery -1: it has none.
func (b *Bridge) AddDevice(id, name, product, model string, battery int, parts ...map[string]any) {
	b.mu.Lock()
	defer b.mu.Unlock()
	owner := obj{"rid": id, "rtype": "device"}
	b.all = append(b.all, obj{"id": id, "type": "device", "metadata": obj{"name": name, "archetype": "unknown_archetype"},
		"product_data": obj{"model_id": model, "product_name": product}})
	parts = append(parts, obj{"id": id + "-zigbee", "type": "zigbee_connectivity", "status": "connected"})
	if battery >= 0 {
		state := "normal"
		if battery < 20 {
			state = "low"
		}
		parts = append(parts, obj{"id": id + "-power", "type": "device_power", "power_state": obj{"battery_level": battery, "battery_state": state}})
	}
	for _, p := range parts {
		p["owner"] = owner
		b.all = append(b.all, p)
	}
}

// Set changes fields of a resource without telling anybody.
func (b *Bridge) Set(id string, fields map[string]any) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, r := range b.all {
		if r["id"] == id {
			for k, v := range fields {
				r[k] = v
			}
		}
	}
}

// Change changes a resource and tells it.
func (b *Bridge) Change(id string, fields map[string]any) {
	b.Set(id, fields)
	kind := ""
	b.mu.Lock()
	for _, r := range b.all {
		if r["id"] == id {
			kind, _ = r["type"].(string)
		}
	}
	b.mu.Unlock()
	d := obj{"id": id, "type": kind}
	for k, v := range fields {
		d[k] = v
	}
	b.Tell("update", d)
}

// Move sets a motion sensor.
func (b *Bridge) Move(id string, on bool) { b.Change(id, obj{"motion": b.motion(on)}) }

// Door sets a contact.
func (b *Bridge) Door(id string, open bool) {
	s := "contact"
	if open {
		s = "no_contact"
	}
	b.Change(id, obj{"contact_report": obj{"changed": b.now(), "state": s}})
}

// Press tells about a button.
func (b *Bridge) Press(id, event string) {
	b.Change(id, obj{"button": obj{"last_event": event, "button_report": obj{"updated": b.now(), "event": event}}})
}

// Turn tells about a knob.
func (b *Bridge) Turn(id string, up bool, ms int) {
	dir := "counter_clock_wise"
	if up {
		dir = "clock_wise"
	}
	b.Change(id, obj{"relative_rotary": obj{"rotary_report": obj{"updated": b.now(), "action": "start", "rotation": obj{"direction": dir, "steps": 30, "duration": ms}}}})
}

// Remove takes a device or a resource away.
func (b *Bridge) Remove(id string) {
	b.mu.Lock()
	var rest, gone []map[string]any
	for _, r := range b.all {
		o, _ := r["owner"].(obj)
		if r["id"] == id || o["rid"] == id {
			gone = append(gone, obj{"id": r["id"], "type": r["type"]})
		} else {
			rest = append(rest, r)
		}
	}
	b.all = rest
	b.mu.Unlock()
	b.Tell("delete", gone...)
}

// Tell sends a message to everybody who listens.
func (b *Bridge) Tell(kind string, data ...map[string]any) {
	m, _ := json.Marshal([]obj{{"creationtime": b.now(), "id": "e", "type": kind, "data": data}})
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.Deaf {
		return
	}
	for c := range b.streams {
		c <- string(m)
	}
}

// Drop ends the open streams.
func (b *Bridge) Drop() {
	b.mu.Lock()
	defer b.mu.Unlock()
	for c := range b.streams {
		close(c)
		delete(b.streams, c)
	}
}

// Streams returns how many listen.
func (b *Bridge) Streams() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.streams)
}

// Do changes the switches of the simulation.
func (b *Bridge) Do(f func()) {
	b.mu.Lock()
	defer b.mu.Unlock()
	f()
}

func (b *Bridge) pair(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	var v struct{ DeviceType string }
	b.mu.Lock()
	defer b.mu.Unlock()
	switch {
	case json.Unmarshal(body, &v) != nil || !strings.Contains(v.DeviceType, "#"):
		write(w, []obj{{"error": obj{"type": 5, "description": "invalid/missing parameters in body"}}})
	case !b.Pressed:
		write(w, []obj{{"error": obj{"type": 101, "address": "", "description": "link button not pressed"}}})
	default:
		write(w, []obj{{"success": obj{"username": Key}}})
	}
}

func (b *Bridge) keyed(f http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		b.mu.Lock()
		b.open++
		b.Most = max(b.Most, b.open)
		busy, bad := b.Busy > 0, b.NoKey || r.Header.Get("hue-application-key") != Key
		if busy {
			b.Busy--
		}
		b.mu.Unlock()
		defer b.Do(func() { b.open-- })
		switch {
		case bad:
			w.WriteHeader(http.StatusForbidden)
		case busy:
			w.WriteHeader(http.StatusTooManyRequests)
		default:
			f(w, r)
		}
	}
}

func (b *Bridge) read(w http.ResponseWriter, _ *http.Request) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.Reads++
	write(w, obj{"errors": []any{}, "data": b.all})
}

func (b *Bridge) stream(w http.ResponseWriter, r *http.Request) {
	c := make(chan string, 64)
	b.Do(func() { b.streams[c] = true })
	defer b.Do(func() { delete(b.streams, c) })
	w.Header().Set("Content-Type", "text/event-stream")
	fmt.Fprint(w, ": hi\n\n")
	w.(http.Flusher).Flush()
	for n := 1; ; n++ {
		select {
		case m, ok := <-c:
			if !ok {
				return
			}
			fmt.Fprintf(w, "id: %d:0\ndata: %s\n\n", n, m)
			w.(http.Flusher).Flush()
		case <-r.Context().Done():
			return
		}
	}
}

func write(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}
