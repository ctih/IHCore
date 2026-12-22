//go:build linux

package kmod

import (
	"os"
	"path/filepath"
	"testing"
)

// newTestManager builds a Manager rooted in a temp dir with a fake kernel module
// tree containing one system driver, ihcfakewl.ko. No SD card is mounted, so
// parked files go to the internal fallback dir.
func newTestManager(t *testing.T) (*Manager, string) {
	t.Helper()
	root := t.TempDir()
	sys := filepath.Join(root, "lib", "modules", "2.6.38.8", "kernel", "drivers", "net")
	if err := os.MkdirAll(sys, 0o755); err != nil {
		t.Fatal(err)
	}
	sysKo := filepath.Join(sys, "ihcfakewl.ko")
	if err := os.WriteFile(sysKo, []byte("fake-ko-system"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := New(filepath.Join(root, "storage", "drivers"), filepath.Join(root, "storage", "drivers.json"))
	m.modRoot = filepath.Join(root, "lib", "modules", "2.6.38.8")
	m.sdMount = filepath.Join(root, "sd") // not a mount point -> internal fallback
	m.testDir = filepath.Join(root, "tmp")
	return m, sysKo
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func getEntry(t *testing.T, m *Manager, name string) Entry {
	t.Helper()
	m.man.mu.Lock()
	defer m.man.mu.Unlock()
	e, i := m.man.getLocked(name)
	if i < 0 {
		t.Fatalf("no manifest entry for %q", name)
	}
	return e
}

func TestSystemDriverBootToggleAndRemoveRestorePurge(t *testing.T) {
	m, sysKo := newTestManager(t)

	// Load at boot OFF adopts the system driver and parks its .ko.
	if err := m.SetAutoload("ihcfakewl", false); err != nil {
		t.Fatalf("autoload off: %v", err)
	}
	e := getEntry(t, m, "ihcfakewl")
	if e.Source != SourceSystem || e.SystemPath != sysKo || e.Autoload {
		t.Fatalf("adopted entry wrong: %+v", e)
	}
	if exists(sysKo) || !exists(e.Parked) {
		t.Fatalf("boot-off must park the .ko: sys=%v parked=%v", exists(sysKo), exists(e.Parked))
	}
	if parkedKind(e.Parked) != "internal" {
		t.Errorf("parked kind = %q, want internal (no SD mounted)", parkedKind(e.Parked))
	}

	// Load at boot ON moves it back home.
	if err := m.SetAutoload("ihcfakewl", true); err != nil {
		t.Fatalf("autoload on: %v", err)
	}
	e = getEntry(t, m, "ihcfakewl")
	if !exists(sysKo) || e.Parked != "" || !e.Autoload {
		t.Fatalf("boot-on must restore the .ko home: %+v", e)
	}

	// Remove parks it and marks it archived; it shows as a removed row.
	if err := m.Remove("ihcfakewl"); err != nil {
		t.Fatalf("remove: %v", err)
	}
	e = getEntry(t, m, "ihcfakewl")
	if !e.Archived || e.Autoload || exists(sysKo) || !exists(e.Parked) {
		t.Fatalf("remove must park + archive: %+v", e)
	}
	var row *DriverView
	for _, v := range m.List() {
		if v.Name == "ihcfakewl" {
			v := v
			row = &v
		}
	}
	if row == nil || row.Status != "archived" || !row.Archived || row.Parked != "internal" {
		t.Fatalf("removed row wrong: %+v", row)
	}
	if err := m.Load("ihcfakewl"); err == nil {
		t.Error("loading a removed driver must fail")
	}

	// Restore puts it back exactly where it came from.
	if err := m.Restore("ihcfakewl"); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if b, err := os.ReadFile(sysKo); err != nil || string(b) != "fake-ko-system" {
		t.Fatalf("restored file wrong: %q %v", b, err)
	}
	if e = getEntry(t, m, "ihcfakewl"); e.Archived || !e.Autoload || e.Parked != "" {
		t.Fatalf("restored entry wrong: %+v", e)
	}

	// Purge is only allowed once removed, then deletes the parked copy for good.
	if err := m.Purge("ihcfakewl"); err == nil {
		t.Error("purge of an installed driver must fail")
	}
	if err := m.Remove("ihcfakewl"); err != nil {
		t.Fatalf("remove 2: %v", err)
	}
	parked := getEntry(t, m, "ihcfakewl").Parked
	if err := m.Purge("ihcfakewl"); err != nil {
		t.Fatalf("purge: %v", err)
	}
	if exists(parked) {
		t.Error("purge must delete the parked file")
	}
	m.man.mu.Lock()
	_, i := m.man.getLocked("ihcfakewl")
	m.man.mu.Unlock()
	if i >= 0 {
		t.Error("purge must forget the driver")
	}
}

func TestFirmwareDriverRemoveRestore(t *testing.T) {
	m, _ := newTestManager(t)
	if err := os.MkdirAll(m.testDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(m.testDir, "ihcfakeeth.ko"), []byte("fake-ko-fw"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Install("ihcfakeeth.ko"); err != nil {
		t.Fatalf("install: %v", err)
	}
	home := filepath.Join(m.driversDir, "ihcfakeeth.ko")
	if err := m.Remove("ihcfakeeth"); err != nil {
		t.Fatalf("remove: %v", err)
	}
	e := getEntry(t, m, "ihcfakeeth")
	if exists(home) || !exists(e.Parked) || !e.Archived {
		t.Fatalf("remove must park, not delete: %+v", e)
	}
	if err := m.Restore("ihcfakeeth"); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if !exists(home) || getEntry(t, m, "ihcfakeeth").Archived {
		t.Fatal("restore must move the driver back to the store")
	}
}

func TestMoveFileAcrossCopyPath(t *testing.T) {
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "a.ko"), filepath.Join(dir, "sub", "b.ko")
	if err := os.WriteFile(src, []byte("payload"), 0o644); err != nil {
		t.Fatal(err)
	}
	// dst dir missing: rename fails and the copy fallback fails too; src must survive.
	if err := moveFile(src, dst); err == nil {
		t.Fatal("expected an error moving into a missing dir")
	}
	if !exists(src) || exists(dst) {
		t.Fatal("failed move must leave src intact and no partial dst")
	}
}
