package flashinst

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"crypto/sha256"

	"ihc-fw/internal/kmod"
	"ihc-fw/internal/nand"
	"ihc-fw/internal/update"
)

// Updates. A version is a kernel, a startup system, the drivers for that kernel and
// ihcd. The new one is written next to the old one and read back; nothing the box uses
// changes until then. The change itself is noted in a file ("trial") and consists of
// renames, plus writing kernel and startup system when they are in the flash.
//
//	stick   ihc/ Drivers/         new: ihc-new/ Drivers-new/   old: ihc-prev/ Drivers-prev/
//	data    ihc/ihcd              new: ihc/ihcd.new            old: ihc/ihcd.prev
//	flash   "system"              the old one is in the spare (SD card, stick, or data area)
//
// After the restart the new version is on trial until ihcd has run well for a minute
// (Commit). Otherwise the old one comes back (Rollback): /init asks at every start
// whether the version on trial is really the one that started, and waits for it to be
// confirmed; U-Boot starts ihc-prev or the spare when a kernel does not start. All that
// is done by the old version's program, which is known to work.
const (
	updateDir  = "ihc/update" // on the data area
	stateFile  = "state.json"
	cardWork   = "ihc-update" // download and images on the SD card
	progFile   = "ihc/ihcd"
	sfxNew     = "-new"
	sfxPrev    = "-prev"
	updateRoom = 2 << 20 // to spare
)

// UpdateState is what became of the last update.
type UpdateState struct {
	State     string `json:"state"` // trial, ok, failed, back
	From      string `json:"from"`
	To        string `json:"to"`
	FromBuild string `json:"from_build"` // kernels, uname -v
	ToBuild   string `json:"to_build"`
	Flash     bool   `json:"flash"` // the system is in the internal flash
	// Reason for going back. With the state "trial": the old version is being put back.
	Reason string    `json:"reason,omitempty"`
	Time   time.Time `json:"time"`
	// Todo: the spare copy or the drivers on the SD card are still the old version's
	Todo bool `json:"todo,omitempty"`
}

// LastUpdate returns the zero state if there was none.
func (in *Installer) LastUpdate() (s UpdateState) {
	b, err := os.ReadFile(filepath.Join(in.Data, updateDir, stateFile))
	if err == nil {
		err = json.Unmarshal(b, &s)
	}
	if err != nil {
		return UpdateState{}
	}
	return s
}

