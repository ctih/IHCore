// Package led drives the controller's three front-panel GPIO status LEDs through
// the standard Linux LED class (/sys/class/leds/<name>/...), driver leds-gpio.
//
// They are GPIO, not PWM: brightness is effectively on/off (any non-zero = on),
// so there is NO fading. The available effects are solid on/off, blink (via the
// kernel "timer" trigger with delay_on/delay_off) and a double-pulse "heartbeat"
// (the kernel "heartbeat" trigger). See memory ihc-daemon / the LED investigation.
//
// This file holds the OS-independent helpers so it builds and unit-tests on any
// platform; the sysfs writes live in led_linux.go with no-op stubs in led_other.go.
package led

import "path/filepath"

// LED class names (one directory each under sysBase).
const (
	Green = "power-green"
	Red   = "led-red"
	Blue  = "led-blue"
)

// sysBase is the Linux LED class root; a var so tests can read it.
var sysBase = "/sys/class/leds"

// Names lists the LEDs this package controls.
var Names = []string{Green, Red, Blue}

// Valid reports whether name is one of the known LEDs.
func Valid(name string) bool {
	for _, n := range Names {
		if n == name {
			return true
		}
	}
	return false
}

// path returns the sysfs attribute path for an LED, e.g.
// /sys/class/leds/power-green/brightness.
func path(name, attr string) string {
	return filepath.Join(sysBase, name, attr)
}
