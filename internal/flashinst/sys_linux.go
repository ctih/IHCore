package flashinst

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"ihc-fw/internal/nand"
	"ihc-fw/internal/ubootenv"
)

type owner struct{ uid, gid int }

func ownerOf(i fs.FileInfo) owner {
	st := i.Sys().(*syscall.Stat_t)
	return owner{int(st.Uid), int(st.Gid)}
}

func chown(name string, o owner) error {
	if os.Geteuid() != 0 {
		return nil // tests
	}
	return os.Lchown(name, o.uid, o.gid)
}

func sameDevice(a, b fs.FileInfo) bool {
	return a.Sys().(*syscall.Stat_t).Dev == b.Sys().(*syscall.Stat_t).Dev
}

func syncAll() { syscall.Sync() }

func command(name string, args ...string) error {
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s: %v: %s", name, err, strings.TrimSpace(string(out)))
	}
	return nil
}

const (
	workDir  = "/run/ihc-flash"
	sdDir    = "/mnt/mmcblk0p1"
	dataDir  = "/mnt/fsuser-1"
	stickDir = "/mnt/stick" // the boot partition, mounted read-only by /init or ihc-drivers
	stickDev = "/dev/sda1"  // the same with an older /init that does not mount it
)

func mounted(dir string) bool {
	b, _ := os.ReadFile("/proc/mounts")
	return strings.Contains(string(b), " "+dir+" ")
}

// onStick: is dir a partition of a USB disk?
func onStick(dir string) bool {
	b, _ := os.ReadFile("/proc/mounts")
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Fields(l); len(f) > 1 && f[1] == dir && strings.HasPrefix(f[0], "/dev/sd") {
			return true
		}
	}
	return false
}

func free(dir string) int64 {
	var s syscall.Statfs_t
	if syscall.Statfs(dir, &s) != nil {
		return 0
	}
	return int64(s.Bavail) * int64(s.Bsize)
}

// BoxSys is the real controller.
func BoxSys() Sys {
	return Sys{
		Open: nand.Open, EnvGet: ubootenv.Get, EnvSet: ubootenv.Set,
		BootedFrom: func() string {
			b, _ := os.ReadFile("/proc/cmdline")
			for _, f := range strings.Fields(string(b)) {
				if v, ok := strings.CutPrefix(f, "ihcboot="); ok {
					return v
				}
			}
			return ""
		},
		Stick: func() string {
			if mounted(stickDir) {
				return stickDir
			}
			return ""
		},
		StickWrite: func(f func(string) error) error {
			if !mounted(stickDir) {
				return errors.New("no USB stick")
			}
			if err := command("mount", "-o", "remount,rw", stickDir); err != nil {
				return err
			}
			err := f(stickDir)
			syscall.Sync()
			if e := command("mount", "-o", "remount,ro", stickDir); err == nil {
				err = e
			}
			return err
		},
		Free:        free,
		DataOnStick: func() bool { return onStick(dataDir) },
		MountedIn: func(dir string) bool {
			b, err := os.ReadFile("/proc/mounts")
			for _, l := range strings.Split(string(b), "\n") {
				if f := strings.Fields(l); len(f) > 1 && (f[1] == dir || strings.HasPrefix(f[1], dir+"/")) {
					return true
				}
			}
			return err != nil // cannot tell
		},
		Images: func() (string, func(), error) {
			if mounted(stickDir) {
				dir := filepath.Join(stickDir, stickStart)
				if !hasSystem(dir) {
					dir = filepath.Join(stickDir, stickSpare)
				}
				return dir, func() {}, nil
			}
			dir := workDir + "/stick"
			if err := os.MkdirAll(dir, 0o700); err != nil {
				return "", nil, err
			}
			if err := command("mount", "-t", "vfat", "-o", "ro", stickDev, dir); err != nil {
				return "", nil, err
			}
			return dir + "/ihc", func() { _ = command("umount", dir) }, nil
		},
		SDCard: func() string {
			if mounted(sdDir) {
				return sdDir
			}
			return ""
		},
		Targets: func() []Target {
			var ts []Target
			if mounted(sdDir) {
				ts = append(ts, Target{ID: "sd", Name: "SD card", Dir: sdDir, Free: free(sdDir)})
			}
			// the stick: a storage partition that somebody mounted, or the data area
			if d := "/mnt/usb-storage"; mounted(d) {
				ts = append(ts, Target{ID: "usb", Name: "USB stick", Dir: d, Free: free(d)})
			} else if onStick(dataDir) {
				ts = append(ts, Target{ID: "usb", Name: "USB stick", Dir: dataDir, Free: free(dataDir)})
			}
			return ts
		},
		NewDataArea: newDataArea,
		Kernel: func() string {
			b, _ := os.ReadFile("/proc/sys/kernel/version")
			return strings.TrimSpace(string(b))
		},
		PrevBoot: func() bool {
			b, _ := os.ReadFile("/proc/cmdline")
			return strings.Contains(string(b)+" ", " ihcprev=1 ")
		},
		Try: func(prog string) (string, error) {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			out, err := exec.CommandContext(ctx, prog, "-version").Output()
			return strings.TrimSpace(string(out)), err
		},
		Restart: func(reason string, pullStick bool) {
			// It ends ihcd, so it must not end with it.
			c := exec.Command("/usr/bin/ihc-stock", reason)
			if pullStick {
				c.Env = append(os.Environ(), "IHC_PULL_STICK=1")
			}
			c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
			if err := c.Start(); err != nil {
				log.Printf("restart: %v", err)
			}
		},
		DropCache: func() {
			syscall.Sync()
			_ = os.WriteFile("/proc/sys/vm/drop_caches", []byte("1"), 0)
		},
	}
}

// busybox's ubiattach and ubidetach insist on the control device.
const ubiCtrl = "/dev/ubi_ctrl"

func newDataArea() (string, func() error, error) {
	parts, err := nand.Partitions()
	if err != nil {
		return "", nil, err
	}
	mtd := strings.TrimPrefix(parts[partData], "/dev/mtd")
	if mtd == "" {
		return "", nil, fmt.Errorf("no partition %q", partData)
	}
	// UBI formats empty flash when it is attached.
	if err := command("ubiattach", "-m", mtd, "-d", "0", ubiCtrl); err != nil {
		return "", nil, err
	}
	detach := func() error { return command("ubidetach", "-d", "0", ubiCtrl) }
	if err := command("ubimkvol", "/dev/ubi0", "-N", partData, "-m"); err != nil {
		_ = detach()
		return "", nil, err
	}
	dir := filepath.Join(workDir, "data")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		_ = detach()
		return "", nil, err
	}
	if err := command("mount", "-t", "ubifs", "ubi0:"+partData, dir); err != nil {
		_ = detach()
		return "", nil, err
	}
	return dir, func() error {
		syscall.Sync()
		if err := command("umount", dir); err != nil {
			return err
		}
		return detach()
	}, nil
}
