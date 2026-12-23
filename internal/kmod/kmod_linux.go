//go:build linux

package kmod

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Manager owns the persistent driver store and performs module load/unload.
type Manager struct {
	man        *manifest
	driversDir string // persistent .ko files (storage/drivers)
	testDir    string // volatile test-load dir (/tmp/ihc-drvtest)

	modRoot      string // kernel module tree override ("" = /lib/modules/<release>); tests
	sdMount      string // SD card mount point for parked drivers
	internalPark string // fallback park dir when no SD card is mounted
	placeFile    string // tests; "" = /run/ihc-drivers
	flash        string // tests; the Drivers folder in the internal memory

	keepMu sync.Mutex // one change of that folder at a time

	cmu       sync.Mutex                 // guards the modinfo/path caches below
	infoCache map[string]modInfoCacheEnt // .ko path -> parsed modinfo (keyed by mtime+size)
	md5Cache  map[string]string          // "path|mtime|size" -> md5 (version identity)
	pathIdx   map[string]string          // module name -> .ko path under /lib/modules
	pathIdxAt time.Time                  // when pathIdx was last built
}

type modInfoCacheEnt struct {
	mtime time.Time
	size  int64
	info  ModInfo
}

// New opens the manifest and ensures the drivers dir exists.
func New(driversDir, manifestPath string) *Manager {
	_ = os.MkdirAll(driversDir, 0o755)
	return &Manager{
		man:          loadManifest(manifestPath),
		driversDir:   driversDir,
		testDir:      "/tmp/ihc-drvtest",
		sdMount:      SDMount,
		internalPark: filepath.Join(driversDir, "archive"),
		infoCache:    map[string]modInfoCacheEnt{},
		md5Cache:     map[string]string{},
	}
}

// List returns the UI rows: kept drivers (with live loaded state) then unmanaged
// loaded modules, each enriched with .modinfo metadata where the .ko is found.
// An unmanaged module whose .ko is in the kernel module tree is a system driver:
// it gets the same controls (it is adopted on first action) and boots via udev.
func (m *Manager) List() []DriverView {
	m.man.mu.Lock()
	ents := m.man.listLocked()
	m.man.mu.Unlock()
	views := mergeViews(ents, m.loadedModules())
	release := runningRelease()
	for i := range views {
		if views[i].Managed {
			for _, e := range ents {
				if e.Name == views[i].Name {
					views[i].OtherKernel = m.entryOtherKernel(e, release)
					break
				}
			}
		}
		p := m.resolveKoPath(views[i].Name, ents)
		if !views[i].Managed && p != "" {
			views[i].Source = SourceSystem
			views[i].Autoload = true // at home in /lib/modules: udev loads it with its device
		}
		curID := ""
		if p != "" {
			if mi, err := m.modInfo(p); err == nil {
				views[i].applyModInfo(mi)
			}
			if id, _, err := m.identity(p); err == nil {
				curID = id
				views[i].Stock = id == m.stockID(views[i].Name)
			}
		}
		if p != "" || views[i].Managed {
			views[i].Versions = m.listVersions(views[i].Name, curID)
		}
		// A loaded module that isn't the installed file: a version switch is
		// waiting for a reboot (or Unload + Load).
		if views[i].Loaded && views[i].SrcVersion != "" {
			if rs := runningSrcVersion(views[i].Name); rs != "" && rs != views[i].SrcVersion {
				views[i].RunningSrcVersion = rs
			}
		}
	}
	linkNeededBy(views)
	linkBootDeps(views)
	return views
}

// resolveKoPath returns the on-disk .ko for a module: a kept driver's current
// file (home or parked), else the module's file under /lib/modules.
func (m *Manager) resolveKoPath(name string, ents []Entry) string {
	for _, e := range ents {
		if e.Name == name {
			if p := m.koPathFor(e); p != "" {
				if _, err := os.Stat(p); err == nil {
					return p
				}
			}
			return ""
		}
	}
	return m.libModulesPath(name)
}

// homePath is where an entry's .ko lives when it is active: the kernel module
// tree for a system driver, else the firmware driver store.
func (m *Manager) homePath(e Entry) string {
	if e.Source == SourceSystem {
		return e.SystemPath
	}
	if e.File == "" {
		return ""
	}
	return filepath.Join(m.driversDir, e.File)
}

// koPathFor is where an entry's .ko is right now: parked, or at home.
func (m *Manager) koPathFor(e Entry) string {
	if e.Parked != "" {
		return e.Parked
	}
	return m.homePath(e)
}

