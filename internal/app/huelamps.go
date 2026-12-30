package app

import (
	"errors"
	"log"
	"maps"
	"slices"
	"strings"
	"time"

	"ihc-fw/internal/engine"
	"ihc-fw/internal/hue"
	"ihc-fw/internal/project"
)

// The other direction of huelink.go: the logic controls the lamps of the bridge.

// hueLamp connects a lamp, or all lamps of a room, with the logic.
type hueLamp struct {
	ID   int    `json:"id"`
	Lamp string `json:"lamp"`
	Mode string `json:"mode"`
	From int    `json:"from"` // the resource, or the function block for lampBlock

	// How it is switched on; without these as it was before.
	Level  int    `json:"level,omitempty"`
	Mirek  int    `json:"mirek,omitempty"`
	Color  string `json:"color,omitempty"`
	Effect string `json:"effect,omitempty"`
	Scene  string `json:"scene,omitempty"`

	OneWay bool        `json:"oneway,omitempty"` // lampFollow: the output does not follow the lamp
	Dir    string      `json:"dir,omitempty"`    // lampButton: "up" or "down" for a button that does only that
	Levels map[int]int `json:"levels,omitempty"` // lampBlock: the light of each scene of the block
}

// What a connection does.
const (
	lampFollow = "follow" // the lamp is like an output, and the output like the lamp
	lampButton = "button" // a short press switches, holding dims
	lampStart  = "start"  // a press or an output that goes ON sets the lamp; nothing switches it off
	lampBlock  = "block"  // the lamp is the dimmer of a dimmer block
)

// holdAfter is how long a button is down before it dims.
const holdAfter = 400 * time.Millisecond

// levelSlack: a dimmer block takes a level that changes by itself for a change by hand, and
// then keeps the light on for longer. So a lamp of a room that lags behind, or a rounding,
// must not reach it.
const levelSlack = 5

// hueWire is what is connected in the engine. Only the loop uses it.
type hueWire struct {
	cut    []func() // takes the listeners away again
	lamps  []*hueLamp
	levels map[int]int       // lampBlock: id of the level input, by connection
	soon   map[int]*bool     // lampBlock: a direction to dim in after this run of the logic, by connection
	dims   map[int]time.Time // lampBlock: it has been dimming since then, by connection
	quiet  map[int]bool      // lampBlock: the block does not know the lamp yet since the start, by connection
	exact  map[int]bool      // lampBlock: the next level counts even if it is almost the last one, by connection
	taking int               // the resource that gets the state of a lamp right now; it is not sent back
	taken  engine.Value
}

// wireLamps connects the lamps anew, after the logic has started: what it does at power-up
// switches no lamp.
func (a *App) wireLamps() {
	h := &a.hue
	a.rt.Do(func() {
		h.mu.Lock()
		b, lamps := h.bridge, slices.Clone(h.store.Lamps)
		h.mu.Unlock()
		w := &h.wire
		for _, f := range w.cut {
			f()
		}
		first := w.levels == nil // since the program has started
		*w = hueWire{levels: map[int]int{}, soon: map[int]*bool{}, dims: map[int]time.Time{}, quiet: map[int]bool{}, exact: map[int]bool{}}
		if b == nil {
			return
		}
		for i := range lamps {
			l := lamps[i]
			l.Levels = maps.Clone(l.Levels)
			w.lamps = append(w.lamps, &l)
			w.quiet[l.ID] = first
			a.wireLamp(b, &l)
		}
		a.takeLamps(b)
	})
}

