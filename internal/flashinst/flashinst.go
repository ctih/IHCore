package flashinst

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"hash/crc32"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime/debug"
	"sort"
	"sync"
	"time"

	"ihc-fw/internal/kmod"
	"ihc-fw/internal/nand"
)

// Sys is what the installer needs from the system; tests replace it.
type Sys struct {
	Open   func(part string, write bool) (nand.Dev, error)
	EnvGet func() (map[string]string, error)
	EnvSet func(map[string]string) (bool, error)

	// BootedFrom is the ihcboot= value of the kernel command line.
	BootedFrom func() string
	// DataOnStick: the data area is the one on the USB stick.
	DataOnStick func() bool
	// MountedIn: is anything mounted on dir or below it?
	MountedIn func(dir string) bool
	// Images mounts the USB stick's boot partition read-only and returns the
	// directory with the 6.18 images.
	Images func() (dir string, done func(), err error)
	// SDCard is the SD card's directory, "" without a card.
	SDCard func() string
	// Stick is where the USB stick's boot partition is mounted, "" without a stick.
	Stick func() string
	// StickWrite makes that partition writable while f runs.
	StickWrite func(f func(dir string) error) error
	// Free is the room left on the file system of dir.
	Free func(dir string) int64
	// Targets lists where a backup can go.
	Targets func() []Target
	// NewDataArea makes a file system on the erased "data" partition and mounts
	// it; done unmounts it.
	NewDataArea func() (dir string, done func() error, err error)
	// DropCache makes the next read of a file come from the medium.
	DropCache func()

	// For updates (update.go):

	// Kernel is the running kernel's build (uname -v).
	Kernel func() string
	// PrevBoot: U-Boot started the version before the update.
	PrevBoot func() bool
	// Try starts a program just to ask for its version.
	Try func(prog string) (string, error)
	// Restart shuts the box down cleanly and starts it again. With pullStick it
	// first waits, shut down, until the USB stick is out.
	Restart func(reason string, pullStick bool)
	// Op is called before each change; nil except in tests.
	Op func() error
}

// Target is a place for backups.
type Target struct {
	ID   string `json:"id"`   // "sd", "usb"
	Name string `json:"name"` // for the user
	Dir  string `json:"-"`
	Free int64  `json:"free"`
}

// Step is one line of the progress list.
type Step struct {
	Name   string `json:"name"`
	State  string `json:"state"` // pending, running, done, failed
	Detail string `json:"detail,omitempty"`
	Done   int64  `json:"done,omitempty"`
	Total  int64  `json:"total,omitempty"`
}

// Job is the running or last job.
type Job struct {
	Kind  string `json:"kind"` // backup, java, check, install, restore, update
	State string `json:"state"`
	Error string `json:"error,omitempty"`
	// CanCancel: the running step may be interrupted
	CanCancel bool      `json:"can_cancel"`
	Started   time.Time `json:"started"`
	Ended     time.Time `json:"ended,omitzero"`
	Steps     []Step    `json:"steps"`
}

// Installer runs one job at a time.
type Installer struct {
	Sys     Sys
	Data    string // the mounted data area: /mnt/fsuser-1
	Version string

	mu     sync.Mutex
	job    *Job
	cancel context.CancelFunc
	safe   bool // the running step may be cancelled
	held   bool // no job may start now
}

// hold keeps jobs from starting; it fails while one is running.
func (in *Installer) hold(on bool) bool {
	in.mu.Lock()
	defer in.mu.Unlock()
	if on && (in.held || in.job != nil && in.job.State == "running") {
		return false
	}
	in.held = on
	return true
}

// ErrBusy: a job is running.
var ErrBusy = errors.New("another flash job is running")

type step struct {
	name string
	run  func(ctx context.Context, r *reporter) error
	// critical steps are not cancelled half way by the user
	critical bool
}

type reporter struct {
	in *Installer
	i  int
}

func (r *reporter) detail(format string, a ...any) {
	s := fmt.Sprintf(format, a...)
	if r.in == nil { // not part of a job
		log.Printf("flash: %s", s)
		return
	}
	r.in.mu.Lock()
	r.in.job.Steps[r.i].Detail = s
	name := r.in.job.Steps[r.i].Name
	r.in.mu.Unlock()
	log.Printf("flash: %s: %s", name, s)
}

