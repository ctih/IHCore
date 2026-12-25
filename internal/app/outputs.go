package app

import (
	"fmt"
	"sort"
	"time"

	"ihc-fw/internal/engine"
	"ihc-fw/internal/northbound"
	"ihc-fw/internal/project"
)

// ---- output control (GET /api/outputs, POST /api/outputs/set) -------------

// isOutput reports whether a resource can be switched or dimmed (a light, an
// outlet relay).
func isOutput(r project.Resource) bool { return r.Switchable() || r.Dimmable() }

type outItem struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"`
	Addr string `json:"addr"`
	On   bool   `json:"on"`

	Level *int   `json:"level,omitempty"` // percent, dimmers only
	Fault string `json:"fault,omitempty"` // what the dimmer reports
}

type outRoom struct {
	Name  string    `json:"name"`
	Items []outItem `json:"items"`
}

type outputsView struct {
	Count int       `json:"count"`
	On    int       `json:"on"`
	Rooms []outRoom `json:"rooms"`
}

// outputStates reads the current value of the given resource ids on the engine
// goroutine (the engine is not concurrency-safe).
func (a *App) outputStates(ids []int) map[int]engine.Value {
	done := make(chan map[int]engine.Value, 1)
	a.rt.Loop.Submit(func() {
		m := make(map[int]engine.Value, len(ids))
		for _, id := range ids {
			if r := a.rt.Eng.Get(id); r != nil {
				m[id] = r.Value()
			}
		}
		done <- m
	})
	select {
	case m := <-done:
		return m
	case <-time.After(2 * time.Second):
		return map[int]engine.Value{}
	}
}

// outputs builds the Control view: physical outputs grouped by room, each with
// its current on/off state.
func (a *App) outputs() any {
	ids := make([]int, 0, 64)
	for _, r := range a.proj.Resources {
		if isOutput(r) {
			ids = append(ids, r.ID)
		}
	}
	state := a.outputStates(ids)

	v := outputsView{}
	roomIdx := map[string]int{}
	for _, r := range a.proj.Resources {
		if !isOutput(r) {
			continue
		}
		it := outItem{
			ID: r.ID, Name: r.FriendlyName(), Kind: r.Kind, Addr: resourceAddr(r), On: state[r.ID] != engine.Off,
		}
		if r.Dimmable() {
			level := int(state[r.ID])
			it.Level = &level
			if r.Dimmer != 0 && a.Dimmers != nil {
				it.Fault = a.Dimmers.Fault(r.Dimmer)
			}
		}
		ri, ok := roomIdx[r.Room]
		if !ok {
			ri = len(v.Rooms)
			roomIdx[r.Room] = ri
			v.Rooms = append(v.Rooms, outRoom{Name: r.Room})
		}
		v.Rooms[ri].Items = append(v.Rooms[ri].Items, it)
		v.Count++
		if it.On {
			v.On++
		}
	}
	return v
}

// setOutput drives one physical output on or off, or a dimmer to a level (percent;
// nil = full light for "on"), on the engine goroutine (which pushes the change to
// the hardware driver and republishes HA state).
func (a *App) setOutput(id int, on bool, level *int) error {
	r, ok := a.proj.ByID(id)
	if !ok || !isOutput(*r) {
		return fmt.Errorf("resource %d is not a controllable output", id)
	}
	v := engine.Off
	switch {
	case !on:
	case !r.Dimmable():
		v = engine.On
	case level == nil:
		v = 100
	default:
		v = engine.Value(min(max(*level, 0), 100))
	}
	a.rt.Loop.Submit(func() { a.rt.Eng.Request(id, v) })
	return nil
}

// publishOutputEvents registers a listener on every controllable output so that
// a state change from any source (a physical button, a schedule, Home Assistant
// or the web toggle) is pushed to the browser over SSE immediately, instead of
// waiting for the next poll. Listeners fire on the engine goroutine; Publish is
// a non-blocking fan-out, so this never stalls the loop.
func (a *App) publishOutputEvents() {
	for _, r := range a.proj.Resources {
		if !isOutput(r) {
			continue
		}
		id := r.ID
		res := a.rt.Eng.Get(id)
		if res == nil {
			continue
		}
		res.OnChange(func(rr *engine.Resource) {
			ev := map[string]any{"id": id, "on": rr.Value() != engine.Off}
			if rr.Kind == engine.LightLevel {
				ev["level"] = int(rr.Value())
			}
			a.web.Publish("output", ev)
		})
	}
}

// ---- Home Assistant exposure (GET /api/ha/entities, POST /api/ha/expose) --

type haEntity struct {
	ID        int    `json:"id"`
	Name      string `json:"name"`
	Room      string `json:"room"`
	Kind      string `json:"kind"`
	Component string `json:"component"` // switch | binary_sensor | light | sensor
	Class     string `json:"class,omitempty"`
	Exposed   bool   `json:"exposed"`
}

type haEntitiesView struct {
	Total    int        `json:"total"`
	Exposed  int        `json:"exposed"`
	MQTT     bool       `json:"mqtt"` // whether a broker is configured
	Entities []haEntity `json:"entities"`
}

// haEntities lists every resource the bridge can expose, with its current
// include/exclude state, sorted by room then name.
func (a *App) haEntities() any {
	a.mu.Lock()
	exclude := a.cfg.HAExcludeSet()
	hasMQTT := a.cfg.HasMQTT()
	a.mu.Unlock()

	v := haEntitiesView{MQTT: hasMQTT}
	for _, r := range a.proj.Resources {
		e, ok := northbound.EntityFor(r)
		if !ok {
			continue
		}
		exposed := !exclude[r.ID]
		v.Entities = append(v.Entities, haEntity{
			ID: r.ID, Name: r.FriendlyName(), Room: r.Room, Kind: r.Kind,
			Component: e.Component, Class: e.Class, Exposed: exposed,
		})
		v.Total++
		if exposed {
			v.Exposed++
		}
	}
	sort.SliceStable(v.Entities, func(i, j int) bool {
		if v.Entities[i].Room != v.Entities[j].Room {
			return v.Entities[i].Room < v.Entities[j].Room
		}
		return v.Entities[i].Name < v.Entities[j].Name
	})
	return v
}

// haSetExpose includes or excludes one entity from Home Assistant: it updates and
// persists the exclude set, then applies it live to the running bridge (which
// republishes or removes the entity's discovery). No reconnect needed.
func (a *App) haSetExpose(id int, expose bool) error {
	r, ok := a.proj.ByID(id)
	if ok {
		_, ok = northbound.EntityFor(*r)
	}
	if !ok {
		return fmt.Errorf("resource %d is not an exposable entity", id)
	}

	a.mu.Lock()
	set := a.cfg.HAExcludeSet()
	if expose {
		delete(set, id)
	} else {
		set[id] = true
	}
	a.cfg.SetHAExcludeSet(set)
	var saveErr error
	if a.cfgPath != "" {
		saveErr = a.cfg.Save(a.cfgPath)
	}
	nb := a.nb
	a.mu.Unlock()

	if saveErr != nil {
		return fmt.Errorf("save config: %w", saveErr)
	}
	if nb != nil {
		nb.SetExcluded(set)
	}
	return nil
}
