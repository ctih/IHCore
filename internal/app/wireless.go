package app

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strconv"
	"sync"
	"time"

	"ihc-fw/internal/driver"
	"ihc-fw/internal/project"
)

// Wireless is the app's view of the RF gateway's pairing control, satisfied by
// *rf.Adapter on the controller and left nil on hosts / when there is no radio.
// It is a consumer-side interface so the app never imports the linux-only rf pkg.
type Wireless interface {
	StartPairing(d time.Duration) error
	StopPairing()
	Pairing() bool
	Detected() <-chan driver.DetectedDevice
	Remove(serial uint64) error
	AskLevel(serial uint64)
}

const (
	pairWindow = 2 * time.Minute // auto-stop pairing after this
	newFor     = 90 * time.Second
	askEvery   = time.Hour // dimmers say nothing unless asked
)

// wlDevice is one paired/known wireless device in the firmware's own registry
// (storage/wireless.json). It is populated at pairing time (full info) and kept
// fresh from passive device events (battery/signal/last-seen).
type wlDevice struct {
	Serial      uint64    `json:"serial"`
	Name        string    `json:"name"`
	DeviceType  int       `json:"device_type"`
	Version     int       `json:"version"`
	Channels    int       `json:"channels"`
	Signal      int       `json:"signal"`
	Battery     int       `json:"battery"` // -1 unknown, 0 low, 1 ok
	LastSeen    time.Time `json:"last_seen"`
	FirstPaired time.Time `json:"first_paired"`
}

// wlActivity is one recent wireless input event (a button press/sensor edge),
// kept in a small ring so the web UI can show live button presses.
type wlActivity struct {
	Serial  uint64
	Channel int
	Push    int // push-button phase (driver.Push*); 0 for non-push events
	On      bool
	At      time.Time
}

const (
	activityRing = 40
	// holdTimeout drops a "held" button whose release frame never arrived, so a
	// missed release can't leave a button stuck down forever (the stock stack has
	// an equivalent missed-release guard).
	holdTimeout = 12 * time.Second
)

type wlRegistry struct {
	mu   sync.Mutex
	path string
	devs map[uint64]*wlDevice
	// resolve maps a serial to the project's human label (room/position/name),
	// or "" when the project does not know it. Set at construction.
	resolve func(serial uint64) string
	known   []project.AirlinkDevice      // the project's devices, listed even if never heard
	recent  []wlActivity                 // newest last
	pressed map[uint64]map[int]time.Time // serial -> channel -> time it went down (held buttons)
	// onBattery is called when the battery of a device has another state than before. It
	// must not wait, as the driver calls it.
	onBattery func()
}

// battery is the state of a device: -1 unknown, 0 low, 1 ok.
func (r *wlRegistry) battery(serial uint64) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	if d := r.devs[serial]; d != nil {
		return d.Battery
	}
	return -1
}

func (r *wlRegistry) setBatteryLocked(d *wlDevice, battery int) {
	if d.Battery != battery {
		d.Battery = battery
		if r.onBattery != nil {
			r.onBattery()
		}
	}
}

func newWLRegistry(path string, resolve func(serial uint64) string) *wlRegistry {
	if resolve == nil {
		resolve = func(uint64) string { return "" }
	}
	r := &wlRegistry{path: path, devs: map[uint64]*wlDevice{}, resolve: resolve,
		pressed: map[uint64]map[int]time.Time{}}
	r.load()
	return r
}

// recordActivity appends a wireless input event to the ring (for the live feed)
// and tracks the button's held state: Press/Hold mark it down, Release/ShortUp
// (and any non-push event) clear it.
func (r *wlRegistry) recordActivity(serial uint64, channel, push int, on bool) {
	r.mu.Lock()
	r.recent = append(r.recent, wlActivity{Serial: serial, Channel: channel, Push: push, On: on, At: time.Now()})
	if len(r.recent) > activityRing {
		r.recent = r.recent[len(r.recent)-activityRing:]
	}
	if channel > 0 {
		switch push {
		case driver.PushPress, driver.PushHold, driver.PushRepeat:
			if r.pressed[serial] == nil {
				r.pressed[serial] = map[int]time.Time{}
			}
			r.pressed[serial][channel] = time.Now()
		case driver.PushUp:
			if m := r.pressed[serial]; m != nil {
				delete(m, channel)
			}
		default:
			// Unknown code or a non-push event (telemetry, on/off report): leave
			// the held state alone — only an explicit release clears it, so a
			// stray event mid-hold can't make a held button look released.
		}
	}
	r.mu.Unlock()
}

