package flashinst

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"ihc-fw/internal/kmod"
	"ihc-fw/internal/kmod/kmodtest"
	"ihc-fw/internal/nand/nandsim"
	"ihc-fw/internal/update"
)

const (
	oldVer, newVer     = "0.3.0", "0.4.0"
	oldBuild, newBuild = "#2", "#3"
	fillNew            = 100 // new images are filled with other bytes
)

// ubox is a box with version 0.3.0 and an archive of 0.4.0. It knows what U-Boot does.
type ubox struct {
	*box
	flash   bool
	m       update.Manifest
	archive string
	broken  map[string]bool // kernels that do not run
	sick    map[string]bool // versions whose ihcd does not run well
	fileOps []int           // the operations that change files
	kernel  string          // what is running
	ram     string
	prev    bool
	restart atomic.Int32
	pull    atomic.Bool // the last restart waits for the stick
}

func newUBox(t *testing.T, flash bool, keep ...string) *ubox {
	b := &ubox{box: newBox(t), flash: flash, broken: map[string]bool{}, sick: map[string]bool{}, kernel: oldBuild}
	put(t, filepath.Join(b.in.Data, "ihc/ihcd"), oldVer)
	os.Remove(filepath.Join(b.in.Data, "ihc/ihcd.prev"))
	if flash {
		id := b.backup()
		if err := b.do(b.in.Install(id, false, keep, false)); err != nil {
			t.Fatal(err)
		}
		b.in.Data, b.from = b.ubi, "nand"
	}
	b.in.Version, b.chip.Ops = oldVer, 0
	s := &b.in.Sys
	s.Kernel = func() string { return b.kernel }
	s.PrevBoot = func() bool { return b.prev }
	s.Restart = func(_ string, pull bool) { b.pull.Store(pull); b.restart.Add(1) }
	s.Try = func(p string) (string, error) { return read(p), nil }
	s.Op = func() error {
		if b.chip.PowerAfter > 0 && b.chip.Ops >= b.chip.PowerAfter {
			return nandsim.ErrPower
		}
		b.fileOps = append(b.fileOps, b.chip.Ops)
		b.chip.Ops++
		return nil
	}

	src := t.TempDir()
	files := []update.File{}
	add := func(name, content string) {
		p := filepath.Join(src, filepath.FromSlash(name))
		put(t, p, content)
		files = append(files, update.File{Name: name, Path: p})
	}
	add("ihcd", newVer)
	for _, im := range []image{imgKernel, imgInitrd, imgScript, imgUBoot} {
		add("ihc/"+im.file, string(uimage(im.kind, im.load, 2*block+99, byte(im.at>>16)+3+fillNew)))
	}
	drv := kmodtest.Folder(t, newBuild)
	names, _, _ := driverFiles(drv)
	for _, n := range names {
		add("Drivers/"+filepath.ToSlash(n), read(filepath.Join(drv, n)))
	}
	var buf bytes.Buffer
	n, err := update.Pack(&buf, files)
	if err != nil {
		t.Fatal(err)
	}
	b.archive = filepath.Join(src, "archive")
	put(t, b.archive, buf.String())
	b.m = update.Manifest{Version: newVer, Build: newBuild, File: "x.tar.gz", Size: int64(buf.Len()), SHA256: strings.Repeat("0", 64), Unpacked: n}
	return b
}

func (b *ubox) fetch(_ context.Context, dst string, _ func(done, total int64)) error {
	return os.WriteFile(dst, []byte(read(b.archive)), 0o644)
}

func (b *ubox) update() error { return b.do(b.in.Update(b.m, b.fetch, false)) }

func buildOfImage(im image, c []byte) string {
	if checkImage(im, c) != nil {
		return ""
	}
	if c[64] >= fillNew && c[64] != byte(im.at>>16)+3 {
		return newBuild
	}
	return oldBuild
}

// system returns what a folder or the flash would start: "" if it is not complete.
func (b *ubox) system(dir string) (kernel, ram string) {
	get := func(im image) string {
		if dir == "flash" {
			c, err := b.in.readFlash(im)
			if err != nil {
				return ""
			}
			return buildOfImage(im, c)
		}
		return buildOfImage(im, []byte(read(filepath.Join(dir, im.file))))
	}
	return get(imgKernel), get(imgInitrd)
}

