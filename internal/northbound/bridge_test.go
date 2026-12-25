package northbound

import (
	"testing"

	"ihc-fw/internal/driver"
	"ihc-fw/internal/engine"
	"ihc-fw/internal/ha"
	"ihc-fw/internal/project"
)

type fakePub struct {
	pubs map[string]string
	subs []string
}

func newFakePub() *fakePub { return &fakePub{pubs: map[string]string{}} }

func (f *fakePub) Publish(topic string, payload []byte, _ bool) error {
	f.pubs[topic] = string(payload)
	return nil
}
func (f *fakePub) Subscribe(filter string) error {
	f.subs = append(f.subs, filter)
	return nil
}

func TestBridgeDiscoveryStateAndCommand(t *testing.T) {
	p := &project.Project{Resources: []project.Resource{
		{ID: 4, Kind: "dataline_output", Name: "Relay", Room: "Kitchen", Addr: 9},
		{ID: 1, Kind: "dataline_input", Name: "Button", Room: "Kitchen", Addr: 5},
		{ID: 2, Kind: "resource_output", Name: "FB var"}, // not physical → not exposed
	}}
	eng := engine.BuildFromProject(p)
	pub := newFakePub()
	b := New(eng, p, pub, func(fn func()) { fn() }, "homeassistant", "IHC Controller", "1.0", nil)

	if b.Count() != 2 {
		t.Fatalf("exposed %d entities, want 2 (physical in+out only)", b.Count())
	}
	if err := b.Start(); err != nil {
		t.Fatal(err)
	}

	// Subscribed to the command wildcard.
	if len(pub.subs) != 1 || pub.subs[0] != ha.CommandWildcard {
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
	b := New(eng, p, pub, func(fn func()) { fn() }, "homeassistant", "IHC Controller", "1.0", map[int]bool{1: true})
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
	b.SetExcluded(map[int]bool{4: true})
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
	b := New(eng, p, pub, func(fn func()) { fn() }, "homeassistant", "IHC", "1.0", nil)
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
