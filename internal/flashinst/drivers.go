package flashinst

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"ihc-fw/internal/kmod"
)

// The drivers of the USB stick when the system moves to the internal flash: with an
// SD card the whole folder is copied there, without one it stays on the stick. Only
// drivers somebody named go to the flash as well.

const driversDir = "Drivers"

type driverPlan struct {
	src   string    // the stick's Drivers folder, "" if it has none
	keep  kmod.Need // what goes to the flash
	spare int64     // size of the spare system that goes to the SD card, too
}

// planDrivers checks that everything fits, before anything is written.
func (in *Installer) planDrivers(p *driverPlan, names []string) error {
	stick, sd := in.Sys.Stick(), in.Sys.SDCard()
	if stick == "" && sd == "" {
		return errors.New("the USB stick is not mounted, so it cannot become the spare")
	}
	if d := filepath.Join(stick, driversDir); stick != "" && kmod.BuildOf(d) != "" {
		p.src = d
	}
	if len(names) > 0 {
		if p.src == "" {
			return errors.New("the USB stick has no Drivers folder")
		}
		var err error
		if p.keep, err = kmod.FolderNeed(p.src, names); err != nil {
			return err
		}
	}
	if sd == "" {
		return nil
	}
	need := p.spare
	if p.src != "" {
		dst := filepath.Join(sd, driversDir)
		if exists(dst) && kmod.BuildOf(dst) == "" {
			return errors.New("the SD card has a folder named Drivers that is not from this system: rename it first")
		}
		if kmod.BuildOf(dst) != kmod.BuildOf(p.src) {
			_, bytes, err := driverFiles(p.src)
			if err != nil {
				return err
			}
			need += bytes
		}
	}
	if free := in.Sys.Free(sd); free < need+1<<20 {
		return fmt.Errorf("the SD card has %d MB free, %d MB are needed for the drivers and the spare copy", free>>20, need>>20+1)
	}
	return nil
}

func driverFiles(dir string) (files []string, bytes int64, err error) {
	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		i, err := d.Info()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		files, bytes = append(files, rel), bytes+i.Size()
		return err
	})
	return files, bytes, err
}

// driversToCard copies the stick's Drivers folder to the SD card and compares it. A
// folder of another build is replaced once the new one is complete; in one of this
// build, which may be in use, only what differs is written.
func (in *Installer) driversToCard(ctx context.Context, r *reporter, p driverPlan) error {
	if p.src == "" {
		r.detail("the USB stick has no Drivers folder")
		return nil
	}
	dst := filepath.Join(in.Sys.SDCard(), driversDir)
	to, build := dst, kmod.BuildOf(p.src)
	if kmod.BuildOf(dst) != build {
		to = dst + ".new"
		if kmod.BuildOf(to) != build { // else: ready, but the power went away
			if err := os.RemoveAll(to); err != nil {
				return err
			}
		}
	}
	files, total, err := driverFiles(p.src)
	if err != nil {
		return err
	}
	same := func(rel string) (bool, error) {
		a, _, err := hashFile(ctx, filepath.Join(p.src, rel), nil)
		if err != nil {
			return false, err
		}
		b, _, err := hashFile(ctx, filepath.Join(to, rel), nil)
		return err == nil && a == b, ctx.Err()
	}
	var done int64
	written := 0
	for _, rel := range files {
		ok, err := same(rel)
		if err != nil {
			return err
		}
		if !ok {
			if err := kmod.CopyFile(filepath.Join(p.src, rel), filepath.Join(to, rel)); err != nil {
				return err
			}
			written++
		}
		if i, err := os.Stat(filepath.Join(p.src, rel)); err == nil {
			done += i.Size()
		}
		r.progress(done, total)
	}
	in.Sys.DropCache()
	for _, rel := range files {
		if ok, err := same(rel); err != nil {
			return err
		} else if !ok {
			return fmt.Errorf("%s does not read back from the SD card", rel)
		}
	}
	if to != dst {
		if err := os.RemoveAll(dst); err != nil {
			return err
		}
		if err := os.Rename(to, dst); err != nil {
			return err
		}
	}
	syncAll()
	r.detail("%d files, %d MB, compared; %d were new", len(files), total>>20, written)
	return nil
}

// ---- the stick: start from it, or spare ---------------------------------------

// Folders on the stick's boot partition. U-Boot always starts a stick with
// stickStart; one with stickSpare only when the system in the flash fails.
const (
	stickStart = "ihc"
	stickSpare = "ihc-spare"
)

func hasSystem(dir string) bool { return exists(filepath.Join(dir, imgKernel.file)) }

// stickRole is "start", "spare" or "" (no stick, or no system on it).
func (in *Installer) stickRole() string {
	dir := in.Sys.Stick()
	switch {
	case dir == "":
	case hasSystem(filepath.Join(dir, stickStart)):
		return "start"
	case hasSystem(filepath.Join(dir, stickSpare)):
		return "spare"
	}
	return ""
}

func (in *Installer) setStick(spare bool) error {
	from, to := stickSpare, stickStart
	if spare {
		from, to = to, from
	}
	return in.Sys.StickWrite(func(dir string) error {
		from, to := filepath.Join(dir, from), filepath.Join(dir, to)
		if !hasSystem(from) {
			if hasSystem(to) {
				return nil // as wanted already
			}
			return errors.New("there is no system on the USB stick")
		}
		old := []string{to} // an older copy
		if spare {          // and what an update left there, which U-Boot would start
			old = append(old, from+sfxPrev, from+sfxNew, filepath.Join(dir, driversDir+sfxPrev), filepath.Join(dir, driversDir+sfxNew))
		}
		for _, d := range old {
			if err := os.RemoveAll(d); err != nil {
				return err
			}
		}
		return os.Rename(from, to)
	})
}

// pullStick: would the box start from the USB stick instead of the internal flash? The
// original system only starts without any stick of ours: the U-Boot on it goes to a
// spare copy first.
func (in *Installer) pullStick(role string, installed bool) bool {
	return in.Sys.Stick() != "" && (role == "start" || !installed)
}

// RestartFlash restarts into what is in the internal flash, after an installation or a
// restore. If the USB stick is in the way, the box shuts down and waits until it is out:
// pulling it out of the running system could damage it.
func (in *Installer) RestartFlash() error {
	if j := in.Job(); j != nil && j.State == "running" {
		return ErrBusy
	}
	env, err := in.Sys.EnvGet()
	if err != nil {
		return err
	}
	in.restartSoon("flash", in.pullStick(in.stickRole(), env["ihc_flash"] == "1"))
	return nil
}

func (in *Installer) restartSoon(reason string, pullStick bool) {
	time.AfterFunc(3*time.Second, func() { in.Sys.Restart(reason, pullStick) })
}

// SetStick says what the stick is for: "start" or "spare".
func (in *Installer) SetStick(role string) error {
	if j := in.Job(); j != nil && j.State == "running" {
		return ErrBusy
	}
	switch role {
	case "start":
		return in.setStick(false)
	case "spare":
		if env, err := in.Sys.EnvGet(); err != nil {
			return err
		} else if env["ihc_flash"] != "1" {
			return errors.New("nothing is installed in the internal flash, so the controller needs the stick to start")
		}
		return in.setStick(true)
	}
	return fmt.Errorf("unknown use of the stick: %q", role)
}