func (a *App) wireLamp(b *hue.Bridge, l *hueLamp) {
	w, eng := &a.hue.wire, a.rt.Eng
	r := eng.Get(l.From)
	listen := func(fn func(*engine.Resource)) {
		if r != nil {
			w.cut = append(w.cut, r.OnChange(fn))
		}
	}
	switch l.Mode {
	case lampFollow:
		listen(func(r *engine.Resource) {
			v := r.Value()
			if w.taking == r.ID && w.taken == v {
				return
			}
			c := hue.Command{On: hue.Off}
			switch {
			case v <= 0:
			case r.Kind == engine.LightLevel:
				if now, _ := b.Lamp(l.Lamp); now.On {
					c = hue.Command{Level: float64(v)}
				} else {
					c = l.lit()
					c.Scene, c.Level = "", float64(v)
				}
			default:
				c = l.lit()
			}
			_ = b.Set(l.Lamp, c)
		})
	case lampStart:
		if r != nil && r.Kind == engine.Scene {
			w.cut = append(w.cut, eng.OnScene(r.ID, func(v engine.Value) {
				if v == engine.SceneRecall {
					_ = b.Set(l.Lamp, l.lit())
				}
			}))
			return
		}
		listen(func(r *engine.Resource) {
			if r.Value() == engine.On {
				_ = b.Set(l.Lamp, l.lit())
			}
		})
	case lampButton:
		p := &lampPress{a: a, b: b, l: l}
		listen(func(r *engine.Resource) { p.turn(r.Value() == engine.On) })
	case lampBlock:
		for _, r := range a.proj.Resources {
			if r.Block != l.From {
				continue
			}
			switch {
			case r.Part == project.Outputs && r.Kind == "resource_scene":
				id := r.ID
				w.cut = append(w.cut, eng.OnScene(id, func(v engine.Value) { a.lampScene(b, l, id, v) }))
			case r.Part == project.Inputs && r.Kind == "resource_light_level" && !a.linkedInputs()[r.ID]:
				w.levels[l.ID] = r.ID
			}
		}
	}
}

// lit is how the lamp is switched on.
func (l *hueLamp) lit() hue.Command {
	return hue.Command{On: hue.Lit, Level: float64(l.Level), Mirek: l.Mirek, Color: l.Color, Effect: l.Effect, Scene: l.Scene}
}

// lampScene does what a dimmer block wants of its dimmer.
func (a *App) lampScene(b *hue.Bridge, l *hueLamp, scene int, v engine.Value) {
	w := &a.hue.wire
	switch v {
	case engine.SceneRecall:
		delete(w.dims, l.ID)
		c := hue.Command{On: hue.Off}
		if n := l.Levels[scene]; n > 0 {
			c = l.lit()
			c.Level = float64(n)
		}
		_ = b.Set(l.Lamp, c)
	case engine.SceneStore:
		now, ok := b.Lamp(l.Lamp)
		if !ok {
			return
		}
		n := 0
		if now.On {
			n = now.Level
		}
		if l.Levels[scene] == n {
			return
		}
		if l.Levels == nil {
			l.Levels = map[int]int{}
		}
		l.Levels[scene] = n
		go func() { // writing takes a while
			err := a.saveHue(func(s *hueStore) {
				for i := range s.Lamps {
					if s.Lamps[i].ID == l.ID && s.Lamps[i].From == l.From {
						m := maps.Clone(s.Lamps[i].Levels)
						if m == nil {
							m = map[int]int{}
						}
						m[scene] = n
						s.Lamps[i].Levels = m
					}
				}
			})
			if err != nil {
				log.Printf("hue: %v", err)
			}
		}()
	case engine.SceneIncrease, engine.SceneDecrease:
		// Blocks switch by hand with a start and a stop at once, like a short press on the
		// dimmer itself. So wait whether the stop comes in the same run.
		up := v == engine.SceneIncrease
		w.soon[l.ID] = &up
		go a.rt.Do(func() {
			if w.soon[l.ID] == &up {
				delete(w.soon, l.ID)
				w.dims[l.ID] = time.Now()
				_ = b.Dim(l.Lamp, up)
			}
		})
	case engine.SceneStop:
		up := w.soon[l.ID]
		delete(w.soon, l.ID)
		if _, dims := w.dims[l.ID]; up == nil || dims { // some blocks end dimming with a start and a stop too
			delete(w.dims, l.ID)
			w.exact[l.ID] = true
			b.StopDim(l.Lamp)
			return
		}
		if !*up {
			_ = b.Set(l.Lamp, hue.Command{On: hue.Off})
		} else if now, _ := b.Lamp(l.Lamp); !now.On {
			c := l.lit()
			c.Level = 0 // the last one
			_ = b.Set(l.Lamp, c)
		}
	}
}

