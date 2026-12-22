//go:build linux

package kmod

import (
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Version store: when a driver is replaced by another build (an upload on the
// Drivers page, or a switch between versions), the file that was in use is not
// overwritten but moved here, so any version can be switched back to later.
//
// Layout (shared with deploy/install-wifi-driver.sh):
//
//	<root>/<module>/<id>.ko   one file per version; id = srcversion, else "md5-<12 hex>"
//	<root>/<module>/STOCK     id of the controller's original (stock) driver
//
// <root> is <SD>/ihc-drivers/versions when the SD card is mounted, else
// storage/drivers/archive/versions. Both are read, so nothing is lost when the
// card comes and goes; new versions go to the SD card when it is there.

const stockMarker = "STOCK"

// stashed is a file moved into the version store, kept so the move can be undone.
type stashed struct {
	path string // where it is in the store ("" = nothing stashed)
	dup  bool   // the store already had this exact file: the source was deleted
}

// versionRoots lists every place the version store can be, preferred first.
func (m *Manager) versionRoots() []string {
	var roots []string
	if m.sdMount != "" && isMountPoint(m.sdMount) {
		roots = append(roots, filepath.Join(m.sdMount, "ihc-drivers", "versions"))
	}
	return append(roots, filepath.Join(m.internalPark, "versions"))
}

// identity returns a .ko's version id and (best-effort) modinfo.
func (m *Manager) identity(path string) (string, ModInfo, error) {
	sum, err := m.md5Of(path)
	if err != nil {
		return "", ModInfo{}, err
	}
	mi, _ := m.modInfo(path)
	return versionID(mi, sum), mi, nil
}

// md5Of hashes a file, cached by path+mtime+size (List calls this for every row).
func (m *Manager) md5Of(path string) (string, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	key := fmt.Sprintf("%s|%d|%d", path, fi.ModTime().UnixNano(), fi.Size())
	m.cmu.Lock()
	if s, ok := m.md5Cache[key]; ok {
		m.cmu.Unlock()
		return s, nil
	}
	m.cmu.Unlock()
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := md5.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	s := hex.EncodeToString(h.Sum(nil))
	m.cmu.Lock()
	m.md5Cache[key] = s
	m.cmu.Unlock()
	return s, nil
}

// stockID is the recorded id of a driver's original (stock) version, or "".
func (m *Manager) stockID(name string) string {
	for _, r := range m.versionRoots() {
		if b, err := os.ReadFile(filepath.Join(r, name, stockMarker)); err == nil {
			if id := strings.TrimSpace(string(b)); validVersionID(id) {
				return id
			}
		}
	}
	return ""
}

// findVersion returns the path of a stored version, or "".
func (m *Manager) findVersion(name, id string) string {
	if !validVersionID(id) {
		return ""
	}
	for _, r := range m.versionRoots() {
		p := filepath.Join(r, name, id+".ko")
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			return p
		}
	}
	return ""
}

// listVersions returns the stored versions of a driver other than currentID,
// newest first.
func (m *Manager) listVersions(name, currentID string) []VersionView {
	stock := m.stockID(name)
	rel := kernelRelease()
	seen := map[string]bool{}
	var out []VersionView
	for _, r := range m.versionRoots() {
		dir := filepath.Join(r, name)
		ents, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, d := range ents {
			id := strings.TrimSuffix(d.Name(), ".ko")
			if d.IsDir() || !strings.HasSuffix(d.Name(), ".ko") || !validVersionID(id) || id == currentID || seen[id] {
				continue
			}
			fi, err := d.Info()
			if err != nil {
				continue
			}
			seen[id] = true
			p := filepath.Join(dir, d.Name())
			v := VersionView{ID: id, Size: fi.Size(), Stock: id == stock, Where: m.whereKind(p), SavedAt: fi.ModTime()}
			if mi, err := m.modInfo(p); err == nil {
				v.Version, v.SrcVersion, v.VerMagic = mi.Version, mi.SrcVersion, mi.VerMagic
			}
			v.Compatible = vermagicCompatible(v.VerMagic, rel)
			out = append(out, v)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].SavedAt.After(out[j].SavedAt) })
	return out
}

// whereKind reports whether a stored file is on the SD card or internal flash.
func (m *Manager) whereKind(p string) string {
	if m.sdMount != "" && strings.HasPrefix(p, m.sdMount+"/") {
		return "sd"
	}
	return "internal"
}

