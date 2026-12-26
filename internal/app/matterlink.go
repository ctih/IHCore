package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"ihc-fw/internal/devices"
	"ihc-fw/internal/engine"
	"ihc-fw/internal/matter"
	"ihc-fw/internal/project"
)

// Matter: the controller as a bridge for Apple Home, Google Home, Alexa and Home
// Assistant, without a broker (internal/matter, docs/matter.md). While it is off, there
// is no node, no listener in the engine and no open port.

// matterFile holds the keys of the apps and the setup code.
const matterFile = "matter.json"

type matterLink struct {
	op sync.Mutex // one change at a time

	mu     sync.Mutex
	node   *matter.Node
	remove []func() // takes the listeners out of the engine again
	busy   bool     // starting
	err    error    // why it did not start
	quiet  bool     // tests: any port, no announcements
}

func (m *matterLink) get() *matter.Node {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.node
}

// matterKind is what a device is in Matter. offered says whether the apps get it unless
// the user decides otherwise: not a siren or a pump, and not every push button.
func matterKind(d devices.Device) (k matter.Kind, offered, ok bool) {
	switch d.Type {
	case devices.Light:
		if d.Dimmable {
			return matter.Dimmer, true, true
		}
		return matter.Light, true, true
	case devices.Outlet:
		return matter.Plug, true, true
	case devices.Switch:
		return matter.Plug, false, true
	case devices.Sensor:
		switch d.Class {
		case devices.Humidity:
			return matter.Humidity, true, true
		case devices.Illuminance:
			return matter.Illuminance, true, true
		}
		return matter.Temperature, true, true
	}
	switch d.Class {
	case devices.Motion:
		return matter.Occupancy, true, true
	case devices.Smoke:
		return matter.Smoke, true, true
	case devices.Moisture:
		return matter.Leak, true, true
	case devices.Problem:
		return 0, false, false
	}
	return matter.Contact, d.Class != "", true
}

// matterValue translates a value of the engine.
func matterValue(d devices.Device, kind engine.Kind, v engine.Value) int64 {
	switch d.Type {
	case devices.Contact:
		if (v != engine.Off) != d.Inverted {
			return 1
		}
		return 0
	case devices.Sensor:
		switch hundredths := kind == engine.Decimal; {
		case d.Class == devices.Illuminance && hundredths:
			return int64(v) / 100
		case d.Class != devices.Illuminance && !hundredths:
			return int64(v) * 100
		}
		return int64(v)
	}
	if !d.Dimmable && v != engine.Off {
		return 100
	}
	return int64(v)
}

// matterNameLimit is the longest name Matter allows, in bytes.
const matterNameLimit = 32

// matterNames makes short names that differ, from the room, the product and the output.
func matterNames(rs []project.Resource) map[int]string {
	names, used := map[int]string{}, map[string]bool{}
	for _, r := range rs {
		s := matterName(strings.TrimSpace(r.Room), strings.TrimSpace(r.Product), strings.TrimSpace(r.Name))
		full := s
		for i := 2; used[strings.ToLower(full)]; i++ {
			end := fmt.Sprintf(" %d", i)
			full = cutWords(s, matterNameLimit-len(end)) + end
		}
		used[strings.ToLower(full)] = true
		names[r.ID] = full
	}
	return names
}

func matterName(room, product, name string) string {
	if product != "" && plainName[strings.ToLower(name)] {
		name = ""
	}
	brief, _, _ := strings.Cut(product, " / ")
	if i := strings.IndexByte(brief, '('); i > 0 {
		brief = strings.TrimSpace(brief[:i])
	}
	for _, parts := range [][]string{{room, product, name}, {room, brief, name}, {room, name}, {brief, name}} {
		if parts[1] == "" && len(parts) == 2 {
			continue
		}
		s := ""
		for i, p := range parts {
			before := s
			s = joinNames(s, p)
			if i == 1 && p != product && s == before { // the brief one only repeats the room
				s = strings.Repeat("-", matterNameLimit+1)
			}
		}
		if s != "" && len(s) <= matterNameLimit {
			return s
		}
	}
	for _, s := range []string{product, name, room, "IHC"} {
		if s != "" {
			return cutWords(strings.NewReplacer("(", "", ")", "").Replace(s), matterNameLimit)
		}
	}
	return ""
}