// lampPress follows a push button that switches and dims a lamp. Only the loop uses it.
type lampPress struct {
	a       *App
	b       *hue.Bridge
	l       *hueLamp
	n       int // counts presses and releases
	down    bool
	dimming bool
	up      bool // the last direction
}

func (p *lampPress) turn(on bool) {
	if on == p.down {
		return
	}
	p.n++
	p.down = on
	if on {
		n := p.n
		time.AfterFunc(holdAfter, func() {
			p.a.rt.Do(func() {
				if p.n == n {
					p.hold()
				}
			})
		})
		return
	}
	if p.dimming {
		p.dimming = false
		p.b.StopDim(p.l.Lamp)
		return
	}
	now, _ := p.b.Lamp(p.l.Lamp)
	c := p.l.lit()
	if p.l.Dir == "down" || p.l.Dir == "" && now.On {
		c = hue.Command{On: hue.Off}
	}
	_ = p.b.Set(p.l.Lamp, c)
}

func (p *lampPress) hold() {
	now, ok := p.b.Lamp(p.l.Lamp)
	if !ok || !now.Dims {
		return // it counts as a short press then
	}
	switch {
	case p.l.Dir != "":
		p.up = p.l.Dir == "up"
	case !now.On || now.Level <= 1:
		p.up = true
	case now.Level >= 99:
		p.up = false
	default:
		p.up = !p.up
	}
	p.dimming = true
	_ = p.b.Dim(p.l.Lamp, p.up)
}

// takeLamps gives the logic the state of the lamps: they can be switched in the Hue app too.
// Call it on the loop.
func (a *App) takeLamps(b *hue.Bridge) {
	w, eng := &a.hue.wire, a.rt.Eng
	state := map[int]engine.Value{} // of several lamps the brightest
	for _, l := range w.lamps {
		id := l.From
		if l.Mode == lampBlock {
			id = w.levels[l.ID]
		}
		r := eng.Get(id)
		if r == nil || l.OneWay || l.Mode != lampFollow && l.Mode != lampBlock {
			continue
		}
		now, ok := b.Lamp(l.Lamp)
		if !ok || !now.Reachable {
			continue
		}
		// An IHC dimmer tells its level when the dimming has ended, and the blocks count on
		// it. The time is for one that never says stop.
		if time.Since(w.dims[l.ID]) < b.T.Dim+b.T.Settle {
			continue
		}
		v := engine.Off
		switch {
		case !now.On:
		case r.Kind == engine.LightLevel:
			v = engine.Value(now.Level)
		default:
			v = engine.On
		}
		state[id] = max(state[id], v)
	}
	for _, l := range w.lamps { // in the order of the list
		id := l.From
		if l.Mode == lampBlock {
			id = w.levels[l.ID]
		}
		v, ok := state[id]
		if !ok || eng.Get(id).Value() == v {
			continue
		}
		delete(state, id)
		w.taking, w.taken = id, v
		if l.Mode == lampBlock {
			old, quiet, exact := eng.Get(id).Value(), w.quiet[l.ID], w.exact[l.ID]
			delete(w.quiet, l.ID)
			delete(w.exact, l.ID)
			switch {
			case quiet: // like the last level of an IHC dimmer after a restart
				eng.TakeBack(id, v)
			case exact || v == 0 || old == 0 || max(v-old, old-v) > levelSlack:
				eng.Request(id, v)
			}
		} else {
			eng.TakeBack(id, v)
		}
		w.taking = 0
	}
}

// ---- web page

