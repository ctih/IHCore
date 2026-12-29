package hue

import (
	"encoding/json"
	"math"
	"slices"
	"strings"
	"time"
)

type ref struct {
	RID   string `json:"rid"`
	RType string `json:"rtype"`
}

// resource is the part of a bridge's resource that is used here. A change has only some of
// the fields; the others are nil then.
type resource struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Owner    *ref   `json:"owner"`
	Children []ref  `json:"children"` // the devices of a room
	Group    *ref   `json:"group"`    // the room of a motion area or a scene
	Name     string `json:"name"`     // of a motion area
	Metadata *struct {
		Name      string `json:"name"`
		Archetype string `json:"archetype"`
		Control   int    `json:"control_id"` // number of a button
	} `json:"metadata"`
	Product *struct {
		Model     string `json:"model_id"`
		Name      string `json:"product_name"`
		Archetype string `json:"product_archetype"`
	} `json:"product_data"`

	Enabled *bool           `json:"enabled"`
	Status  json.RawMessage `json:"status"` // a word, for the connection to a device
	Motion  *struct {
		Motion bool  `json:"motion"`
		Valid  *bool `json:"motion_valid"`
		Report *struct {
			Changed time.Time `json:"changed"`
			Motion  bool      `json:"motion"`
		} `json:"motion_report"`
	} `json:"motion"`
	Button *struct {
		Report *struct {
			Updated time.Time `json:"updated"`
			Event   string    `json:"event"`
		} `json:"button_report"`
		Repeat int `json:"repeat_interval"`
	} `json:"button"`
	Rotary *struct {
		Report *struct {
			Updated  time.Time `json:"updated"`
			Rotation struct {
				Direction string `json:"direction"`
				Duration  int    `json:"duration"` // ms
			} `json:"rotation"`
		} `json:"rotary_report"`
	} `json:"relative_rotary"`
	Contact *struct {
		Changed time.Time `json:"changed"`
		State   string    `json:"state"`
	} `json:"contact_report"`
	Tamper []struct {
		Changed time.Time `json:"changed"`
		State   string    `json:"state"`
	} `json:"tamper_reports"`
	Temperature *struct {
		Temperature float64 `json:"temperature"`
		Valid       *bool   `json:"temperature_valid"`
		Report      *struct {
			Changed     time.Time `json:"changed"`
			Temperature float64   `json:"temperature"`
		} `json:"temperature_report"`
	} `json:"temperature"`
	Light *struct {
		Level  int   `json:"light_level"`
		Valid  *bool `json:"light_level_valid"`
		Report *struct {
			Changed time.Time `json:"changed"`
			Level   int       `json:"light_level"`
		} `json:"light_level_report"`
	} `json:"light"`
	Power *struct {
		Level *int   `json:"battery_level"`
		State string `json:"battery_state"`
	} `json:"power_state"`

	// Lamps.
	On *struct {
		On bool `json:"on"`
	} `json:"on"`
	Dimming *struct {
		Brightness float64 `json:"brightness"`
	} `json:"dimming"`
	White *struct {
		Mirek *int  `json:"mirek"`
		Valid *bool `json:"mirek_valid"`
		Range *struct {
			Min int `json:"mirek_minimum"`
			Max int `json:"mirek_maximum"`
		} `json:"mirek_schema"`
	} `json:"color_temperature"`
	Color *struct {
		XY *struct {
			X float64 `json:"x"`
			Y float64 `json:"y"`
		} `json:"xy"`
	} `json:"color"`
	Effects *struct {
		Action *struct {
			Values []string `json:"effect_values"`
		} `json:"action"`
		Status *struct {
			Effect string `json:"effect"`
		} `json:"status"`
	} `json:"effects_v2"`
}

// used are the types of resources that are kept.
var used = map[string]bool{
	"device": true, "room": true, "motion_area_configuration": true,
	"motion": true, "camera_motion": true, "convenience_area_motion": true, "security_area_motion": true,
	"button": true, "bell_button": true, "relative_rotary": true, "contact": true, "tamper": true,
	"temperature": true, "light_level": true, "device_power": true, "zigbee_connectivity": true,
	"light": true, "grouped_light": true, "zone": true, "bridge_home": true, "scene": true, "smart_scene": true,
}

