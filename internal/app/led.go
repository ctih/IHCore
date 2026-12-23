package app

import (
	"sync"
	"time"

	"ihc-fw/internal/led"
	"ihc-fw/internal/netcfg"
)

// ledState tracks what has been applied to each LED so the controller only writes
// sysfs when a steady state actually changes.
type ledState struct {
	mu      sync.Mutex
	applied map[string]string
}

const ledEvalInterval = 3 * time.Second

// startLED launches the LED controller: it applies the configured per-LED
// functions and keeps the dynamic ones (health/alarm/pairing) in step.
func (a *App) startLED() {
	a.led = &ledState{applied: map[string]string{}}
	a.ledStop = make(chan struct{})
	a.evalLEDs()
	go a.ledLoop(a.ledStop)
}

func (a *App) ledLoop(stop chan struct{}) {
	t := time.NewTicker(ledEvalInterval)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			a.evalLEDs()
		}
	}
}

func (a *App) ledFuncs() (green, red, blue string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg.LEDGreen, a.cfg.LEDRed, a.cfg.LEDBlue
}

// evalLEDs recomputes and applies each LED's current state.
func (a *App) evalLEDs() {
	if a.led == nil {
		return
	}
	g, r, b := a.ledFuncs()
	a.applyLED(led.Green, g)
	a.applyLED(led.Red, r)
	a.applyLED(led.Blue, b)
}

func (a *App) applyLED(name, fn string) {
	token, do := a.resolveLED(name, fn)
	a.led.mu.Lock()
	changed := a.led.applied[name] != token
	a.led.applied[name] = token
	a.led.mu.Unlock()
	if changed && do != nil {
		_ = do()
	}
}

// resolveLED maps a function name to a steady-state token and the action that
// realizes it. Tokens let applyLED dedupe repeated writes.
func (a *App) resolveLED(name, fn string) (string, func() error) {
	switch fn {
	case "off":
		return "off", func() error { return led.Set(name, false) }
	case "on":
		return "on", func() error { return led.Set(name, true) }
	case "blink":
		return "blink", func() error { return led.Blink(name, 500, 500) }
	case "heartbeat":
		return "hb", func() error { return led.Heartbeat(name) }
	case "health":
		if a.healthy() {
			return "health-on", func() error { return led.Set(name, true) }
		}
		return "health-blink", func() error { return led.Blink(name, 200, 1300) }
	case "wireless_alarm":
		if a.wirelessAlarm() {
			return "alarm-on", func() error { return led.Set(name, true) }
		}
		return "alarm-off", func() error { return led.Set(name, false) }
	case "wireless_pairing", "wireless_activity":
		if a.pairingActive() {
			return "pair", func() error { return led.Blink(name, 150, 150) }
		}
		return "idle", func() error { return led.Set(name, false) }
	case "identify":
		return "identify", func() error { return led.Blink(name, 120, 120) }
	default:
		return "off", func() error { return led.Set(name, false) }
	}
}

// ledEffect maps an LED function to the visual effect the dashboard twin should
// show for it right now: "off", "on", "blink" (slow), "fast" (fast blink) or
// "heartbeat". It reuses resolveLED so dynamic functions (health/alarm/pairing)
// reflect real state. The action closure is discarded, so the LED-class name is
// irrelevant here. Caller must NOT hold a.mu (health/alarm checks re-lock it).
func (a *App) ledEffect(fn string) string {
	token, _ := a.resolveLED("", fn)
	switch token {
	case "on", "health-on", "alarm-on":
		return "on"
	case "blink", "health-blink":
		return "blink"
	case "pair", "identify":
		return "fast"
	case "hb":
		return "heartbeat"
	default: // "off", "idle", "alarm-off"
		return "off"
	}
}

// ledActivity flashes the blue LED on a wireless event when blue is in activity
// mode and not currently pairing.
func (a *App) ledActivity() {
	_, _, b := a.ledFuncs()
	if b == "wireless_activity" && !a.pairingActive() {
		_ = led.Flash(led.Blue, 60)
	}
}

func (a *App) pairingActive() bool { return a.wl != nil && a.wl.Pairing() }

func (a *App) wirelessAlarm() bool {
	a.mu.Lock()
	hrs := a.cfg.LEDOfflineHours
	a.mu.Unlock()
	return a.wlReg.anyAlarm(hrs, a.wirelessDimmers())
}

// healthy reports whether the controller is in a good state: the clock has been
// synced at least once and there is a working default route.
func (a *App) healthy() bool {
	a.mu.Lock()
	ok := a.clockOK
	a.mu.Unlock()
	if !ok {
		return false
	}
	st, err := netcfg.ReadStatus("")
	return err == nil && st.HasDefaultRoute
}

// ledReapply is called after the LED config changes so the new functions take
// effect immediately (not on the next tick).
func (a *App) ledReapply() {
	if a.led == nil {
		return
	}
	a.led.mu.Lock()
	a.led.applied = map[string]string{}
	a.led.mu.Unlock()
	a.evalLEDs()
}