// hueSource is something of the project that can control a lamp.
type hueSource struct {
	ID    int    `json:"id"`
	Room  string `json:"room"`
	Block string `json:"block"`
	Name  string `json:"name"`
	Kind  string `json:"kind"` // button, output, level, scene
	Used  bool   `json:"used"` // the project uses this button already
}

// hueBlock is a function block that a lamp can be the dimmer of.
type hueBlock struct {
	ID     int             `json:"id"`
	Room   string          `json:"room"`
	Name   string          `json:"name"`
	Scenes []hueBlockScene `json:"scenes"`
	Used   bool            `json:"used"` // it has a dimmer already
}

type hueBlockScene struct {
	ID    int    `json:"id"`
	Name  string `json:"name"`
	Level int    `json:"level"` // a guess from its name
}

// huePoints is what the dialogs of the page choose from.
type huePoints struct {
	Inputs  []hueTarget `json:"inputs"`
	Sources []hueSource `json:"sources"`
	Blocks  []hueBlock  `json:"blocks"`
}

func (a *App) huePoints() any {
	p := huePoints{Inputs: a.hueTargets(), Sources: a.hueSources(), Blocks: a.hueBlocks()}
	if p.Blocks == nil {
		p.Blocks = []hueBlock{}
	}
	return p
}

func (a *App) hueSources() []hueSource {
	used, all := map[int]bool{}, []hueSource{}
	for _, l := range a.proj.Links {
		if l.Kind == "link_from_resource" {
			used[l.Owner] = true
		}
	}
	for _, r := range a.proj.Resources {
		s := hueSource{ID: r.ID, Room: strings.TrimSpace(r.Room), Block: strings.TrimSpace(r.Product), Name: strings.TrimSpace(r.Name)}
		switch {
		case r.Physical() && (r.Kind == "dataline_input" || r.Kind == "airlink_input"):
			s.Kind, s.Used = "button", used[r.ID]
		case r.Switchable(), r.Part == project.Outputs && r.Kind == "resource_output":
			s.Kind = "output"
		case r.Dimmable(), r.Part == project.Outputs && r.Kind == "resource_light_level":
			s.Kind = "level"
		case r.Part == project.Outputs && r.Kind == "resource_scene":
			s.Kind = "scene"
		default:
			continue
		}
		all = append(all, s)
	}
	return all
}

// hueBlocks lists the function blocks that control a dimmer: they have scenes for it and
// want to know its level.
func (a *App) hueBlocks() []hueBlock {
	linked := a.linkedInputs()
	var all []hueBlock
	at, level := map[int]int{}, map[int]bool{}
	for _, r := range a.proj.Resources {
		if r.Block == 0 {
			continue
		}
		i, ok := at[r.Block]
		if !ok {
			i = len(all)
			at[r.Block] = i
			all = append(all, hueBlock{ID: r.Block, Room: strings.TrimSpace(r.Room), Name: strings.TrimSpace(r.Product)})
		}
		switch {
		case r.Part == project.Outputs && r.Kind == "resource_scene":
			n := strings.TrimSpace(r.Name)
			all[i].Scenes = append(all[i].Scenes, hueBlockScene{r.ID, n, guessLevel(n)})
		case r.Part == project.Inputs && r.Kind == "resource_light_level":
			level[r.Block] = true
			all[i].Used = all[i].Used || linked[r.ID]
		}
	}
	return slices.DeleteFunc(all, func(b hueBlock) bool { return !level[b.ID] || len(b.Scenes) == 0 })
}

func guessLevel(name string) int {
	name = strings.ToLower(name)
	for _, w := range []struct {
		word  string
		level int
	}{{"sluk", 0}, {"off", 0}, {"lav", 20}, {"low", 20}} {
		if strings.Contains(name, w.word) {
			return w.level
		}
	}
	return 100
}

var (
	errNoLamp   = errors.New("the bridge does not have this lamp")
	errNoSource = errors.New("this is not in the project")
	errSettings = errors.New("the settings do not fit this lamp")
)

