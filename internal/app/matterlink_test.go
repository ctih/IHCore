package app

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"ihc-fw/internal/config"
	"ihc-fw/internal/devices"
	"ihc-fw/internal/driver"
	"ihc-fw/internal/engine"
	"ihc-fw/internal/matter"
	"ihc-fw/internal/project"
)

func matterHouse() *project.Project {
	res := func(id int, kind, room, product, name string, typ, icon int) project.Resource {
		r := project.Resource{ID: id, Kind: kind, Room: room, Product: product, Name: name, Addr: id}
		r.In.ID, r.In.Icon = typ, icon
		return r
	}
	return &project.Project{Resources: []project.Resource{
		res(1, "dataline_output", "Kitchen", "Ceiling lamp", "Udgang", 0x2202, 0),
		res(2, "dataline_output", "Kitchen", "Outlet", "Output", 0x2201, 0),
		res(3, "dataline_output", "Bath", "Fan", "Relay", 0x2203, 0),
		res(4, "dataline_input", "Hall", "Door contact", "Input", 0x2109, 0),
		res(5, "dataline_input", "Hall", "Push button", "Top left", 0x2101, 0),
		res(6, "resource_integer", "Hall", "", "Counter", 0, 0),
	}}
}

func matterApp(t *testing.T, dir string, on bool) *App {
	mock := driver.NewMock()
	path := filepath.Join(dir, "ihc.conf")
	cfg := &config.Config{HolidayCountry: "DK", NetName: "IHCore", MatterEnabled: on}
	if c, err := config.Load(path); err == nil {
		cfg = c
		cfg.WebEnabled, cfg.NTPEnabled = false, false
	}
	a := Build(cfg, matterHouse(), dir, path, "0.6.0", mock, mock, nil, nil)
	a.matter.quiet = true
	a.Start()
	return a
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal(what)
		}
	}
}

func TestMatter(t *testing.T) {
	dir := t.TempDir()
	a := matterApp(t, dir, false)
	view := func() matterView { return a.matterView().(matterView) }
	offered := func() (ids []int) {
		for _, d := range view().Devices {
			if d.Offered {
				ids = append(ids, d.ID)
			}
		}
		return ids
	}
	time.Sleep(50 * time.Millisecond)
	if v := view(); v.Enabled || v.Running || len(v.Devices) != 5 || len(offered()) != 3 {
		t.Errorf("%+v", v)
	}
	if a.matterDo([]byte(`{"do":"open"}`)) == nil {
		t.Error("opened while it is off")
	}
	if _, err := os.Stat(filepath.Join(dir, matterFile)); err == nil {
		t.Error("keys were made while it is off")
	}
	do := func(s string) {
		t.Helper()
		if err := a.matterDo([]byte(s)); err != nil {
			t.Fatal(s, err)
		}
	}
	do(`{"do":"on"}`)
	waitFor(t, "not started", func() bool { return view().Running })
	if v := view(); v.Open || v.Digits != "" || v.QR != "" {
		t.Error("the code is shown before anybody asks")
	}
	do(`{"do":"open"}`)
	v := view()
	if !v.Open || v.Seconds < 800 || len(v.Digits) != 13 || !strings.HasPrefix(v.QR, "M0 0h7v1h-7z") {
		t.Errorf("%+v", v)
	}
	code := v.Digits
	do(`{"do":"offer","id":3,"on":true}`)
	do(`{"do":"offer","id":1,"on":false}`)
	n := a.matter.get()
	if got := offered(); len(got) != 3 || got[0] != 3 || n.Status().Devices != 3 {
		t.Error(got)
	}
	if a.matterDo([]byte(`{"do":"offer","id":6,"on":true}`)) == nil {
		t.Error("offered a counter")
	}
	info, err := os.Stat(filepath.Join(dir, matterFile))
	if err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Error(info, err)
	}

	// off: nothing is left of it
	gone := make(chan bool)
	runtime.AddCleanup(n, func(int) { close(gone) }, 0)
	n = nil
	do(`{"do":"off"}`)
	waitFor(t, "Matter is still in the memory", func() bool {
		runtime.GC()
		select {
		case <-gone:
			return true
		default:
			return false
		}
	})
	do(`{"do":"on"}`)
	waitFor(t, "not started again", func() bool { return view().Running })
	a.Stop()

	// after a restart everything is as before, the code too
	a = matterApp(t, dir, false)
	defer a.Stop()
	waitFor(t, "not started after a restart", func() bool { return view().Running })
	do(`{"do":"open"}`)
	if v := view(); v.Digits != code || len(offered()) != 3 {
		t.Errorf("%q %v", v.Digits, offered())
	}
}

