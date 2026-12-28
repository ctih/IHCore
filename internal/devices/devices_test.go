package devices

import (
	"testing"

	"ihc-fw/internal/driver"
	"ihc-fw/internal/project"
)

func TestOf(t *testing.T) {
	in := func(id, icon int, name string) project.Product {
		return project.Product{ID: id, Icon: icon, Name: name}
	}
	wired := func(kind, name, position string, p project.Product) project.Resource {
		return project.Resource{ID: 1, Kind: kind, Name: name, Product: position, Addr: 7, In: p}
	}
	radio := func(kind string, p project.Product) project.Resource {
		return project.Resource{ID: 1, Kind: kind, Serial: 0x640100000001, Channel: 1, In: p}
	}
	out, inp := "dataline_output", "dataline_input"
	for name, c := range map[string]struct {
		r    project.Resource
		want Device
	}{
		"lamp":                    {wired(out, "Udgang", "Loft", in(0x2202, 0x86, "Lampeudtag")), Device{Type: Light}},
		"outlet":                  {wired(out, "Udgang", "Lampe i vindue", in(0x2201, 0x88, "Stikkontakt")), Device{Type: Outlet}},
		"fan":                     {wired(out, "Udgang", "Bad", in(0x220c, 0x84, "Ventilator")), Device{Type: Switch, Class: Fan}},
		"fan with a light's name": {wired(out, "Udgang", "Badlys", in(0x220c, 0x84, "Ventilator")), Device{Type: Switch, Class: Fan}},
		"relay for a hood":        {wired(out, "Udgang", "Emh\u00e6tte", in(0x2703, 0x84, "Rel\u00e6")), Device{Type: Switch, Class: Fan}},
		"lamp in a fan's panel":   {wired(out, "Ventilator", "Panel", in(0x107, 0x85, "Panel")), Device{Type: Switch}},
		"pump":                    {wired(out, "Pumpe", "Pumpe", in(0x2703, 0x84, "Pumpe")), Device{Type: Switch}},
		"relay for a lamp":        {wired(out, "Udgang", "Udelys, nord", in(0x2703, 0x84, "Relæ")), Device{Type: Light}},
		"output called a spot":    {wired(out, "Spots", "", in(0x2703, 0x84, "Relæ")), Device{Type: Light}},
		"sounder":                 {wired(out, "Udgang", "Gavl", in(0x2204, 0x84, "Lydgiver ekstern")), Device{Type: Switch}},
		"lamp in a panel":         {wired(out, "Lampe", "Alarm Panel", in(0x107, 0x85, "Alarm Panel")), Device{Type: Switch}},
		"wired dimmer":            {wired(out, "Udgang for 230V", "Stue", in(0x21000007, 0x86, "Dimmer")), Device{Type: Light}},
		"wired dimmer's button":   {wired(out, "Touch", "Stue", in(0x21000007, 0x86, "Dimmer")), Device{Type: Switch}},
		"unknown product":         {wired(out, "Udgang", "", project.Product{}), Device{Type: Switch}},
		"wireless lamp relay":     {radio("airlink_relay", in(0x4202, 0, "")), Device{Type: Light}},
		"wireless combi relay":    {radio("airlink_relay", in(0x4404, 0, "")), Device{Type: Light}},
		"wireless plug":           {radio("airlink_relay", in(0x4201, 0, "")), Device{Type: Outlet}},
		"wireless relay":          {radio("airlink_relay", in(0x4203, 0, "")), Device{Type: Switch}},
		"wireless dimmer":         {radio("airlink_dimming", in(0x4304, 0x86, "")), Device{Type: Light, Dimmable: true}},
		"wireless button":         {radio("airlink_input", in(0x4102, 0x85, "")), Device{Type: Contact}},

		"button by a door": {wired(inp, "Tryk (øverst venstre)", "Ved dør", in(0x2103, 0x85, "FUGA Tryk 6 tast")), Device{Type: Contact}},
		"door":             {wired(inp, "Indgang", "Terrassedør", in(0x2109, 0x83, "Magnetkontaktsæt")), Device{Type: Contact, Class: Door, Inverted: true}},
		"window":           {wired(inp, "Indgang", "Vindue mod syd", in(0x2109, 0x83, "Magnetkontaktsæt")), Device{Type: Contact, Class: Window, Inverted: true}},
		"some contact":     {wired(inp, "Indgang", "Skab", in(0x2109, 0x83, "Magnetkontaktsæt")), Device{Type: Contact, Class: Opening, Inverted: true}},
		"door and window":  {wired(inp, "Indgang", "Dør og vindue", in(0x2109, 0x83, "Magnetkontaktsæt")), Device{Type: Contact, Class: Opening, Inverted: true}},
		"smoke":            {wired(inp, "Indgang", "", in(0x210a, 0x83, "")), Device{Type: Contact, Class: Smoke}},
		"water":            {wired(inp, "Indgang", "", in(0x210c, 0x83, "Vandsensor")), Device{Type: Contact, Class: Moisture}},
		"motion":           {wired(inp, "Tilstedeværelses indikering", "", in(0x210e, 0x83, "PIR")), Device{Type: Contact, Class: Motion}},
		"motion, dark":     {wired(inp, "Skumringsindikering", "", in(0x210e, 0x83, "PIR")), Device{Type: Contact}},
		"motion alarm":     {wired(inp, "Alarm detektion", "", in(0x210f, 0x83, "PIR alarm")), Device{Type: Contact, Class: Motion}},
		"dusk":             {wired(inp, "Skumring", "", in(0x2110, 0x83, "Skumringsrelæ")), Device{Type: Contact}},
		"unknown smoke":    {wired(inp, "Indgang", "Røgalarm", in(0x2fff, 0x83, "Sensor")), Device{Type: Contact, Class: Smoke}},
	} {
		if d, ok := Of(c.r); !ok || d != c.want {
			t.Errorf("%s: %+v %v, want %+v", name, d, ok, c.want)
		}
	}
	for name, r := range map[string]project.Resource{
		"variable":         {ID: 1, Kind: "resource_output"},
		"no address":       {ID: 1, Kind: out},
		"line of a sensor": wired(inp, "Dataline", "", in(0x2124, 0x83, "")),
		"temperature":      {ID: 1, Kind: "resource_temperature"},
	} {
		if d, ok := Of(r); ok {
			t.Errorf("%s: %+v", name, d)
		}
	}
	for m, want := range map[driver.Measure]Device{
		driver.Temperature: {Type: Sensor, Class: Temperature}, driver.DewPoint: {Type: Sensor, Class: Temperature},
		driver.Humidity: {Type: Sensor, Class: Humidity}, driver.Illuminance: {Type: Sensor, Class: Illuminance},
		driver.SensorFault: {Type: Contact, Class: Problem},
	} {
		if d, ok := Of(project.Resource{ID: 1, Kind: "resource_x", Measure: m, Addr: 3}); !ok || d != want || d.Controllable() {
			t.Errorf("measure %d: %+v", m, d)
		}
	}
}

