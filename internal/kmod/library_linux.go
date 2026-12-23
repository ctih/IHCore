//go:build linux

package kmod

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"syscall"
	"time"
)

// Library lists every module in the running kernel's module tree with its
// live state. On the new kernel that tree is a Drivers folder (mounted there by
// ihc-drivers when its build stamp matches); on stock it is the rootfs
// /lib/modules/<release>.
func (m *Manager) Library() Library {
	root := m.modRoot
	if root == "" {
		root = modulesRoot()
	}
	var lib Library
	if root == "" {
		return lib
	}
	lib.Release = filepath.Base(root)
	lib.Place = m.place()
	flash := m.flashDir()
	lib.CanKeep = flash != ""
	kept := map[string]bool{}
	fits := flash != "" && stamp(flash) != "" && stamp(flash) == stamp(root)
	if fits {
		for _, n := range Kept(flash) {
			kept[n] = true
		}
	}
	ab, _ := os.ReadFile(filepath.Join(root, "modules.alias"))
	aliases := parseModulesAlias(ab)
	loaded := loadedByName(m.loadedModules())
	kroot := filepath.Join(root, "kernel")
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(d.Name(), ".ko") {
			return nil
		}
		name := moduleName(d.Name())
		rel, rerr := filepath.Rel(kroot, filepath.Dir(p))
		if rerr != nil || strings.HasPrefix(rel, "..") {
			rel, _ = filepath.Rel(root, filepath.Dir(p))
		}
		lm := LibraryMod{Name: name, Group: filepath.ToSlash(rel), Kept: kept[name]}
		if fits {
			_, err := os.Stat(filepath.Join(flash, rel, d.Name()))
			lm.InFlash = err == nil
		}
		if fi, e := d.Info(); e == nil {
			lm.Size = fi.Size()
		}
		_, lm.Loaded = loaded[name]
		if mi, e := m.modInfo(p); e == nil {
			lm.Info = mi.Info
		}
		st := aliases[name]
		lm.IDs, lm.Buses = st.ids, st.buses
		lib.Modules = append(lib.Modules, lm)
		return nil
	})
	sort.Slice(lib.Modules, func(i, j int) bool {
		a, b := lib.Modules[i], lib.Modules[j]
		if a.Group != b.Group {
			return a.Group < b.Group
		}
		return a.Name < b.Name
	})
	return lib
}

