// Package kmod manages loadable kernel modules (device drivers) for the firmware.
//
// It provides a safe test-load from /tmp (volatile: a driver that hangs the box is
// cleared by the watchdog reboot, since it was never persisted), a persistent store
// with boot-time auto-load, and a self-healing quarantine: a kept driver that hangs
// the controller at boot is detected and disabled on the next boot, so the box comes
// up clean. OS-touching code (insmod/rmmod, /proc, exec) is in kmod_linux.go; this
// file holds the platform-neutral types, the JSON manifest, and the pure helpers.
package kmod

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Entry is one persistent (kept) driver in the manifest (storage/drivers.json).
type Entry struct {
	Name        string    `json:"name"`        // module name as it appears in lsmod, e.g. "usbnet"
	File        string    `json:"file"`        // filename under the drivers dir, e.g. "usbnet.ko"
	Autoload    bool      `json:"autoload"`    // load at boot
	Description string    `json:"description"` // optional user note
	Size        int64     `json:"size"`        // .ko size in bytes
	SHA256      string    `json:"sha256"`      // integrity of the stored .ko
	Order       int       `json:"order"`       // load order (install order; lower loads first)
	InstalledAt time.Time `json:"installed_at"`
	Quarantined bool      `json:"quarantined"` // disabled after hanging a boot
	LastError   string    `json:"last_error"`  // last load error / quarantine reason

	// System drivers live in /lib/modules and are loaded by udev hotplug, not by
	// the firmware. They are adopted into the manifest on first action so the UI
	// can manage them; SystemPath remembers where the .ko belongs.
	Source     string `json:"source,omitempty"`      // "" = firmware store | "system" = /lib/modules
	SystemPath string `json:"system_path,omitempty"` // original /lib/modules path (system drivers)
	// Parked is where the .ko currently sits when it has been moved out of its
	// home (SD card, or internal fallback): a removed driver, or a system driver
	// with load-at-boot off. Empty = the file is at home.
	Parked   string `json:"parked,omitempty"`
	Archived bool   `json:"archived,omitempty"` // removed by the user; restorable from Parked
}

// SourceSystem marks a driver whose home is the kernel module tree (/lib/modules).
const SourceSystem = "system"

// SDMount is the SD card mount point; parked drivers go to SDMount/ihc-drivers.
var SDMount = "/mnt/mmcblk0p1"

// parkedKind reports where a parked file lives, for the UI: "sd" or "internal".
func parkedKind(path string) string {
	if path == "" {
		return ""
	}
	if strings.HasPrefix(path, SDMount+"/") {
		return "sd"
	}
	return "internal"
}

// LoadedMod is one currently-loaded module parsed from /proc/modules.
type LoadedMod struct {
	Name     string   `json:"name"`
	Size     int64    `json:"size"`
	RefCount int      `json:"refcount"`
	UsedBy   []string `json:"used_by"`
}

// DriverView is one row for the web UI: a kept driver, a loaded module, or both.
type DriverView struct {
	Name     string   `json:"name"`
	Status   string   `json:"status"` // loaded | unloaded | quarantined | unmanaged | archived
	Managed  bool     `json:"managed"`
	Autoload bool     `json:"autoload"`
	Loaded   bool     `json:"loaded"`
	Size     int64    `json:"size"`
	UsedBy   []string `json:"used_by"`
	RefCount int      `json:"refcount"`            // kernel reference count (in use when > 0)
	NeededBy []string `json:"needed_by,omitempty"` // installed drivers whose modinfo depends on this one
	// Boot-time dependency locks (see linkBootDeps):
	BootNeededBy []string `json:"boot_needed_by,omitempty"` // dependants that load at boot (keep this on)
	BootNeeds    []string `json:"boot_needs,omitempty"`     // dependencies that don't load at boot (turn them on first)
	Description  string   `json:"description"`
	Quarantined  bool     `json:"quarantined"`
	LastError    string   `json:"last_error"`
	Source       string   `json:"source,omitempty"`   // "" firmware store | "system" /lib/modules
	Archived     bool     `json:"archived,omitempty"` // removed; restorable
	Parked       string   `json:"parked,omitempty"`   // "sd" | "internal" when the .ko is parked

	// Metadata parsed from the .ko's ELF .modinfo section (best-effort; empty if
	// the file could not be located or has no .modinfo).
	Version    string   `json:"version,omitempty"`
	SrcVersion string   `json:"srcversion,omitempty"`
	VerMagic   string   `json:"vermagic,omitempty"`
	Info       string   `json:"info,omitempty"`
	Author     string   `json:"author,omitempty"`
	License    string   `json:"license,omitempty"`
	Depends    []string `json:"depends,omitempty"`
	Params     int      `json:"params,omitempty"`

	// Version history (see versions_linux.go): Stock marks the controller's
	// original driver; Versions are the inactive older/other versions kept in the
	// version store; RunningSrcVersion is set when the loaded module is not the
	// installed file (a version change waiting for a reboot or Unload + Load).
	Stock             bool          `json:"stock,omitempty"`
	Versions          []VersionView `json:"versions,omitempty"`
	RunningSrcVersion string        `json:"running_srcversion,omitempty"`

	// OtherKernel is the kernel release this kept driver was built for when it
	// is not the running one (e.g. "2.6.38.8" while the new kernel runs): it is
	// kept for that system and never loaded here.
	OtherKernel string `json:"other_kernel,omitempty"`
}