func (r *reporter) progress(done, total int64) {
	if r.in == nil {
		return
	}
	r.in.mu.Lock()
	r.in.job.Steps[r.i].Done, r.in.job.Steps[r.i].Total = done, total
	r.in.mu.Unlock()
}

// Job returns a copy of the current or last job, nil if there was none.
func (in *Installer) Job() *Job {
	in.mu.Lock()
	defer in.mu.Unlock()
	if in.job == nil {
		return nil
	}
	j := *in.job
	j.Steps = append([]Step(nil), j.Steps...)
	j.CanCancel = in.cancel != nil && in.safe
	return &j
}

// Cancel stops the running job if its current step allows that.
func (in *Installer) Cancel() error {
	in.mu.Lock()
	defer in.mu.Unlock()
	switch {
	case in.cancel == nil:
		return errors.New("nothing is running")
	case !in.safe:
		return errors.New("this step must not be interrupted")
	}
	in.cancel()
	return nil
}

// Wait blocks until the running job has ended and returns its error.
func (in *Installer) Wait() error {
	for {
		j := in.Job()
		if j == nil || j.State != "running" {
			if j != nil && j.Error != "" {
				return errors.New(j.Error)
			}
			return nil
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (in *Installer) start(kind string, steps []step) error {
	in.mu.Lock()
	defer in.mu.Unlock()
	if in.held || in.job != nil && in.job.State == "running" {
		return ErrBusy
	}
	ctx, cancel := context.WithCancel(context.Background())
	in.job, in.cancel = &Job{Kind: kind, State: "running", Started: time.Now()}, cancel
	for _, s := range steps {
		in.job.Steps = append(in.job.Steps, Step{Name: s.name, State: "pending"})
	}
	go in.run(ctx, cancel, steps)
	return nil
}

func (in *Installer) run(ctx context.Context, cancel context.CancelFunc, steps []step) {
	defer cancel()
	defer sparing()()
	set := func(i int, state string) {
		in.mu.Lock()
		in.job.Steps[i].State = state
		in.safe = state == "running" && !steps[i].critical
		in.mu.Unlock()
	}
	var err error
	for i, s := range steps {
		if err = ctx.Err(); err != nil {
			break
		}
		set(i, "running")
		log.Printf("flash: %s …", s.name)
		use := ctx
		if s.critical {
			use = context.WithoutCancel(ctx)
		}
		if err = safely(func() error { return s.run(use, &reporter{in, i}) }); err != nil {
			set(i, "failed")
			err = fmt.Errorf("%s: %w", s.name, err)
			break
		}
		set(i, "done")
		debug.FreeOSMemory()
	}
	in.mu.Lock()
	in.job.State, in.job.Ended, in.cancel = "done", time.Now(), nil
	if err != nil {
		in.job.State, in.job.Error = "failed", err.Error()
	}
	kind := in.job.Kind
	in.mu.Unlock()
	log.Printf("flash: %s finished: %v", kind, err)
}

// sparing keeps the program small while a job runs. The box has 54 MB for everything,
// and the kernel needs room for the file system in the flash: once the swap space is
// full, the box hardly answers any more.
func sparing() (end func()) {
	old := debug.SetGCPercent(25)
	debug.FreeOSMemory()
	return func() {
		debug.SetGCPercent(old)
		debug.FreeOSMemory()
	}
}

func safely(f func() error) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("internal error: %v", p)
		}
	}()
	return f()
}

// ---- backup ----------------------------------------------------------------

const manifestName = "backup.json"

// Manifest describes a backup directory. It is written last, so a directory
// without one is an unfinished backup.
type Manifest struct {
	Name      string       `json:"name,omitempty"` // the user's
	Created   time.Time    `json:"created"`
	Version   string       `json:"version"`
	Installed bool         `json:"installed"` // 6.18 was already in the flash
	Parts     []PartBackup `json:"parts"`

	Dir string `json:"-"`
	ID  string `json:"id,omitempty"` // "<target>/<directory>", filled when listed
}

// PartBackup is one partition file.
type PartBackup struct {
	Name   string `json:"name"`
	File   string `json:"file"`
	Size   int64  `json:"size"` // partition size
	SHA256 string `json:"sha256"`
	nand.Summary
}

const backupDir = "ihc-backup"

func (in *Installer) target(id string) (Target, error) {
	for _, t := range in.Sys.Targets() {
		if t.ID == id {
			return t, nil
		}
	}
	return Target{}, fmt.Errorf("backup target %q is not available", id)
}