func TestUsual(t *testing.T) {
	for d, want := range map[Device]bool{
		{Type: Light}: true, {Type: Light, Dimmable: true}: true, {Type: Outlet}: true, {Type: Switch, Class: Fan}: true,
		{Type: Switch}: false, {Type: Contact}: false, {Type: Contact, Class: Motion}: false, {Type: Sensor, Class: Temperature}: false,
	} {
		if d.Usual() != want {
			t.Errorf("%+v: %v", d, !want)
		}
	}
}

func TestInRoom(t *testing.T) {
	var rs []project.Resource
	var want []string
	for _, c := range [][4]string{
		{"G\u00e6stev\u00e6relse", "Gastevarelse fan", "Udgang", "fan"}, // the room, written in another way
		{"G\u00e6stev\u00e6relse", "G\u00e6stev\u00e6relse", "Tryk (Midt)", "Tryk (Midt)"},
		{"G\u00e6stev\u00e6relse", "gastevarelse", "Tryk (Midt)", "Tryk (Midt) 2"},
		{"Bryggers", "", "Tryk (Midt)", "Tryk (Midt)"}, // the same in another room
		{"1st floor Bath", "Bath mirror", "Output", "mirror"},
		{"1st floor Bath", "Bath", "Output", "Output"}, // nothing better is known
		{"", "Doorbell", "Input", "Doorbell"},
		{"Attic", "", "", ""},
	} {
		rs = append(rs, project.Resource{ID: len(rs), Room: c[0], Product: c[1], Name: c[2]})
		want = append(want, c[3])
	}
	for id, n := range InRoom(rs) {
		if n != want[id] {
			t.Errorf("%d: %q, want %q", id, n, want[id])
		}
	}
}
