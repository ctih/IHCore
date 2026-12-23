package kmod

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"ihc-fw/internal/kmod/kmodtest"
)

func putFile(t *testing.T, name, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func tree(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(dir, p)
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	slices.Sort(out)
	return out
}

func TestSetKept(t *testing.T) {
	src, dst := kmodtest.Folder(t, "#1"), filepath.Join(t.TempDir(), "ihc/Drivers")
	index := []string{stampFile, keptFile, "modules.alias", "modules.dep"}
	check := func(names string, files ...string) {
		t.Helper()
		if got := strings.Join(Kept(dst), " "); got != names {
			t.Errorf("kept %q, want %q", got, names)
		}
		if len(files) > 0 {
			files = append(files, index...)
			slices.Sort(files)
		}
		if got := tree(t, dst); !slices.Equal(got, files) {
			t.Errorf("%s: files\n %v, want\n %v", names, got, files)
		}
	}
	set := func(src string, names ...string) {
		t.Helper()
		if err := SetKept(src, dst, names); err != nil {
			t.Fatal(err)
		}
	}
	wifi := []string{"firmware/lib.bin", "firmware/maker/chip.bin", "wifi/lib80.ko", "wifi/usbwifi.ko"}
	set(src, "usbwifi")
	check("usbwifi", wifi...)
	set(src, "usb-two", "usbwifi", "usbwifi") // shares the library
	check("usb-two usbwifi", append([]string{"wifi/usb-two.ko"}, wifi...)...)
	set(dst, "usb-two") // removing needs no other copy
	check("usb-two", "firmware/lib.bin", "wifi/lib80.ko", "wifi/usb-two.ko")

	if err := SetKept(src, dst, []string{"nothere"}); err == nil {
		t.Error("unknown driver accepted")
	}
	check("usb-two", "firmware/lib.bin", "wifi/lib80.ko", "wifi/usb-two.ko")

	// A newer system: everything is replaced, also files of the same size.
	src2 := kmodtest.Folder(t, "#2")
	set(src2, "usbwifi")
	check("usbwifi", wifi...)
	if b, _ := os.ReadFile(filepath.Join(dst, "firmware/maker/chip.bin")); string(b) != "chip #2" || stamp(dst) != "#2" {
		t.Errorf("not replaced: %q, %q", b, stamp(dst))
	}
	set(src2)
	check("")
	if len(tree(t, src2)) != len(tree(t, src)) {
		t.Error("the source changed")
	}
}

func TestLibraryKeep(t *testing.T) {
	m, _ := newTestManager(t)
	m.modRoot, m.placeFile = kmodtest.Folder(t, "#1"), filepath.Join(t.TempDir(), "place")
	if err := m.LibraryKeep("usbwifi", true); err == nil {
		t.Error("possible although the system does not run from the internal memory")
	}
	if m.Library().CanKeep {
		t.Error("offered although the system does not run from the internal memory")
	}
	m.flash = filepath.Join(t.TempDir(), "ihc/Drivers")
	if err := m.LibraryKeep("usbwifi", true); err == nil {
		t.Error("possible without a stick or SD card")
	}
	putFile(t, m.placeFile, "stick\n")
	c, err := m.LibraryKeepCost("usbwifi")
	if err != nil || c.Files != 7 || c.Bytes == 0 || c.Free == 0 {
		t.Errorf("%+v, %v", c, err)
	}
	if err := m.LibraryKeep("usbwifi", true); err != nil {
		t.Fatal(err)
	}
	if c, err := m.LibraryKeepCost("usb-two"); err != nil || c.Files != 1 {
		t.Errorf("the shared library is counted again: %+v, %v", c, err)
	}
	l := m.Library()
	got := map[string][2]bool{}
	for _, x := range l.Modules {
		got[x.Name] = [2]bool{x.InFlash, x.Kept}
	}
	if l.Place != "stick" || !l.CanKeep || got["usbwifi"] != [2]bool{true, true} || got["lib80"] != [2]bool{true, false} || got["ch341"] != [2]bool{} {
		t.Errorf("%+v %v", l, got)
	}
	// the stick is pulled out: only removing is still possible
	m.modRoot = m.flash
	putFile(t, m.placeFile, "flash\n")
	if err := m.LibraryKeep("ch341", true); err == nil {
		t.Error("added without a source")
	}
	if err := m.LibraryKeep("usbwifi", false); err != nil {
		t.Error(err)
	}
	if exists(m.flash) {
		t.Error("the empty folder is still there")
	}
}
