//go:build linux

package kmod

import (
	"os"
	"path/filepath"
	"testing"
)

func stage(t *testing.T, m *Manager, file, content string) {
	t.Helper()
	if err := os.MkdirAll(m.testDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(m.testDir, file), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func row(t *testing.T, m *Manager, name string) DriverView {
	t.Helper()
	for _, v := range m.List() {
		if v.Name == name {
			return v
		}
	}
	t.Fatalf("no row for %q", name)
	return DriverView{}
}

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// A new version of a system driver replaces the file udev loads, and the
// original is kept as the stock version; switching back and forth swaps files.
func TestSystemDriverUpgradeKeepsStockVersion(t *testing.T) {
	m, sysKo := newTestManager(t)

	stage(t, m, "ihcfakewl.ko", "fake-ko-fixed")
	if _, err := m.Install("ihcfakewl.ko"); err != nil {
		t.Fatalf("install: %v", err)
	}
	if got := readFile(t, sysKo); got != "fake-ko-fixed" {
		t.Fatalf("new version must replace the system file, got %q", got)
	}
	e := getEntry(t, m, "ihcfakewl")
	if e.Source != SourceSystem || e.SystemPath != sysKo || !e.Autoload {
		t.Fatalf("must stay a system driver at home: %+v", e)
	}
	if exists(filepath.Join(m.driversDir, "ihcfakewl.ko")) {
		t.Error("a system driver's new version must not go to the firmware store")
	}
	v := row(t, m, "ihcfakewl")
	if v.Stock || len(v.Versions) != 1 || !v.Versions[0].Stock || v.Versions[0].Where != "internal" {
		t.Fatalf("want current non-stock + one stock older version: stock=%v versions=%+v", v.Stock, v.Versions)
	}
	stockID := v.Versions[0].ID

	// Re-installing the same build changes nothing.
	stage(t, m, "ihcfakewl.ko", "fake-ko-fixed")
	if _, err := m.Install("ihcfakewl.ko"); err != nil {
		t.Fatalf("reinstall: %v", err)
	}
	if n := len(row(t, m, "ihcfakewl").Versions); n != 1 {
		t.Fatalf("same build must not add a version, have %d", n)
	}

	// Switch back to stock: the fixed build becomes the older version.
	if err := m.UseVersion("ihcfakewl", stockID); err != nil {
		t.Fatalf("use stock: %v", err)
	}
	if got := readFile(t, sysKo); got != "fake-ko-system" {
		t.Fatalf("stock must be back home, got %q", got)
	}
	v = row(t, m, "ihcfakewl")
	if !v.Stock || len(v.Versions) != 1 || v.Versions[0].Stock {
		t.Fatalf("after revert: stock=%v versions=%+v", v.Stock, v.Versions)
	}
	fixedID := v.Versions[0].ID

	// And forward again; the stock marker is not moved to the fixed build.
	if err := m.UseVersion("ihcfakewl", fixedID); err != nil {
		t.Fatalf("use fixed: %v", err)
	}
	if got := readFile(t, sysKo); got != "fake-ko-fixed" {
		t.Fatalf("fixed must be home, got %q", got)
	}
	if v = row(t, m, "ihcfakewl"); v.Stock || len(v.Versions) != 1 || !v.Versions[0].Stock {
		t.Fatalf("after re-switch: stock=%v versions=%+v", v.Stock, v.Versions)
	}

	if err := m.UseVersion("ihcfakewl", "nope"); err == nil {
		t.Error("unknown version must fail")
	}
	if err := m.UseVersion("ihcfakewl", "../../etc"); err == nil {
		t.Error("a path as version id must be rejected")
	}

	// Delete the stored stock version.
	if err := m.DeleteVersion("ihcfakewl", stockID); err != nil {
		t.Fatalf("delete version: %v", err)
	}
	if n := len(row(t, m, "ihcfakewl").Versions); n != 0 {
		t.Fatalf("deleted version still listed (%d)", n)
	}
}

// Firmware-store drivers get the same history; purge deletes it too.
func TestFirmwareDriverVersionsAndPurge(t *testing.T) {
	m, _ := newTestManager(t)
	stage(t, m, "ihcfakeeth.ko", "eth-v1")
	if _, err := m.Install("ihcfakeeth.ko"); err != nil {
		t.Fatal(err)
	}
	stage(t, m, "ihcfakeeth.ko", "eth-v2")
	if _, err := m.Install("ihcfakeeth.ko"); err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(m.driversDir, "ihcfakeeth.ko")
	if got := readFile(t, home); got != "eth-v2" {
		t.Fatalf("home = %q, want eth-v2", got)
	}
	v := row(t, m, "ihcfakeeth")
	if len(v.Versions) != 1 || v.Versions[0].Stock {
		t.Fatalf("want one non-stock older version, got %+v", v.Versions)
	}
	if err := m.UseVersion("ihcfakeeth", v.Versions[0].ID); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, home); got != "eth-v1" {
		t.Fatalf("home = %q after switch, want eth-v1", got)
	}

	// Uploading v2 again while it sits in the store: the stored copy is dropped.
	stage(t, m, "ihcfakeeth.ko", "eth-v2")
	if _, err := m.Install("ihcfakeeth.ko"); err != nil {
		t.Fatal(err)
	}
	if v = row(t, m, "ihcfakeeth"); len(v.Versions) != 1 {
		t.Fatalf("want only v1 stored after re-installing v2, got %+v", v.Versions)
	}
	if ents, _ := os.ReadDir(filepath.Join(m.internalPark, "versions", "ihcfakeeth")); len(ents) != 1 {
		t.Fatalf("store must hold exactly v1, has %d files", len(ents))
	}

	// Installing over a removed driver keeps the removed copy as a version.
	if err := m.Remove("ihcfakeeth"); err != nil {
		t.Fatal(err)
	}
	stage(t, m, "ihcfakeeth.ko", "eth-v3")
	if _, err := m.Install("ihcfakeeth.ko"); err != nil {
		t.Fatal(err)
	}
	if e := getEntry(t, m, "ihcfakeeth"); e.Archived || e.Parked != "" {
		t.Fatalf("install must un-remove: %+v", e)
	}
	if n := len(row(t, m, "ihcfakeeth").Versions); n != 2 {
		t.Fatalf("want 2 older versions (v1 parked + v2), got %d", n)
	}

	if err := m.Remove("ihcfakeeth"); err != nil {
		t.Fatal(err)
	}
	if err := m.Purge("ihcfakeeth"); err != nil {
		t.Fatal(err)
	}
	if exists(filepath.Join(m.internalPark, "versions", "ihcfakeeth")) {
		t.Error("purge must delete the stored versions")
	}
}
