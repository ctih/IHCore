package app

import (
	"path/filepath"
	"strings"
	"testing"

	"ihc-fw/internal/config"
	"ihc-fw/internal/driver"
	"ihc-fw/internal/project"
)

func haApp(t *testing.T, cfg *config.Config) *App {
	t.Helper()
	p := &project.Project{Resources: []project.Resource{
		{ID: 1, Kind: "dataline_output", Room: "Gastevarelse ", Product: "Gastevarelse loft", Name: "Udgang", Addr: 1, In: project.Product{ID: 0x2202}},
		{ID: 2, Kind: "dataline_input", Room: "Gastevarelse ", Product: "D\u00f8r", Name: "Tryk", Addr: 2},
		{ID: 3, Kind: "dataline_input", Room: "Hall", Name: "Tryk", Addr: 3},
	}}
	dir, mock := t.TempDir(), driver.NewMock()
	a := Build(cfg, p, dir, filepath.Join(dir, "ihc.conf"), "test", mock, mock, nil, nil)
	a.matter.quiet = true
	return a
}

func sent(a *App) (ids []int) {
	for _, e := range a.haEntities().(haEntitiesView).Entities {
		if e.Exposed {
			ids = append(ids, e.ID)
		}
	}
	return ids
}

func TestHASelect(t *testing.T) {
	cfg := config.Default()
	cfg.HAAll, cfg.HADevices = true, "-3"
	a := haApp(t, cfg)
	step := func(what string, err error, devices string, want ...int) {
		t.Helper()
		got := map[int]bool{}
		for _, id := range sent(a) {
			got[id] = true
		}
		ok := err == nil && len(got) == len(want) && !cfg.HAAll == (what != "all")
		for _, id := range want {
			ok = ok && got[id]
		}
		if !ok || cfg.HADevices != devices {
			t.Errorf("%s: %v %v %q %v", what, err, got, cfg.HADevices, cfg.HAAll)
		}
	}
	step("all", nil, "-3", 1, 2)
	step("usual", a.haUsual(), "-3", 1)
	step("one more", a.haSetExpose(2, true), "2,-3", 1, 2)
	step("not the lamp", a.haSetExpose(1, false), "-1,2,-3", 2)
	step("the lamp again", a.haSetExpose(1, true), "2,-3", 1, 2)
	step("usual again", a.haUsual(), "-3", 1) // what was turned off stays off
	if a.haSetExpose(99, true) == nil {
		t.Error("something that is not there")
	}
	if c, err := config.Load(a.cfgPath); err != nil || c.HADevices != "-3" || c.HAAll {
		t.Errorf("stored: %+v %v", c, err)
	}
}

func TestRoomSet(t *testing.T) {
	a := haApp(t, config.Default())
	const kitchen = "G\u00e6stev\u00e6relse"
	if err := a.roomSet("Gastevarelse", "  "+kitchen+" "); err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, e := range a.haEntities().(haEntitiesView).Entities {
		if e.RoomID == "Gastevarelse" {
			seen++
			if e.Room != kitchen || !strings.HasPrefix(e.Name, kitchen+" / ") || strings.Contains(strings.ToLower(e.Label), "gastevarelse") {
				t.Errorf("%+v", e)
			}
		} else if e.Room != "Hall" {
			t.Errorf("%+v", e)
		}
	}
	if seen != 2 {
		t.Errorf("%d in the kitchen", seen)
	}
	if r := a.outputs().(outputsView).Rooms; len(r) != 1 || r[0].Name != kitchen {
		t.Errorf("control: %+v", r)
	}
	if m := a.matterItems(); m[0].name != kitchen+" loft" {
		t.Errorf("matter: %q", m[0].name)
	}
	if a.proj.Resources[0].Room != "Gastevarelse " {
		t.Error("the project was changed")
	}
	c, err := config.Load(a.cfgPath)
	if err != nil || c.Rooms()["Gastevarelse"] != kitchen {
		t.Errorf("stored: %q %v", c.RoomNames, err)
	}
	for _, bad := range [][2]string{{"Kitchen", "x"}, {"", "x"}, {"Hall", strings.Repeat("\u00f8", 41)}, {"Hall", "a\x01"}, {"Hall", "\xff"}} {
		if a.roomSet(bad[0], bad[1]) == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if err := a.roomSet("Gastevarelse", ""); err != nil || a.cfg.RoomNames != "" || a.room("Gastevarelse") != "Gastevarelse" {
		t.Errorf("taking it back: %v %q", err, a.cfg.RoomNames)
	}
}

func TestAnnounced(t *testing.T) {
	a := haApp(t, config.Default())
	if a.loadAnnounced() != nil {
		t.Error("something is known from the start")
	}
	a.saveAnnounced(map[int]string{4: "r\u00f8d"})
	if m := a.loadAnnounced(); len(m) != 1 || m[4] != "r\u00f8d" {
		t.Error(m)
	}
}
