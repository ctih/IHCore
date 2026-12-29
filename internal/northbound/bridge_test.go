package northbound

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"ihc-fw/internal/driver"
	"ihc-fw/internal/engine"
	"ihc-fw/internal/ha"
	"ihc-fw/internal/project"
)

type fakePub struct {
	pubs map[string]string
	all  []string // every topic and payload, in order
	subs []string
}

func newFakePub() *fakePub { return &fakePub{pubs: map[string]string{}} }

func (f *fakePub) Publish(topic string, payload []byte, _ bool) error {
	f.pubs[topic] = string(payload)
	f.all = append(f.all, topic+" "+string(payload))
	return nil
}
func (f *fakePub) Subscribe(filter string) error {
	f.subs = append(f.subs, filter)
	return nil
}

var everything = Options{Prefix: "homeassistant", Device: "IHC Controller", Version: "1.0", Select: Selection{All: true}}

func TestBridgeDiscoveryStateAndCommand(t *testing.T) {
	p := &project.Project{Resources: []project.Resource{
		{ID: 4, Kind: "dataline_output", Name: "Relay", Room: "Kitchen", Addr: 9},
		{ID: 1, Kind: "dataline_input", Name: "Button", Room: "Kitchen", Addr: 5},
		{ID: 2, Kind: "resource_output", Name: "FB var"}, // not physical → not exposed
	}}
	eng := engine.BuildFromProject(p)
	pub := newFakePub()
	b := New(eng, p.Resources, pub, func(fn func()) { fn() }, everything)

	if b.Count() != 2 {
		t.Fatalf("exposed %d entities, want 2 (physical in+out only)", b.Count())
	}
	if err := b.Start(); err != nil {
		t.Fatal(err)
	}

	// Subscribed to the command wildcard.
	if !slices.Contains(pub.subs, ha.CommandWildcard) {
		t.Fatalf("subs = %v, want [%s]", pub.subs, ha.CommandWildcard)
	}
	// Discovery published for both, with friendly name.
	if _, ok := pub.pubs["homeassistant/switch/ihc_4/config"]; !ok {
		t.Fatal("no switch discovery for output 4")
	}
	if _, ok := pub.pubs["homeassistant/binary_sensor/ihc_1/config"]; !ok {
		t.Fatal("no binary_sensor discovery for input 1")
	}
	// Initial state retained OFF.
	if pub.pubs[ha.StateTopic(4)] != "OFF" {
		t.Fatalf("initial state = %q, want OFF", pub.pubs[ha.StateTopic(4)])
	}

	// HA command ON → engine output on → state republished ON.
	b.HandleCommand(ha.CommandTopic(4), []byte("ON"))
	if eng.Get(4).Value() != engine.On {
		t.Fatal("command did not turn the engine output on")
	}
	if pub.pubs[ha.StateTopic(4)] != "ON" {
		t.Fatalf("state after command = %q, want ON", pub.pubs[ha.StateTopic(4)])
	}

	// OFF again.
	b.HandleCommand(ha.CommandTopic(4), []byte("OFF"))
	if eng.Get(4).Value() != engine.Off || pub.pubs[ha.StateTopic(4)] != "OFF" {
		t.Fatal("command OFF did not take effect")
	}
}