// hueSetLamp stores a connection of a lamp: a new one with ID 0, or a changed one.
func (a *App) hueSetLamp(l hueLamp) error {
	h := &a.hue
	h.mu.Lock()
	b, old := h.bridge, slices.Clone(h.store.Lamps)
	h.mu.Unlock()
	if b == nil {
		return errNoHue
	}
	lamp, ok := b.Lamp(l.Lamp)
	if !ok {
		return errNoLamp
	}
	fits := func(kinds ...string) bool {
		return slices.ContainsFunc(a.hueSources(), func(s hueSource) bool { return s.ID == l.From && slices.Contains(kinds, s.Kind) })
	}
	switch l.Mode {
	case lampFollow:
		ok = fits("output", "level")
	case lampButton:
		ok = fits("button")
	case lampStart:
		ok = fits("button", "output", "scene")
	case lampBlock:
		blocks := a.hueBlocks()
		i := slices.IndexFunc(blocks, func(x hueBlock) bool { return x.ID == l.From })
		if ok = i >= 0; ok {
			levels := map[int]int{}
			for _, s := range blocks[i].Scenes {
				n, set := l.Levels[s.ID]
				if !set {
					n = s.Level
				}
				levels[s.ID] = min(max(n, 0), 100)
			}
			l.Levels = levels
		}
	default:
		ok = false
	}
	if !ok {
		return errNoSource
	}
	switch {
	case l.Level < 0 || l.Level > 100 || l.Level > 0 && !lamp.Dims,
		l.Mirek < 0 || l.Mirek > 0 && lamp.White == nil,
		l.Color != "" && (!lamp.Colors || !hue.ValidColor(l.Color)),
		l.Effect != "" && !slices.Contains(lamp.Effects, l.Effect),
		l.Scene != "" && !slices.ContainsFunc(lamp.Scenes, func(s hue.Scene) bool { return s.ID == l.Scene }),
		l.Dir != "" && l.Dir != "up" && l.Dir != "down",
		l.Mode == lampStart && l.Level == 0 && l.Mirek == 0 && l.Color == "" && l.Effect == "" && l.Scene == "":
		return errSettings
	}
	if l.Mode != lampBlock {
		l.Levels = nil
	}
	if l.Mode != lampButton {
		l.Dir = ""
	}
	i := slices.IndexFunc(old, func(x hueLamp) bool { return x.ID == l.ID })
	if i < 0 {
		l.ID = 1
		for _, x := range old {
			l.ID = max(l.ID, x.ID+1)
		}
	}
	if err := a.saveHue(func(s *hueStore) {
		if i < 0 {
			s.Lamps = append(s.Lamps, l)
			return
		}
		for i := range s.Lamps {
			if s.Lamps[i].ID == l.ID {
				s.Lamps[i] = l
			}
		}
	}); err != nil {
		return err
	}
	a.wireLamps()
	a.tellHA()
	return nil
}

func (a *App) hueCutLamp(id int) error {
	if err := a.saveHue(func(s *hueStore) {
		s.Lamps = slices.DeleteFunc(s.Lamps, func(l hueLamp) bool { return l.ID == id })
	}); err != nil {
		return err
	}
	a.wireLamps()
	a.tellHA()
	return nil
}

// hueSwitch switches a lamp from the page.
func (a *App) hueSwitch(id string, on *bool, l hueLamp) error {
	h := &a.hue
	h.mu.Lock()
	b := h.bridge
	h.mu.Unlock()
	if b == nil {
		return errNoHue
	}
	c := l.lit()
	c.On = on
	if l.Color != "" && !hue.ValidColor(l.Color) || l.Level < 0 || l.Level > 100 {
		return errSettings
	}
	if (l.Mirek > 0 || l.Color != "" || l.Effect != "") && on == nil {
		c.On = hue.Lit
	}
	return b.Set(id, c)
}