// downChannelsLocked returns the channels currently held on a device, pruning any
// whose release was missed (older than holdTimeout). Caller holds r.mu.
func (r *wlRegistry) downChannelsLocked(serial uint64) []int {
	m := r.pressed[serial]
	if len(m) == 0 {
		return nil
	}
	cutoff := time.Now().Add(-holdTimeout)
	var out []int
	for ch, at := range m {
		if at.Before(cutoff) {
			delete(m, ch)
			continue
		}
		out = append(out, ch)
	}
	sort.Ints(out)
	return out
}

func (r *wlRegistry) load() {
	b, err := os.ReadFile(r.path)
	if err != nil {
		return
	}
	var list []*wlDevice
	if json.Unmarshal(b, &list) == nil {
		for _, d := range list {
			r.devs[d.Serial] = d
		}
	}
}

func (r *wlRegistry) saveLocked() {
	list := make([]*wlDevice, 0, len(r.devs))
	for _, d := range r.devs {
		list = append(list, d)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Serial < list[j].Serial })
	b, err := json.MarshalIndent(list, "", "  ")
	if err != nil || r.path == "" {
		return
	}
	tmp := r.path + ".tmp"
	if os.WriteFile(tmp, b, 0o644) == nil {
		_ = os.Rename(tmp, r.path)
	}
}

func defaultName(serial uint64) string { return fmt.Sprintf("Device %012X", serial) }

// seen updates a device from a passive event (bus=Airlink). Unknown devices are
// auto-added so the registry self-populates from live traffic. signal/battery of
// -1 (unknown) are left unchanged.
func (r *wlRegistry) seen(serial uint64, signal, battery int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	d := r.devs[serial]
	if d == nil {
		d = &wlDevice{Serial: serial, Name: defaultName(serial), Battery: -1, Signal: -1, FirstPaired: now}
		r.devs[serial] = d
	}
	d.LastSeen = now
	if signal >= 0 {
		d.Signal = signal
	}
	if battery >= 0 {
		r.setBatteryLocked(d, battery)
	}
	r.saveLocked()
}

// addDetected enrolls (or refreshes) a device announced during pairing.
func (r *wlRegistry) addDetected(dd driver.DetectedDevice) {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	d := r.devs[dd.Serial]
	if d == nil {
		d = &wlDevice{Serial: dd.Serial, Name: defaultName(dd.Serial), Battery: -1, FirstPaired: now}
		r.devs[dd.Serial] = d
	} else {
		d.FirstPaired = now // re-detected: treat as freshly paired for the "new" badge
	}
	d.DeviceType = dd.DeviceType
	d.Version = dd.Version
	d.Channels = dd.Channels
	d.Signal = dd.Signal
	r.setBatteryLocked(d, dd.Battery)
	d.LastSeen = now
	r.saveLocked()
}

func (r *wlRegistry) remove(serial uint64) {
	r.mu.Lock()
	if d := r.devs[serial]; d != nil {
		r.setBatteryLocked(d, -1)
		delete(r.devs, serial)
	}
	r.saveLocked()
	r.mu.Unlock()
}

func (r *wlRegistry) rename(serial uint64, name string) {
	r.mu.Lock()
	if r.devs[serial] == nil && name != "" {
		for _, k := range r.known {
			if k.Serial == serial {
				r.devs[serial] = unheard(k)
			}
		}
	}
	if d := r.devs[serial]; d != nil && name != "" {
		d.Name = name
		r.saveLocked()
	}
	r.mu.Unlock()
}

// unheard is the entry of a project device that has not been heard yet.
func unheard(k project.AirlinkDevice) *wlDevice {
	return &wlDevice{Serial: k.Serial, Name: defaultName(k.Serial), DeviceType: k.DeviceType, Signal: -1, Battery: -1}
}

// allLocked returns the registered devices and the others of the project. Caller
// holds r.mu.
func (r *wlRegistry) allLocked() []*wlDevice {
	out := make([]*wlDevice, 0, len(r.devs)+len(r.known))
	for _, d := range r.devs {
		out = append(out, d)
	}
	for _, k := range r.known {
		if d := r.devs[k.Serial]; d == nil {
			out = append(out, unheard(k))
		} else if d.DeviceType == 0 {
			d.DeviceType = k.DeviceType
		}
	}
	return out
}