// boot switches the box on and lets U-Boot, /init and ihcd do their part until the box
// stays up. It returns the version that runs then.
func (b *ubox) boot(when string) string {
	b.t.Helper()
	b.chip.PowerAfter = 0
	bootfail := 0
	for range 12 {
		bootfail++
		type place struct {
			dir, from string
			prev      bool
		}
		order := []place{{filepath.Join(b.stick, "ihc"), "usb", false}, {filepath.Join(b.stick, "ihc-prev"), "usb", true}}
		if b.flash {
			order = []place{{"flash", "nand", false}, {filepath.Join(b.sd, "ihc-spare"), "spare", false}, {filepath.Join(b.stick, "ihc-spare"), "spare", false}}
		}
		if bootfail >= 3 {
			order = order[1:]
		}
		b.kernel = ""
		for _, p := range order {
			if k, r := b.system(p.dir); k != "" && r != "" {
				b.kernel, b.ram, b.from, b.prev = k, r, p.from, p.prev
				break
			}
		}
		if b.kernel == "" {
			b.t.Fatalf("%s: nothing starts", when)
		}
		if b.broken[b.kernel] {
			continue
		}
		b.in.job = nil
		b.in.Version = "" // the old program asks, whatever its name is now
		code, err := b.in.Boot(b.ram)
		if err != nil {
			b.t.Fatalf("%s: boot: %v", when, err)
		}
		if code == BootRestart {
			bootfail = 0
			continue
		}
		v := read(b.in.prog())
		b.in.Version = v
		if b.sick[v] {
			if code != BootTrial {
				b.t.Fatalf("%s: a sick version is not on trial", when)
			}
			if err := b.in.Rollback(Unhealthy); err != nil {
				b.t.Fatalf("%s: rollback: %v", when, err)
			}
			continue // ihc-stock restarts
		}
		if err := b.in.Commit(); err != nil {
			b.t.Fatalf("%s: commit: %v", when, err)
		}
		return v
	}
	b.t.Fatalf("%s: the box keeps restarting", when)
	return ""
}

// whole checks that everything belongs to version v and nothing is left lying about.
func (b *ubox) whole(when, v string) {
	b.t.Helper()
	build := oldBuild
	if v == newVer {
		build = newBuild
	}
	k, r := b.system("flash")
	dirs := []string{filepath.Join(b.sd, driversDir), filepath.Join(b.in.Data, kmod.FlashFolder)}
	if !b.flash {
		k, r = b.system(filepath.Join(b.stick, "ihc"))
		dirs = []string{filepath.Join(b.stick, driversDir)}
	}
	if k != build || r != build || b.kernel != build {
		b.t.Errorf("%s: version %s, but kernel %s, startup system %s, running %s", when, v, k, r, b.kernel)
	}
	for _, d := range dirs {
		if got := kmod.BuildOf(d); got != build && exists(d) {
			b.t.Errorf("%s: version %s, but %s is for %s", when, v, d, got)
		}
		if exists(d + sfxNew) {
			b.t.Errorf("%s: %s is left", when, d+sfxNew)
		}
	}
	if b.flash {
		if k, r := b.system(filepath.Join(b.sd, "ihc-spare")); k != build || r != build {
			b.t.Errorf("%s: version %s, but the spare is %s/%s", when, v, k, r)
		}
	}
	for _, f := range []string{b.in.prog() + ".new", filepath.Join(b.stick, "ihc-new"), filepath.Join(b.sd, cardWork), filepath.Join(b.in.Data, updateDir, "dl"), b.in.ownSpare()} {
		if exists(f) {
			b.t.Errorf("%s: %s is left", when, f)
		}
	}
	if read(filepath.Join(b.in.Data, "utcs/controller/storage/ihcproject.gz")) != "project" {
		b.t.Errorf("%s: the project changed", when)
	}
}

