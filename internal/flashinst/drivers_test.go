package flashinst

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"ihc-fw/internal/kmod"
	"ihc-fw/internal/kmod/kmodtest"
)

func read(name string) string {
	b, _ := os.ReadFile(name)
	return string(b)
}

// sameTree compares two Drivers folders.
func sameTree(t *testing.T, when, a, b string) {
	t.Helper()
	fa, _, _ := driverFiles(a)
	fb, _, _ := driverFiles(b)
	if len(fa) == 0 || !slices.Equal(fa, fb) {
		t.Fatalf("%s: files\n %v\n %v", when, fa, fb)
	}
	for _, f := range fa {
		if read(filepath.Join(a, f)) != read(filepath.Join(b, f)) {
			t.Errorf("%s: %s differs", when, f)
		}
	}
}

// With an SD card the whole folder goes there, and nothing but it; the stick keeps
// its copy and still starts the box.
func TestDriversToCard(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	id := b.backup()
	stick, card := filepath.Join(b.stick, driversDir), filepath.Join(b.sd, driversDir)
	put(t, filepath.Join(b.sd, "photos", "a.jpg"), "photo")
	put(t, filepath.Join(b.sd, "ihc-modules", "x.ko"), "older layout")
	install := func(when string) {
		t.Helper()
		if err := b.do(b.in.Install(id, true, nil, false)); err != nil {
			t.Fatal(when, err)
		}
		sameTree(t, when, stick, card)
		if read(filepath.Join(b.sd, "photos", "a.jpg")) != "photo" || read(filepath.Join(b.sd, "ihc-modules", "x.ko")) == "" {
			t.Errorf("%s: other folders on the card changed", when)
		}
		if exists(filepath.Join(b.ubi, kmod.FlashFolder)) {
			t.Errorf("%s: drivers in the flash that nobody asked for", when)
		}
		if b.in.State().Stick != "start" {
			t.Errorf("%s: the stick does not start any more", when)
		}
	}
	install("empty card")

	// the same build, damaged on the card
	put(t, filepath.Join(card, "wifi", "lib80.ko"), "damaged")
	os.Remove(filepath.Join(card, "modules.dep"))
	install("damaged")

	// another build, and a rest of a copy that was interrupted
	os.RemoveAll(card)
	os.Rename(kmodtest.Folder(t, "#1"), card)
	put(t, filepath.Join(card, "wifi", "gone.ko"), "only in the old one")
	put(t, filepath.Join(card+".new", "wifi", "rest.ko"), "rest")
	install("other build")
	if exists(card + ".new") {
		t.Error("the temporary folder is still there")
	}

	// the power went away between removing the old folder and renaming the new one
	os.Rename(card, card+".new")
	install("almost done")
}

func TestDriversRefusals(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	id := b.backup()
	ops, env := b.chip.Ops, maps.Clone(b.env)
	refuse := func(what, msg string, names ...string) {
		t.Helper()
		for _, dry := range []bool{true, false} {
			err := b.do(b.in.Install(id, true, names, dry))
			if err == nil || !strings.Contains(err.Error(), msg) {
				t.Errorf("%s: %v", what, err)
			}
			if b.chip.Ops != ops || !maps.Equal(env, b.env) {
				t.Fatalf("%s: something was written to the flash", what)
			}
		}
	}
	b.free = 1 << 20
	refuse("card full", "MB free")
	b.free = 1 << 30
	refuse("unknown driver", "not in the Drivers folder", "nothere")

	card := filepath.Join(b.sd, driversDir)
	put(t, filepath.Join(card, "printer.exe"), "mine")
	refuse("somebody else's folder", "not from this system")
	if read(filepath.Join(card, "printer.exe")) != "mine" {
		t.Error("somebody else's folder was touched")
	}
	os.RemoveAll(card)

	// the card is pulled out: found out before the flash is touched
	b.in.Sys.SDCard = func() string { return "/proc/pulled-out" }
	if err := b.do(b.in.Install(id, true, nil, false)); err == nil || b.chip.Ops != ops || !maps.Equal(env, b.env) {
		t.Errorf("card pulled out: %v, flash written: %v", err, b.chip.Ops != ops)
	}
	b.in.Sys.SDCard = func() string { return b.sd }
	stick := b.stick
	b.stick = t.TempDir()
	os.Rename(filepath.Join(stick, stickStart), filepath.Join(b.stick, stickStart))
	refuse("stick without drivers", "no Drivers folder", "usbwifi")
	if err := b.do(b.in.Install(id, true, nil, true)); err != nil {
		t.Error("a stick without drivers can be installed:", err)
	}
}