// anyAlarm reports whether any device is low on battery, or one of the asked devices
// has not answered for offlineHours (the red "wireless_alarm" condition). The others,
// such as battery-powered buttons, only send when used: their silence means nothing.
func (r *wlRegistry) anyAlarm(offlineHours int, asked map[uint64]int) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	cutoff := time.Now().Add(-time.Duration(offlineHours) * time.Hour)
	for _, d := range r.devs {
		if d.Battery == 0 {
			return true
		}
		if _, ok := asked[d.Serial]; ok && offlineHours > 0 && !d.LastSeen.IsZero() && d.LastSeen.Before(cutoff) {
			return true
		}
	}
	return false
}

// wlDeviceView is the JSON shape returned to the web UI.
type wlDeviceView struct {
	Serial   string `json:"serial"` // 12-hex
	Name     string `json:"name"`
	Project  string `json:"project"` // installer label from the .vis (room/position/name), or ""
	Type     int    `json:"type"`
	TypeHex  string `json:"type_hex"` // e.g. "0x0801"
	Channels int    `json:"channels"`
	Battery  string `json:"battery"` // ok | low | unknown
	Signal   int    `json:"signal"`
	LastSeen string `json:"last_seen"` // RFC3339 or ""
	New      bool   `json:"new"`
	Down     []int  `json:"down"` // channels currently held down
	Dimmer   bool   `json:"dimmer"`
	Level    *int   `json:"level,omitempty"` // percent, dimmers only
}

// wlActivityView is one live wireless event for the UI feed.
type wlActivityView struct {
	Serial  string `json:"serial"` // 12-hex
	Name    string `json:"name"`   // best label (registry/project/serial)
	Channel int    `json:"channel"`
	On      bool   `json:"on"`
	Phase   string `json:"phase"` // press | hold | release | on | off
	At      string `json:"at"`    // RFC3339Nano
}

type wlView struct {
	Supported bool             `json:"supported"`
	Pairing   bool             `json:"pairing"`
	Devices   []wlDeviceView   `json:"devices"`
	Recent    []wlActivityView `json:"recent"` // newest first
}

func batteryLabel(b int) string {
	switch b {
	case 0:
		return "low"
	case 1:
		return "ok"
	default:
		return "unknown"
	}
}

func typeHex(t int) string {
	if t == 0 {
		return ""
	}
	return fmt.Sprintf("0x%04X", t)
}

// bestLabelLocked picks the clearest name for a device: the user's registry name
// if they set one (not the auto "Device …"), else the project's installer label,
// else the auto default. Caller holds r.mu.
func (r *wlRegistry) bestLabelLocked(serial uint64, regName string) string {
	if regName != "" && regName != defaultName(serial) {
		return regName
	}
	if pn := r.resolve(serial); pn != "" {
		return pn
	}
	if regName != "" {
		return regName
	}
	return defaultName(serial)
}

func (r *wlRegistry) views() []wlDeviceView {
	r.mu.Lock()
	defer r.mu.Unlock()
	all := r.allLocked()
	out := make([]wlDeviceView, 0, len(all))
	now := time.Now()
	for _, d := range all {
		ls := ""
		if !d.LastSeen.IsZero() {
			ls = d.LastSeen.Format(time.RFC3339)
		}
		out = append(out, wlDeviceView{
			Serial:   fmt.Sprintf("%012X", d.Serial),
			Name:     d.Name,
			Project:  r.resolve(d.Serial),
			Type:     d.DeviceType,
			TypeHex:  typeHex(d.DeviceType),
			Channels: d.Channels,
			Battery:  batteryLabel(d.Battery),
			Signal:   d.Signal,
			LastSeen: ls,
			New:      now.Sub(d.FirstPaired) < newFor,
			Down:     r.downChannelsLocked(d.Serial),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].Serial < out[j].Serial
	})
	return out
}

// pushPhase maps a push-button phase code (+ on/off for non-push events) to a
// stable token the UI localizes.
func pushPhase(push int, on bool) string {
	switch push {
	case driver.PushPress:
		return "press"
	case driver.PushHold, driver.PushRepeat:
		return "hold"
	case driver.PushUp:
		return "release"
	}
	if on {
		return "on"
	}
	return "off"
}