// LibraryLoad loads a library module now with modprobe (its dependencies
// first). Hotplug does this by itself when matching hardware is plugged in; this
// is for modules without hardware (ipv6, nfs) or for trying a driver by hand.
func (m *Manager) LibraryLoad(name string) error {
	if !validModName(name) {
		return fmt.Errorf("invalid module name %q", name)
	}
	if m.libModulesPath(strings.ReplaceAll(name, "-", "_")) == "" {
		return fmt.Errorf("%s is not in the module library", name)
	}
	if m.isLoaded(strings.ReplaceAll(name, "-", "_")) {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if out, err := runModTool(ctx, "modprobe", name); err != nil {
		return errors.New(firstLine(out, err))
	}
	return nil
}

// LibraryUnload unloads a library module (and dependencies nothing else uses).
func (m *Manager) LibraryUnload(name string) error {
	if !validModName(name) {
		return fmt.Errorf("invalid module name %q", name)
	}
	name = strings.ReplaceAll(name, "-", "_")
	loaded, busy := m.unloadable(name)
	if busy != nil {
		return busy
	}
	if !loaded {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if out, err := runModTool(ctx, "modprobe", "-r", name); err != nil {
		return m.rmmodErr(name, out, err)
	}
	return nil
}

const placeFile = "/run/ihc-drivers" // written by ihc-drivers

// place says which Drivers folder is in use.
func (m *Manager) place() string {
	f := m.placeFile
	if f == "" {
		f = placeFile
	}
	b, _ := os.ReadFile(f)
	return strings.TrimSpace(string(b))
}

// flashDir is the Drivers folder in the internal memory, "" if the system does not
// run from there.
func (m *Manager) flashDir() string {
	if m.flash != "" {
		return m.flash
	}
	const data = "/mnt/fsuser-1"
	b, _ := os.ReadFile("/proc/mounts")
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Fields(l); len(f) > 2 && f[1] == data && f[2] == "ubifs" {
			return filepath.Join(data, FlashFolder)
		}
	}
	return ""
}

// KeepCost is what copying a driver to the internal memory takes.
type KeepCost struct {
	Files int   `json:"files"`
	Bytes int64 `json:"bytes"`
	Free  int64 `json:"free"`
}

// keepSource is where drivers can be copied from.
func (m *Manager) keepSource() (string, error) {
	switch m.place() {
	case "sd", "stick":
		if m.modRoot != "" {
			return m.modRoot, nil
		}
		return modulesRoot(), nil
	}
	return "", errors.New("the complete Drivers folder is not here: insert the SD card or the USB stick that has it")
}

// LibraryKeepCost says what LibraryKeep would add for a driver.
func (m *Manager) LibraryKeepCost(name string) (KeepCost, error) {
	var c KeepCost
	dst := m.flashDir()
	if dst == "" {
		return c, errNotFlash
	}
	src, err := m.keepSource()
	if err != nil {
		return c, err
	}
	return keepCost(src, dst, append(Kept(dst), name))
}

var errNotFlash = errors.New("the system does not run from the internal memory")

func keepCost(src, dst string, names []string) (KeepCost, error) {
	var c KeepCost
	need, err := FolderNeed(src, names)
	if err != nil {
		return c, err
	}
	same := stamp(dst) == stamp(src)
	for _, f := range need.Files {
		a, err := os.Stat(filepath.Join(src, f))
		if err != nil {
			return c, err
		}
		if b, err := os.Stat(filepath.Join(dst, f)); err == nil && same && a.Size() == b.Size() {
			continue
		}
		c.Files++
		c.Bytes += a.Size()
	}
	var s syscall.Statfs_t
	for d := dst; ; d = filepath.Dir(d) { // the folder may not exist yet
		if err := syscall.Statfs(d, &s); err == nil {
			c.Free = int64(s.Bavail) * int64(s.Bsize)
			return c, nil
		} else if d == filepath.Dir(d) {
			return c, err
		}
	}
}

// keepRoom is left free in the internal memory for the project and settings.
const keepRoom = 8 << 20

// LibraryKeep copies a driver with everything it needs to the internal memory, or
// removes that copy. The copy on the SD card or stick is never touched.
func (m *Manager) LibraryKeep(name string, on bool) error {
	if !validModName(name) {
		return fmt.Errorf("invalid module name %q", name)
	}
	name = strings.ReplaceAll(name, "-", "_")
	m.keepMu.Lock()
	defer m.keepMu.Unlock()
	dst := m.flashDir()
	if dst == "" {
		return errNotFlash
	}
	names := Kept(dst)
	src, err := m.keepSource()
	if on {
		if err != nil {
			return err
		}
		names = append(names, name)
		c, err := keepCost(src, dst, names)
		if err != nil {
			return err
		}
		if c.Bytes+keepRoom > c.Free {
			return fmt.Errorf("not enough room in the internal memory: %d KB needed, %d KB free", c.Bytes>>10, max(0, c.Free-keepRoom)>>10)
		}
	} else {
		if err != nil {
			src = dst // enough to remove something
		}
		names = slices.DeleteFunc(names, func(n string) bool { return n == name })
	}
	if err := SetKept(src, dst, names); err != nil {
		return err
	}
	// The folder in use may have to change; the kernel's copy of a loaded driver stays.
	if _, err := os.Stat(driversTool); err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		if out, err := exec.CommandContext(ctx, driversTool).CombinedOutput(); err != nil {
			return errors.New(firstLine(out, err))
		}
	}
	return nil
}

const driversTool = "/usr/sbin/ihc-drivers"

// runningRelease is the running kernel release ("" if unknown).
func runningRelease() string {
	b, err := os.ReadFile("/proc/sys/kernel/osrelease")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// entryOtherKernel reports the kernel a kept driver was built for when it is
// not the running one: a system driver whose module tree belongs to another
// release, or a stored .ko whose vermagic doesn't match.
func (m *Manager) entryOtherKernel(e Entry, release string) string {
	if e.Source == SourceSystem {
		if r := releaseOfModPath(e.SystemPath); r != "" && release != "" && r != release {
			return r
		}
		return ""
	}
	p := m.koPathFor(e)
	if p == "" {
		return ""
	}
	mi, err := m.modInfo(p)
	if err != nil {
		return ""
	}
	return otherKernel(mi.VerMagic, release)
}