// LibraryMod is one module in the kernel's module library (/lib/modules/<release>;
// on the new kernel that is the Drivers folder in use): the optional drivers,
// loaded on demand when matching hardware appears (hotplug) or by hand.
type LibraryMod struct {
	Name   string   `json:"name"`
	Group  string   `json:"group"` // its folder: "wifi", "network", "serial", "other"
	Size   int64    `json:"size"`
	Loaded bool     `json:"loaded"`
	Info   string   `json:"info,omitempty"`  // modinfo description
	Buses  []string `json:"buses,omitempty"` // device buses it binds by modalias (usb, sdio, of, …)
	IDs    int      `json:"ids"`             // hardware ids (modaliases) it handles

	InFlash bool `json:"in_flash,omitempty"` // a copy that fits this kernel is in the internal memory
	Kept    bool `json:"kept,omitempty"`     // … because the user chose it, not because another needs it
}

// Library is the module library of the running kernel.
type Library struct {
	Release string       `json:"release"`
	Place   string       `json:"place"`    // where the Drivers folder in use is: "sd", "stick", "flash"; "" = none
	CanKeep bool         `json:"can_keep"` // running from the internal memory: single drivers can be copied there
	Modules []LibraryMod `json:"modules"`
}

// aliasStat counts the hardware ids a module handles, from modules.alias.
type aliasStat struct {
	ids   int
	buses []string
}

// parseModulesAlias reads modules.alias ("alias <pattern> <module>") into
// per-module hardware-id counts and buses. Only device aliases ("bus:…") count;
// protocol aliases like "net-pf-10" are not hardware.
func parseModulesAlias(b []byte) map[string]aliasStat {
	out := map[string]aliasStat{}
	for _, ln := range strings.Split(string(b), "\n") {
		f := strings.Fields(ln)
		if len(f) != 3 || f[0] != "alias" {
			continue
		}
		bus, _, ok := strings.Cut(f[1], ":")
		if !ok || bus == "" {
			continue
		}
		st := out[f[2]]
		st.ids++
		found := false
		for _, x := range st.buses {
			if x == bus {
				found = true
				break
			}
		}
		if !found {
			st.buses = append(st.buses, bus)
			sort.Strings(st.buses)
		}
		out[f[2]] = st
	}
	return out
}

// validModName accepts a module name as modprobe/lsmod spell it.
func validModName(n string) bool {
	if n == "" || len(n) > 64 {
		return false
	}
	for _, r := range n {
		if !(r >= '0' && r <= '9' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r == '_' || r == '-') {
			return false
		}
	}
	return true
}

// otherKernel returns the kernel release a module was built for when that is not
// the running release ("" = fits, or unknown). Example: a driver kept under the
// stock 2.6.38 kernel, seen while the new kernel runs.
func otherKernel(vermagic, release string) string {
	if vermagic == "" || release == "" || vermagicCompatible(vermagic, release) {
		return ""
	}
	return strings.Fields(vermagic)[0]
}

// releaseOfModPath returns <release> for a path under /lib/modules/<release>/.
func releaseOfModPath(p string) string {
	rest, ok := strings.CutPrefix(p, "/lib/modules/")
	if !ok {
		return ""
	}
	rel, _, _ := strings.Cut(rest, "/")
	return rel
}

