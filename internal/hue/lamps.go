package hue

import (
	"math"
	"slices"
	"strconv"
	"strings"
)

// What a lamp is.
const (
	Bulb = "lamp"
	Plug = "plug"
	Room = "room"
	Zone = "zone"
	Home = "home" // everything on the bridge
)

// Lamp is a lamp or a plug, or all lamps of a room, a zone or the house together.
type Lamp struct {
	ID        string   `json:"id"`
	Kind      string   `json:"kind"`
	Name      string   `json:"name"`
	Room      string   `json:"room"`
	Product   string   `json:"product,omitempty"`
	Reachable bool     `json:"reachable"`
	On        bool     `json:"on"`
	Dims      bool     `json:"dims"`
	Level     int      `json:"level"` // 1 to 100, also while it is off; of several lamps the average
	White     []int    `json:"white,omitempty"`
	Mirek     int      `json:"mirek,omitempty"` // 0: it shows a colour, or it has no white tones
	Colors    bool     `json:"colors"`
	Color     string   `json:"color,omitempty"`
	Effects   []string `json:"effects,omitempty"`
	Effect    string   `json:"effect,omitempty"`
	Scenes    []Scene  `json:"scenes,omitempty"`

	of    string // the bridge's name for its type
	exact float64
}

// Scene is one that the bridge knows for a room or a zone.
type Scene struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Smart bool   `json:"smart,omitempty"` // it follows the time of day
}

const noEffect = "no_effect"

// lamps lists the lamps by room and name, and then the rooms, zones and the house.
func (h *home) lamps() []Lamp {
	room := map[string]string{}    // by device
	reach := map[string]bool{}     // by device; not there: it can be reached
	members := map[string][]*ref{} // of a room or zone
	scenes := map[string][]Scene{} // of a room or zone
	for _, r := range h.all {
		switch r.Type {
		case "room", "zone":
			for i := range r.Children {
				members[r.ID] = append(members[r.ID], &r.Children[i])
				if r.Type == "room" {
					room[r.Children[i].RID] = r.name()
				}
			}
		case "scene", "smart_scene":
			if r.Group != nil {
				scenes[r.Group.RID] = append(scenes[r.Group.RID], Scene{ID: r.ID, Name: r.name(), Smart: r.Type == "smart_scene"})
			}
		case "zigbee_connectivity":
			if r.Owner != nil && !r.reachable() {
				reach[r.Owner.RID] = false
			}
		}
	}
	near := func(dev string) bool { ok, known := reach[dev]; return ok || !known }

	var single, groups []Lamp
	in := map[string][]int{} // by light and by device, indexes of single
	for _, r := range h.all {
		if r.Type != "light" || r.Owner == nil || r.On == nil {
			continue
		}
		d := h.all[r.Owner.RID]
		if d == nil {
			continue
		}
		l := Lamp{ID: r.ID, Kind: Bulb, Name: r.name(), Room: room[d.ID], Reachable: near(d.ID), of: r.Type}
		if l.Name == "" {
			l.Name = d.name()
		}
		if d.Product != nil {
			l.Product = d.Product.Name
			if d.Product.Archetype == "plug" {
				l.Kind = Plug
			}
		}
		if r.Metadata != nil && r.Metadata.Archetype == "plug" {
			l.Kind = Plug
		}
		l.shows(r)
		if w := r.White; w != nil {
			l.White = []int{153, 500}
			if w.Range != nil && w.Range.Min > 0 && w.Range.Max > w.Range.Min {
				l.White = []int{w.Range.Min, w.Range.Max}
			}
		}
		l.Colors = r.Color != nil
		if e := r.Effects; e != nil && e.Action != nil {
			for _, v := range e.Action.Values {
				if v != noEffect {
					l.Effects = append(l.Effects, v)
				}
			}
			if e.Status != nil && e.Status.Effect != noEffect {
				l.Effect = e.Status.Effect
			}
		}
		single = append(single, l)
	}
	slices.SortFunc(single, func(a, b Lamp) int {
		return cmpOr(strings.Compare(a.Room, b.Room), strings.Compare(a.Name, b.Name), strings.Compare(a.ID, b.ID))
	})
	for i, l := range single {
		in[l.ID] = append(in[l.ID], i)
		dev := h.all[l.ID].Owner.RID
		in[dev] = append(in[dev], i)
	}
	for _, r := range h.all {
		if r.Type != "grouped_light" || r.Owner == nil || r.On == nil {
			continue
		}
		o := h.all[r.Owner.RID]
		if o == nil {
			continue
		}
		l := Lamp{ID: r.ID, Name: o.name(), Scenes: scenes[o.ID], of: r.Type}
		var has []int
		switch o.Type {
		case "room":
			l.Kind = Room
		case "zone":
			l.Kind = Zone
		case "bridge_home":
			l.Kind, l.Name = Home, ""
			for i := range single {
				has = append(has, i)
			}
		default:
			continue
		}
		for _, m := range members[o.ID] {
			has = append(has, in[m.RID]...)
		}
		if len(has) == 0 {
			continue
		}
		l.shows(r)
		l.Dims, l.Mirek, l.Color = false, 0, ""
		for _, i := range has {
			m := single[i]
			l.Reachable = l.Reachable || m.Reachable
			l.Dims, l.Colors = l.Dims || m.Dims, l.Colors || m.Colors
			if m.White != nil {
				if l.White == nil {
					l.White = slices.Clone(m.White)
				}
				l.White[0], l.White[1] = min(l.White[0], m.White[0]), max(l.White[1], m.White[1])
			}
		}
		slices.SortFunc(l.Scenes, func(a, b Scene) int {
			return cmpOr(strings.Compare(a.Name, b.Name), strings.Compare(a.ID, b.ID))
		})
		groups = append(groups, l)
	}
	order := map[string]int{Room: 1, Zone: 2, Home: 3}
	slices.SortFunc(groups, func(a, b Lamp) int {
		return cmpOr(order[a.Kind]-order[b.Kind], strings.Compare(a.Name, b.Name), strings.Compare(a.ID, b.ID))
	})
	return append(single, groups...)
}