func TestBridgeExclude(t *testing.T) {
	p := &project.Project{Resources: []project.Resource{
		{ID: 4, Kind: "dataline_output", Name: "Relay", Room: "Kitchen", Addr: 9},
		{ID: 1, Kind: "dataline_input", Name: "Button", Room: "Kitchen", Addr: 5},
	}}
	eng := engine.BuildFromProject(p)
	pub := newFakePub()
	// Start with the input (id 1) excluded.
	b := New(eng, p.Resources, pub, func(fn func()) { fn() },
		Options{Prefix: "homeassistant", Select: Selection{All: true, Choice: map[int]bool{1: false}}})
	if b.Count() != 1 {
		t.Fatalf("Count = %d, want 1 (output only; input excluded)", b.Count())
	}
	if err := b.Start(); err != nil {
		t.Fatal(err)
	}
	// Excluded input gets an empty retained discovery (removal); output has config.
	if pub.pubs["homeassistant/binary_sensor/ihc_1/config"] != "" {
		t.Fatal("excluded input should have empty (removed) discovery")
	}
	if pub.pubs["homeassistant/switch/ihc_4/config"] == "" {
		t.Fatal("output discovery missing")
	}
	// A command for the excluded entity is ignored.
	b.HandleCommand(ha.CommandTopic(1), []byte("ON"))
	if eng.Get(1).Value() != engine.Off {
		t.Fatal("excluded entity accepted a command")
	}

	// Now flip: expose the input, exclude the output.
	b.SetSelection(Selection{All: true, Choice: map[int]bool{4: false}})
	if b.Count() != 1 {
		t.Fatalf("Count after flip = %d, want 1", b.Count())
	}
	if pub.pubs["homeassistant/binary_sensor/ihc_1/config"] == "" {
		t.Fatal("re-exposed input should have discovery republished")
	}
	if pub.pubs["homeassistant/switch/ihc_4/config"] != "" {
		t.Fatal("excluded output discovery should be cleared")
	}
}

func TestParseCommandID(t *testing.T) {
	if id, ok := ha.ParseCommandID("ihc/42/set"); !ok || id != 42 {
		t.Fatalf("parse ihc/42/set = %d,%v", id, ok)
	}
	for _, bad := range []string{"ihc/42/state", "x/42/set", "ihc/abc/set", "ihc/42"} {
		if _, ok := ha.ParseCommandID(bad); ok {
			t.Errorf("%q should not parse", bad)
		}
	}
}

func TestBridgeTypes(t *testing.T) {
	p := &project.Project{Resources: []project.Resource{
		{ID: 1, Kind: "dataline_output", Room: "Hall", Addr: 1, In: project.Product{ID: 0x2202, Icon: 0x86}},
		{ID: 2, Kind: "airlink_dimming", Room: "Hall", Serial: 1, Channel: 1},
		{ID: 3, Kind: "resource_temperature", Room: "Hall", Addr: 3, Measure: driver.Temperature, Init: 2150},
		{ID: 4, Kind: "resource_light", Room: "Hall", Addr: 3, Measure: driver.Illuminance, Init: 300},
		{ID: 5, Kind: "dataline_input", Room: "Hall", Addr: 3, In: project.Product{ID: 0x2136, Icon: 0x83}},
		{ID: 6, Kind: "dataline_input", Room: "Hall", Addr: 6, Init: 1, In: project.Product{ID: 0x2109, Icon: 0x83}},
	}}
	eng := engine.BuildFromProject(p)
	pub := newFakePub()
	b := New(eng, p.Resources, pub, func(fn func()) { fn() }, everything)
	if err := b.Start(); err != nil {
		t.Fatal(err)
	}
	for topic, want := range map[string]string{ // "" = cleared
		"homeassistant/switch/ihc_1/config": "", "homeassistant/binary_sensor/ihc_5/config": "",
		ha.StateTopic(1): "OFF", ha.StateTopic(2): `{"state":"OFF"}`, ha.StateTopic(3): "21.5", ha.StateTopic(4): "300",
		ha.StateTopic(6): "ON", ha.StatusTopic: "online",
	} {
		if got, ok := pub.pubs[topic]; !ok || got != want {
			t.Errorf("%s: %q, want %q", topic, got, want)
		}
	}
	for _, topic := range []string{"light/ihc_1", "light/ihc_2", "sensor/ihc_3", "sensor/ihc_4", "binary_sensor/ihc_6",
		"binary_sensor/" + ha.ControllerID} {
		if pub.pubs["homeassistant/"+topic+"/config"] == "" {
			t.Errorf("%s is not announced", topic)
		}
	}
	if _, ok := pub.pubs[ha.StateTopic(5)]; ok {
		t.Error("the line of a sensor is announced")
	}
	b.HandleCommand(ha.CommandTopic(1), []byte("ON"))
	b.HandleCommand(ha.CommandTopic(2), []byte(`{"state":"ON","brightness":40}`))
	b.HandleCommand(ha.CommandTopic(3), []byte("ON")) // only reports
	b.HandleCommand(ha.CommandTopic(6), []byte("OFF"))
	for id, want := range map[int]engine.Value{1: engine.On, 2: 40, 3: 2150, 6: engine.On} {
		if got := eng.Get(id).Value(); got != want {
			t.Errorf("%d: %d, want %d", id, got, want)
		}
	}

	b.Stop()
	if pub.pubs[ha.StatusTopic] != "offline" {
		t.Error("no goodbye")
	}
	eng.Request(1, engine.Off)
	if pub.pubs[ha.StateTopic(1)] != "ON" {
		t.Error("still publishes after Stop")
	}
}