// libModulesPath looks a module name up in a cached index of /lib/modules. The
// index is rebuilt at most once a minute, or on demand when a name is missing.
func (m *Manager) libModulesPath(name string) string {
	m.cmu.Lock()
	defer m.cmu.Unlock()
	if m.pathIdx == nil || time.Since(m.pathIdxAt) > time.Minute {
		m.buildPathIdxLocked()
	}
	if p, ok := m.pathIdx[name]; ok {
		return p
	}
	// A freshly-loaded module may post-date the last walk; rebuild once if stale.
	if time.Since(m.pathIdxAt) > 5*time.Second {
		m.buildPathIdxLocked()
		return m.pathIdx[name]
	}
	return ""
}

// buildPathIdxLocked walks the kernel module tree and maps module name -> path.
// Caller holds cmu.
func (m *Manager) buildPathIdxLocked() {
	root := m.modRoot
	if root == "" {
		root = modulesRoot()
	}
	idx := map[string]string{}
	if root != "" {
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			base := d.Name()
			if strings.HasSuffix(base, ".ko") {
				idx[moduleName(base)] = p
			}
			return nil
		})
	}
	m.pathIdx = idx
	m.pathIdxAt = time.Now()
}

// modInfo parses a .ko's .modinfo, caching the result by path+mtime.
func (m *Manager) modInfo(path string) (ModInfo, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return ModInfo{}, err
	}
	m.cmu.Lock()
	if ent, ok := m.infoCache[path]; ok && ent.mtime.Equal(fi.ModTime()) && ent.size == fi.Size() {
		m.cmu.Unlock()
		return ent.info, nil
	}
	m.cmu.Unlock()
	mi, err := parseModInfoFile(path)
	if err != nil {
		return ModInfo{}, err
	}
	m.cmu.Lock()
	m.infoCache[path] = modInfoCacheEnt{mtime: fi.ModTime(), size: fi.Size(), info: mi}
	m.cmu.Unlock()
	return mi, nil
}

// modulesRoot is /lib/modules/<release>, release from /proc/sys/kernel/osrelease;
// if that is unreadable it falls back to the single entry under /lib/modules.
func modulesRoot() string {
	if b, err := os.ReadFile("/proc/sys/kernel/osrelease"); err == nil {
		if rel := strings.TrimSpace(string(b)); rel != "" {
			p := filepath.Join("/lib/modules", rel)
			if _, err := os.Stat(p); err == nil {
				return p
			}
		}
	}
	if ents, err := os.ReadDir("/lib/modules"); err == nil {
		for _, e := range ents {
			if e.IsDir() {
				return filepath.Join("/lib/modules", e.Name())
			}
		}
	}
	return ""
}

func (m *Manager) loadedModules() []LoadedMod {
	b, _ := os.ReadFile("/proc/modules")
	return parseProcModules(b)
}

// unloadable checks /proc/modules before an rmmod: it reports whether the module
// is loaded, and an explanatory error if it is in use (so the user sees which
// drivers to unload first instead of rmmod's bare "Resource temporarily
// unavailable").
func (m *Manager) unloadable(name string) (loaded bool, err error) {
	for _, lm := range m.loadedModules() {
		if lm.Name == name {
			if r := busyReason(lm); r != "" {
				return true, errors.New(r)
			}
			return true, nil
		}
	}
	return false, nil
}

// rmmodErr turns an rmmod failure into a readable error; if the module became
// busy between the check and the rmmod, the in-use explanation wins.
func (m *Manager) rmmodErr(name string, out []byte, err error) error {
	if _, busy := m.unloadable(name); busy != nil {
		return busy
	}
	return fmt.Errorf("%s", firstLine(out, err))
}

func (m *Manager) isLoaded(name string) bool {
	for _, lm := range m.loadedModules() {
		if lm.Name == name {
			return true
		}
	}
	return false
}