// VersionView is one inactive version of a driver kept in the version store.
type VersionView struct {
	ID         string    `json:"id"` // store identity: srcversion, or "md5-…"
	Version    string    `json:"version,omitempty"`
	SrcVersion string    `json:"srcversion,omitempty"`
	VerMagic   string    `json:"vermagic,omitempty"`
	Size       int64     `json:"size"`
	Stock      bool      `json:"stock,omitempty"` // the controller's original driver
	Where      string    `json:"where"`           // "sd" | "internal"
	SavedAt    time.Time `json:"saved_at"`
	Compatible bool      `json:"compatible"` // vermagic matches the running kernel
}

// versionID is the store identity of a .ko: its srcversion (a hash of the driver
// source, stable across rebuilds of the same source) when it has one, else a
// prefix of the file's md5.
func versionID(mi ModInfo, md5hex string) string {
	if validVersionID(mi.SrcVersion) {
		return mi.SrcVersion
	}
	if len(md5hex) > 12 {
		md5hex = md5hex[:12]
	}
	return "md5-" + md5hex
}

// validVersionID accepts only ids that are safe as a filename (no path parts).
func validVersionID(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for _, r := range id {
		if !(r >= '0' && r <= '9' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r == '-') {
			return false
		}
	}
	return true
}

// vermagicCompatible reports whether a module's vermagic was built for the given
// kernel release (vermagic starts with the release, then the build flags).
func vermagicCompatible(vermagic, release string) bool {
	if vermagic == "" || release == "" {
		return true // unknown: don't block, insmod will still refuse a mismatch
	}
	return vermagic == release || strings.HasPrefix(vermagic, release+" ")
}

// applyModInfo copies parsed .ko metadata onto a UI row.
func (v *DriverView) applyModInfo(mi ModInfo) {
	v.Version = mi.Version
	v.SrcVersion = mi.SrcVersion
	v.VerMagic = mi.VerMagic
	v.Info = mi.Info
	v.Author = mi.Author
	v.License = mi.License
	v.Depends = mi.Depends
	v.Params = mi.Params
}

// TestResult is returned after a /tmp test-load.
type TestResult struct {
	Name   string `json:"name"`   // module name (lsmod), e.g. "rtl_8153"
	File   string `json:"file"`   // stored filename to pass to Install, e.g. "rtl-8153.ko"
	OK     bool   `json:"ok"`     // insmod succeeded
	Loaded bool   `json:"loaded"` // module is present after the attempt
	Output string `json:"output"` // insmod message + dmesg tail (diagnostic)

	// Upgrade: another version of this module is already running, so the upload
	// could not be test-loaded; it was checked against the running kernel
	// (vermagic) instead and, if kept, becomes active at the next reboot (or
	// Unload + Load). The running version is kept as an older version.
	Upgrade       bool   `json:"upgrade,omitempty"`
	Same          bool   `json:"same,omitempty"` // identical to the installed file
	Version       string `json:"version,omitempty"`
	SrcVersion    string `json:"srcversion,omitempty"`
	CurVersion    string `json:"cur_version,omitempty"`
	CurSrcVersion string `json:"cur_srcversion,omitempty"`
}