// plainName has the names that products give their outputs and inputs by themselves. The
// name of the product says more.
var plainName = map[string]bool{
	"udgang": true, "indgang": true, "output": true, "input": true, "utg\u00e5ng": true, "ing\u00e5ng": true, "ausgang": true, "eingang": true,
	"udgang for 230v": true, "output for 230v": true, "lys niveau": true, "lysniveau": true, "light level": true,
	"alarm detektion": true, "alarm detection": true, "tilstedev\u00e6relses indikering": true, "presence indication": true,
}

// joinNames puts b after a. What a ends with and b starts with is there only once:
// "1st floor Kitchen" and "Kitchen lamp".
func joinNames(a, b string) string {
	x, y := strings.Fields(a), strings.Fields(b)
	for n := min(len(x), len(y)); n > 0; n-- {
		if plainLetters(strings.Join(x[len(x)-n:], " ")) == plainLetters(strings.Join(y[:n], " ")) {
			y = y[n:]
			break
		}
	}
	return strings.Join(append(x, y...), " ")
}

// plainLetters is for comparing: people write the same room in several ways.
func plainLetters(s string) string {
	return strings.NewReplacer(",", "", "\u00e6", "a", "\u00e4", "a", "\u00e5", "a", "\u00f8", "o", "\u00f6", "o", "\u00e9", "e", "\u00fc", "u").Replace(strings.ToLower(s))
}

// cutWords shortens s to limit bytes, at the end of a word if there is one.
func cutWords(s string, limit int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) <= limit {
		return s
	}
	for !utf8.RuneStart(s[limit]) {
		limit--
	}
	if i := strings.LastIndexByte(s[:limit+1], ' '); i > limit/2 {
		limit = i
	}
	return strings.TrimRight(s[:limit], " ,-+/")
}

type matterItem struct {
	r       project.Resource
	d       devices.Device
	kind    matter.Kind
	offered bool
	name    string
}

// matterItems lists what can be offered, and whether it is.
func (a *App) matterItems() (all []matterItem) {
	a.mu.Lock()
	choice := a.cfg.MatterChoices()
	a.mu.Unlock()
	var rs []project.Resource
	for _, r := range a.proj.Resources {
		d, ok := devices.Of(r)
		if !ok {
			continue
		}
		kind, offered, ok := matterKind(d)
		if !ok {
			continue
		}
		if on, chosen := choice[r.ID]; chosen {
			offered = on
		}
		all = append(all, matterItem{r: r, d: d, kind: kind, offered: offered})
		rs = append(rs, r)
	}
	names := matterNames(rs)
	for i := range all {
		all[i].name = names[all[i].r.ID]
	}
	return all
}

func (a *App) matterDevices(items []matterItem) (ds []matter.Device) {
	mains := a.mainsPowered()
	for _, it := range items {
		if !it.offered {
			continue
		}
		id := it.r.ID
		d := matter.Device{ID: id, Kind: it.kind, Name: it.name, Room: strings.TrimSpace(it.r.Room), Product: strings.TrimSpace(it.r.In.Name)}
		if s := it.r.Serial; s != 0 && !mains[s] {
			switch a.wlReg.battery(s) {
			case 0:
				d.Battery = matter.BatteryLow
			case 1:
				d.Battery = matter.BatteryOK
			}
		}
		if it.d.Controllable() {
			d.Set = func(level int) {
				if err := a.setOutput(id, level > 0, &level); err != nil {
					log.Printf("matter: %v", err)
				}
			}
		}
		ds = append(ds, d)
	}
	return ds
}

// mainsPowered returns the wireless products that switch or dim something. They are wired
// to the mains, but some of them report a battery all the same.
func (a *App) mainsPowered() map[uint64]bool {
	m := map[uint64]bool{}
	for _, r := range a.proj.Resources {
		if r.Serial != 0 && isOutput(r) {
			m[r.Serial] = true
		}
	}
	return m
}

// matterBatteries tells the apps about the batteries when one has changed.
func (a *App) matterBatteries() {
	m := &a.matter
	m.op.Lock()
	defer m.op.Unlock()
	if n := m.get(); n != nil {
		n.SetDevices(a.matterDevices(a.matterItems()))
	}
}