// Test stages the uploaded module in /tmp and insmods it (volatile): if it hangs
// the box, the watchdog reboots and /tmp is cleared, so nothing persists.
func (m *Manager) Test(name string, ko []byte) (TestResult, error) {
	if len(ko) == 0 {
		return TestResult{}, errors.New("empty module file")
	}
	file := sanitizeFile(name)
	mod := moduleName(file)
	if err := os.MkdirAll(m.testDir, 0o755); err != nil {
		return TestResult{}, err
	}
	path := filepath.Join(m.testDir, file)
	if err := os.WriteFile(path, ko, 0o644); err != nil {
		return TestResult{}, err
	}
	res := TestResult{Name: mod, File: file}
	mi, miErr := parseModInfoFile(path)
	res.Version, res.SrcVersion = mi.Version, mi.SrcVersion
	if m.isLoaded(mod) {
		m.man.mu.Lock()
		ents := m.man.listLocked()
		m.man.mu.Unlock()
		cur := m.resolveKoPath(mod, ents)
		if cur == "" { // loaded from an earlier, un-kept test
			res.OK, res.Loaded = true, true
			res.Output = "already loaded"
			return res, nil
		}
		// A new version of a running driver: it can't be test-loaded while the
		// current one runs (same module name), so check it can load on this kernel.
		res.Upgrade, res.Loaded = true, true
		if cmi, err := m.modInfo(cur); err == nil {
			res.CurVersion, res.CurSrcVersion = cmi.Version, cmi.SrcVersion
		}
		if rs := runningSrcVersion(mod); rs != "" {
			res.CurSrcVersion = rs
		}
		if c, err := os.ReadFile(cur); err == nil && sum256(c) == sum256(ko) {
			res.Same = true
		}
		rel := kernelRelease()
		switch {
		case miErr != nil:
			res.Output = "not a kernel module: " + miErr.Error()
		case !vermagicCompatible(mi.VerMagic, rel):
			res.Output = fmt.Sprintf("built for another kernel (vermagic %q) — this controller runs %s, so it would not load", mi.VerMagic, rel)
		default:
			res.OK = true
		}
		return res, nil
	}
	out, err := m.insmod(path)
	res.Output = strings.TrimSpace(string(out))
	res.OK = err == nil
	res.Loaded = m.isLoaded(mod)
	if dm := m.dmesgTail(12); dm != "" {
		if res.Output != "" {
			res.Output += "\n"
		}
		res.Output += dm
	}
	if !res.OK && res.Output == "" && err != nil {
		res.Output = err.Error()
	}
	return res, nil
}

// Install persists the previously tested module (from /tmp) with load at boot on.
//
// A new version of a driver that is already installed replaces it where it
// lives — in the kernel module tree for a system driver (udev loads it from
// there), else in the firmware store — and the file it replaces (at home or
// parked) is kept in the version store, so it can be switched back to. A
// running module is not touched: the new version is active after the next
// reboot (or Unload + Load).
func (m *Manager) Install(name string) (Entry, error) {
	file := sanitizeFile(name)
	mod := moduleName(file)
	data, err := os.ReadFile(filepath.Join(m.testDir, file))
	if err != nil {
		return Entry{}, fmt.Errorf("no tested driver for %q — upload and test it first", mod)
	}
	sum := sum256(data)

	m.man.mu.Lock()
	e, i := m.man.getLocked(mod)
	m.man.mu.Unlock()
	known := i >= 0
	if !known && m.libModulesPath(mod) != "" {
		if e, err = m.entry(mod); err != nil { // adopt the system driver being replaced
			return Entry{}, err
		}
		known = true
	}
	if !known {
		m.man.mu.Lock()
		e = Entry{Name: mod, Order: m.man.nextOrderLocked()}
		m.man.mu.Unlock()
	}

	dst := filepath.Join(m.driversDir, file)
	if e.Source == SourceSystem {
		dst = e.SystemPath
	}
	var st stashed
	cur, write := "", true
	if known {
		cur = m.koPathFor(e)
	}
	if cur != "" {
		if c, err := os.ReadFile(cur); err == nil {
			if sum256(c) == sum { // same build: just make sure it is at home
				if cur != dst {
					if err := moveFile(cur, dst); err != nil {
						return Entry{}, err
					}
				}
				write = false
			} else if st, err = m.stash(mod, cur, e.Source == SourceSystem); err != nil {
				return Entry{}, err
			}
		}
	}
	if write {
		if err := writeFileSync(dst, data); err != nil {
			unstash(st, cur)
			return Entry{}, fmt.Errorf("install %s: %w", mod, err)
		}
	}
	m.dropStoredCopy(mod, dst) // the new version may have been stored earlier

	e.Autoload = true
	e.Size = int64(len(data))
	e.SHA256 = sum
	e.Quarantined = false
	e.LastError = ""
	e.Archived = false // a new install supersedes a removed copy (now an older version)
	e.Parked = ""
	e.InstalledAt = time.Now()
	if e.Source != SourceSystem {
		e.File = file
		e.Source, e.SystemPath = "", ""
	}
	if err := m.save(e); err != nil {
		return Entry{}, err
	}
	return e, nil
}

