package app

import (
	"path/filepath"
	"slices"
	"testing"
	"time"

	"ihc-fw/internal/config"
	"ihc-fw/internal/driver"
	"ihc-fw/internal/engine"
	"ihc-fw/internal/project"
)

type fakeWireless struct{ asked chan uint64 }

func (f fakeWireless) StartPairing(time.Duration) error       { return nil }
func (f fakeWireless) StopPairing()                           {}
func (f fakeWireless) Pairing() bool                          { return false }
func (f fakeWireless) Detected() <-chan driver.DetectedDevice { return nil }
func (f fakeWireless) Remove(uint64) error                    { return nil }
func (f fakeWireless) AskLevel(serial uint64)                 { f.asked <- serial }

// A wireless dimmer never sends anything by itself. It is listed all the same, asked
// for its level, and does not look like a button that was pressed.
func TestWirelessDimmerListed(t *testing.T) {
	const dimmer, button = 0x640811223344, 0x640111223344
	p := &project.Project{
		Resources: []project.Resource{
			{ID: 1, Kind: "airlink_dimmer_increase", Serial: dimmer, Channel: 1},
			{ID: 3, Kind: "airlink_dimming", Serial: dimmer, Channel: 1},
			{ID: 4, Kind: "airlink_input", Serial: button, Channel: 1},
		},
		Airlink: []project.AirlinkDevice{
			{Serial: dimmer, Room: "Hall", Name: "Dimmer", DeviceType: 0x808},
			{Serial: button, Room: "Hall", Name: "Button", DeviceType: 0x801},
		},
	}
	m := driver.NewMock()
	wl := fakeWireless{make(chan uint64, 4)}
	dir := t.TempDir()
	a := Build(config.Default(), p, dir, "", "test", m, m, wl, nil)
	a.rt.Start()
	defer a.rt.Stop()
	find := func(serial string) wlDeviceView {
		t.Helper()
		v := a.wirelessView().(wlView)
		i := slices.IndexFunc(v.Devices, func(d wlDeviceView) bool { return d.Serial == serial })
		if len(v.Devices) != 2 || i < 0 {
			t.Fatalf("%+v", v.Devices)
		}
		return v.Devices[i]
	}
	d := find("640811223344")
	if !d.Dimmer || d.Level == nil || d.TypeHex != "0x0808" || d.Project != "Hall / Dimmer" || d.LastSeen != "" || d.New || d.Signal != -1 {
		t.Errorf("%+v", d)
	}
	if b := find("640111223344"); b.Dimmer || b.Level != nil || b.Battery != "unknown" {
		t.Errorf("%+v", b)
	}
	if a.wirelessAlarm() {
		t.Error("a device that was never heard raises the alarm")
	}
	// Silence only counts for the dimmer, which answers when asked; a button sends
	// nothing until it is pressed. A low battery always counts.
	heard := func(serial uint64, ago time.Duration, battery int) {
		a.wlReg.seen(serial, 40, battery)
		a.wlReg.mu.Lock()
		a.wlReg.devs[serial].LastSeen = time.Now().Add(-ago)
		a.wlReg.mu.Unlock()
	}
	for _, c := range []struct {
		dimmer, button time.Duration
		battery        int
		want           bool
	}{
		{0, 30 * 24 * time.Hour, 1, false},
		{25 * time.Hour, 0, 1, true},
		{0, 0, 0, true},
	} {
		heard(dimmer, c.dimmer, -1)
		heard(button, c.button, c.battery)
		if got := a.wirelessAlarm(); got != c.want {
			t.Errorf("alarm %v for %+v", got, c)
		}
	}
	a.wlReg.remove(dimmer)
	a.wlReg.remove(button)

	stop := make(chan struct{})
	go a.askDimmers(stop)
	if s := <-wl.asked; s != dimmer {
		t.Errorf("asked %x", s)
	}
	close(stop)

	level := driver.Point{Bus: driver.Airlink, Serial: dimmer, Channel: 1, Output: true, Dimming: true}
	m.Dim(level, 40)
	for i := 0; i < 100 && *find("640811223344").Level != 40; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if d = find("640811223344"); *d.Level != 40 || d.LastSeen == "" || d.TypeHex != "0x0808" {
		t.Errorf("after the answer: %+v", d)
	}
	if n := len(a.wirelessView().(wlView).Recent); n != 0 {
		t.Errorf("%d button presses", n)
	}

	// the buttons on the page go through the logic
	if err := a.wirelessControl(dimmer, false, false, 0); err != nil {
		t.Fatal(err)
	}
	if v := a.outputStates([]int{3})[3]; v != engine.Off {
		t.Errorf("level %d after switching off", v)
	}

	// a name sticks to a device that was never heard
	if err := a.wirelessName(button, "Door"); err != nil {
		t.Fatal(err)
	}
	again := newWLRegistry(filepath.Join(dir, "wireless.json"), nil)
	if d := again.devs[button]; d == nil || d.Name != "Door" {
		t.Errorf("saved %+v", d)
	}
}
