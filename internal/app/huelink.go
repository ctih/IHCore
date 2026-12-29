package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"time"

	"ihc-fw/internal/engine"
	"ihc-fw/internal/hue"
	"ihc-fw/internal/project"
)

// Philips Hue: sensors and switches of a Hue Bridge drive the inputs of function blocks
// (internal/hue, docs/hue.md). Without a paired bridge nothing of it runs.

// hueFile holds the key of the bridge and what is connected to what.
const hueFile = "hue.json"

type hueStore struct {
	Bridge hue.Access `json:"bridge"`
	Inputs []hueInput `json:"inputs"`
	Lamps  []hueLamp  `json:"lamps,omitempty"`
}

// hueInput is an input of a function block that follows points of the bridge. It is on
// while any of them is.
type hueInput struct {
	To   int      `json:"to"`
	From []string `json:"from"`
}

type hueLink struct {
	op sync.Mutex // one change at a time

	mu     sync.Mutex
	store  hueStore
	bridge *hue.Bridge
	stop   func()
	sent   map[int]engine.Value // what the inputs were set to
	told   *time.Timer          // tells the web page soon
	times  *hue.Times           // tests: shorter ones
	taking bool                 // takeLamps is on its way
	wire   hueWire
}

// startHue connects to the bridge, if one was paired.
func (a *App) startHue() {
	h := &a.hue
	h.op.Lock()
	defer h.op.Unlock()
	path := filepath.Join(a.storage, hueFile)
	b, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			log.Printf("hue: %v", err)
		}
		return
	}
	var s hueStore
	if err := json.Unmarshal(b, &s); err != nil {
		log.Printf("hue: %s is damaged and put aside; the bridge must be connected again", hueFile)
		_ = os.Rename(path, path+".bad")
		return
	}
	h.mu.Lock()
	h.store = s
	h.mu.Unlock()
	a.runHue()
}

