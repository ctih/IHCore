package app

import (
	"fmt"

	"ihc-fw/internal/engine"
	"ihc-fw/internal/rs485"
)

// Dimmers is what the app uses of the RS485 line (rs485.Adapter); the light levels
// themselves go through the drivers.
type Dimmers interface {
	Start(channels []rs485.Channel)
	RecallScene(num int)
	StoreScene(num int)
	DimScene(num int, up bool)
	StopScene(num int)
	Fault(channel int) string
}

// startDimmers tells the dimmers what the project wants of them, and hands scenes
// over to them: they remember their own levels and fade by themselves.
func (a *App) startDimmers() {
	var chans []rs485.Channel
	at := map[int]int{} // light level resource -> index in chans
	for _, d := range a.proj.LEDDimmers {
		at[d.Level] = len(chans)
		c := rs485.Channel{ID: d.Channel, Name: d.Name, Sync: d.Sync, Settings: rs485.Settings{
			Min: d.Min, Max: d.Max, FadeUp: d.FadeUp, FadeDown: d.FadeDown, Rate: d.Rate,
		}}
		switch d.LoadMode {
		case "rc":
			c.Settings.LoadMode = 1
		case "rl":
			c.Settings.LoadMode = 2
		}
		chans = append(chans, c)
	}
	for num, s := range a.proj.DimmerScenes() {
		if num > 255 {
			break // the dimmers know no higher number
		}
		for _, v := range s.Values {
			level := int(v.Value)
			if stored, ok := a.rt.Eng.SceneValue(s.Scene, v.ID); ok {
				level = int(stored) // someone stored the scene anew
			}
			c := &chans[at[v.Target]]
			c.Scenes = append(c.Scenes, rs485.Scene{Num: num, Level: level, Ramp: v.Ramp, Delay: v.Delay})
		}
		num := num
		a.rt.Eng.OnScene(s.Scene, func(v engine.Value) { a.dimmerScene(num, v) })
	}
	a.Dimmers.Start(chans)
}

func (a *App) dimmerScene(num int, v engine.Value) {
	what := ""
	switch v {
	case engine.SceneRecall:
		what = "recall"
		a.Dimmers.RecallScene(num)
	case engine.SceneStore:
		what = "store"
		a.Dimmers.StoreScene(num)
	case engine.SceneIncrease, engine.SceneDecrease:
		what = "dim"
		a.Dimmers.DimScene(num, v == engine.SceneIncrease)
	case engine.SceneStop:
		what = "stop"
		a.Dimmers.StopScene(num)
	}
	a.ioRec.Record("out", "rs485", fmt.Sprintf("scene %d", num), what)
}