// Without an SD card the drivers stay on the stick, which becomes the spare. The
// flash only gets the drivers that were named.
func TestInstallWithoutCard(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	id := b.backup() // on a card that is taken out afterwards
	b.in.Sys.SDCard = func() string { return "" }
	before := read(filepath.Join(b.sd, "ihc-boot", "uImage"))
	if err := b.in.Do(Request{Action: "stick", Target: "spare"}); err == nil {
		t.Error("nothing is installed, but the stick was made the spare")
	}
	if err := b.do(b.in.Install(id, false, nil, false)); err != nil {
		t.Fatal(err)
	}
	b.startable("no card", false)
	if exists(filepath.Join(b.ubi, kmod.FlashFolder)) {
		t.Error("drivers in the flash that nobody asked for")
	}
	if s := b.in.State().Stick; s != "spare" || exists(filepath.Join(b.stick, stickStart)) {
		t.Errorf("the stick would start instead of the flash (%q)", s)
	}
	if exists(filepath.Join(b.sd, driversDir)) || read(filepath.Join(b.sd, "ihc-boot", "uImage")) != before {
		t.Error("something was written to the card")
	}

	// again from the same session, now with a driver
	if err := b.do(b.in.Install(id, false, []string{"usbwifi"}, false)); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(b.ubi, kmod.FlashFolder)
	if got := kmod.Kept(dst); !slices.Equal(got, []string{"usbwifi"}) || kmod.BuildOf(dst) != "#2" {
		t.Errorf("kept %v of %q", got, kmod.BuildOf(dst))
	}
	for f, want := range map[string]bool{"wifi/usbwifi.ko": true, "wifi/lib80.ko": true, "firmware/maker/chip.bin": true, "serial/ch341.ko": false} {
		if exists(filepath.Join(dst, f)) != want {
			t.Errorf("%s in the flash: want %v", f, want)
		}
	}

	// back to a stick that starts, with an older start folder in the way
	b.from = "nand"
	put(t, filepath.Join(b.stick, stickStart, "uboot-log.txt"), "log")
	for _, role := range []string{"start", "start", "spare", "start"} {
		if err := b.in.Do(Request{Action: "stick", Target: role}); err != nil {
			t.Fatal(err)
		}
		if got := b.in.State().Stick; got != role {
			t.Errorf("stick is %q, want %q", got, role)
		}
	}
	if err := b.in.SetStick("other"); err == nil {
		t.Error("unknown role accepted")
	}
}

// The last step makes the stick the spare. Until then the stick starts the box.
func TestNoCardPowerCut(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	id := b.backup()
	b.in.Sys.SDCard = func() string { return "" }
	start := b.chip.Ops
	if err := b.do(b.in.Install(id, true, nil, false)); err != nil {
		t.Fatal(err)
	}
	total := b.chip.Ops - start
	for _, n := range []int{1, total / 2, total - 1} {
		if err := b.in.setStick(false); err != nil {
			t.Fatal(err)
		}
		b.env["ihc_flash"] = "0"
		b.chip.PowerAfter = b.chip.Ops + n
		err := b.do(b.in.Install(id, true, nil, false))
		b.chip.PowerAfter = 0
		if err == nil || b.in.stickRole() != "start" {
			t.Errorf("cut after %d of %d: %v, stick %q", n, total, err, b.in.stickRole())
		}
	}
}

// The restart after an installation or a restore waits for the stick only when the box
// would start from it otherwise.
func TestRestartFlash(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	type call struct {
		reason string
		pull   bool
	}
	calls := make(chan call, 1)
	b.in.Sys.Restart = func(reason string, pull bool) { calls <- call{reason, pull} }
	want := func(when string, pull bool) {
		t.Helper()
		if s := b.in.State(); s.PullStick != pull {
			t.Errorf("%s: the page says %v, want %v", when, s.PullStick, pull)
		}
		if err := b.in.Do(Request{Action: "restart"}); err != nil {
			t.Fatal(err)
		}
		select {
		case c := <-calls:
			if c.reason != "flash" || c.pull != pull {
				t.Errorf("%s: %+v, want pull %v", when, c, pull)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("no restart")
		}
	}
	id := b.backup()
	if err := b.do(b.in.Install(id, false, nil, false)); err != nil {
		t.Fatal(err)
	}
	want("installed, the stick starts", true)
	if err := b.in.SetStick("spare"); err != nil {
		t.Fatal(err)
	}
	want("installed, the stick is the spare", false)
	if err := b.do(b.in.Restore(id)); err != nil {
		t.Fatal(err)
	}
	delete(b.env, "ihc_flash") // the simulated settings are not in the simulated flash
	want("restored", true)     // the stick's U-Boot would start a spare copy
	b.in.Sys.Stick = func() string { return "" }
	want("restored, no stick", false)
}