// runHue starts the connection to the stored bridge. Call it with h.op held.
func (a *App) runHue() {
	h := &a.hue
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.store.Bridge.Key == "" || h.bridge != nil {
		return
	}
	b := hue.New(h.store.Bridge)
	if h.times != nil {
		b.T = *h.times
	}
	b.Changed = a.hueChanged
	b.Moved = func(ac hue.Access) {
		log.Printf("hue: the bridge has a new address")
		if err := a.saveHue(func(s *hueStore) { s.Bridge = ac }); err != nil {
			log.Printf("hue: %v", err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	h.bridge, h.sent = b, map[int]engine.Value{}
	h.stop = func() { cancel(); <-done }
	go func() { b.Run(ctx); close(done) }()
	go a.wireLamps() // not with h.mu held
}

// stopHue ends the connection and gives its memory back. The inputs keep their state; see
// hueRelease. Call it with h.op held.
func (a *App) stopHue() {
	h := &a.hue
	h.mu.Lock()
	stop := h.stop
	h.mu.Unlock()
	if stop == nil {
		return
	}
	stop() // not with h.mu held: hueChanged takes it
	h.mu.Lock()
	h.bridge, h.stop = nil, nil
	h.mu.Unlock()
	debug.FreeOSMemory()
}

// saveHue changes what is stored.
func (a *App) saveHue(change func(*hueStore)) error {
	h := &a.hue
	h.mu.Lock()
	defer h.mu.Unlock()
	s := hueStore{Bridge: h.store.Bridge, Inputs: slices.Clone(h.store.Inputs), Lamps: slices.Clone(h.store.Lamps)}
	change(&s)
	b, err := json.MarshalIndent(s, "", " ")
	if err != nil {
		return err
	}
	if err := writeSecret(filepath.Join(a.storage, hueFile), b); err != nil {
		return err
	}
	h.store = s
	return nil
}

// hueChanged hands the state of the bridge on to the inputs. The bridge calls it for
// every change, a press and its release one after the other.
func (a *App) hueChanged() {
	h := &a.hue
	h.mu.Lock()
	b := h.bridge
	if b == nil {
		h.mu.Unlock()
		return
	}
	for _, in := range h.store.Inputs {
		v, ok := hueValue(b, in.From)
		if last, sent := h.sent[in.To]; !ok || sent && last == v {
			continue
		}
		h.sent[in.To] = v
		a.setHue(in.To, v)
	}
	if len(h.store.Lamps) > 0 && !h.taking {
		h.taking = true
		a.rt.Do(func() {
			h.mu.Lock()
			h.taking = false
			h.mu.Unlock()
			a.takeLamps(b)
		})
	}
	if h.told == nil { // the page does not need every step
		h.told = time.AfterFunc(200*time.Millisecond, func() {
			h.mu.Lock()
			h.told = nil
			h.mu.Unlock()
			a.web.Publish("hue", nil)
		})
	}
	h.mu.Unlock()
}

// setHue gives an input a value, in the order of the calls.
func (a *App) setHue(id int, v engine.Value) {
	a.rt.Do(func() {
		if r := a.rt.Eng.Get(id); r != nil && r.Value() != v {
			a.rt.Eng.Request(id, v)
		}
	})
}

// hueValue is what an input gets from its points: a number from the first that has one, or
// whether any of them is on. It is not ok while that cannot be said.
func hueValue(b *hue.Bridge, from []string) (v engine.Value, ok bool) {
	ok = true
	for _, id := range from {
		p, known := b.Point(id)
		switch {
		case p.Measures():
			if p.Valid {
				return engine.Value(p.Value), true
			}
			ok = false // it keeps the last number
		case p.On:
			return engine.On, true
		case !known:
			ok = false
		}
	}
	return engine.Off, ok
}

// hueTarget is an input of a function block.
type hueTarget struct {
	ID     int    `json:"id"`
	Room   string `json:"room"`
	Block  string `json:"block"`
	Name   string `json:"name"`
	Kind   string `json:"kind"`   // what it takes: "" on and off, temperature, light
	Linked bool   `json:"linked"` // something in the project drives it already
}

// hueTargets lists the inputs of function blocks that can follow the bridge.
func (a *App) hueTargets() []hueTarget {
	linked, all := a.linkedInputs(), []hueTarget{}
	for _, r := range a.proj.Resources {
		if r.Part != project.Inputs {
			continue
		}
		kind, ok := map[string]string{"resource_input": "", "resource_temperature": hue.Temperature, "resource_light": hue.Light}[r.Kind]
		if ok {
			all = append(all, hueTarget{ID: r.ID, Room: strings.TrimSpace(r.Room), Block: strings.TrimSpace(r.Product),
				Name: strings.TrimSpace(r.Name), Kind: kind, Linked: linked[r.ID]})
		}
	}
	return all
}

// linkedInputs tells which resources get their value over a link in the project.
func (a *App) linkedInputs() map[int]bool {
	linked := map[int]bool{}
	for _, l := range a.proj.Links {
		if l.Kind == "link_to_resource" {
			linked[l.Owner] = true
		}
	}
	return linked
}

// hueDriven tells which inputs follow the bridge.
func (a *App) hueDriven() map[int]bool {
	h := &a.hue
	h.mu.Lock()
	defer h.mu.Unlock()
	m := map[int]bool{}
	if h.store.Bridge.Key != "" {
		for _, in := range h.store.Inputs {
			m[in.To] = true
		}
		for _, l := range h.store.Lamps {
			for _, r := range a.proj.Resources {
				if l.Mode == lampBlock && r.Block == l.From && r.Part == project.Inputs && r.Kind == "resource_light_level" {
					m[r.ID] = true
				}
			}
		}
	}
	return m
}

// tellHA lets Home Assistant only look at the inputs that follow the bridge.
func (a *App) tellHA() {
	a.mu.Lock()
	nb := a.nb
	a.mu.Unlock()
	if nb != nil {
		nb.SetDriven(a.hueDriven())
	}
}

// hueConnect chooses the points an input follows; none ends it.
func (a *App) hueConnect(to int, from []string) error {
	targets := a.hueTargets()
	i := slices.IndexFunc(targets, func(t hueTarget) bool { return t.ID == to })
	if i < 0 && len(from) > 0 {
		return errors.New("this input is not in the project")
	}
	h := &a.hue
	h.mu.Lock()
	b := h.bridge
	h.mu.Unlock()
	if b == nil {
		return errNoHue
	}
	kinds := map[string]string{}
	for _, d := range b.State().Devices {
		for _, p := range d.Points {
			if p.Measures() {
				kinds[p.ID] = p.Kind
			} else {
				kinds[p.ID] = ""
			}
		}
	}
	old := map[string]bool{} // may stay although the bridge does not have it any more
	for _, in := range a.hueInputs() {
		for _, id := range in.From {
			old[id] = old[id] || in.To == to
		}
	}
	for _, id := range from {
		if k, ok := kinds[id]; !ok && !old[id] {
			return errors.New("the bridge does not have this sensor")
		} else if ok && k != targets[i].Kind {
			return errors.New("the sensor and the input do not fit together")
		}
	}
	if err := a.saveHue(func(s *hueStore) {
		s.Inputs = slices.DeleteFunc(s.Inputs, func(in hueInput) bool { return in.To == to })
		if len(from) > 0 {
			s.Inputs = append(s.Inputs, hueInput{To: to, From: from})
		}
	}); err != nil {
		return err
	}
	if len(from) == 0 {
		a.hueRelease(to)
	}
	a.tellHA()
	a.hueChanged()
	return nil
}

func (a *App) hueInputs() []hueInput {
	h := &a.hue
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.store.Inputs
}

// hueRelease sets an input off that nothing of the bridge drives any more, so that it does
// not stay on for ever.
func (a *App) hueRelease(to int) {
	h := &a.hue
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.sent[to] == engine.On {
		a.setHue(to, engine.Off)
	}
	delete(h.sent, to)
}

// ---- web page (GET/POST /api/hue) -------------------------------------------

var errNoHue = errors.New("no Hue Bridge is connected")

// hueWord is the word by which the page knows an error, "" if it does not.
func hueWord(err error) string {
	for w, e := range map[string]error{"button": hue.ErrButton, "key": hue.ErrKey, "other": hue.ErrOther, "old": hue.ErrOld, "none": hue.ErrNone} {
		if errors.Is(err, e) {
			return w
		}
	}
	return ""
}

// huePost is hueDo for the page.
func (a *App) huePost(b []byte) error {
	err := a.hueDo(b)
	if w := hueWord(err); w != "" {
		return errors.New(w)
	}
	return err
}

type hueView struct {
	Paired  bool                    `json:"paired"`
	Name    string                  `json:"name"`
	Host    string                  `json:"host"`
	Up      bool                    `json:"up"`
	Since   time.Time               `json:"since,omitzero"`
	Error   string                  `json:"error,omitempty"` // key | other | away
	Text    string                  `json:"text,omitempty"`  // what the error says
	Devices []hue.Device            `json:"devices"`
	News    map[string][]hue.Change `json:"news"`
	Inputs  []hueInput              `json:"inputs"`
	Lamps   []hue.Lamp              `json:"lamps"`
	Uses    []hueLamp               `json:"uses"`  // what the lamps are connected to
	Names   map[int]hueTarget       `json:"names"` // of what is connected
}

func (a *App) hueView() any {
	h := &a.hue
	h.mu.Lock()
	v := hueView{Paired: h.store.Bridge.Key != "", Name: h.store.Bridge.Name, Host: h.store.Bridge.Host,
		Devices: []hue.Device{}, News: map[string][]hue.Change{}, Inputs: slices.Clone(h.store.Inputs), Lamps: []hue.Lamp{},
		Uses: slices.Clone(h.store.Lamps), Names: map[int]hueTarget{}}
	b := h.bridge
	h.mu.Unlock()
	if v.Inputs == nil {
		v.Inputs = []hueInput{}
	}
	if v.Uses == nil {
		v.Uses = []hueLamp{}
	}
	if b == nil {
		return v
	}
	s := b.State()
	v.Up, v.Since, v.News = s.Up, s.Since, s.News
	if s.Devices != nil {
		v.Devices = s.Devices
	}
	if s.Lamps != nil {
		v.Lamps = s.Lamps
	}
	named := map[int]bool{}
	for _, in := range v.Inputs {
		named[in.To] = true
	}
	for _, l := range v.Uses {
		named[l.From] = true
	}
	for _, r := range a.proj.Resources {
		t := hueTarget{ID: r.ID, Room: strings.TrimSpace(r.Room), Block: strings.TrimSpace(r.Product), Name: strings.TrimSpace(r.Name)}
		if named[r.ID] {
			v.Names[r.ID] = t
		}
		if named[r.Block] && r.Block != 0 {
			t.ID, t.Name, t.Block = r.Block, t.Block, ""
			v.Names[r.Block] = t
		}
	}
	if s.Err != nil {
		v.Error, v.Text = "away", s.Err.Error()
		if w := hueWord(s.Err); w == "key" || w == "other" {
			v.Error = w
		}
	}
	return v
}

// hueFind looks for bridges in the network.
func (a *App) hueFind(ctx context.Context) any { return hue.Find(ctx) }

func (a *App) hueDo(b []byte) error {
	var r struct {
		Do   string   `json:"do"`
		Host string   `json:"host"`
		To   int      `json:"to"`
		From []string `json:"from"`
		Lamp string   `json:"lamp"`
		On   *bool    `json:"on"`
		Set  hueLamp  `json:"set"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return err
	}
	if r.Do == "switch" { // at once, whatever else is going on
		return a.hueSwitch(r.Lamp, r.On, r.Set)
	}
	h := &a.hue
	h.op.Lock()
	defer h.op.Unlock()
	switch r.Do {
	case "pair":
		host, err := hue.CleanHost(r.Host)
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		ac, err := hue.Pair(ctx, host)
		if err != nil {
			return err
		}
		a.stopHue()
		var gone []hueInput // they follow sensors of another bridge
		if err := a.saveHue(func(s *hueStore) {
			if s.Bridge.ID != ac.ID {
				gone, s.Inputs, s.Lamps = s.Inputs, nil, nil
			}
			s.Bridge = ac
		}); err != nil {
			return err
		}
		for _, in := range gone {
			a.hueRelease(in.To)
		}
		log.Printf("hue: connected to a bridge")
		a.runHue()
	case "forget":
		a.stopHue()
		for _, in := range a.hueInputs() {
			a.hueRelease(in.To)
		}
		if err := os.Remove(filepath.Join(a.storage, hueFile)); err != nil && !os.IsNotExist(err) {
			return err
		}
		h.mu.Lock()
		h.store = hueStore{}
		h.mu.Unlock()
		a.wireLamps()
	case "connect":
		return a.hueConnect(r.To, r.From)
	case "lamp":
		if err := a.hueSetLamp(r.Set); err != nil {
			return err
		}
	case "cut":
		if err := a.hueCutLamp(r.To); err != nil {
			return err
		}
	default:
		return fmt.Errorf("unknown request %q", r.Do)
	}
	a.tellHA()
	a.web.Publish("hue", nil)
	return nil
}
