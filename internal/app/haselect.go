package app

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"ihc-fw/internal/devices"
	"ihc-fw/internal/northbound"
	"ihc-fw/internal/project"
)

// What Home Assistant gets (GET /api/ha/entities, POST /api/ha/expose, /api/ha/usual).

type haEntity struct {
	ID        int    `json:"id"`
	Name      string `json:"name"`  // with the room and the product
	Label     string `json:"label"` // in Home Assistant, within the room
	Room      string `json:"room"`
	Component string `json:"component"` // switch | binary_sensor | light | sensor
	Class     string `json:"class,omitempty"`
	Usual     bool   `json:"usual"`
	Exposed   bool   `json:"exposed"`
	Block     bool   `json:"block,omitempty"` // a variable of a function block
}

type haEntitiesView struct {
	Total   int  `json:"total"`
	Exposed int  `json:"exposed"`
	MQTT    bool `json:"mqtt"` // whether a broker is configured
	// Connected reports whether the broker has accepted the controller.
	Connected bool       `json:"connected"`
	Entities  []haEntity `json:"entities"`
}

// haVariable is a variable of a function block that Home Assistant can get.
type haVariable struct {
	ID      int    `json:"id"`
	Room    string `json:"room"`
	Block   string `json:"block"`
	Name    string `json:"name"`
	Part    string `json:"part"`   // input | output | flag
	Hue     bool   `json:"hue"`    // a Hue Bridge drives it
	Linked  bool   `json:"linked"` // something in the project drives it
	Exposed bool   `json:"exposed"`
}

// haSelection is what the settings say. Call it with a.mu held.
func (a *App) haSelection() northbound.Selection {
	return northbound.Selection{All: a.cfg.HAAll, Choice: a.cfg.HAChoices()}
}

// haAll returns everything that Home Assistant can get.
func (a *App) haAll() []northbound.Entity {
	return northbound.Entities(a.homeResources(), a.hueDriven())
}

// haEntities lists everything that Home Assistant can get and whether it does, sorted by
// room, with the usual devices first. Of the variables of function blocks, only those that
// it gets are in the list; haBlocks has them all.
func (a *App) haEntities() any {
	a.mu.Lock()
	sel, mqtt, up := a.haSelection(), a.cfg.HasMQTT(), a.mq != nil
	a.mu.Unlock()

	v := haEntitiesView{MQTT: mqtt, Connected: up, Entities: []haEntity{}}
	in := map[int]project.Resource{}
	for _, r := range a.proj.Resources {
		in[r.ID] = r
	}
	for _, e := range a.haAll() {
		r := in[e.ID]
		h := haEntity{ID: e.ID, Name: r.FriendlyName(), Label: e.Name, Room: e.Room, Component: e.Component,
			Class: e.Class, Usual: e.Device.Usual(), Exposed: sel.Has(e), Block: e.Part != ""}
		if h.Block && !h.Exposed {
			continue
		}
		if e.Device.Class == devices.Fan {
			h.Class = devices.Fan
		}
		v.Entities = append(v.Entities, h)
		v.Total++
		if h.Exposed {
			v.Exposed++
		}
	}
	sort.SliceStable(v.Entities, func(i, j int) bool {
		x, y := v.Entities[i], v.Entities[j]
		if x.Room != y.Room {
			return x.Room < y.Room
		}
		if x.Usual != y.Usual {
			return x.Usual
		}
		return x.Label < y.Label
	})
	return v
}

// haBlocks lists the variables of function blocks that Home Assistant can get, in the order
// of the project.
func (a *App) haBlocks() any {
	a.mu.Lock()
	sel := a.haSelection()
	a.mu.Unlock()
	in, linked, hue := map[int]project.Resource{}, a.linkedInputs(), a.hueDriven()
	for _, r := range a.proj.Resources {
		in[r.ID] = r
	}
	all := []haVariable{}
	for _, e := range a.haAll() {
		if e.Part == "" {
			continue
		}
		r, part := in[e.ID], "flag"
		switch {
		case r.Kind == "resource_flag":
		case e.Part == project.Inputs:
			part = "input"
		default:
			part = "output"
		}
		all = append(all, haVariable{ID: e.ID, Room: e.Room, Block: strings.TrimSpace(r.Product), Name: strings.TrimSpace(r.Name),
			Part: part, Hue: hue[e.ID], Linked: part == "input" && linked[e.ID], Exposed: sel.Has(e)})
	}
	return all
}

// haSetExpose turns one entity on or off for Home Assistant. It is stored and applied to
// the running bridge at once.
func (a *App) haSetExpose(id int, expose bool) error {
	for _, e := range a.haAll() {
		if e.ID != id {
			continue
		}
		return a.haSelect(func(sel *northbound.Selection) {
			delete(sel.Choice, id)
			if sel.Has(e) != expose {
				sel.Choice[id] = expose
			}
		})
	}
	return fmt.Errorf("resource %d is not something Home Assistant can use", id)
}

// haUsual takes everything out of Home Assistant that is not usual there. What the user
// turned off stays off.
func (a *App) haUsual() error {
	return a.haSelect(func(sel *northbound.Selection) {
		sel.All = false
		for id, on := range sel.Choice {
			if on {
				delete(sel.Choice, id)
			}
		}
	})
}

func (a *App) haSelect(change func(*northbound.Selection)) error {
	a.mu.Lock()
	sel := a.haSelection()
	change(&sel)
	a.cfg.HAAll = sel.All
	a.cfg.SetHAChoices(sel.Choice)
	var err error
	if a.cfgPath != "" {
		err = a.cfg.Save(a.cfgPath)
	}
	nb := a.nb
	a.mu.Unlock()
	if err != nil {
		return fmt.Errorf("save config: %w", err)
	}
	if nb != nil {
		nb.SetSelection(sel)
	}
	return nil
}

// homeResources returns what can matter outside the logic.
func (a *App) homeResources() (rs []project.Resource) {
	for _, r := range a.proj.Resources {
		if r.Physical() || r.Measure != 0 || r.Block != 0 {
			rs = append(rs, r)
		}
	}
	return rs
}

// ---- what was announced ----------------------------------------------------

func (a *App) announcedFile() string { return filepath.Join(a.storage, "ha.json") }

// loadAnnounced returns the device in Home Assistant that every entity was on last, nil
// if that is not known.
func (a *App) loadAnnounced() (m map[int]string) {
	if b, err := os.ReadFile(a.announcedFile()); err == nil {
		_ = json.Unmarshal(b, &m)
	}
	return m
}

func (a *App) saveAnnounced(m map[int]string) {
	b, _ := json.Marshal(m)
	if err := os.WriteFile(a.announcedFile(), b, 0o644); err != nil {
		log.Printf("mqtt: %v", err)
	}
}