// activityViews returns the recent wireless events, newest first, each labelled
// with the device's best human name.
func (r *wlRegistry) activityViews() []wlActivityView {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]wlActivityView, 0, len(r.recent))
	for i := len(r.recent) - 1; i >= 0; i-- {
		a := r.recent[i]
		regName := ""
		if d := r.devs[a.Serial]; d != nil {
			regName = d.Name
		}
		out = append(out, wlActivityView{
			Serial:  fmt.Sprintf("%012X", a.Serial),
			Name:    r.bestLabelLocked(a.Serial, regName),
			Channel: a.Channel,
			On:      a.On,
			Phase:   pushPhase(a.Push, a.On),
			At:      a.At.Format(time.RFC3339Nano), // sub-second so rapid presses stay distinct
		})
	}
	return out
}

// ---- web callbacks -------------------------------------------------------

func (a *App) wirelessView() any {
	v := wlView{Supported: a.wl != nil, Devices: a.wlReg.views(), Recent: a.wlReg.activityViews()}
	if dimmers := a.wirelessDimmers(); len(dimmers) > 0 {
		ids := make([]int, 0, len(dimmers))
		for _, id := range dimmers {
			ids = append(ids, id)
		}
		state := a.outputStates(ids)
		for i := range v.Devices {
			serial, _ := strconv.ParseUint(v.Devices[i].Serial, 16, 64)
			if id, ok := dimmers[serial]; ok {
				level := int(state[id])
				v.Devices[i].Dimmer, v.Devices[i].Level = true, &level
			}
		}
	}
	if a.wl != nil {
		v.Pairing = a.wl.Pairing()
	}
	return v
}

// wirelessDimmers returns the light level resource of each wireless dimmer in the
// project, by serial.
func (a *App) wirelessDimmers() map[uint64]int {
	m := map[uint64]int{}
	for _, r := range a.proj.Resources {
		if r.Serial != 0 && r.Dimmable() {
			m[r.Serial] = r.ID
		}
	}
	return m
}

// askDimmers gets the levels of the wireless dimmers at the start, as they may have
// changed while the controller was off, and now and then to know they are there.
func (a *App) askDimmers(stop chan struct{}) {
	t := time.NewTicker(askEvery)
	defer t.Stop()
	for {
		for serial := range a.wirelessDimmers() {
			a.wl.AskLevel(serial)
		}
		select {
		case <-t.C:
		case <-stop:
			return
		}
	}
}

func (a *App) wirelessPair(start bool) error {
	if a.wl == nil {
		return fmt.Errorf("no wireless gateway")
	}
	if start {
		if err := a.wl.StartPairing(pairWindow); err != nil {
			return err
		}
	} else {
		a.wl.StopPairing()
	}
	a.evalLEDs() // reflect pairing state on the blue LED at once
	return nil
}

func (a *App) wirelessName(serial uint64, name string) error {
	a.wlReg.rename(serial, name)
	return nil
}

// wirelessControl drives a paired device for a manual test. dimming selects a
// level (0..100) vs an on/off; channel defaults to 1. A device of the project is
// switched through the logic, so that this knows about it.
func (a *App) wirelessControl(serial uint64, dimming, on bool, level int) error {
	for _, r := range a.proj.Resources {
		if r.Serial == serial && isOutput(r) {
			if dimming {
				return a.setOutput(r.ID, level > 0, &level)
			}
			return a.setOutput(r.ID, on, nil)
		}
	}
	pt := driver.Point{Bus: driver.Airlink, Serial: serial, Channel: 1, Output: true, Dimming: dimming}
	if dimming {
		return a.out.SetLevel(pt, level)
	}
	return a.out.SetOutput(pt, on)
}

func (a *App) wirelessRemove(serial uint64) error {
	if a.wl != nil {
		if err := a.wl.Remove(serial); err != nil {
			return err
		}
	}
	a.wlReg.remove(serial)
	return nil
}

// drainDetected moves devices announced during pairing into the registry.
func (a *App) drainDetected(stop chan struct{}) {
	if a.wl == nil {
		return
	}
	ch := a.wl.Detected()
	for {
		select {
		case <-stop:
			return
		case d, ok := <-ch:
			if !ok {
				return
			}
			a.wlReg.addDetected(d)
			a.evalLEDs()
		}
	}
}
