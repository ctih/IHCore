//go:build !linux

package ntp

import (
	"errors"
	"time"
)

// SetSystemClock is unsupported off Linux (host builds/tests); it is a no-op that
// reports the fact so callers log and carry on.
func SetSystemClock(time.Time) error {
	return errors.New("ntp: setting the system clock is only supported on linux")
}

// PersistRTC is a no-op off Linux.
func PersistRTC() error { return nil }