// entry returns the manifest entry for name, adopting a system driver (a module
// whose .ko is in the kernel module tree) on first use so it can be managed.
func (m *Manager) entry(name string) (Entry, error) {
	m.man.mu.Lock()
	e, i := m.man.getLocked(name)
	m.man.mu.Unlock()
	if i >= 0 {
		return e, nil
	}
	p := m.libModulesPath(name)
	if p == "" {
		return Entry{}, fmt.Errorf("unknown driver %q", name)
	}
	e = Entry{Name: name, File: filepath.Base(p), Source: SourceSystem, SystemPath: p,
		Autoload: true, InstalledAt: time.Now()}
	if fi, err := os.Stat(p); err == nil {
		e.Size = fi.Size()
	}
	m.man.mu.Lock()
	defer m.man.mu.Unlock()
	if cur, i := m.man.getLocked(name); i >= 0 { // adopted concurrently
		return cur, nil
	}
	e.Order = m.man.nextOrderLocked()
	m.man.putLocked(e)
	if err := m.man.saveLocked(); err != nil {
		return Entry{}, err
	}
	return e, nil
}

func (m *Manager) save(e Entry) error {
	m.man.mu.Lock()
	defer m.man.mu.Unlock()
	m.man.putLocked(e)
	return m.man.saveLocked()
}