// merge takes over what a change says.
func (r *resource) merge(n *resource) {
	if n.Owner != nil {
		r.Owner = n.Owner
	}
	if n.Children != nil {
		r.Children = n.Children
	}
	if n.Group != nil {
		r.Group = n.Group
	}
	if n.Name != "" {
		r.Name = n.Name
	}
	if n.Metadata != nil {
		old := r.Metadata
		r.Metadata = n.Metadata
		if old != nil && n.Metadata.Name == "" {
			r.Metadata.Name = old.Name
		}
		if old != nil && n.Metadata.Control == 0 {
			r.Metadata.Control = old.Control
		}
		if old != nil && n.Metadata.Archetype == "" {
			r.Metadata.Archetype = old.Archetype
		}
	}
	if n.Product != nil {
		r.Product = n.Product
	}
	if n.Enabled != nil {
		r.Enabled = n.Enabled
	}
	if n.Status != nil {
		r.Status = n.Status
	}
	// Messages and the answer to a question can overtake each other, so what is about
	// something before the known state is left out.
	if m, old := n.Motion, r.Motion; m != nil {
		if old != nil {
			if m.Valid == nil {
				m.Valid = old.Valid
			}
			if old.Report != nil && (m.Report == nil || m.Report.Changed.Before(old.Report.Changed)) {
				m.Report = old.Report
			}
		}
		r.Motion = m
	}
	if n.Contact != nil && (r.Contact == nil || !n.Contact.Changed.Before(r.Contact.Changed)) {
		r.Contact = n.Contact
	}
	if n.Tamper != nil {
		r.Tamper = n.Tamper
	}
	if n.Temperature != nil {
		r.Temperature = n.Temperature
	}
	if n.Light != nil {
		r.Light = n.Light
	}
	if n.Power != nil {
		r.Power = n.Power
	}
	if n.On != nil {
		r.On = n.On
	}
	if n.Dimming != nil {
		r.Dimming = n.Dimming
	}
	if n.White != nil {
		if r.White != nil && n.White.Range == nil {
			n.White.Range = r.White.Range
		}
		r.White = n.White
	}
	if n.Color != nil {
		if r.Color == nil || n.Color.XY != nil {
			r.Color = n.Color
		}
	}
	if n.Effects != nil {
		if r.Effects != nil && n.Effects.Action == nil {
			n.Effects.Action = r.Effects.Action
		}
		r.Effects = n.Effects
	}
}

// What a point is about.
const (
	Motion      = "motion"
	Button      = "button"
	Turn        = "turn" // a knob: number 1 up, 2 down; on while it is turned
	Contact     = "contact"
	Tamper      = "tamper"
	Temperature = "temperature" // Value in 1/100 degrees
	Light       = "light"       // Value in lux
)

// Point is one thing that a device reports.
type Point struct {
	ID     string    `json:"id"`
	Kind   string    `json:"kind"`
	Number int       `json:"number,omitempty"`
	On     bool      `json:"on"`
	Value  int       `json:"value,omitempty"`
	Valid  bool      `json:"valid"` // false: switched off in the Hue app, out of reach, or no value yet
	Since  time.Time `json:"since,omitzero"`
}

// Measures reports whether the point has a number instead of ON and OFF.
func (p Point) Measures() bool { return p.Kind == Temperature || p.Kind == Light }

// Device is one device of the bridge that has points, or a motion area.
type Device struct {
	ID        string  `json:"id"`
	Name      string  `json:"name"`
	Room      string  `json:"room"`
	Product   string  `json:"product"`
	Battery   int     `json:"battery"` // percent, -1 if it has none or that is not known
	Low       bool    `json:"low"`
	Reachable bool    `json:"reachable"`
	Points    []Point `json:"points"`
}

// home is what the bridge has.
type home struct{ all map[string]*resource }

func newHome(list []*resource) *home {
	h := &home{map[string]*resource{}}
	for _, r := range list {
		h.all[r.ID] = r
	}
	return h
}

// take applies a change.
func (h *home) take(c change) {
	for _, r := range c.Data {
		switch old := h.all[r.ID]; {
		case c.Type == "delete":
			delete(h.all, r.ID)
		case old != nil:
			old.merge(r)
		case c.Type == "add" && used[r.Type]:
			h.all[r.ID] = r
		}
	}
}

// differs reports whether a sensor is on in one of the two and off in the other.
func (h *home) differs(o *home) bool {
	for id, r := range h.all {
		if n := o.all[id]; n != nil && (r.Type != "button" && r.Type != "relative_rotary") {
			a, b := r.points(), n.points()
			if len(a) > 0 && len(b) > 0 && a[0].On != b[0].On {
				return true
			}
		}
	}
	return false
}