// shows takes over how the lamp is now.
func (l *Lamp) shows(r *resource) {
	l.On, l.exact = r.On.On, 100
	if r.Dimming != nil {
		l.Dims, l.exact = true, r.Dimming.Brightness
	}
	l.Level = whole(l.exact)
	if w := r.White; w != nil && w.Mirek != nil && yes(w.Valid) {
		l.Mirek = *w.Mirek
	} else if c := r.Color; c != nil && c.XY != nil {
		l.Color = hexOf(c.XY.X, c.XY.Y)
	}
}

// whole rounds a brightness. The bridge has 0 for the lowest level of a lamp that is on.
func whole(b float64) int { return min(max(int(math.Round(b)), 1), 100) }

// reachable reports what the connection of a device says.
func (r *resource) reachable() bool {
	switch strings.Trim(string(r.Status), `"`) {
	case "disconnected", "connectivity_issue",
		"pending_discovery": // taken over from another bridge, and not heard since
		return false
	}
	return true // "unidirectional_incoming" is normal for devices without a battery
}

// ---- colours: the bridge has them as x and y of CIE 1931, a page as #rrggbb

// ValidColor reports whether s is a colour as a page has it.
func ValidColor(s string) bool {
	_, err := strconv.ParseUint(strings.TrimPrefix(s, "#"), 16, 32)
	return len(s) == 7 && s[0] == '#' && err == nil
}

func xyOf(s string) (x, y float64) {
	n, _ := strconv.ParseUint(strings.TrimPrefix(s, "#"), 16, 32)
	lin := func(v uint64) float64 {
		c := float64(v&255) / 255
		if c <= 0.04045 {
			return c / 12.92
		}
		return math.Pow((c+0.055)/1.055, 2.4)
	}
	r, g, b := lin(n>>16), lin(n>>8), lin(n)
	X := 0.4124*r + 0.3576*g + 0.1805*b
	Y := 0.2126*r + 0.7152*g + 0.0722*b
	Z := 0.0193*r + 0.1192*g + 0.9505*b
	if sum := X + Y + Z; sum > 0 {
		return math.Round(X/sum*1e4) / 1e4, math.Round(Y/sum*1e4) / 1e4
	}
	return 0.3127, 0.329 // black has no colour: white
}

func hexOf(x, y float64) string {
	if y <= 0 {
		return ""
	}
	X, Z := x/y, (1-x-y)/y
	c := []float64{3.2406*X - 1.5372 - 0.4986*Z, -0.9689*X + 1.8758 + 0.0415*Z, 0.0557*X - 0.204 + 1.057*Z}
	top := max(c[0], c[1], c[2])
	if top <= 0 {
		return ""
	}
	n := 0
	for _, v := range c {
		v = max(v/top, 0)
		if v <= 0.0031308 {
			v *= 12.92
		} else {
			v = 1.055*math.Pow(v, 1/2.4) - 0.055
		}
		n = n<<8 | int(math.Round(v*255))
	}
	return "#" + strconv.FormatInt(int64(n)|1<<24, 16)[1:]
}