// Only products that run on a battery get one in the apps, and only when it is known.
func TestMatterBattery(t *testing.T) {
	const button, combi = 0x640111223344, 0x640811223344
	p := matterHouse()
	wireless := func(id int, kind string, serial uint64) {
		p.Resources = append(p.Resources, project.Resource{ID: id, Kind: kind, Room: "Hall", Serial: serial, Channel: 1})
	}
	wireless(20, "airlink_input", button)
	wireless(21, "airlink_input", combi)
	wireless(22, "airlink_relay", combi)
	mock := driver.NewMock()
	a := Build(&config.Config{HolidayCountry: "DK", NetName: "IHCore", MatterEnabled: true}, p, t.TempDir(), "", "0.6.3", mock, mock, nil, nil)
	a.matter.quiet = true
	a.Start()
	defer a.Stop()
	waitFor(t, "not started", func() bool { return a.matterView().(matterView).Running })
	has := func() (b [3]matter.Battery) {
		items := a.matterItems()
		for i := range items {
			items[i].offered = true
		}
		for _, d := range a.matterDevices(items) {
			if d.ID >= 20 {
				b[d.ID-20] = d.Battery
			} else if d.Battery != matter.NoBattery {
				t.Errorf("a wired product has a battery: %+v", d)
			}
		}
		return b
	}
	if err := a.matterOffer(20, true); err != nil {
		t.Fatal(err)
	}
	if b := has(); b != [3]matter.Battery{} {
		t.Error("known before anything was heard:", b)
	}
	told := make(chan bool, 10)
	tell := a.wlReg.onBattery
	a.wlReg.onBattery = func() { tell(); told <- true }
	for _, c := range []struct {
		battery int
		want    matter.Battery
		news    int
	}{{1, matter.BatteryOK, 2}, {1, matter.BatteryOK, 0}, {-1, matter.BatteryOK, 0}, {0, matter.BatteryLow, 2}} {
		a.wlReg.seen(button, 40, c.battery)
		a.wlReg.seen(combi, 40, c.battery)
		if b := has(); b != [3]matter.Battery{c.want} {
			t.Error(c, b)
		}
		if len(told) != c.news {
			t.Errorf("%+v: told %d times", c, len(told))
		}
		for len(told) > 0 {
			<-told
		}
	}
	a.wlReg.remove(button)
	if b := has(); b != [3]matter.Battery{} || len(told) != 1 {
		t.Error("after removing it:", b, len(told))
	}
}

func TestMatterDamagedFile(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, matterFile)
	os.WriteFile(f, []byte(`{"Passcode": 12`), 0o600)
	if b, err := loadMatter(f); b != nil || err != nil {
		t.Error(b, err)
	}
	if _, err := os.Stat(f + ".bad"); err != nil {
		t.Error(err)
	}
	os.Mkdir(f, 0o700) // cannot be read: do not go on as if there was nothing
	if _, err := loadMatter(f); err == nil {
		t.Error("no error")
	}
}

func TestMatterValue(t *testing.T) {
	door := devices.Device{Type: devices.Contact, Class: devices.Door, Inverted: true}
	for _, c := range []struct {
		d    devices.Device
		kind engine.Kind
		v    engine.Value
		want int64
	}{
		{door, engine.Boolean, engine.On, 0}, {door, engine.Boolean, engine.Off, 1},
		{devices.Device{Type: devices.Contact, Class: devices.Motion}, engine.Boolean, engine.On, 1},
		{devices.Device{Type: devices.Light}, engine.Boolean, engine.On, 100},
		{devices.Device{Type: devices.Light, Dimmable: true}, engine.LightLevel, 37, 37},
		{devices.Device{Type: devices.Sensor, Class: devices.Temperature}, engine.Decimal, 2150, 2150},
		{devices.Device{Type: devices.Sensor, Class: devices.Illuminance}, engine.Integer, 300, 300},
	} {
		if got := matterValue(c.d, c.kind, c.v); got != c.want {
			t.Errorf("%+v %d: %d", c.d, c.v, got)
		}
	}
}

func TestMatterNames(t *testing.T) {
	var rs []project.Resource
	var want []string
	for _, c := range [][4]string{
		{"Kitchen", "Lampeudtag", "Udgang", "Kitchen Lampeudtag"},
		{"Kitchen", "Lampeudtag", "Udgang", "Kitchen Lampeudtag 2"},
		{"1st floor K\u00f8kken", "Kokken bordlampe", "", "1st floor K\u00f8kken bordlampe"},
		{"Upstairs living room", "Combination relay with 4 buttons", "Table", "Upstairs living room Table"},
		{"Upstairs living room", "Very long name of one lamp above the table", "Output", "Very long name of one lamp above"},
		{"Bath", "Spots (over the mirror and the door)", "Udgang for 230V", "Bath Spots"},
		{"Bath", "Spots / LED Dimmer kanal 1", "Lys niveau", "Bath Spots / LED Dimmer kanal 1"},
		{"Bathroom", "Spots / LED Dimmer kanal 1", "Lys niveau", "Bathroom Spots"},
		{"Bathroom", "Spots / LED Dimmer kanal 2", "Lys niveau", "Bathroom Spots 2"},
		{"Upstairs bedroom", "Bedroom (Outlet next to the window)", "Udgang", "Bedroom Outlet next to the"},
		{"Bl\u00e5b\u00e6rv\u00e6relset p\u00e5 1. sal", "", "L\u00e6selampe ved \u00f8nskestolen", "L\u00e6selampe ved \u00f8nskestolen"},
		{"1st floor Room 2", "Room 2, lamp", "", "1st floor Room 2 lamp"},
		{"Attic", "", "", "Attic"},
		{"", "", "", "IHC"},
	} {
		rs = append(rs, project.Resource{ID: len(rs), Room: c[0], Product: c[1], Name: c[2]})
		want = append(want, c[3])
	}
	for id, n := range matterNames(rs) {
		if n != want[id] || len(n) > matterNameLimit {
			t.Errorf("%d: %q, want %q", id, n, want[id])
		}
	}
}