// parkDir is where moved-out drivers go: the SD card when one is mounted, else an
// internal fallback dir. It is created on demand.
func (m *Manager) parkDir() (string, error) {
	dir := m.internalPark
	if m.sdMount != "" && isMountPoint(m.sdMount) {
		dir = filepath.Join(m.sdMount, "ihc-drivers")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	return dir, nil
}

// park moves an entry's .ko from its home to the park dir and records it.
func (m *Manager) park(e *Entry) error {
	if e.Parked != "" {
		return nil // already parked
	}
	src := m.homePath(*e)
	if src == "" {
		return fmt.Errorf("driver %q has no file", e.Name)
	}
	if e.Source == SourceSystem && m.place() == "stick" {
		return errors.New("this driver is in the Drivers folder of the USB stick, where it cannot be switched off or removed")
	}
	dir, err := m.parkDir()
	if err != nil {
		return err
	}
	dst := filepath.Join(dir, filepath.Base(src))
	if _, err := os.Stat(dst); err == nil { // keep an older parked copy intact
		dst = filepath.Join(dir, fmt.Sprintf("%s-%d.ko", strings.TrimSuffix(filepath.Base(src), ".ko"), time.Now().Unix()))
	}
	if err := moveFile(src, dst); err != nil {
		return fmt.Errorf("park %s: %w", e.Name, err)
	}
	e.Parked = dst
	return nil
}

// unpark moves a parked .ko back to its home.
func (m *Manager) unpark(e *Entry) error {
	if e.Parked == "" {
		return nil
	}
	dst := m.homePath(*e)
	if dst == "" {
		return fmt.Errorf("driver %q has no home path", e.Name)
	}
	if _, err := os.Stat(dst); err == nil {
		return fmt.Errorf("a file already exists at %s", dst)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if err := moveFile(e.Parked, dst); err != nil {
		return fmt.Errorf("restore %s: %w", e.Name, err)
	}
	e.Parked = ""
	return nil
}

// Remove unloads a driver (if loaded) and parks its .ko on the SD card instead of
// deleting it, so it can be restored. An "in use" unload error is surfaced so the
// caller can unload dependents first; nothing is moved in that case.
func (m *Manager) Remove(name string) error {
	e, err := m.entry(name)
	if err != nil {
		return err
	}
	loaded, busy := m.unloadable(name)
	if busy != nil {
		return busy
	}
	if loaded {
		if out, err := m.rmmod(name); err != nil {
			return m.rmmodErr(name, out, err)
		}
	}
	if err := m.park(&e); err != nil {
		return err
	}
	e.Archived = true
	e.Autoload = false
	e.LastError = ""
	return m.save(e)
}

// Restore moves a removed driver back to where it came from with load-at-boot
// on. It is not loaded now; the caller can Load it.
func (m *Manager) Restore(name string) error {
	m.man.mu.Lock()
	e, i := m.man.getLocked(name)
	m.man.mu.Unlock()
	if i < 0 || !e.Archived {
		return fmt.Errorf("driver %q is not removed", name)
	}
	if err := m.unpark(&e); err != nil {
		return err
	}
	e.Archived = false
	e.Autoload = true
	e.Quarantined = false
	e.LastError = ""
	return m.save(e)
}

// Purge permanently deletes a removed driver's parked file and its stored older
// versions, and forgets it. Only a removed (archived) driver can be purged.
func (m *Manager) Purge(name string) error {
	m.man.mu.Lock()
	e, i := m.man.getLocked(name)
	m.man.mu.Unlock()
	if i < 0 || !e.Archived {
		return fmt.Errorf("driver %q is not removed — remove it first", name)
	}
	if e.Parked != "" {
		if err := os.Remove(e.Parked); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	m.removeVersions(e.Name)
	m.man.mu.Lock()
	defer m.man.mu.Unlock()
	m.man.removeLocked(name)
	return m.man.saveLocked()
}

// Load insmods a driver now, from wherever its .ko currently is.
func (m *Manager) Load(name string) error {
	e, err := m.entry(name)
	if err != nil {
		return err
	}
	if e.Archived {
		return fmt.Errorf("driver %q is removed — restore it first", name)
	}
	if m.isLoaded(name) {
		return nil
	}
	if rel := runningRelease(); m.entryOtherKernel(e, rel) != "" {
		return fmt.Errorf("%s is built for kernel %s — it can't load on %s", name, m.entryOtherKernel(e, rel), rel)
	}
	out, err := m.insmod(m.koPathFor(e))
	if err != nil {
		msg := firstLine(out, err)
		m.setLastError(name, msg)
		return fmt.Errorf("%s", msg)
	}
	m.setLastError(name, "")
	return nil
}

// Unload rmmods a module now. A system driver is adopted first so its row stays
// listed (with a Load button) after it leaves /proc/modules.
func (m *Manager) Unload(name string) error {
	if _, busy := m.unloadable(name); busy != nil {
		return busy
	}
	_, _ = m.entry(name) // best-effort adoption; unknown modules can still be rmmod'ed
	if out, err := m.rmmod(name); err != nil {
		return m.rmmodErr(name, out, err)
	}
	return nil
}

// SetAutoload toggles boot-loading; re-enabling also clears a quarantine. A
// firmware-store driver just flips the flag (LoadAutoAtBoot honours it). A system
// driver is loaded by udev whenever its .ko is in the module tree, so "off" parks
// the .ko on the SD card and "on" moves it back; the running module is untouched.
func (m *Manager) SetAutoload(name string, on bool) error {
	// Keep boot dependencies consistent: a dependant that loads at boot needs its
	// dependencies to load too, or it fails at boot with "Unknown symbol".
	if r := bootConflict(m.List(), name, on); r != "" {
		return errors.New(r)
	}
	e, err := m.entry(name)
	if err != nil {
		return err
	}
	if e.Archived {
		return fmt.Errorf("driver %q is removed — restore it first", name)
	}
	if e.Source == SourceSystem {
		if on {
			err = m.unpark(&e)
		} else {
			err = m.park(&e)
		}
		if err != nil {
			return err
		}
	}
	e.Autoload = on
	if on {
		e.Quarantined = false
		e.LastError = ""
	}
	return m.save(e)
}

// LoadAutoAtBoot loads kept drivers in install order, guarded by a fsync'd marker:
// a driver that hung a previous boot (its marker survived) is quarantined and
// skipped, so the box self-heals.
func (m *Manager) LoadAutoAtBoot() {
	marker := filepath.Join(m.driversDir, ".loading")
	if b, err := os.ReadFile(marker); err == nil {
		bad := strings.TrimSpace(string(b))
		_ = os.Remove(marker)
		if bad != "" {
			m.man.mu.Lock()
			if e, i := m.man.getLocked(bad); i >= 0 {
				e.Quarantined = true
				e.Autoload = false
				e.LastError = "hung the controller at boot; quarantined and disabled"
				m.man.putLocked(e)
				_ = m.man.saveLocked()
			}
			m.man.mu.Unlock()
			log.Printf("kmod: driver %q quarantined — it hung a previous boot", bad)
		}
	}

	m.man.mu.Lock()
	ents := m.man.listLocked()
	m.man.mu.Unlock()
	// Load dependencies first (from each .ko's .modinfo "depends"), so the order
	// no longer relies on drivers having been installed in the right order.
	deps := map[string][]string{}
	for _, e := range ents {
		if mi, err := m.modInfo(m.koPathFor(e)); err == nil {
			deps[e.Name] = mi.Depends
		}
	}
	ents = bootOrder(ents, deps)
	release := runningRelease()
	for _, e := range ents {
		// System drivers boot via udev; removed ones are parked and stay off.
		if !e.Autoload || e.Quarantined || e.Archived || e.Source == SourceSystem {
			continue
		}
		// Kept for another kernel (e.g. the stock 2.6.38 system on this
		// controller): leave it for that system instead of failing every boot.
		if ok := m.entryOtherKernel(e, release); ok != "" {
			log.Printf("kmod: %q is built for kernel %s, not loaded on %s", e.Name, ok, release)
			m.setLastError(e.Name, "")
			continue
		}
		if m.isLoaded(e.Name) {
			continue
		}
		writeMarker(marker, e.Name) // fsync'd before insmod so a hang leaves it
		out, err := m.insmod(m.koPathFor(e))
		_ = os.Remove(marker) // insmod returned: the box is alive
		if err != nil {
			msg := firstLine(out, err)
			log.Printf("kmod: autoload %q failed: %s", e.Name, msg)
			m.setLastError(e.Name, msg)
		} else {
			log.Printf("kmod: autoloaded %q", e.Name)
			m.setLastError(e.Name, "")
		}
	}
}

func (m *Manager) setLastError(name, msg string) {
	m.man.mu.Lock()
	defer m.man.mu.Unlock()
	if e, i := m.man.getLocked(name); i >= 0 {
		e.LastError = msg
		m.man.putLocked(e)
		_ = m.man.saveLocked()
	}
}

func (m *Manager) insmod(path string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return runModTool(ctx, "insmod", path)
}

func (m *Manager) rmmod(name string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return runModTool(ctx, "rmmod", name)
}

func (m *Manager) dmesgTail(n int) string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := runModTool(ctx, "dmesg")
	if err != nil {
		return ""
	}
	lines := strings.Split(strings.TrimRight(string(out), "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

// moveFile moves src to dst. A rename is tried first; across filesystems (rootfs
// -> vfat SD card) it copies, fsyncs, verifies the size, then removes src. On any
// failure the partial dst is removed and src is left untouched.
func moveFile(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	if err := copyFile(src, dst); err != nil {
		return err
	}
	return os.Remove(src)
}

// copyFile copies src to a new dst (which must not exist), fsyncs and verifies
// the size. On failure the partial dst is removed.
func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	fi, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	n, err := io.Copy(out, in)
	if err == nil {
		err = out.Sync()
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil && n != fi.Size() {
		err = fmt.Errorf("short copy: %d of %d bytes", n, fi.Size())
	}
	if err != nil {
		_ = os.Remove(dst)
		return err
	}
	return nil
}

// isMountPoint reports whether dir is a mount point listed in /proc/mounts.
func isMountPoint(dir string) bool {
	b, err := os.ReadFile("/proc/mounts")
	if err != nil {
		return false
	}
	for _, ln := range strings.Split(string(b), "\n") {
		if f := strings.Fields(ln); len(f) >= 2 && f[1] == dir {
			return true
		}
	}
	return false
}

// writeMarker writes and fsyncs the boot marker so it survives a power loss / hang.
func writeMarker(path, name string) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	_, _ = f.WriteString(name)
	_ = f.Sync()
	_ = f.Close()
}

// runModTool runs a busybox applet that may live on PATH, in /sbin, /bin, or only
// inside busybox — try each form until one is found.
func runModTool(ctx context.Context, applet string, args ...string) ([]byte, error) {
	candidates := [][]string{
		{applet}, {"/sbin/" + applet}, {"/bin/" + applet},
		{"busybox", applet}, {"/bin/busybox", applet},
	}
	var out []byte
	var err error
	for _, c := range candidates {
		full := append(append([]string(nil), c[1:]...), args...)
		out, err = exec.CommandContext(ctx, c[0], full...).CombinedOutput()
		if err == nil || !errors.Is(err, exec.ErrNotFound) {
			return out, err
		}
	}
	return out, err
}

func firstLine(out []byte, err error) string {
	s := strings.TrimSpace(string(out))
	if s == "" {
		if err != nil {
			return err.Error()
		}
		return "failed"
	}
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return s
}
