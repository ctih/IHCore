//go:build linux

package led

import (
	"os"
	"strconv"
	"time"
)

func write(name, attr, val string) error {
	return os.WriteFile(path(name, attr), []byte(val), 0o644)
}

// Set turns an LED solid on or off (trigger "none"). On GPIO any non-zero
// brightness means on.
func Set(name string, on bool) error {
	if err := write(name, "trigger", "none"); err != nil {
		return err
	}
	v := "0"
	if on {
		v = "1"
	}
	return write(name, "brightness", v)
}

// Blink uses the kernel "timer" trigger to blink at the given on/off periods
// (milliseconds) with no CPU involvement.
func Blink(name string, onMs, offMs int) error {
	if err := write(name, "trigger", "timer"); err != nil {
		return err
	}
	// delay_on/delay_off only exist once the timer trigger is selected.
	if err := write(name, "delay_on", strconv.Itoa(onMs)); err != nil {
		return err
	}
	return write(name, "delay_off", strconv.Itoa(offMs))
}

// Heartbeat uses the kernel "heartbeat" trigger (a life-sign double pulse).
func Heartbeat(name string) error {
	return write(name, "trigger", "heartbeat")
}

// Flash briefly lights an LED then turns it off after ms, for activity blips.
// It returns immediately; the off is scheduled.
func Flash(name string, ms int) error {
	if err := Set(name, true); err != nil {
		return err
	}
	time.AfterFunc(time.Duration(ms)*time.Millisecond, func() { _ = Set(name, false) })
	return nil
}