func modes(t *testing.T, f func(t *testing.T, flash bool)) {
	t.Run("stick", func(t *testing.T) { f(t, false) })
	t.Run("flash", func(t *testing.T) { f(t, true) })
}

func TestUpdate(t *testing.T) {
	t.Parallel()
	modes(t, func(t *testing.T, flash bool) {
		b := newUBox(t, flash, "usbwifi")
		if err := b.update(); err != nil {
			t.Fatal(err)
		}
		if s := b.in.LastUpdate(); s.State != "trial" || s.From != oldVer || s.To != newVer {
			t.Errorf("%+v", s)
		}
		if err := b.in.Update(b.m, b.fetch, true); err == nil {
			t.Error("a second update during the trial")
		}
		if v := b.boot("good"); v != newVer {
			t.Fatalf("runs %s", v)
		}
		b.whole("good", newVer)
		if s := b.in.LastUpdate(); s.State != "ok" || s.Todo {
			t.Errorf("%+v", s)
		}
		if flash {
			if n := kmod.Kept(filepath.Join(b.in.Data, kmod.FlashFolder)); len(n) != 1 || n[0] != "usbwifi" {
				t.Errorf("drivers in the flash: %v", n)
			}
			if b.in.CanGoBack() {
				t.Error("nothing to go back to in the flash")
			}
			return
		}
		// back again, because the user wants to
		if !b.in.CanGoBack() {
			t.Fatal("cannot go back")
		}
		if err := b.in.GoBack(); err != nil {
			t.Fatal(err)
		}
		if v := b.boot("back"); v != oldVer {
			t.Errorf("runs %s", v)
		}
		b.whole("back", oldVer)
		if b.in.LastUpdate().State != "back" || b.in.CanGoBack() {
			t.Errorf("%+v", b.in.LastUpdate())
		}
	})
}

func TestUpdateFails(t *testing.T) {
	t.Parallel()
	modes(t, func(t *testing.T, flash bool) {
		for _, c := range []struct {
			name, reason string
			prepare      func(b *ubox)
		}{
			{"kernel does not run", NotStarted, func(b *ubox) { b.broken[newBuild] = true }},
			{"ihcd does not run", Unhealthy, func(b *ubox) { b.sick[newVer] = true }},
		} {
			b := newUBox(t, flash)
			c.prepare(b)
			if err := b.update(); err != nil {
				t.Fatal(err)
			}
			if v := b.boot(c.name); v != oldVer {
				t.Errorf("%s: runs %s", c.name, v)
			}
			b.whole(c.name, oldVer)
			if s := b.in.LastUpdate(); s.State != "failed" || s.Reason != c.reason || s.To != newVer {
				t.Errorf("%s: %+v", c.name, s)
			}
			// and a second try works
			clear(b.broken)
			clear(b.sick)
			if err := b.update(); err != nil {
				t.Fatal(c.name, err)
			}
			if v := b.boot(c.name + ", again"); v != newVer {
				t.Errorf("%s: then runs %s", c.name, v)
			}
			b.whole(c.name+", again", newVer)
		}
	})
}

// The power goes away before every change to a file, at many points of writing to the
// flash, and right after the end. Afterwards the box runs one of the two versions,
// complete: the new one only if everything was done.
func TestUpdatePowerCut(t *testing.T) {
	t.Parallel()
	modes(t, func(t *testing.T, flash bool) {
		b := newUBox(t, flash, "usbwifi")
		if err := b.update(); err != nil {
			t.Fatal(err)
		}
		total, cuts := b.chip.Ops, append(b.fileOps, b.chip.Ops)
		for i := 1; i < total; i += 41 {
			cuts = append(cuts, i)
		}
		t.Logf("%d operations, %d cuts", total, len(cuts))
		for _, cut := range cuts {
			if cut == 0 {
				continue // PowerAfter 0 is never
			}
			t.Run(fmt.Sprint(cut), func(t *testing.T) {
				t.Parallel()
				b := newUBox(t, flash, "usbwifi")
				b.chip.PowerAfter = cut
				want := oldVer
				if cut == total {
					want = newVer
				}
				if err := b.update(); (err == nil) != (cut == total) {
					t.Fatal(err)
				}
				v := b.boot("cut")
				b.whole("cut", v)
				if v != want {
					t.Errorf("runs %s", v)
				}
				// and in the middle of going back
				b = cutGoingBack(t, flash, cut)
				if v = b.boot("cut while going back"); v != oldVer {
					t.Errorf("after going back: runs %s", v)
				}
				b.whole("cut while going back", v)
			})
		}
	})
}