// devices puts it all together, sorted by room and name.
func (h *home) devices() []Device {
	room := map[string]string{} // by device
	for _, r := range h.all {
		if r.Type == "room" {
			for _, c := range r.Children {
				room[c.RID] = r.name()
			}
		}
	}
	devs := map[string]*Device{}
	of := func(id string) *Device {
		if d := devs[id]; d != nil {
			return d
		}
		r := h.all[id]
		if r == nil {
			return nil
		}
		d := &Device{ID: id, Name: r.name(), Room: room[id], Battery: -1, Reachable: true}
		if r.Type == "motion_area_configuration" {
			d.Product = "motion area"
			if r.Group != nil && h.all[r.Group.RID] != nil {
				d.Room = h.all[r.Group.RID].name()
			}
		} else if r.Product != nil {
			d.Product = r.Product.Name
		}
		devs[id] = d
		return d
	}
	for _, r := range h.all {
		if r.Owner == nil {
			continue
		}
		d := of(r.Owner.RID)
		if d == nil {
			continue
		}
		switch r.Type {
		case "device_power":
			if p := r.Power; p != nil {
				if p.Level != nil {
					d.Battery = *p.Level
				}
				d.Low = p.State == "low" || p.State == "critical"
			}
		case "zigbee_connectivity":
			d.Reachable = d.Reachable && r.reachable()
		default:
			d.Points = append(d.Points, r.points()...)
		}
	}
	var list []Device
	for _, d := range devs {
		if len(d.Points) == 0 {
			continue
		}
		slices.SortFunc(d.Points, func(a, b Point) int {
			return cmpOr(strings.Compare(a.Kind, b.Kind), a.Number-b.Number, strings.Compare(a.ID, b.ID))
		})
		list = append(list, *d)
	}
	slices.SortFunc(list, func(a, b Device) int {
		return cmpOr(strings.Compare(a.Room, b.Room), strings.Compare(a.Name, b.Name), strings.Compare(a.ID, b.ID))
	})
	return list
}

func cmpOr(all ...int) int {
	for _, n := range all {
		if n != 0 {
			return n
		}
	}
	return 0
}

func (r *resource) name() string {
	if r.Metadata != nil && r.Metadata.Name != "" {
		return r.Metadata.Name
	}
	return r.Name
}

func yes(b *bool) bool { return b == nil || *b }

// points returns what the resource reports. Buttons and knobs are never on here: they
// tell what is done to them, not how they are.
func (r *resource) points() []Point {
	p := Point{ID: r.ID, Valid: yes(r.Enabled)}
	switch r.Type {
	case "motion", "camera_motion", "convenience_area_motion", "security_area_motion":
		p.Kind = Motion
		m := r.Motion
		if m == nil {
			p.Valid = false
			break
		}
		p.On = m.Motion
		if m.Report != nil {
			p.On, p.Since = m.Report.Motion, m.Report.Changed
		}
		p.Valid = p.Valid && yes(m.Valid)
	case "button", "bell_button":
		p.Kind, p.Valid = Button, true
		if r.Metadata != nil {
			p.Number = r.Metadata.Control
		}
	case "relative_rotary":
		p.Kind, p.Valid = Turn, true
		up, down := p, p
		up.ID, up.Number, down.ID, down.Number = r.ID+"/up", 1, r.ID+"/down", 2
		return []Point{up, down}
	case "contact":
		p.Kind = Contact
		if r.Contact == nil {
			p.Valid = false
			break
		}
		p.On, p.Since = r.Contact.State == "no_contact", r.Contact.Changed
	case "tamper":
		p.Kind, p.Valid = Tamper, true
		for _, t := range r.Tamper {
			p.On = p.On || t.State == "tampered"
			if t.Changed.After(p.Since) {
				p.Since = t.Changed
			}
		}
	case "temperature":
		p.Kind = Temperature
		v := r.Temperature
		if v == nil || !yes(v.Valid) {
			p.Valid = false
			break
		}
		c := v.Temperature
		if v.Report != nil {
			c, p.Since = v.Report.Temperature, v.Report.Changed
		}
		p.Value = int(math.Round(c * 100))
	case "light_level":
		p.Kind = Light
		v := r.Light
		if v == nil || !yes(v.Valid) {
			p.Valid = false
			break
		}
		n := v.Level
		if v.Report != nil {
			n, p.Since = v.Report.Level, v.Report.Changed
		}
		p.Value = lux(n)
	default:
		return nil
	}
	return []Point{p}
}

// lux translates the bridge's light level, 10000 x log10(lux) + 1.
func lux(level int) int {
	if level <= 0 {
		return 0
	}
	return int(math.Round(math.Pow(10, float64(level-1)/10000)))
}