// Backups lists the finished backups on all targets, newest first.
func (in *Installer) Backups() []Manifest {
	var out []Manifest
	for _, t := range in.Sys.Targets() {
		ms, _ := filepath.Glob(filepath.Join(t.Dir, backupDir, "*", manifestName))
		for _, f := range ms {
			if m, err := readManifest(filepath.Dir(f)); err == nil {
				m.ID = t.ID + "/" + filepath.Base(m.Dir)
				out = append(out, m)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created.After(out[j].Created) })
	return out
}

func readManifest(dir string) (Manifest, error) {
	var m Manifest
	b, err := os.ReadFile(filepath.Join(dir, manifestName))
	if err == nil {
		err = json.Unmarshal(b, &m)
	}
	m.Dir = dir
	return m, err
}

func (in *Installer) backup(id string) (Manifest, error) {
	for _, m := range in.Backups() {
		if m.ID == id {
			return m, nil
		}
	}
	return Manifest{}, fmt.Errorf("no backup %q", id)
}

// Backup copies all stock partitions, with OOB, to a target. name may be empty.
func (in *Installer) Backup(target, name string) error {
	t, err := in.target(target)
	if err != nil {
		return err
	}
	if name, err = cleanName(name); err != nil {
		return err
	}
	m := Manifest{Name: name, Created: time.Now().UTC(), Version: in.Version}
	m.Dir = filepath.Join(t.Dir, backupDir, m.folder())
	steps := []step{{name: "Check free space", run: func(_ context.Context, r *reporter) error {
		var need int64
		for _, p := range stockParts {
			d, err := in.Sys.Open(p, false)
			if err != nil {
				return err
			}
			need += nand.BackupSize(d.Info())
			d.Close()
		}
		if t.Free < need+1<<20 {
			return fmt.Errorf("%s has %d MB free, %d MB are needed", t.Name, t.Free>>20, need>>20)
		}
		if env, err := in.Sys.EnvGet(); err == nil {
			m.Installed = env["ihc_flash"] == "1"
		}
		r.detail("%d MB to %s", need>>20, t.Name)
		return os.MkdirAll(m.Dir, 0o700)
	}}}
	for _, p := range stockParts {
		steps = append(steps, step{name: "Copy " + p, run: func(ctx context.Context, r *reporter) error {
			pb, err := in.backupPart(ctx, r, p, m.Dir)
			if err == nil {
				m.Parts = append(m.Parts, pb)
			}
			return err
		}})
	}
	steps = append(steps, step{name: "Read the copy back and compare", run: func(ctx context.Context, r *reporter) error {
		if err := in.verify(ctx, r, m); err != nil {
			return err
		}
		r.detail("all checksums match, folder %s/%s", backupDir, m.folder())
		return m.save()
	}})
	return in.start("backup", steps)
}

func (in *Installer) backupPart(ctx context.Context, r *reporter, part, dir string) (PartBackup, error) {
	pb := PartBackup{Name: part, File: part + ".nand"}
	d, err := in.Sys.Open(part, false)
	if err != nil {
		return pb, err
	}
	defer d.Close()
	pb.Size = d.Info().Size
	f, err := os.Create(filepath.Join(dir, pb.File))
	if err != nil {
		return pb, err
	}
	defer f.Close()
	h := sha256.New()
	if pb.Summary, err = nand.Backup(ctx, d, io.MultiWriter(f, h), r.progress); err != nil {
		return pb, err
	}
	pb.SHA256 = hex.EncodeToString(h.Sum(nil))
	if err := f.Sync(); err != nil {
		return pb, err
	}
	r.detail("%d bad blocks, %d unreadable, %d bits repaired", len(pb.Bad), len(pb.Unreadable), pb.Corrected)
	return pb, f.Close()
}

// verify checks that a backup is complete and unchanged on its medium.
func (in *Installer) verify(ctx context.Context, r *reporter, m Manifest) error {
	have := map[string]PartBackup{}
	var total, done int64
	for _, p := range m.Parts {
		have[p.Name] = p
		total += p.Bytes
	}
	for _, name := range stockParts {
		if _, ok := have[name]; !ok {
			return fmt.Errorf("the backup has no %s", name)
		}
	}
	in.Sys.DropCache()
	for _, p := range m.Parts {
		sum, n, err := hashFile(ctx, filepath.Join(m.Dir, p.File), func(n int64) { r.progress(done+n, total) })
		if err != nil {
			return err
		}
		if sum != p.SHA256 || n != p.Bytes {
			return fmt.Errorf("%s does not match its checksum", p.File)
		}
		done += n
	}
	r.detail("%d MB, all checksums match", done>>20)
	return nil
}

type countWriter struct {
	hash.Hash
	ctx context.Context
	n   int64
	cb  func(int64)
}

func (c *countWriter) Write(b []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	c.n += int64(len(b))
	if c.cb != nil {
		c.cb(c.n)
	}
	return c.Hash.Write(b)
}

func hashFile(ctx context.Context, name string, cb func(int64)) (string, int64, error) {
	f, err := os.Open(name)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	c := &countWriter{Hash: sha256.New(), ctx: ctx, cb: cb}
	// a plain writer: io.Copy would otherwise read 32 KiB pieces, slow on USB
	if _, err := io.CopyBuffer(struct{ io.Writer }{c}, struct{ io.Reader }{f}, make([]byte, 256<<10)); err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(c.Sum(nil)), c.n, nil
}

func writeFileSync(name string, b []byte) error {
	f, err := os.Create(name)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.Write(b); err != nil {
		return err
	}
	return f.Sync()
}

// ---- install ---------------------------------------------------------------

// checkImage validates a U-Boot image: magic, both checksums, type, address.
func checkImage(im image, b []byte) error {
	if len(b) < 64 || binary.BigEndian.Uint32(b) != 0x27051956 {
		return errors.New("not a boot image")
	}
	size, hcrc := binary.BigEndian.Uint32(b[12:]), binary.BigEndian.Uint32(b[4:])
	hdr := append([]byte(nil), b[:64]...)
	copy(hdr[4:8], []byte{0, 0, 0, 0})
	switch {
	case crc32.ChecksumIEEE(hdr) != hcrc:
		return errors.New("header checksum is wrong")
	case int64(size)+64 != int64(len(b)):
		return fmt.Errorf("is %d bytes, its header says %d", len(b), int64(size)+64)
	case crc32.ChecksumIEEE(b[64:]) != binary.BigEndian.Uint32(b[24:]):
		return errors.New("data checksum is wrong")
	case b[30] != im.kind:
		return fmt.Errorf("wrong image type %d", b[30])
	case im.load != 0 && binary.BigEndian.Uint32(b[16:]) != im.load:
		return errors.New("wrong load address")
	case int64(len(b)) > im.limit:
		return fmt.Errorf("too large: %d bytes, room for %d", len(b), im.limit)
	}
	return nil
}

// maxData: the 101 MB data partition minus UBI/UBIFS overhead and some room to
// work with (compression comes on top).
const maxData = 80 << 20

// Install puts 6.18 into the internal flash. With dry set it only does the
// checks. backupID names the backup that makes it reversible. The named drivers are
// copied to the internal flash; all others stay on the stick and the SD card.
func (in *Installer) Install(backupID string, java bool, drivers []string, dry bool) error {
	bk, err := in.backup(backupID)
	if err != nil {
		return err
	}
	var steps []step
	if java && !in.haveJava() { // from another place or the original system
		places := in.javaPlaces()
		if steps, err = in.javaSteps(places[0], places); err != nil {
			return err
		}
		if dry {
			steps = nil // it writes nothing, not even to the stick
		}
	}
	imgs := map[string][]byte{}
	var plan copyPlan
	var drv driverPlan
	card := in.Sys.SDCard() != ""
	noJava := func(rel string) bool { return !java && (rel == stockDir || rel == flagRel) }

	steps = append(steps, []step{
		{name: "Check the system", run: func(ctx context.Context, r *reporter) error {
			if from := in.Sys.BootedFrom(); from != "usb" {
				return fmt.Errorf("this needs a start from the USB stick (now: %q)", from)
			}
			if bk.Installed {
				return errors.New("this backup is not of the stock system")
			}
			if java && !dry && !in.haveJava() {
				return errors.New("the stock Java files are missing")
			}
			var err error
			if plan, err = planCopy(in.Data, noJava); err != nil {
				return err
			}
			if plan.bytes > maxData {
				return fmt.Errorf("%d MB of data do not fit", plan.bytes>>20)
			}
			dir, done, err := in.Sys.Images()
			if err != nil {
				return err
			}
			defer done()
			for _, im := range []image{imgKernel, imgInitrd, imgScript, imgUBoot} {
				b, err := os.ReadFile(filepath.Join(dir, im.file))
				if err != nil {
					return err
				}
				if err := checkImage(im, b); err != nil {
					return fmt.Errorf("%s (%s) %w", im.file, im.what, err)
				}
				d, err := in.Sys.Open(im.part, false)
				if err != nil {
					return err
				}
				err = nand.CheckRoom(d, im.at, im.limit, len(b))
				d.Close()
				if err != nil {
					return err
				}
				if im.part == partSystem {
					drv.spare += int64(len(b))
					b = nil // 9 MB: read again when it is written
				}
				imgs[im.file] = b
			}
			if err := in.planDrivers(&drv, drivers); err != nil {
				return err
			}
			if sum := plan.bytes + drv.keep.Bytes; sum > maxData {
				return fmt.Errorf("%d MB of data and drivers do not fit", sum>>20)
			}
			r.detail("%d files, %d MB of data", len(plan.items), (plan.bytes+drv.keep.Bytes)>>20)
			return nil
		}},
		{name: "Check the backup", run: func(ctx context.Context, r *reporter) error { return in.verify(ctx, r, bk) }},
	}...)
	if dry {
		return in.start("check", steps)
	}

	if card { // while nothing in the flash has changed yet
		steps = append(steps, step{name: "Copy the drivers to the SD card", run: func(ctx context.Context, r *reporter) error {
			return in.driversToCard(ctx, r, drv)
		}})
	}
	steps = append(steps,
		step{name: "Switch off the stock rescue mode", critical: true, run: func(context.Context, *reporter) error {
			return in.setEnv(envNoRescue)
		}},
		in.writeStep(imgKernel, imgs),
		in.writeStep(imgInitrd, imgs),
		step{name: "Erase the data area", critical: true, run: func(ctx context.Context, r *reporter) error {
			d, err := in.Sys.Open(partData, true)
			if err != nil {
				return err
			}
			defer d.Close()
			return nand.EraseAll(ctx, d, r.progress)
		}},
		step{name: "Copy project, settings and programs", critical: true, run: func(ctx context.Context, r *reporter) error {
			dir, done, err := in.Sys.NewDataArea()
			if err != nil {
				return err
			}
			err = copyAll(ctx, r, plan, in.Data, dir, noJava)
			if err == nil && len(drivers) > 0 {
				err = kmod.SetKept(drv.src, filepath.Join(dir, kmod.FlashFolder), drivers)
			}
			if e := done(); err == nil {
				err = e
			}
			return err
		}},
		step{name: "Spare copy", critical: true, run: func(ctx context.Context, r *reporter) error {
			return in.spare(ctx, r)
		}},
		in.writeStep(imgUBoot, imgs),
		in.writeStep(imgScript, imgs),
		step{name: "Change the boot settings", critical: true, run: func(context.Context, *reporter) error {
			return in.setEnv(envInstall)
		}},
	)
	if !card {
		// The stick stays plugged in for its drivers, so it must not start the box.
		steps = append(steps, step{name: "Make the USB stick the spare", critical: true, run: func(context.Context, *reporter) error {
			return in.setStick(true)
		}})
	}
	return in.start("install", steps)
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// setEnv writes the settings and reads them back.
func (in *Installer) setEnv(want map[string]string) error {
	if _, err := in.Sys.EnvSet(want); err != nil {
		return err
	}
	env, err := in.Sys.EnvGet()
	if err != nil {
		return err
	}
	for k, v := range want {
		if env[k] != v {
			return fmt.Errorf("%s was not saved", k)
		}
	}
	return nil
}

func (in *Installer) writeStep(im image, imgs map[string][]byte) step {
	return step{name: "Write " + im.what, critical: true, run: func(ctx context.Context, r *reporter) error {
		b := imgs[im.file]
		if b == nil {
			dir, done, err := in.Sys.Images()
			if err != nil {
				return err
			}
			b, err = os.ReadFile(filepath.Join(dir, im.file))
			done()
			if err != nil {
				return err
			}
			if err := checkImage(im, b); err != nil {
				return fmt.Errorf("%s %w", im.file, err)
			}
		}
		d, err := in.Sys.Open(im.part, true)
		if err != nil {
			return err
		}
		defer d.Close()
		if err := nand.WriteImage(ctx, d, im.at, im.limit, b, r.progress); err != nil {
			return err
		}
		// Once more as a whole, the way U-Boot will read it.
		got, ecc, err := nand.ReadImage(d, im.at, im.limit, len(b))
		if err != nil {
			return err
		}
		if !bytes.Equal(got, b) {
			return errors.New("does not read back as written")
		}
		r.detail("%d KB, read back, %d bits repaired", (len(b)+1023)>>10, ecc.Corrected)
		return nil
	}}
}

// spare puts this very kernel and startup system on the SD card, for the case
// that the copy in flash does not start, and takes the old boot copy out of the
// way: the card comes before the flash in the start order.
func (in *Installer) spare(ctx context.Context, r *reporter) error {
	sd := in.Sys.SDCard()
	if sd == "" {
		r.detail("no SD card: the USB stick will be the spare")
		return nil
	}
	src, done, err := in.Sys.Images()
	if err != nil {
		return err
	}
	defer done()
	tmp, dst := filepath.Join(sd, "ihc-spare.new"), filepath.Join(sd, "ihc-spare")
	if err := os.RemoveAll(tmp); err != nil {
		return err
	}
	if err := os.MkdirAll(tmp, 0o755); err != nil {
		return err
	}
	for _, im := range []image{imgKernel, imgInitrd} {
		b, err := os.ReadFile(filepath.Join(src, im.file))
		if err != nil {
			return err
		}
		want := sha256.Sum256(b)
		if err := writeFileSync(filepath.Join(tmp, im.file), b); err != nil {
			return err
		}
		in.Sys.DropCache()
		if got, _, err := hashFile(ctx, filepath.Join(tmp, im.file), nil); err != nil || got != hex.EncodeToString(want[:]) {
			return fmt.Errorf("%s does not read back from the SD card (%v)", im.file, err)
		}
	}
	if err := os.RemoveAll(dst); err != nil {
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		return err
	}
	if boot := filepath.Join(sd, "ihc-boot"); exists(boot) {
		old := boot + ".old"
		if err := os.RemoveAll(old); err != nil {
			return err
		}
		if err := os.Rename(boot, old); err != nil {
			return err
		}
	}
	r.detail("ihc-spare on the SD card")
	return nil
}

// ---- restore ---------------------------------------------------------------

// Restore puts a backup back: everything except the boot loader.
func (in *Installer) Restore(backupID string) error { return in.restore(backupID, restoreOrder) }

// RestorePart puts back a single partition (used to rehearse a restore).
func (in *Installer) RestorePart(backupID, part string) error {
	for _, p := range restoreOrder {
		if p == part {
			return in.restore(backupID, []string{part})
		}
	}
	return fmt.Errorf("%q cannot be restored", part)
}

func (in *Installer) restore(backupID string, parts []string) error {
	bk, err := in.backup(backupID)
	if err != nil {
		return err
	}
	steps := []step{
		{name: "Check the system", run: func(context.Context, *reporter) error {
			if from := in.Sys.BootedFrom(); from != "usb" {
				return fmt.Errorf("this needs a start from the USB stick (now: %q)", from)
			}
			for _, p := range bk.Parts {
				d, err := in.Sys.Open(p.Name, false)
				if err != nil {
					return err
				}
				size, bytes := d.Info().Size, nand.BackupSize(d.Info())
				d.Close()
				if size != p.Size || bytes != p.Bytes {
					return fmt.Errorf("%s has a different size in the backup", p.Name)
				}
			}
			return nil
		}},
		{name: "Check the backup", run: func(ctx context.Context, r *reporter) error { return in.verify(ctx, r, bk) }},
	}
	for _, name := range parts {
		steps = append(steps, step{name: "Restore " + name, critical: true, run: func(ctx context.Context, r *reporter) error {
			d, err := in.Sys.Open(name, true)
			if err != nil {
				return err
			}
			defer d.Close()
			f, err := os.Open(filepath.Join(bk.Dir, name+".nand"))
			if err != nil {
				return err
			}
			defer f.Close()
			lost, err := nand.Restore(ctx, d, f, r.progress)
			if err != nil {
				return err
			}
			if len(lost) > 0 {
				return fmt.Errorf("blocks %v have gone bad since the backup, their content is lost", lost)
			}
			r.detail("written and read back")
			return nil
		}})
	}
	return in.start("restore", steps)
}