// cutGoingBack updates, finds the new version sick and loses the power while going back.
func cutGoingBack(t *testing.T, flash bool, cut int) *ubox {
	b := newUBox(t, flash, "usbwifi")
	b.sick[newVer] = true
	if err := b.update(); err != nil {
		t.Fatal(err)
	}
	b.chip.PowerAfter = b.chip.Ops + 1 + cut%300
	b.kernel, b.ram = newBuild, newBuild
	_ = b.in.Rollback(Unhealthy)
	if cut%2 == 0 && b.in.LastUpdate().Reason != "" {
		delete(b.sick, newVer) // it would run now, but the decision is made
	}
	return b
}
func TestUpdateRefused(t *testing.T) {
	t.Parallel()
	b := newUBox(t, false)
	try := func(name, want string, m update.Manifest, f Fetch) {
		t.Helper()
		if err := b.do(b.in.Update(m, f, false)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", name, err)
		}
		if v := b.boot(name); v != oldVer {
			t.Errorf("%s: runs %s", name, v)
		}
		b.whole(name, oldVer)
	}
	older := b.m
	older.Version = "0.2.9"
	try("older", "not newer", older, b.fetch)
	other := b.m
	other.Build = "#9"
	try("drivers of another kernel", "another kernel", other, b.fetch)
	try("no download", "no network", b.m, func(context.Context, string, func(int64, int64)) error { return errors.New("no network") })
	try("damaged archive", "", b.m, func(_ context.Context, dst string, _ func(int64, int64)) error {
		return os.WriteFile(dst, []byte(read(b.archive)[:b.m.Size/2]), 0o644)
	})
	b.in.Sys.Try = func(string) (string, error) { return "", errors.New("exec format error") }
	try("program does not start", "does not start here", b.m, b.fetch)
	b.in.Sys.Try = func(p string) (string, error) { return read(p), nil }
	b.free = 1000
	try("no room", "MB", b.m, b.fetch)
	b.free = 1 << 30
	b.from = "sd"
	if err := b.in.Update(b.m, b.fetch, false); err == nil {
		t.Error("started from the SD card: accepted")
	}
}

// Without a spare the user has to agree, and a copy in the flash makes going back
// possible when only ihcd fails.
func TestUpdateNoSpare(t *testing.T) {
	t.Parallel()
	b := newUBox(t, true)
	os.RemoveAll(filepath.Join(b.sd, "ihc-spare"))
	os.RemoveAll(filepath.Join(b.stick, "ihc"))
	b.in.Sys.SDCard = func() string { return "" }
	b.in.Sys.Stick = func() string { return "" }
	if err := b.in.Update(b.m, b.fetch, false); !errors.Is(err, ErrNoSpare) {
		t.Fatal(err)
	}
	b.sick[newVer] = true
	if err := b.do(b.in.Update(b.m, b.fetch, true)); err != nil {
		t.Fatal(err)
	}
	if v := b.boot("no spare"); v != oldVer {
		t.Errorf("runs %s", v)
	}
	if k, r := b.system("flash"); k != oldBuild || r != oldBuild {
		t.Errorf("flash has %s/%s", k, r)
	}
}

// A stick that becomes the spare must not start the version before an update.
func TestSpareStickHasNoPrev(t *testing.T) {
	t.Parallel()
	b := newUBox(t, false)
	if err := b.update(); err != nil {
		t.Fatal(err)
	}
	b.boot("update")
	if err := b.in.setStick(true); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"ihc", "ihc-prev", "Drivers-prev"} {
		if exists(filepath.Join(b.stick, d)) {
			t.Errorf("%s is left", d)
		}
	}
}
