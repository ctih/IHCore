package projsrc

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	"ihc-fw/internal/flashinst"
	"ihc-fw/internal/nand"
)

const (
	sdDir    = "/mnt/mmcblk0p1"
	mountDir = "/run/ihc-src"
)

// Box finds projects on the real controller.
func Box() *Finder {
	f := &Finder{Volumes: volumes}
	// The stock system's own flash can only be read on the new system (on the
	// stock one it is mounted), and only until it is replaced.
	if cmdline("ihcboot") != "" && !flashinst.Installed() {
		f.OpenFlash = func() (nand.Dev, error) { return nand.Open("userFS", false) }
	}
	return f
}

func cmdline(key string) string {
	b, _ := os.ReadFile("/proc/cmdline")
	for _, f := range strings.Fields(string(b)) {
		if v, ok := strings.CutPrefix(f, key+"="); ok {
			return v
		}
	}
	return ""
}

// mountedAt returns where a device is mounted, "" if nowhere.
func mountedAt(dev string) string {
	b, _ := os.ReadFile("/proc/mounts")
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Fields(l); len(f) > 1 && f[0] == dev {
			return f[1]
		}
	}
	return ""
}

func volumes() []Volume {
	var vs []Volume
	if mountedAt("/dev/mmcblk0p1") == sdDir {
		vs = append(vs, Volume{Kind: SD, Name: "mmcblk0p1", Open: func() (string, func(), error) { return sdDir, func() {}, nil }})
	}
	// The disk with our data area is the stick we started from.
	own := ""
	if b, _ := os.ReadFile("/proc/mounts"); b != nil {
		for _, l := range strings.Split(string(b), "\n") {
			if f := strings.Fields(l); len(f) > 1 && f[1] == "/mnt/fsuser-1" && strings.HasPrefix(f[0], "/dev/sd") {
				own = strings.TrimRight(filepath.Base(f[0]), "0123456789")
			}
		}
	}
	parts, _ := filepath.Glob("/sys/class/block/sd*")
	for _, p := range parts {
		name := filepath.Base(p)
		disk := strings.TrimRight(name, "0123456789")
		if name == disk { // a whole disk: only if it has no partitions
			if sub, _ := filepath.Glob(p + "/" + name + "[0-9]*"); len(sub) > 0 {
				continue
			}
		}
		kind := USB
		if disk == own {
			kind = Stick
		}
		if at := mountedAt("/dev/" + name); at != "" {
			if strings.HasPrefix(at, "/mnt/fsuser-1") {
				continue // the data area itself
			}
			vs = append(vs, Volume{Kind: kind, Name: name, Open: func() (string, func(), error) { return at, func() {}, nil }})
			continue
		}
		vs = append(vs, Volume{Kind: kind, Name: name, Open: func() (string, func(), error) { return mountRO(name) }})
	}
	return vs
}

var mountMu sync.Mutex // one temporary mount at a time

func mountRO(name string) (string, func(), error) {
	mountMu.Lock()
	dir := filepath.Join(mountDir, name)
	err := os.MkdirAll(dir, 0o700)
	if err == nil {
		// Only FAT: no file system on a stranger's stick can then bring device
		// files or programs with special rights.
		err = exec.Command("mount", "-t", "vfat", "-o", "ro,nodev,nosuid,noexec,utf8", "/dev/"+name, dir).Run()
	}
	if err != nil {
		mountMu.Unlock()
		return "", nil, err
	}
	return dir, func() {
		_ = exec.Command("umount", dir).Run()
		mountMu.Unlock()
	}, nil
}
