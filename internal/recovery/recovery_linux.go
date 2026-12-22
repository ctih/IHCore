//go:build linux

package recovery

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// fsyncDir flushes a directory entry so a freshly created/removed flag survives a
// power cut or watchdog reboot.
func fsyncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

// sysReboot reboots the box, trying the usual busybox locations.
func sysReboot() error {
	cands := [][]string{{"reboot"}, {"/sbin/reboot"}, {"busybox", "reboot"}, {"/bin/busybox", "reboot"}}
	var last error
	for _, c := range cands {
		cmd := exec.Command(c[0], c[1:]...)
		cmd.Env = append(os.Environ(), "PATH=/sbin:/usr/sbin:/bin:/usr/bin")
		if err := cmd.Run(); err == nil {
			return nil
		} else {
			last = err
		}
	}
	if last == nil {
		last = errors.New("reboot: no candidate command")
	}
	return last
}

// ihcdRunning reports whether a process named "ihcd" is alive (via /proc/*/comm).
func ihcdRunning() bool {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return false
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		b, err := os.ReadFile(filepath.Join("/proc", e.Name(), "comm"))
		if err == nil && strings.TrimSpace(string(b)) == "ihcd" {
			return true
		}
	}
	return false
}