// Lamps, outlets and fans are there without being asked for; the rest is up to the user.
func TestSelection(t *testing.T) {
	es := Entities([]project.Resource{
		{ID: 1, Kind: "dataline_output", Addr: 1, In: project.Product{ID: 0x2202}},
		{ID: 2, Kind: "dataline_output", Addr: 2, In: project.Product{ID: 0x2201}},
		{ID: 3, Kind: "dataline_output", Addr: 3, In: project.Product{ID: 0x220c}},
		{ID: 4, Kind: "dataline_output", Addr: 4, Name: "Siren"},
		{ID: 5, Kind: "dataline_input", Addr: 5},
		{ID: 6, Kind: "resource_output", Block: 9, Part: project.Outputs},
	}, nil)
	for name, c := range map[string]struct {
		s    Selection
		want []int
	}{
		"usual":   {Selection{}, []int{1, 2, 3}},
		"choices": {Selection{Choice: map[int]bool{1: false, 5: true, 6: true}}, []int{2, 3, 5, 6}},
		"all":     {Selection{All: true, Choice: map[int]bool{4: false}}, []int{1, 2, 3, 5}},
	} {
		var got []int
		for _, e := range es {
			if c.s.Has(e) {
				got = append(got, e.ID)
			}
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
	if f := es[2]; f.Component != ha.Switch || f.Icon != "mdi:fan" || f.Class != "" {
		t.Errorf("fan: %+v", f)
	}
}

// An entity that was on another device is taken away before it is announced, once.
func TestMovesToRoom(t *testing.T) {
	rs := []project.Resource{
		{ID: 1, Kind: "dataline_output", Room: "Hall", Name: "A", Addr: 1, In: project.Product{ID: 0x2202}},
		{ID: 2, Kind: "dataline_output", Room: "hall ", Name: "B", Addr: 2, In: project.Product{ID: 0x2202}},
		{ID: 3, Kind: "dataline_input", Room: "Hall", Name: "C", Addr: 3},
	}
	eng := engine.BuildFromProject(&project.Project{Resources: rs})
	pub := newFakePub()
	var saved []map[int]string
	hall := "ihc_v3_room_hall"
	b := New(eng, rs, pub, func(fn func()) { fn() }, Options{Prefix: "h", Known: map[int]string{1: hall, 2: "ihc_v3_0x2"},
		Save: func(m map[int]string) { saved = append(saved, m) }})
	configs := func(id string) (got []bool) { // false = taken away
		for _, s := range pub.all {
			if rest, ok := strings.CutPrefix(s, "h/light/ihc_"+id+"/config "); ok {
				got = append(got, rest != "")
				if rest != "" && !strings.Contains(rest, `"ids":["`+hall+`"]`) {
					t.Errorf("%s: %s", id, rest)
				}
			}
		}
		pub.all = nil
		return got
	}
	if err := b.Start(); err != nil {
		t.Fatal(err)
	}
	all := pub.all
	if got := configs("1"); !slices.Equal(got, []bool{true}) {
		t.Errorf("known: %v", got)
	}
	pub.all = all
	if got := configs("2"); !slices.Equal(got, []bool{false, true}) {
		t.Errorf("moved: %v", got)
	}
	if len(saved) != 1 || !maps.Equal(saved[0], map[int]string{1: hall, 2: hall, 3: hall}) {
		t.Fatalf("saved %v", saved)
	}
	if err := b.Resync(); err != nil {
		t.Fatal(err)
	}
	if got := configs("2"); !slices.Equal(got, []bool{true}) || len(saved) != 1 {
		t.Errorf("again: %v, saved %d times", got, len(saved))
	}
}

// Inputs and flags of function blocks can be switched, outputs only report. Home Assistant
// gets none that was not chosen.
func TestBlocks(t *testing.T) {
	v := func(id int, kind, part, name string) project.Resource {
		return project.Resource{ID: id, Kind: kind, Part: part, Block: 9, Product: "Light", Room: "Hall", Name: name}
	}
	rs := []project.Resource{v(1, "resource_input", project.Inputs, "Motion"), v(2, "resource_flag", project.Internal, "Holiday"),
		v(3, "resource_output", project.Outputs, "Udgang"), v(4, "resource_timer", project.Settings, "Time"), v(5, "resource_input", project.Inputs, "Indgang"),
		{ID: 6, Kind: "dataline_output", Room: "Hall", Name: "Light Motion", Addr: 1}}
	eng := engine.BuildFromProject(&project.Project{Resources: rs})
	pub := newFakePub()
	var saved map[int]string
	opt := Options{Prefix: "h", Select: Selection{All: true, Choice: map[int]bool{1: true, 2: true, 3: true}}, Known: map[int]string{5: "x"},
		Save: func(m map[int]string) { saved = m }}
	b := New(eng, rs, pub, func(fn func()) { fn() }, opt)
	if err := b.Start(); err != nil {
		t.Fatal(err)
	}
	config := func(what string) string { return pub.pubs["h/"+what+"/config"] }
	for what, name := range map[string]string{"switch/ihc_1": "Light Motion 2", "switch/ihc_2": "Light Holiday", "binary_sensor/ihc_3": "Light Udgang", "light/ihc_6": "Light Motion"} {
		if !strings.Contains(config(what), `"name":"`+name+`"`) {
			t.Errorf("%s: %q", what, config(what))
		}
	}
	if c, ok := pub.pubs["h/switch/ihc_5/config"]; !ok || c != "" || saved[5] != "" || saved[1] == "" {
		t.Errorf("not taken away: %v %v", ok, saved)
	}
	if !slices.Contains(pub.subs, ha.HomeStatusTopic) {
		t.Error("does not listen to Home Assistant's state")
	}
	value := func(what string, want ...engine.Value) {
		t.Helper()
		for i, w := range want {
			if got := eng.Get(i + 1).Value(); got != w {
				t.Errorf("%s: %d is %d, want %d", what, i+1, got, w)
			}
		}
	}
	on := func(ids ...int) {
		for _, id := range ids {
			b.HandleCommand(ha.CommandTopic(id), []byte("ON"))
		}
	}
	on(1, 2, 3, 5)
	value("switched on", 1, 1, 0, 0, 0)
	b.HandleCommand(ha.HomeStatusTopic, []byte("online"))
	value("Home Assistant started", 1, 1)
	b.HandleCommand(ha.HomeStatusTopic, []byte("offline"))
	value("Home Assistant stopped", 0, 1)
	eng.Request(1, engine.On) // not by Home Assistant
	b.HandleCommand(ha.HomeStatusTopic, []byte("offline"))
	value("on by itself", 1, 1)

	b.SetDriven(map[int]bool{1: true})
	if config("switch/ihc_1") != "" || config("binary_sensor/ihc_1") == "" {
		t.Error("still a switch")
	}
	b.HandleCommand(ha.CommandTopic(1), []byte("OFF"))
	value("driven", 1)
	b.SetDriven(nil)
	if config("switch/ihc_1") == "" || config("binary_sensor/ihc_1") != "" {
		t.Error("still a sensor")
	}

	on(1)
	b.SetSelection(Selection{All: true, Choice: map[int]bool{5: true}})
	value("not chosen any more", 0, 1)
	if config("switch/ihc_1") != "" || config("switch/ihc_5") == "" || saved[5] == "" {
		t.Errorf("selection: %v", saved)
	}
	on(5)
	b.Stop()
	value("stopped", 0, 1, 0, 0, 0)
}