// sanitizeFile reduces an uploaded filename to a safe basename ending in ".ko".
// It strips any path and keeps only a conservative character set.
func sanitizeFile(name string) string {
	name = name[strings.LastIndexAny(name, `/\`)+1:]
	var b strings.Builder
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9',
			r == '_', r == '-', r == '.':
			b.WriteRune(r)
		}
	}
	s := b.String()
	s = strings.TrimLeft(s, ".") // no leading dots (hidden / traversal)
	if s == "" {
		s = "driver"
	}
	if !strings.HasSuffix(s, ".ko") {
		s += ".ko"
	}
	return s
}

// moduleName is the name lsmod/rmmod use: the file base without ".ko", with "-"
// normalized to "_" (the kernel does this substitution).
func moduleName(file string) string {
	n := strings.TrimSuffix(sanitizeFile(file), ".ko")
	return strings.ReplaceAll(n, "-", "_")
}

func sum256(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// parseProcModules parses the contents of /proc/modules into loaded-module rows.
// Each line is: name size refcount usedby state address. usedby is a comma list or
// "-".
func parseProcModules(b []byte) []LoadedMod {
	var out []LoadedMod
	for _, ln := range strings.Split(string(b), "\n") {
		f := strings.Fields(ln)
		if len(f) < 3 {
			continue
		}
		m := LoadedMod{Name: f[0]}
		m.Size, _ = strconv.ParseInt(f[1], 10, 64)
		m.RefCount, _ = strconv.Atoi(f[2])
		if len(f) >= 4 && f[3] != "-" {
			for _, u := range strings.Split(strings.TrimSuffix(f[3], ","), ",") {
				if u != "" {
					m.UsedBy = append(m.UsedBy, u)
				}
			}
		}
		out = append(out, m)
	}
	return out
}

// busyReason explains why a loaded module cannot be unloaded right now, or "" if
// it can. The kernel refuses rmmod while the refcount is non-zero: either other
// modules link against it (used_by, e.g. cdc_ether -> usbnet) or something else
// holds a reference (an open device, etc.).
func busyReason(lm LoadedMod) string {
	if len(lm.UsedBy) > 0 {
		users := strings.Join(lm.UsedBy, ", ")
		return fmt.Sprintf("%s is in use by %s — unload %s first", lm.Name, users, users)
	}
	if lm.RefCount > 0 {
		return fmt.Sprintf("%s is in use (%d reference(s) held) — stop what uses it first", lm.Name, lm.RefCount)
	}
	return ""
}

// linkNeededBy fills NeededBy: for each driver, the other installed (not removed)
// drivers whose .modinfo "depends" lists it. Removing such a driver leaves its
// dependants unable to load.
func linkNeededBy(views []DriverView) {
	for i := range views {
		views[i].NeededBy = nil
	}
	idx := make(map[string]int, len(views))
	for i, v := range views {
		idx[v.Name] = i
	}
	for _, w := range views {
		if w.Archived {
			continue
		}
		for _, dep := range w.Depends {
			if i, ok := idx[strings.TrimSpace(dep)]; ok && views[i].Name != w.Name {
				views[i].NeededBy = append(views[i].NeededBy, w.Name)
			}
		}
	}
}

// linkBootDeps fills the boot-time dependency locks from .modinfo "depends":
//   - BootNeededBy: dependants with load-at-boot on. While any exist, this
//     driver's load-at-boot must stay on, or they fail at boot (Unknown symbol).
//   - BootNeeds: dependencies (known to the manager) with load-at-boot off. This
//     driver's load-at-boot can't be turned on until they are.
//
// Dependencies the manager doesn't list (built into the kernel) are ignored.
// Call after linkNeededBy.
func linkBootDeps(views []DriverView) {
	idx := make(map[string]int, len(views))
	for i, v := range views {
		idx[v.Name] = i
		views[i].BootNeededBy, views[i].BootNeeds = nil, nil
	}
	for i, v := range views {
		if v.Archived {
			continue
		}
		for _, dep := range v.Depends {
			j, ok := idx[strings.TrimSpace(dep)]
			if !ok || j == i {
				continue
			}
			if v.Autoload {
				views[j].BootNeededBy = append(views[j].BootNeededBy, v.Name)
			}
			if !views[j].Autoload || views[j].Archived {
				views[i].BootNeeds = append(views[i].BootNeeds, views[j].Name)
			}
		}
	}
}

// bootConflict explains why load-at-boot can't be set to on for name, or "".
func bootConflict(views []DriverView, name string, on bool) string {
	for _, v := range views {
		if v.Name != name {
			continue
		}
		if !on && len(v.BootNeededBy) > 0 {
			users := strings.Join(v.BootNeededBy, ", ")
			return fmt.Sprintf("%s loads at boot and needs %s — turn off load at boot for %s first", users, name, users)
		}
		if on && len(v.BootNeeds) > 0 {
			deps := strings.Join(v.BootNeeds, ", ")
			return fmt.Sprintf("%s needs %s, which doesn't load at boot — turn on load at boot for %s first", name, deps, deps)
		}
	}
	return ""
}

// bootOrder orders boot-load entries so each driver comes after the drivers it
// depends on (deps maps name -> .modinfo depends), keeping install order
// otherwise. Dependency cycles fall back to install order.
func bootOrder(ents []Entry, deps map[string][]string) []Entry {
	sorted := append([]Entry(nil), ents...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Order < sorted[j].Order })
	byName := make(map[string]Entry, len(sorted))
	for _, e := range sorted {
		byName[e.Name] = e
	}
	const (
		unseen = iota
		visiting
		done
	)
	state := map[string]int{}
	out := make([]Entry, 0, len(sorted))
	var visit func(e Entry)
	visit = func(e Entry) {
		if state[e.Name] != unseen {
			return // done, or a cycle: leave the rest to install order
		}
		state[e.Name] = visiting
		for _, d := range deps[e.Name] {
			if de, ok := byName[strings.TrimSpace(d)]; ok {
				visit(de)
			}
		}
		state[e.Name] = done
		out = append(out, e)
	}
	for _, e := range sorted {
		visit(e)
	}
	return out
}

// loadedByName indexes loaded modules for quick lookup.
func loadedByName(mods []LoadedMod) map[string]LoadedMod {
	m := make(map[string]LoadedMod, len(mods))
	for _, x := range mods {
		m[x.Name] = x
	}
	return m
}

// mergeViews builds the UI list from the manifest and the loaded modules. Kept
// drivers come first (install order), then any loaded module not in the manifest
// (built-ins / volatile test loads) as unmanaged rows.
func mergeViews(entries []Entry, mods []LoadedMod) []DriverView {
	byName := loadedByName(mods)
	seen := map[string]bool{}
	var out []DriverView

	ents := append([]Entry(nil), entries...)
	sort.SliceStable(ents, func(i, j int) bool { return ents[i].Order < ents[j].Order })
	for _, e := range ents {
		lm, loaded := byName[e.Name]
		v := DriverView{
			Name: e.Name, Managed: true, Autoload: e.Autoload, Loaded: loaded,
			Description: e.Description, Quarantined: e.Quarantined, LastError: e.LastError,
			Size: e.Size, Source: e.Source, Archived: e.Archived, Parked: parkedKind(e.Parked),
		}
		if loaded {
			v.UsedBy = lm.UsedBy
			v.RefCount = lm.RefCount
			if lm.Size > 0 {
				v.Size = lm.Size
			}
		}
		switch {
		case e.Archived && !loaded:
			v.Status = "archived"
		case e.Quarantined:
			v.Status = "quarantined"
		case loaded:
			v.Status = "loaded"
		default:
			v.Status = "unloaded"
		}
		out = append(out, v)
		seen[e.Name] = true
	}

	rest := append([]LoadedMod(nil), mods...)
	sort.Slice(rest, func(i, j int) bool { return rest[i].Name < rest[j].Name })
	for _, lm := range rest {
		if seen[lm.Name] {
			continue
		}
		out = append(out, DriverView{
			Name: lm.Name, Managed: false, Loaded: true, Status: "unmanaged",
			Size: lm.Size, UsedBy: lm.UsedBy, RefCount: lm.RefCount,
		})
	}
	return out
}

// manifest is the persistent driver list, guarded by a mutex and saved atomically
// (temp file + rename), matching the wireless registry convention.
type manifest struct {
	mu      sync.Mutex
	path    string
	entries []Entry
}

func loadManifest(path string) *manifest {
	m := &manifest{path: path}
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, &m.entries)
	}
	return m
}

func (m *manifest) saveLocked() error {
	if m.path == "" {
		return nil
	}
	b, err := json.MarshalIndent(m.entries, "", "  ")
	if err != nil {
		return err
	}
	tmp := m.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, m.path)
}

func (m *manifest) listLocked() []Entry { return append([]Entry(nil), m.entries...) }

func (m *manifest) getLocked(name string) (Entry, int) {
	for i, e := range m.entries {
		if e.Name == name {
			return e, i
		}
	}
	return Entry{}, -1
}

// putLocked adds a new entry or replaces an existing one by name.
func (m *manifest) putLocked(e Entry) {
	if _, i := m.getLocked(e.Name); i >= 0 {
		m.entries[i] = e
		return
	}
	m.entries = append(m.entries, e)
}

func (m *manifest) removeLocked(name string) {
	if _, i := m.getLocked(name); i >= 0 {
		m.entries = append(m.entries[:i], m.entries[i+1:]...)
	}
}

func (m *manifest) nextOrderLocked() int {
	n := 0
	for _, e := range m.entries {
		if e.Order >= n {
			n = e.Order + 1
		}
	}
	return n
}
