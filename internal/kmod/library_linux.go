//go:build linux

package kmod

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Library lists every module in the running kernel's module tree with its
// live state. On the new kernel that tree is the SD card's ihc-modules/<release>
// (bind-mounted by /init when its build stamp matches); on stock it is the
// rootfs /lib/modules/<release>.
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
	if _, err := os.Stat(filepath.Join(root, "ihc-build-id")); err == nil {
		lib.OnSD = true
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
		lm := LibraryMod{Name: name, Group: filepath.ToSlash(rel)}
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
