package flashinst

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
	"log"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ihc-fw/internal/kmod/kmodtest"
	"ihc-fw/internal/nand"
	"ihc-fw/internal/nand/nandsim"
)

const block = 128 << 10

// parts: name → first block, blocks; as in the kernel's device tree, where the
// new partitions overlap the old ones.
var parts = map[string][2]int{
	"Bootstrap": {0, 1}, "Bootloader": {1, 3}, "Boot-Env": {4, 2}, "Kernel-initramfs": {6, 80},
	"RescueFS": {86, 80}, "rootFS": {166, 104}, "userFS": {270, 754},
	"system": {86, 128}, "data": {214, 810},
}

// window is one partition of the simulated chip.
type window struct {
	*nandsim.Sim
	in    nand.Info
	first int
}

func (w window) Info() nand.Info { return w.in }
func (w window) ReadBlock(b int, d, o []byte) (nand.ECC, error) {
	return w.Sim.ReadBlock(w.first+b, d, o)
}
func (w window) WritePage(b, p int, d, o []byte) error { return w.Sim.WritePage(w.first+b, p, d, o) }
func (w window) EraseBlock(b int) error                { return w.Sim.EraseBlock(w.first + b) }
func (w window) IsBad(b int) (bool, error)             { return w.Sim.IsBad(w.first + b) }
func (w window) MarkBad(b int) error                   { return w.Sim.MarkBad(w.first + b) }

type box struct {
	t       *testing.T
	chip    *nandsim.Sim
	env     map[string]string
	from    string
	stick   string // boot partition of the stick
	sd      string
	ubi     string // content of the new data area
	free    int64  // on the SD card
	mounted bool   // something is mounted in the Java directory
	in      *Installer
}

// images is where the stick has the system now.
func (b *box) images() string {
	if d := filepath.Join(b.stick, stickStart); hasSystem(d) {
		return d
	}
	return filepath.Join(b.stick, stickSpare)
}

func uimage(kind byte, load uint32, size int, fill byte) []byte {
	b := bytes.Repeat([]byte{fill}, 64+size)
	clear(b[:64])
	be := binary.BigEndian
	be.PutUint32(b, 0x27051956)
	be.PutUint32(b[12:], uint32(size))
	be.PutUint32(b[16:], load)
	be.PutUint32(b[24:], crc32.ChecksumIEEE(b[64:]))
	b[30] = kind
	be.PutUint32(b[4:], crc32.ChecksumIEEE(b[:64]))
	return b
}

func put(t *testing.T, name, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(content), 0o640); err != nil {
		t.Fatal(err)
	}
}