func (in *Installer) setState(s UpdateState) error {
	if err := in.op(); err != nil {
		return err
	}
	s.Time = time.Now().UTC().Truncate(time.Second)
	dir := filepath.Join(in.Data, updateDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(s, "", "  ")
	tmp := filepath.Join(dir, stateFile+".new")
	if err := writeFileSync(tmp, append(b, '\n')); err != nil {
		return err
	}
	err := os.Rename(tmp, filepath.Join(dir, stateFile))
	syncAll()
	return err
}

// ---- small steps, each on the medium before the next -------------------------------

func (in *Installer) op() error {
	if in.Sys.Op != nil {
		return in.Sys.Op() // tests: the power goes away
	}
	return nil
}

func (in *Installer) remove(p string) error {
	if !exists(p) {
		return nil
	}
	if err := in.op(); err != nil {
		return err
	}
	return os.RemoveAll(p)
}

func (in *Installer) rename(from, to string) error {
	if err := in.op(); err != nil {
		return err
	}
	err := os.Rename(from, to)
	syncAll()
	return err
}

// swapIn makes name+"-new" the current one and keeps the old one as name+"-prev".
func (in *Installer) swapIn(name string) error {
	if !exists(name + sfxNew) {
		return nil
	}
	if exists(name) {
		if err := in.rename(name, name+sfxPrev); err != nil {
			return err
		}
	}
	return in.rename(name+sfxNew, name)
}

// swapBack undoes swapIn, however far it came.
func (in *Installer) swapBack(name string) error {
	if exists(name + sfxPrev) {
		if exists(name) { // the new one, or part of it: never leave a half removed one
			if err := in.remove(name + sfxNew); err != nil {
				return err
			}
			if err := in.rename(name, name+sfxNew); err != nil {
				return err
			}
		}
		if err := in.rename(name+sfxPrev, name); err != nil {
			return err
		}
	}
	return in.remove(name + sfxNew)
}

func (in *Installer) prog() string { return filepath.Join(in.Data, filepath.FromSlash(progFile)) }

func (in *Installer) swapProg() error {
	p := in.prog()
	if err := in.op(); err != nil {
		return err
	}
	if err := os.Link(p, p+".prev"); err != nil {
		return err
	}
	return in.rename(p+".new", p)
}

func (in *Installer) swapProgBack() error {
	p := in.prog()
	if exists(p + ".prev") {
		if err := in.rename(p+".prev", p); err != nil {
			return err
		}
	}
	return in.remove(p + ".new")
}

// ---- where things are ---------------------------------------------------------------

// flashMode: does the system run from the internal flash (true) or the stick?
func (in *Installer) flashMode() (bool, error) {
	switch from := in.Sys.BootedFrom(); from {
	case "usb":
		if in.Sys.Stick() == "" {
			return false, errors.New("the USB stick is not there")
		}
		return false, nil
	case "nand", "spare":
		if env, err := in.Sys.EnvGet(); err != nil {
			return false, err
		} else if env["ihc_flash"] == "1" {
			return true, nil
		}
	}
	return false, errors.New("the system was not started from its USB stick or the internal memory")
}

// spareDir finds the complete spare system that U-Boot can start: on the SD card, or
// else on the stick.
func (in *Installer) spareDir() string {
	for _, d := range []string{in.Sys.SDCard(), in.Sys.Stick()} {
		if d != "" && goodSystem(filepath.Join(d, stickSpare)) {
			return filepath.Join(d, stickSpare)
		}
	}
	return ""
}

// ownSpare is a copy on the data area, made for one update when the spare is missing or
// of yet another version. Rollback uses it, U-Boot can't.
func (in *Installer) ownSpare() string { return filepath.Join(in.Data, updateDir, "old") }

func goodSystem(dir string) bool { return checkSystem(dir) == nil }

func checkSystem(dir string) error {
	for _, im := range []image{imgKernel, imgInitrd} {
		b, err := os.ReadFile(filepath.Join(dir, im.file))
		if err != nil {
			return err
		}
		if err := checkImage(im, b); err != nil {
			return fmt.Errorf("%s %w", im.file, err)
		}
	}
	return nil
}

// workDir is where the download and, for the flash, the new images go.
func (in *Installer) workDir(flash bool, need int64) (string, error) {
	own := filepath.Join(in.Data, updateDir)
	if sd := in.Sys.SDCard(); flash && sd != "" && in.Sys.Free(sd) >= need {
		return filepath.Join(sd, cardWork), nil
	}
	if free := in.Sys.Free(in.Data); free < need {
		return "", fmt.Errorf("%d MB are free, the update needs %d MB", free>>20, need>>20+1)
	}
	return own, nil
}

// dropWork removes the download and what was unpacked, but not the state.
func (in *Installer) dropWork() {
	own := filepath.Join(in.Data, updateDir)
	for _, d := range []string{"dl", "ihc", "Drivers"} {
		_ = os.RemoveAll(filepath.Join(own, d))
	}
	if sd := in.Sys.SDCard(); sd != "" {
		_ = os.RemoveAll(filepath.Join(sd, cardWork))
	}
}

// tidy removes what an update that did not get as far as the change left behind.
func (in *Installer) tidy() error {
	in.dropWork()
	var old []string
	names := []string{in.prog() + ".new", filepath.Join(in.Data, kmod.FlashFolder) + sfxNew}
	if sd := in.Sys.SDCard(); sd != "" {
		names = append(names, filepath.Join(sd, driversDir)+sfxNew)
	}
	if st := in.Sys.Stick(); st != "" {
		names = append(names, filepath.Join(st, driversDir)+sfxNew, filepath.Join(st, stickStart)+sfxNew)
	}
	for _, p := range names {
		if exists(p) {
			old = append(old, p)
		}
	}
	if len(old) == 0 {
		return nil
	}
	return in.withStick(func() error {
		for _, p := range old {
			if err := in.remove(p); err != nil {
				return err
			}
		}
		return nil
	})
}

// driverHomes are the Drivers folders of this system that an update renews.
func (in *Installer) driverHomes(flash bool) []string {
	if !flash {
		return []string{filepath.Join(in.Sys.Stick(), driversDir)}
	}
	return []string{in.driversHome(), filepath.Join(in.Data, kmod.FlashFolder)}
}

// driversHome is the folder that gets the whole new Drivers, "" without a place for it.
func (in *Installer) driversHome() string {
	if sd := in.Sys.SDCard(); sd != "" {
		return filepath.Join(sd, driversDir)
	}
	if st := in.Sys.Stick(); st != "" {
		return filepath.Join(st, driversDir)
	}
	return ""
}

// withStick runs f with the stick writable, if there is one.
func (in *Installer) withStick(f func() error) error {
	if in.Sys.Stick() == "" {
		return f()
	}
	return in.Sys.StickWrite(func(string) error { return f() })
}

func dirBytes(dirs ...string) (sum int64) {
	for _, d := range dirs {
		if exists(d) {
			_, n, _ := driverFiles(d)
			sum += n
		}
	}
	return sum
}

// ---- update --------------------------------------------------------------------------

// Fetch downloads the archive to a file.
type Fetch func(ctx context.Context, dst string, progress func(done, total int64)) error

// ErrNoSpare: nothing could start the box if the new version in the flash does not.
var ErrNoSpare = errors.New("there is no spare copy on an SD card or USB stick")

// UpdatePossible says whether this box can be updated, and how.
func (in *Installer) UpdatePossible() (flash, noSpare bool, err error) {
	if flash, err = in.flashMode(); err != nil {
		return false, false, err
	}
	return flash, flash && !in.hasSpare(), nil
}

// hasSpare is spareDir without reading everything.
func (in *Installer) hasSpare() bool {
	for _, d := range []string{in.Sys.SDCard(), in.Sys.Stick()} {
		if d != "" && hasSystem(filepath.Join(d, stickSpare)) {
			return true
		}
	}
	return false
}

// Update installs the version that m describes and restarts the box. noSpare allows it
// for a system in the flash that has no spare copy.
func (in *Installer) Update(m update.Manifest, fetch Fetch, noSpare bool) error {
	if err := m.Valid(); err != nil {
		return err
	}
	if !update.Newer(m.Version, in.Version) {
		return fmt.Errorf("version %s is not newer than %s", m.Version, in.Version)
	}
	flash, err := in.flashMode()
	if err != nil {
		return err
	}
	if in.LastUpdate().State == "trial" {
		return errors.New("the last update is still being tried; wait a minute")
	}
	if flash && !noSpare && in.spareDir() == "" {
		return ErrNoSpare
	}
	var work, archive string

	steps := []step{
		{name: "Check the system", run: func(ctx context.Context, r *reporter) error {
			in.dropWork()
			need := m.Size + updateRoom
			if flash {
				need += m.Unpacked
			} else {
				st := in.Sys.Stick()
				ihc, drv := filepath.Join(st, stickStart), filepath.Join(st, driversDir)
				room := in.Sys.Free(st) + dirBytes(ihc+sfxNew, ihc+sfxPrev, drv+sfxNew, drv+sfxPrev)
				if room < m.Unpacked+updateRoom {
					return fmt.Errorf("the start partition of the USB stick has %d MB free, %d MB are needed", room>>20, (m.Unpacked+updateRoom)>>20+1)
				}
				need += m.Unpacked / 3 // ihcd
			}
			var err error
			if work, err = in.workDir(flash, need); err != nil {
				return err
			}
			archive = filepath.Join(work, "dl", "update.tar.gz")
			return os.MkdirAll(filepath.Dir(archive), 0o755)
		}},
		{name: "Download", run: func(ctx context.Context, r *reporter) error {
			if err := fetch(ctx, archive, r.progress); err != nil {
				_ = in.tidy()
				return err
			}
			r.detail("%d MB, checksum is right", m.Size>>20)
			return nil
		}},
		{name: "Write the new version next to the old one", run: func(ctx context.Context, r *reporter) error {
			err := in.withStick(func() error { return in.stage(ctx, r, m, flash, work, archive) })
			if err != nil {
				_ = in.tidy()
			}
			return err
		}},
	}
	if flash {
		steps = append(steps, step{name: "Check the spare copy of the old version", run: in.keepOld})
	}
	steps = append(steps, step{name: "Change to the new version", critical: true, run: func(ctx context.Context, r *reporter) error {
		st := UpdateState{State: "trial", From: in.Version, To: m.Version, Flash: flash,
			FromBuild: in.Sys.Kernel(), ToBuild: m.Build}
		err := in.change(ctx, r, st, filepath.Join(work, "ihc"))
		if err != nil {
			if e := in.Rollback(err.Error()); e != nil {
				return fmt.Errorf("%w; and the old version could not be put back: %v", err, e)
			}
		}
		return err
	}}, step{name: "Restart", critical: true, run: func(context.Context, *reporter) error {
		time.AfterFunc(3*time.Second, in.Sys.Restart) // the page sees the end first
		return nil
	}})
	return in.start("update", steps)
}

// stage unpacks the archive next to what is in use and reads everything back.
func (in *Installer) stage(ctx context.Context, r *reporter, m update.Manifest, flash bool, work, archive string) error {
	prog := in.prog()
	images, drivers := filepath.Join(work, "ihc"), filepath.Join(work, driversDir)
	clean := []string{prog + ".new", prog + ".prev", images, drivers}
	if !flash {
		images = filepath.Join(in.Sys.Stick(), stickStart) + sfxNew
		clean = append(clean, images, strings.TrimSuffix(images, sfxNew)+sfxPrev)
	}
	for _, h := range in.driverHomes(flash) {
		if h != "" {
			clean = append(clean, h+sfxNew, h+sfxPrev)
		}
	}
	if h := in.driverHomes(flash)[0]; h != "" {
		if exists(h) && kmod.BuildOf(h) == "" {
			return fmt.Errorf("there is a folder named %s that is not from this system: rename it first", driversDir)
		}
		drivers = h + sfxNew
	}
	for _, p := range clean {
		if err := in.remove(p); err != nil {
			return err
		}
	}
	sums, err := update.Unpack(ctx, archive, func(name string) string {
		dir, rest, _ := strings.Cut(name, "/")
		switch dir {
		case stickStart:
			return filepath.Join(images, rest)
		case driversDir:
			return filepath.Join(drivers, filepath.FromSlash(rest))
		}
		return prog + ".new"
	}, func(done int64) { r.progress(done, 2*m.Unpacked) })
	if err != nil {
		return err
	}
	if err := in.op(); err != nil {
		return err
	}
	in.Sys.DropCache()
	done := m.Unpacked
	for name, want := range sums {
		got, n, err := hashFile(ctx, name, nil)
		if err != nil {
			return err
		}
		if got != want {
			return fmt.Errorf("%s does not read back as written", filepath.Base(name))
		}
		done += n
		r.progress(done, 2*m.Unpacked)
	}
	if err := checkSystem(images); err != nil {
		return err
	}
	if b := kmod.BuildOf(drivers); b != m.Build {
		return fmt.Errorf("the drivers are for another kernel (%s)", b)
	}
	if err := os.Chmod(prog+".new", 0o755); err != nil {
		return err
	}
	if v, err := in.Sys.Try(prog + ".new"); err != nil || v != m.Version {
		return fmt.Errorf("the new program does not start here (%q, %v)", v, err)
	}
	if flash { // the drivers that somebody copied to the flash
		own := filepath.Join(in.Data, kmod.FlashFolder)
		if names := kmod.Kept(own); len(names) > 0 {
			if err := kmod.SetKept(drivers, own+sfxNew, names); err != nil {
				return fmt.Errorf("drivers in the internal memory: %w", err)
			}
		}
	}
	syncAll()
	r.detail("%d files, read back and compared", len(sums))
	return os.RemoveAll(filepath.Dir(archive))
}

// keepOld makes sure that there is a copy of what is in the flash now.
func (in *Installer) keepOld(ctx context.Context, r *reporter) error {
	if d := in.spareDir(); d != "" {
		if same, err := in.inFlash(d); err != nil || same {
			return err
		}
	}
	r.detail("copied to the internal memory")
	dir := in.ownSpare()
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for _, im := range []image{imgKernel, imgInitrd} {
		b, err := in.readFlash(im)
		if err != nil {
			return err
		}
		if free := in.Sys.Free(in.Data); free < int64(len(b))+updateRoom {
			return fmt.Errorf("%d MB are free, not enough for a copy of the old version", free>>20)
		}
		if err := writeFileSync(filepath.Join(dir, im.file), b); err != nil {
			return err
		}
	}
	in.Sys.DropCache()
	return checkSystem(dir)
}

// readFlash reads an image back; how long it is stands in its header.
func (in *Installer) readFlash(im image) ([]byte, error) {
	d, err := in.Sys.Open(im.part, false)
	if err != nil {
		return nil, err
	}
	defer d.Close()
	h, _, err := nand.ReadImage(d, im.at, im.limit, 64)
	if err != nil {
		return nil, err
	}
	size := int64(h[12])<<24 | int64(h[13])<<16 | int64(h[14])<<8 | int64(h[15]) + 64
	if size > im.limit {
		return nil, fmt.Errorf("there is no %s in the flash", im.what)
	}
	b, _, err := nand.ReadImage(d, im.at, im.limit, int(size))
	if err != nil {
		return nil, err
	}
	return b, checkImage(im, b)
}

// inFlash: is the system in dir the one in the flash?
func (in *Installer) inFlash(dir string) (bool, error) {
	for _, im := range []image{imgKernel, imgInitrd} {
		a, err := in.readFlash(im)
		if err != nil {
			return false, err
		}
		if b, _, err := hashFile(context.Background(), filepath.Join(dir, im.file), nil); err != nil || b != sum(a) {
			return false, nil
		}
	}
	return true, nil
}

func sum(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

func (in *Installer) change(ctx context.Context, r *reporter, st UpdateState, images string) error {
	if err := in.setState(st); err != nil {
		return err
	}
	if err := in.swapProg(); err != nil {
		return err
	}
	return in.withStick(func() error {
		for _, h := range in.driverHomes(st.Flash) {
			if h != "" {
				if err := in.swapIn(h); err != nil {
					return err
				}
			}
		}
		if st.Flash {
			return in.toFlash(ctx, r, images)
		}
		return in.swapIn(filepath.Join(in.Sys.Stick(), stickStart)) // last: from here on it starts
	})
}

// toFlash writes kernel and startup system from dir, unless they are there already.
func (in *Installer) toFlash(ctx context.Context, r *reporter, dir string) error {
	for _, im := range []image{imgKernel, imgInitrd} {
		b, err := os.ReadFile(filepath.Join(dir, im.file))
		if err != nil {
			return err
		}
		if err := checkImage(im, b); err != nil {
			return fmt.Errorf("%s %w", im.file, err)
		}
		if old, err := in.readFlash(im); err == nil && sum(old) == sum(b) {
			continue
		}
		if err := in.writeStep(im, map[string][]byte{im.file: b}).run(ctx, r); err != nil {
			return err
		}
	}
	return nil
}

// Rollback puts the version before the update back. It can be called again after it was
// interrupted. The kernel that runs may still be the new one afterwards.
func (in *Installer) Rollback(reason string) error {
	st := in.LastUpdate()
	if st.State != "trial" {
		return errors.New("no update is being tried")
	}
	// First of all note it: if this is interrupted, the next start goes on with it.
	if st.Reason == "" {
		st.Reason = reason
		if err := in.setState(st); err != nil {
			return err
		}
	}
	if err := in.back(st); err != nil {
		return err
	}
	if st.State, st.Todo = "failed", false; st.Reason == byUser {
		st.State = "back"
	}
	log.Printf("update: %s is back instead of %s: %s", st.From, st.To, st.Reason)
	err := in.setState(st)
	in.dropWork()
	return err
}

func (in *Installer) back(st UpdateState) error {
	err := in.withStick(func() error {
		if !st.Flash {
			if in.Sys.Stick() == "" {
				return errors.New("the USB stick is not there")
			}
			if err := in.swapBack(filepath.Join(in.Sys.Stick(), stickStart)); err != nil {
				return err
			}
		}
		for _, h := range in.driverHomes(st.Flash) {
			if h != "" {
				if err := in.swapBack(h); err != nil {
					return err
				}
			}
		}
		if st.Flash {
			dir := in.ownSpare()
			if !goodSystem(dir) {
				dir = in.spareDir()
			}
			if dir == "" {
				return errors.New("no copy of the old system was found")
			}
			return in.toFlash(context.Background(), &reporter{}, dir)
		}
		return nil
	})
	if err != nil {
		return err
	}
	return in.swapProgBack()
}

// ---- the start after an update -------------------------------------------------------

// What Boot found out, as the program's exit code for /init.
const (
	BootNothing = 0 // go on
	BootTrial   = 3 // a new version is on trial: wait for it to be confirmed
	BootRestart = 4 // the old version is back, but the new kernel is running
)

// Reasons for going back; the web page translates them.
const (
	NotStarted  = "nostart"
	Interrupted = "interrupted"
	Unhealthy   = "unhealthy" // from /init: ihcd did not confirm it in time
	byUser      = "user"
)

// Boot is called by /init at every start, before ihcd and before the drivers are used.
// ram is the build that the startup system belongs to.
func (in *Installer) Boot(ram string) (int, error) {
	st := in.LastUpdate()
	if st.State != "trial" {
		return BootNothing, nil
	}
	kernel, from := in.Sys.Kernel(), in.Sys.BootedFrom()
	reason := st.Reason
	switch {
	case reason != "":
	case in.Sys.PrevBoot() || from == "spare":
		reason = NotStarted
	case kernel != st.ToBuild || ram != st.ToBuild:
		reason = Interrupted
	case !st.Flash && exists(filepath.Join(in.Sys.Stick(), stickStart)+sfxNew), exists(in.prog() + ".new"):
		reason = Interrupted
	}
	if reason == "" {
		return BootTrial, nil
	}
	if err := in.Rollback(reason); err != nil {
		return BootNothing, err
	}
	if kernel != st.FromBuild {
		return BootRestart, nil
	}
	return BootNothing, nil
}

// Commit is called when ihcd has run well for a while: an update on trial is accepted.
// The spare copy follows only now, so that until here one working copy was left.
func (in *Installer) Commit() error {
	if !in.hold(true) {
		return ErrBusy
	}
	defer in.hold(false)
	st := in.LastUpdate()
	switch {
	case st.State == "trial" && st.Reason == "" && st.To == in.Version && st.ToBuild == in.Sys.Kernel():
		st.State, st.Todo = "ok", true
		if err := in.setState(st); err != nil {
			return err
		}
		log.Printf("update: version %s runs well and is accepted", st.To)
	case st.State == "trial":
		return errors.New("version " + st.To + " is being tried, but another one runs")
	case !st.Todo:
		return in.tidy()
	}
	if err := in.catchUp(st); err != nil {
		return err
	}
	st.Todo = false
	in.dropWork()
	return in.setState(st)
}

// catchUp brings the copies that did not take part in the change to the new version.
func (in *Installer) catchUp(st UpdateState) error {
	ctx, sd := context.Background(), in.Sys.SDCard()
	if !st.Flash {
		// The stick's drivers may also be on the SD card.
		src := filepath.Join(in.Sys.Stick(), driversDir)
		if sd != "" && in.Sys.Stick() != "" {
			if b := kmod.BuildOf(filepath.Join(sd, driversDir)); b != "" && b != kmod.BuildOf(src) {
				return in.driversToCard(ctx, &reporter{}, driverPlan{src: src})
			}
		}
		return nil
	}
	if err := in.remove(in.ownSpare()); err != nil {
		return err
	}
	dir := ""
	if sd != "" {
		dir = filepath.Join(sd, stickSpare)
	} else if st := in.Sys.Stick(); st != "" && exists(filepath.Join(st, stickSpare)) {
		dir = filepath.Join(st, stickSpare)
	}
	if dir == "" {
		return nil
	}
	if same, err := in.inFlash(dir); err != nil || same {
		return err
	}
	return in.withStick(func() error {
		if err := in.remove(dir + ".new"); err != nil {
			return err
		}
		if err := os.MkdirAll(dir+".new", 0o755); err != nil {
			return err
		}
		for _, im := range []image{imgKernel, imgInitrd} {
			b, err := in.readFlash(im)
			if err != nil {
				return err
			}
			if err := writeFileSync(filepath.Join(dir+".new", im.file), b); err != nil {
				return err
			}
			in.Sys.DropCache()
			if got, _, err := hashFile(ctx, filepath.Join(dir+".new", im.file), nil); err != nil || got != sum(b) {
				return fmt.Errorf("%s does not read back (%v)", im.file, err)
			}
		}
		if err := in.remove(dir); err != nil {
			return err
		}
		return in.rename(dir+".new", dir)
	})
}

// CanGoBack: is the version before the last update still there? (Not read: it is asked often.)
func (in *Installer) CanGoBack() bool {
	st := in.LastUpdate()
	return st.State == "ok" && !st.Flash && in.Sys.BootedFrom() == "usb" && in.Sys.Stick() != "" &&
		exists(in.prog()+".prev") && hasSystem(filepath.Join(in.Sys.Stick(), stickStart)+sfxPrev)
}

// GoBack returns to it because the user wants to, and restarts.
func (in *Installer) GoBack() error {
	if j := in.Job(); j != nil && j.State == "running" {
		return ErrBusy
	}
	if !in.CanGoBack() {
		return errors.New("the version before the update is not there any more")
	}
	if err := checkSystem(filepath.Join(in.Sys.Stick(), stickStart) + sfxPrev); err != nil {
		return fmt.Errorf("the version before the update is damaged: %w", err)
	}
	st := in.LastUpdate()
	st.State, st.Reason = "trial", byUser
	if err := in.setState(st); err != nil {
		return err
	}
	if err := in.Rollback(byUser); err != nil {
		return err
	}
	time.AfterFunc(3*time.Second, in.Sys.Restart)
	return nil
}

// UpdateMain is the command-line program for /init (the same binary as ihcupdate).
func UpdateMain(data, version string, args []string, out io.Writer) int {
	in := &Installer{Sys: BoxSys(), Data: data, Version: version}
	if len(args) == 0 {
		args = []string{"status"}
	}
	switch args[0] {
	case "boot":
		code, err := in.Boot(strings.Join(args[1:], " "))
		if err != nil {
			fmt.Fprintln(out, "FAILED:", err)
		}
		return code
	case "rollback":
		if err := in.Rollback(strings.Join(args[1:], " ")); err != nil {
			fmt.Fprintln(out, "FAILED:", err)
			return 1
		}
		return 0
	case "status":
		b, _ := json.MarshalIndent(in.LastUpdate(), "", "  ")
		fmt.Fprintf(out, "version %s\n%s\n", version, b)
		return 0
	}
	fmt.Fprintln(out, "usage: ihcupdate status | boot <build> | rollback <reason>")
	return 2
}