// startMatter turns Matter on, if the settings say so.
func (a *App) startMatter() {
	m := &a.matter
	m.op.Lock()
	defer m.op.Unlock()
	a.mu.Lock()
	on, name := a.cfg.MatterEnabled, a.cfg.NetName
	a.mu.Unlock()
	if !on || m.get() != nil {
		return
	}
	set := func(n *matter.Node, busy bool, err error) {
		m.mu.Lock()
		m.node, m.busy, m.err = n, busy, err
		m.mu.Unlock()
		a.web.Publish("matter", nil)
	}
	set(nil, true, nil)
	n, err := a.newMatterNode(name)
	if err != nil {
		log.Printf("matter: not started: %v", err)
	}
	set(n, false, err)
	if n == nil {
		return
	}
	items := a.matterItems()
	var remove []func()
	if err := a.onLoop(func() {
		for _, it := range items { // also those not offered yet
			id, d := it.r.ID, it.d
			if res := a.rt.Eng.Get(id); res != nil {
				remove = append(remove, res.OnChange(func(r *engine.Resource) {
					n.Update(id, matterValue(d, r.Kind, r.Value()))
				}))
			}
		}
	}); err != nil {
		log.Printf("matter: %v", err)
	}
	m.mu.Lock()
	m.remove = remove
	m.mu.Unlock()
	a.matterValues(n, items)
	st := n.Status()
	log.Printf("matter: %d devices offered to %d apps", st.Devices, len(st.Apps))
}

func (a *App) newMatterNode(name string) (*matter.Node, error) {
	if a.Controller {
		if err := a.enableIPv6(); err != nil {
			return nil, err
		}
	}
	path := filepath.Join(a.storage, matterFile)
	stored, err := loadMatter(path)
	if err != nil {
		return nil, err
	}
	port := 0
	if a.matter.quiet {
		port = -1
	}
	return matter.Start(matter.Config{
		Name: name, Version: a.version, Vendor: matter.TestVendor, Product: matter.TestProduct,
		Port: port, NoNotice: a.matter.quiet,
		Load: func() ([]byte, error) {
			if stored == nil {
				return nil, os.ErrNotExist
			}
			return stored, nil
		},
		Save:    func(b []byte) error { return writeSecret(path, b) },
		Changed: func() { a.web.Publish("matter", nil) },
	}, a.matterDevices(a.matterItems()))
}

// loadMatter returns what was stored, or nil if there is nothing. When the storage has a
// problem it is an error: with a new file the apps would lose the controller for good.
func loadMatter(path string) ([]byte, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err == nil && !json.Valid(b) {
		log.Printf("matter: %s is damaged and put aside; the apps must be connected again", matterFile)
		return nil, os.Rename(path, path+".bad")
	}
	return b, err
}

// writeSecret replaces a file that only root may read. After a power cut either the old
// or the new one is there.
func writeSecret(path string, b []byte) error {
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}

// matterValues tells the node how everything is now.
func (a *App) matterValues(n *matter.Node, items []matterItem) {
	_ = a.onLoop(func() {
		for _, it := range items {
			r := a.rt.Eng.Get(it.r.ID)
			if r == nil || it.d.Type == devices.Sensor && r.Value() == 0 {
				continue // a sensor has not told anything yet
			}
			n.Update(it.r.ID, matterValue(it.d, r.Kind, r.Value()))
		}
	})
}

// onLoop runs f in the goroutine of the engine and waits for it.
func (a *App) onLoop(f func()) error {
	done := make(chan struct{})
	a.rt.Loop.Submit(func() { f(); close(done) })
	select {
	case <-done:
		return nil
	case <-time.After(10 * time.Second):
		return errors.New("the engine does not answer")
	}
}

// stopMatter turns it off and gives its memory back. The keys of the apps stay stored.
func (a *App) stopMatter() {
	m := &a.matter
	m.op.Lock()
	defer m.op.Unlock()
	m.mu.Lock()
	n, remove := m.node, m.remove
	m.node, m.remove, m.err = nil, nil, nil
	m.mu.Unlock()
	if n == nil {
		return
	}
	_ = a.onLoop(func() {
		for _, f := range remove {
			f()
		}
	})
	n.Close()
	debug.FreeOSMemory()
	a.web.Publish("matter", nil)
}

// ---- web page (GET/POST /api/matter) ---------------------------------------

type matterDevice struct {
	ID        int    `json:"id"`
	Name      string `json:"name"`
	Room      string `json:"room"`
	Label     string `json:"label"` // its name in the apps
	Component string `json:"component"`
	Class     string `json:"class,omitempty"`
	Offered   bool   `json:"offered"`
}