func newBox(t *testing.T) *box {
	log.SetOutput(io.Discard)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	b := &box{t: t, chip: nandsim.New("chip", 1024), from: "usb",
		stick: t.TempDir(), sd: t.TempDir(), ubi: t.TempDir(), free: 1 << 30,
		env: map[string]string{"bootcmd": "run load_script; autoscr 0x22000000", "bootfail": "2", "max_bootfail": "6", "produsb": "1"}}
	for _, i := range []int{175, 179, 759, 884} { // as on the test box
		b.chip.Bad[i] = true
	}
	// Some content with file system bytes in the OOB, in every partition.
	data, oob := make([]byte, 2048), bytes.Repeat([]byte{0xff}, 64)
	for blk := 0; blk < 1024; blk++ {
		if b.chip.Bad[blk] || (blk > 20 && blk%5 != 0) {
			continue
		}
		for pg := 0; pg < 3; pg++ {
			for i := range data {
				data[i] = byte(blk + pg*7 + i)
			}
			oob[2], oob[3], oob[4] = byte(blk), byte(pg), 0x5a
			if err := b.chip.WritePage(blk, pg, data, oob); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, f := range []struct {
		im   image
		size int
	}{{imgKernel, 3*block + 5}, {imgInitrd, 2 * block}, {imgScript, 900}, {imgUBoot, block + 1}} {
		put(t, filepath.Join(b.stick, stickStart, f.im.file), string(uimage(f.im.kind, f.im.load, f.size, byte(f.im.at>>16)+3)))
	}
	if err := os.Rename(kmodtest.Folder(t, "#2"), filepath.Join(b.stick, driversDir)); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(b.sd, "ihc-boot", "uImage"), "old kernel")

	d := t.TempDir()
	put(t, filepath.Join(d, "utcs/controller/storage/ihcproject.gz"), "project")
	put(t, filepath.Join(d, flagRel), "")
	put(t, filepath.Join(d, "ihc/ihcd"), strings.Repeat("program", 10000))
	put(t, filepath.Join(d, "ihc/ihcd.prev"), "old program")
	put(t, filepath.Join(d, backupDir, "20260101-000000", "userFS.nand"), "a backup on the stick")
	put(t, filepath.Join(d, "stock/mnt/fsuser-1/j8/bin/java"), "java")

	b.in = &Installer{Data: d, Version: "test", Sys: Sys{
		Open: func(name string, write bool) (nand.Dev, error) {
			p, ok := parts[name]
			if !ok {
				return nil, errors.New("no partition " + name)
			}
			in := b.chip.Info()
			in.Name, in.Size, in.Writable = name, int64(p[1])*block, write
			return window{b.chip, in, p[0]}, nil
		},
		EnvGet: func() (map[string]string, error) { return maps.Clone(b.env), nil },
		EnvSet: func(ch map[string]string) (bool, error) {
			if b.chip.PowerAfter > 0 && b.chip.Ops >= b.chip.PowerAfter {
				return false, nandsim.ErrPower
			}
			b.chip.Ops++
			maps.Copy(b.env, ch)
			return true, nil
		},
		BootedFrom:  func() string { return b.from },
		DataOnStick: func() bool { return b.from == "usb" },
		MountedIn:   func(string) bool { return b.mounted },
		Images:      func() (string, func(), error) { return b.images(), func() {}, nil },
		Stick:       func() string { return b.stick },
		StickWrite:  func(f func(string) error) error { return f(b.stick) },
		Free:        func(string) int64 { return b.free },
		SDCard:      func() string { return b.sd },
		Targets:     func() []Target { return []Target{{ID: "sd", Name: "SD card", Dir: b.sd, Free: 1 << 30}} },
		NewDataArea: func() (string, func() error, error) {
			// UBI accepts only erased flash
			for i := parts["data"][0]; i < 1024; i++ {
				if !b.chip.Bad[i] && b.chip.Data()[i*block] != 0xff {
					t.Errorf("block %d is not erased", i)
				}
			}
			os.RemoveAll(b.ubi)
			return b.ubi, func() error { return nil }, os.MkdirAll(b.ubi, 0o755)
		},
		DropCache: func() {},
	}}
	return b
}

func (b *box) do(err error) error {
	if err != nil {
		return err
	}
	return b.in.Wait()
}

func (b *box) backup() string {
	b.t.Helper()
	if err := b.do(b.in.Backup("sd", "")); err != nil {
		b.t.Fatal(err)
	}
	bs := b.in.Backups()
	if len(bs) == 0 {
		b.t.Fatal("no backup listed")
	}
	return bs[0].ID
}

// untouched checks what must survive anything the installer does.
func (b *box) untouched(orig []byte, when string) {
	b.t.Helper()
	now := b.chip.Data()
	check := func(from, to int, what string) {
		b.t.Helper()
		if !bytes.Equal(now[from:to], orig[from:to]) {
			b.t.Errorf("%s: %s changed", when, what)
		}
	}
	check(0, 0x80000, "boot loader")
	check(0xC0000, 0x100000, "stock script")
	check(0x100000+scriptMax, 0x3A0000, "stock kernel")
	check(0x3A0000+ubootMax, 0xAC0000, "stock initramfs")
}

// startable checks that everything the new boot settings refer to is there.
func (b *box) startable(when string, java bool) {
	b.t.Helper()
	for _, im := range []image{imgKernel, imgInitrd, imgScript, imgUBoot} {
		want, _ := os.ReadFile(filepath.Join(b.images(), im.file))
		d, _ := b.in.Sys.Open(im.part, false)
		got, _, err := nand.ReadImage(d, im.at, im.limit, len(want))
		if err != nil || !bytes.Equal(got, want) {
			b.t.Errorf("%s: %s is not in the flash (%v)", when, im.what, err)
		}
	}
	for f, want := range map[string]bool{
		"utcs/controller/storage/ihcproject.gz": true, "ihc/ihcd": true, "ihc/ihcd.prev": false, backupDir: false,
		"stock/mnt/fsuser-1/j8/bin/java": java, flagRel: java,
	} {
		if exists(filepath.Join(b.ubi, f)) != want {
			b.t.Errorf("%s: %s in the data area: want %v", when, f, want)
		}
	}
}

func TestInstallAndRestore(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	orig := bytes.Clone(b.chip.Data())
	origEnv := maps.Clone(b.env)
	id := b.backup()
	if !bytes.Equal(orig, b.chip.Data()) {
		t.Fatal("the backup changed the flash")
	}

	// The dry run writes nothing.
	ops := b.chip.Ops
	if err := b.do(b.in.Install(id, true, nil, true)); err != nil {
		t.Fatal(err)
	}
	if b.chip.Ops != ops || !maps.Equal(b.env, origEnv) {
		t.Error("the dry run wrote something")
	}

	for _, java := range []bool{true, false} {
		if err := b.do(b.in.Install(id, java, nil, false)); err != nil {
			t.Fatal(err)
		}
		b.startable("installed", java)
		b.untouched(orig, "installed")
		if b.env["ihc_flash"] != "1" || b.env["max_bootfail"] != "999999" || b.env["produsb"] != "0" {
			t.Errorf("boot settings: %v", b.env)
		}
		if exists(filepath.Join(b.sd, "ihc-boot")) || !exists(filepath.Join(b.sd, "ihc-spare", "uImage")) {
			t.Error("SD card: the start copy must become the spare")
		}
	}

	if err := b.do(b.in.Restore(id)); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(orig, b.chip.Data()) {
		t.Error("the restored flash differs from the original")
	}
}

// The power goes away somewhere during the installation. The stick must still
// start the box (stock boot loader and script intact), the new settings may
// only be there when everything is, and a second try must work.
func TestInstallPowerCut(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	orig := bytes.Clone(b.chip.Data())
	id := b.backup()
	start := b.chip.Ops
	clean := maps.Clone(b.env)
	cut := func(after int) (finished bool) {
		b.env = maps.Clone(clean)
		b.chip.PowerAfter = b.chip.Ops + after
		err := b.do(b.in.Install(id, true, nil, false))
		b.chip.PowerAfter = 0
		when := "cut"
		if err == nil {
			when = "finished"
		} else if !errors.Is(err, nandsim.ErrPower) && !strings.Contains(err.Error(), nandsim.ErrPower.Error()) {
			t.Errorf("after %d: %v", after, err)
		}
		b.untouched(orig, when)
		if b.env["ihc_flash"] == "1" {
			b.startable(when, true)
			if err != nil {
				t.Errorf("after %d: settings changed although it failed", after)
			}
		}
		if after > 1 && b.env["max_bootfail"] != "999999" {
			t.Errorf("after %d: the stock rescue mode can still start", after)
		}
		return err == nil
	}
	if !cut(1 << 30) {
		t.Fatal("the installation fails without a power cut")
	}
	total := b.chip.Ops - start
	for _, n := range []int{1, 2, total / 8, total / 3, total / 2, total - 200, total - 60, total - 2, total - 1} {
		if cut(n) {
			t.Errorf("cut after %d of %d had no effect", n, total)
		}
	}
	if err := b.do(b.in.Install(id, true, nil, false)); err != nil {
		t.Fatal("second try:", err)
	}
	b.startable("second try", true)

	// A restore that was interrupted is simply run again.
	b.chip.PowerAfter = b.chip.Ops + 500
	if err := b.do(b.in.Restore(id)); err == nil {
		t.Error("interrupted restore reported success")
	}
	b.chip.PowerAfter = 0
	if err := b.do(b.in.Restore(id)); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(orig, b.chip.Data()) {
		t.Error("the restored flash differs from the original")
	}
}

func TestRefusals(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	id := b.backup()
	ops, env := b.chip.Ops, maps.Clone(b.env)
	refuse := func(what string, f func() error) {
		t.Helper()
		if err := b.do(f()); err == nil {
			t.Errorf("%s: accepted", what)
		}
		if b.chip.Ops != ops || !maps.Equal(env, b.env) {
			t.Fatalf("%s: something was written", what)
		}
	}
	install := func() error { return b.in.Install(id, true, nil, false) }

	// requests from the web page must repeat the backup's name
	for _, a := range []string{"install", "restore"} {
		refuse(a+" without confirmation", func() error { return b.in.Do(Request{Action: a, Backup: id}) })
		refuse(a+" with a wrong confirmation", func() error { return b.in.Do(Request{Action: a, Backup: id, Erase: "sd/other"}) })
		refuse(a+" without a backup", func() error { return b.in.Do(Request{Action: a}) })
	}
	refuse("unknown backup", func() error { return b.in.Install("sd/none", true, nil, false) })
	refuse("restore of the boot loader", func() error { return b.in.RestorePart(id, "Bootloader") })
	b.from = "nand"
	refuse("not started from the stick", install)
	refuse("restore, not started from the stick", func() error { return b.in.Restore(id) })
	b.from = "usb"

	for _, im := range []image{imgKernel, imgInitrd, imgScript, imgUBoot} {
		name := filepath.Join(b.images(), im.file)
		good, _ := os.ReadFile(name)
		bad := bytes.Clone(good)
		bad[len(bad)-1] ^= 1
		put(t, name, string(bad))
		refuse("damaged "+im.file, install)
		put(t, name, string(good[:len(good)-1]))
		refuse("short "+im.file, install)
		put(t, name, string(uimage(9, im.load, 1000, 1)))
		refuse("wrong type "+im.file, install)
		put(t, name, string(good))
	}

	java := filepath.Join(b.in.Data, "stock", "mnt", "fsuser-1", "j8", "bin", "java")
	os.Rename(java, java+"x")
	refuse("Java files missing", install)
	os.Rename(java+"x", java)

	f := filepath.Join(b.sd, backupDir, filepath.Base(id), "userFS.nand")
	fh, err := os.OpenFile(f, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	fh.WriteAt([]byte{1, 2, 3}, 12345)
	fh.Close()
	refuse("damaged backup", install)
	refuse("restore of a damaged backup", func() error { return b.in.Restore(id) })
}

func TestBackupRefusals(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	b.in.Sys.Targets = func() []Target { return []Target{{ID: "sd", Name: "SD card", Dir: b.sd, Free: 50 << 20}} }
	if err := b.do(b.in.Backup("sd", "")); err == nil {
		t.Error("backup on a full card accepted")
	}
	if err := b.do(b.in.Backup("usb", "")); err == nil {
		t.Error("backup without a target accepted")
	}
	if n := len(b.in.Backups()); n != 0 {
		t.Errorf("%d unfinished backups listed", n)
	}
}

func TestJavaFile(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ part, path, want string }{
		{"rootFS", "lib/libc.so.6", "lib/libc.so.6"},
		{"rootFS", "lib/modules/2.6.38/x.ko", ""},
		{"rootFS", "lib/modulesx", "lib/modulesx"},
		{"rootFS", "mnt/fsuser-1", ""},
		{"rootFS", "root/.ash_history", ""},
		{"userFS", "j8/bin/java", "mnt/fsuser-1/j8/bin/java"},
		{"userFS", "utcs/controller/controller.jar", "mnt/fsuser-1/utcs/controller/controller.jar"},
		{"userFS", "utcs/controller/storage", ""},
		{"userFS", "utcs/controller/storage/users.xml", ""},
		{"userFS", "trace_agent/log", ""},
		{"userFS", "dota", "mnt/fsuser-1/dota"},
		{"userFS", "dota/update.bin", ""},
	} {
		if got := javaFile(c.part, c.path); got != c.want {
			t.Errorf("%s %s: %q, want %q", c.part, c.path, got, c.want)
		}
	}
}