// stash moves the .ko at path into the version store. markStock records it as
// the driver's original when no original is recorded yet: the first time a
// system driver's file is replaced, the file being replaced is the stock one.
func (m *Manager) stash(name, path string, markStock bool) (stashed, error) {
	id, _, err := m.identity(path)
	if err != nil {
		return stashed{}, err
	}
	base, err := m.parkDir()
	if err != nil {
		return stashed{}, err
	}
	dir := filepath.Join(base, "versions", name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return stashed{}, err
	}
	writeStock := markStock && m.stockID(name) == ""
	if prev := m.findVersion(name, id); prev != "" {
		if s, err := m.md5Of(prev); err == nil && s == mustMD5(m, path) {
			// This exact version is already stored: the copy at path is redundant.
			if err := os.Remove(path); err != nil {
				return stashed{}, err
			}
			if writeStock {
				writeMarker(filepath.Join(filepath.Dir(prev), stockMarker), id)
			}
			return stashed{path: prev, dup: true}, nil
		}
		// Same id, different bytes (a rebuild of the same source): keep both.
		id = fmt.Sprintf("%s-%d", id, time.Now().Unix())
	}
	dst := filepath.Join(dir, id+".ko")
	if err := moveFile(path, dst); err != nil {
		return stashed{}, fmt.Errorf("keep old version of %s: %w", name, err)
	}
	if writeStock {
		writeMarker(filepath.Join(dir, stockMarker), id)
	}
	return stashed{path: dst}, nil
}

func mustMD5(m *Manager, p string) string { s, _ := m.md5Of(p); return s }

// unstash puts a stashed file back at path (undoing stash after a failed swap).
func unstash(st stashed, path string) {
	if st.path == "" {
		return
	}
	if st.dup {
		_ = copyFile(st.path, path)
		return
	}
	_ = moveFile(st.path, path)
}

// UseVersion makes a stored version the installed one: the current file goes to
// the version store and the chosen one takes its place. The running module is
// not touched — the switch takes effect at the next reboot (or Unload + Load).
func (m *Manager) UseVersion(name, id string) error {
	e, err := m.entry(name)
	if err != nil {
		return err
	}
	if e.Archived {
		return fmt.Errorf("driver %q is removed — restore it first", name)
	}
	src := m.findVersion(name, id)
	if src == "" {
		return fmt.Errorf("version %s of %q not found", id, name)
	}
	if mi, err := m.modInfo(src); err == nil {
		if rel := kernelRelease(); !vermagicCompatible(mi.VerMagic, rel) {
			return fmt.Errorf("version %s of %q was built for another kernel (%s; this controller runs %s)", id, name, mi.VerMagic, rel)
		}
	}
	cur := m.koPathFor(e)
	if cur == "" {
		return fmt.Errorf("driver %q has no file location", name)
	}
	var st stashed
	if _, err := os.Stat(cur); err == nil {
		if st, err = m.stash(name, cur, e.Source == SourceSystem); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(filepath.Dir(cur), 0o755); err != nil {
		unstash(st, cur)
		return err
	}
	if err := moveFile(src, cur); err != nil {
		unstash(st, cur)
		return fmt.Errorf("switch %s to %s: %w", name, id, err)
	}
	if b, err := os.ReadFile(cur); err == nil {
		e.Size, e.SHA256 = int64(len(b)), sum256(b)
	}
	e.InstalledAt = time.Now()
	e.Quarantined = false
	e.LastError = ""
	return m.save(e)
}

// dropStoredCopy deletes a stored version identical to the active file at path:
// once a version is active again it is not an "older version".
func (m *Manager) dropStoredCopy(name, path string) {
	id, _, err := m.identity(path)
	if err != nil {
		return
	}
	if p := m.findVersion(name, id); p != "" && mustMD5(m, p) == mustMD5(m, path) {
		_ = os.Remove(p)
	}
}

// DeleteVersion permanently deletes one stored (inactive) version.
func (m *Manager) DeleteVersion(name, id string) error {
	p := m.findVersion(name, id)
	if p == "" {
		return fmt.Errorf("version %s of %q not found", id, name)
	}
	return os.Remove(p)
}

// removeVersions deletes every stored version of a driver (on Purge).
func (m *Manager) removeVersions(name string) {
	if name == "" || strings.ContainsAny(name, `/\`) || strings.HasPrefix(name, ".") {
		return
	}
	for _, r := range m.versionRoots() {
		_ = os.RemoveAll(filepath.Join(r, name))
	}
}

// runningSrcVersion is the srcversion of the loaded module, from sysfs ("" if
// not loaded or the module has none).
func runningSrcVersion(name string) string {
	b, err := os.ReadFile(filepath.Join("/sys/module", name, "srcversion"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// kernelRelease is the running kernel's release, e.g. "2.6.38.8".
func kernelRelease() string {
	b, err := os.ReadFile("/proc/sys/kernel/osrelease")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// writeFileSync writes data to path via a fsync'd temp file and a rename, so a
// power cut never leaves a half-written driver in place.
func writeFileSync(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".new"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		_ = os.Remove(tmp)
	}
	return err
}
