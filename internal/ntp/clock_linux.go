//go:build linux

package ntp

import (
	"os/exec"
	"syscall"
	"time"
)

// SetSystemClock sets the OS wall clock (CLOCK_REALTIME) to t. Requires root.
func SetSystemClock(t time.Time) error {
	tv := syscall.NsecToTimeval(t.UnixNano())
	return syscall.Settimeofday(&tv)
}

// PersistRTC writes the current system time to the hardware clock so it survives
// a reboot. Best-effort; the caller treats failure as non-fatal (ihcd re-syncs on
// every boot anyway). hwclock may be a standalone binary on PATH or a busybox
// applet that is not — try the direct form first, then the "busybox hwclock" form.
func PersistRTC() error {
	if err := exec.Command("hwclock", "-w").Run(); err == nil {
		return nil
	}
	if err := exec.Command("busybox", "hwclock", "-w").Run(); err != nil {
		return err
	}
	return nil
}