type matterView struct {
	Enabled bool           `json:"enabled"`
	Busy    bool           `json:"busy"`
	Running bool           `json:"running"`
	Error   string         `json:"error,omitempty"`
	Apps    []matter.App   `json:"apps"`
	Open    bool           `json:"open"`
	Seconds int            `json:"seconds,omitempty"` // left to add an app
	Digits  string         `json:"digits,omitempty"`
	QR      string         `json:"qr,omitempty"` // path of an SVG of 25 x 25
	Devices []matterDevice `json:"devices"`
}

func (a *App) matterView() any {
	a.mu.Lock()
	v := matterView{Enabled: a.cfg.MatterEnabled, Apps: []matter.App{}, Devices: []matterDevice{}}
	a.mu.Unlock()
	m := &a.matter
	m.mu.Lock()
	n := m.node
	v.Busy = m.busy
	if m.err != nil {
		v.Error = m.err.Error()
	}
	m.mu.Unlock()
	if n != nil {
		st := n.Status()
		v.Running, v.Apps = true, append(v.Apps, st.Apps...)
		if left := time.Until(st.Until); st.Open && left > 0 { // the code only while it is of use
			code := n.Code()
			q := code.Square()
			v.Open, v.Seconds, v.Digits, v.QR = true, int(left.Seconds()), code.Digits(), q.Path()
		}
	}
	for _, it := range a.matterItems() {
		component := "sensor"
		switch it.d.Type {
		case devices.Light:
			component = "light"
		case devices.Outlet, devices.Switch:
			component = "switch"
		}
		class := it.d.Class
		if it.d.Type == devices.Outlet {
			class = "outlet"
		}
		v.Devices = append(v.Devices, matterDevice{ID: it.r.ID, Name: it.r.FriendlyName(), Room: strings.TrimSpace(it.r.Room),
			Label: it.name, Component: component, Class: class, Offered: it.offered})
	}
	sort.SliceStable(v.Devices, func(i, j int) bool {
		x, y := v.Devices[i], v.Devices[j]
		return x.Room < y.Room || x.Room == y.Room && x.Name < y.Name
	})
	return v
}

var errMatterOff = errors.New("Matter is turned off")

// matterDo runs what the user asks on the web page.
func (a *App) matterDo(b []byte) error {
	var r struct {
		Do    string `json:"do"`
		Index byte   `json:"index"` // of an app
		ID    int    `json:"id"`    // of a device
		On    bool   `json:"on"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return err
	}
	n := a.matter.get()
	switch r.Do {
	case "on", "off":
		if err := a.saveMatter(func() { a.cfg.MatterEnabled = r.Do == "on" }); err != nil {
			return err
		}
		if r.Do == "off" {
			a.stopMatter()
			return nil
		}
		go a.startMatter()
		return nil
	case "offer":
		return a.matterOffer(r.ID, r.On)
	}
	if n == nil {
		return errMatterOff
	}
	switch r.Do {
	case "open":
		return n.OpenWindow()
	case "close":
		n.CloseWindow()
		return nil
	case "remove":
		if !n.Remove(r.Index) {
			return errors.New("this app is not connected any more")
		}
		return nil
	}
	return fmt.Errorf("unknown request %q", r.Do)
}

func (a *App) saveMatter(change func()) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	change()
	if a.cfgPath == "" {
		return nil
	}
	if err := a.cfg.Save(a.cfgPath); err != nil {
		return fmt.Errorf("save config: %w", err)
	}
	return nil
}

// matterOffer adds a device to what the apps get, or takes it away.
func (a *App) matterOffer(id int, on bool) error {
	m := &a.matter
	m.op.Lock()
	defer m.op.Unlock()
	i := -1
	items := a.matterItems()
	for j := range items {
		if items[j].r.ID == id {
			i = j
		}
	}
	if i < 0 {
		return fmt.Errorf("resource %d cannot be offered", id)
	}
	_, usual, _ := matterKind(items[i].d)
	if err := a.saveMatter(func() {
		c := a.cfg.MatterChoices()
		if on == usual {
			delete(c, id)
		} else {
			c[id] = on
		}
		a.cfg.SetMatterChoices(c)
	}); err != nil {
		return err
	}
	if n := m.get(); n != nil {
		items[i].offered = on
		n.SetDevices(a.matterDevices(items))
		a.matterValues(n, items)
	}
	return nil
}
