package flashinst

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// noise does not repeat: in a repetitive file a damaged archive can still give the right
// contents.
func noise(n int) string {
	r, b := rand.New(rand.NewPCG(1, 2)), make([]byte, n)
	for i := range b {
		b[i] = byte(r.Uint32())
	}
	return string(b)
}

// javaBox has a complete set of stock files on its data area.
func javaBox(t *testing.T) *box {
	b := newBox(t)
	os.Remove(filepath.Join(b.in.Data, flagRel))
	d := filepath.Join(b.in.Data, stockDir)
	put(t, filepath.Join(d, "mnt/fsuser-1/j8/bin/java"), noise(200000))
	put(t, filepath.Join(d, "mnt/fsuser-1/utcs/controller/controller.jar"), "jar")
	put(t, filepath.Join(d, "lib/libc-2.so"), "libc")
	put(t, filepath.Join(d, "bin/busybox"), "busybox")
	put(t, filepath.Join(d, "empty"), "")
	for _, l := range [][2]string{{"libc-2.so", "lib/libc.so.6"}, {"busybox", "bin/sh"}, {"/run/resolv.conf", "resolv.conf"}} {
		if err := os.Symlink(l[0], filepath.Join(d, l[1])); err != nil {
			t.Fatal(err)
		}
	}
	os.MkdirAll(filepath.Join(d, "proc"), 0o755)
	os.Chmod(filepath.Join(d, "bin/busybox"), 0o755)
	os.Chtimes(filepath.Join(d, "bin/busybox"), time.Unix(1e9, 0), time.Unix(1e9, 0))
	return b
}

// tree describes a directory: names, kinds, rights, times and contents.
func tree(t *testing.T, dir string) string {
	t.Helper()
	var s strings.Builder
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		i, _ := d.Info()
		rel, _ := filepath.Rel(dir, p)
		s.WriteString(rel + " " + i.Mode().String())
		switch {
		case i.Mode()&fs.ModeSymlink != 0:
			l, _ := os.Readlink(p)
			s.WriteString(" -> " + l)
		case i.Mode().IsRegular():
			s.WriteString(" " + i.ModTime().UTC().Format(time.DateTime) + " " + read(p))
		}
		s.WriteString("\n")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return s.String()
}

func (b *box) saved() string {
	var s []string
	for _, p := range b.in.State().Java {
		if p.Saved {
			n := p.ID
			if p.Old {
				n += "(old)"
			}
			s = append(s, n)
		}
	}
	return strings.Join(s, " ")
}

func TestSaveJava(t *testing.T) {
	t.Parallel()
	b := javaBox(t)
	stock := filepath.Join(b.in.Data, stockDir)
	orig := tree(t, stock)
	for _, s := range []struct {
		from, target string
		move         bool
		want         string
	}{
		{"usb", "sd", false, "usb sd"},
		{"usb", "sd", true, "sd"}, // it is there: only the other copy goes
		{"usb", "usb", true, "usb"},
		{"usb", "sd", true, "sd"},
		{"usb", "", false, "usb sd"},
		{"usb", "sd", true, "sd"},
		{"nand", "usb", false, "sd usb"}, // archive to archive
		{"nand", "usb", true, "usb"},
		{"nand", "nand", true, "nand"},
		{"nand", "usb", true, "usb"},
		{"usb", "", false, "usb usb(old)"}, // the stick starts and has an archive too
		{"usb", "sd", true, "sd"},
		{"spare", "nand", true, "nand"},
	} {
		b.from = s.from
		if err := b.do(b.in.SaveJava(s.target, s.move)); err != nil {
			t.Fatalf("%+v: %v", s, err)
		}
		if got := b.saved(); got != s.want {
			t.Fatalf("%+v: saved on %q", s, got)
		}
		if exists(stock) {
			if got := tree(t, stock); got != orig {
				t.Fatalf("%+v: the files changed:\n%.2000s\nwant\n%.2000s", s, got, orig)
			}
		}
		for _, d := range []string{stock + ".new", stock + ".old", filepath.Join(b.sd, javaArchive) + sfxNew, filepath.Join(b.stick, javaArchive) + sfxNew} {
			if exists(d) {
				t.Errorf("%+v: %s is left", s, d)
			}
		}
	}
	if exists(filepath.Join(b.sd, "ihc-java")) || exists(filepath.Join(b.stick, "ihc-java")) {
		t.Error("an empty folder is left")
	}
}

func TestSaveJavaRefused(t *testing.T) {
	t.Parallel()
	b := javaBox(t)
	stock, file := filepath.Join(b.in.Data, stockDir), filepath.Join(b.sd, javaArchive)
	orig := tree(t, stock)
	refuse := func(what, target string, move bool, why string) {
		t.Helper()
		err := b.do(b.in.SaveJava(target, move))
		if err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("%s: %v", what, err)
		}
		if tree(t, stock) != orig {
			t.Fatalf("%s: the files changed", what)
		}
	}
	refuse("no such place", "nand", false, "cannot be saved")
	refuse("already there", "usb", false, "already")
	refuse("already there and nowhere else", "usb", true, "already")
	b.free = 1 << 20
	refuse("card full", "sd", true, "free")
	b.free = 1 << 30
	b.mounted = true
	refuse("still mounted", "sd", true, "restart")
	refuse("still mounted", "sd", false, "restart")
	b.mounted = false
	put(t, filepath.Join(b.in.Data, flagRel), "")
	refuse("in use", "sd", true, "in use")
	os.Remove(filepath.Join(b.in.Data, flagRel))
	if exists(file) {
		t.Fatal("something was written")
	}
	b.in.Sys.SDCard = func() string { return "" }
	refuse("no card", "sd", false, "cannot be saved")
	b.in.Sys.SDCard = func() string { return b.sd }

	// a copy that is damaged never takes the place of the good one
	if err := b.do(b.in.SaveJava("sd", false)); err != nil {
		t.Fatal(err)
	}
	good := []byte(read(file))
	for _, at := range []int{0, len(good) / 2, len(good) - 5} {
		bad := bytes.Clone(good)
		bad[at] ^= 0x10
		put(t, file, string(bad))
		refuse(fmt.Sprintf("damaged copy stays, byte %d of %d", at, len(good)), "sd", true, "")
	}
	put(t, file, string(good[:len(good)/2]))
	refuse("half a copy stays", "sd", true, "damaged")

	// nor is it unpacked
	os.Rename(stock, stock+"-away")
	for _, bad := range [][]byte{good[:len(good)/2], archive(t, "stock/bin/sh"), archive(t, "stock/../../out"), archive(t, "other/x")} {
		put(t, file, string(bad))
		if err := b.do(b.in.SaveJava("usb", true)); err == nil {
			t.Error("a bad copy was unpacked")
		}
		if exists(stock) || !exists(file) {
			t.Error("a bad copy was used, or removed")
		}
	}
	b.env["ihc_flash"] = "1"
	os.Remove(file)
	if err := b.do(b.in.SaveJava("usb", false)); err == nil || !strings.Contains(err.Error(), "no copy") {
		t.Errorf("without any source: %v", err)
	}
}

func archive(t *testing.T, names ...string) []byte {
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	tw := tar.NewWriter(gz)
	for _, n := range names {
		if err := tw.WriteHeader(&tar.Header{Name: n, Typeflag: tar.TypeReg, Mode: 0o644}); err != nil {
			t.Fatal(err)
		}
	}
	tw.Close()
	gz.Close()
	return b.Bytes()
}

// An archive must not write outside its directory, not even through its own links.
func TestUnpackStaysInside(t *testing.T) {
	t.Parallel()
	dir, out := t.TempDir(), t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := unpackOne(root, "link", &tar.Header{Typeflag: tar.TypeSymlink, Linkname: out}, nil); err != nil {
		t.Fatal(err)
	}
	if err := unpackOne(root, "link/x", &tar.Header{Typeflag: tar.TypeReg, Mode: 0o644}, strings.NewReader("x")); err == nil || exists(filepath.Join(out, "x")) {
		t.Errorf("wrote through a link: %v", err)
	}
	if err := unpackOne(root, "dev", &tar.Header{Typeflag: tar.TypeChar}, nil); err == nil {
		t.Error("a device file was accepted")
	}
}

// Java that is only on the card is taken along when it is installed.
func TestInstallJavaFromCard(t *testing.T) {
	t.Parallel()
	b := javaBox(t)
	stock := filepath.Join(b.in.Data, stockDir)
	orig := tree(t, stock)
	id := b.backup()
	if err := b.do(b.in.SaveJava("sd", true)); err != nil {
		t.Fatal(err)
	}
	if err := b.do(b.in.Install(id, true, nil, true)); err != nil {
		t.Fatal(err)
	}
	if b.saved() != "sd" {
		t.Error("the dry run copied files:", b.saved())
	}
	if err := b.do(b.in.Install(id, true, nil, false)); err != nil {
		t.Fatal(err)
	}
	if got := tree(t, filepath.Join(b.ubi, stockDir)); got != orig {
		t.Error("the installed files differ")
	}
	if b.saved() != "usb sd" {
		t.Error("saved on", b.saved())
	}
}

func TestJavaState(t *testing.T) {
	t.Parallel()
	b := javaBox(t)
	ids := func() string {
		var s []string
		for _, p := range b.in.State().Java {
			s = append(s, p.ID)
		}
		return strings.Join(s, " ")
	}
	for from, want := range map[string]string{"usb": "usb sd", "nand": "nand sd usb"} {
		b.from = from
		if got := ids(); got != want {
			t.Errorf("%s: places %q, want %q", from, got, want)
		}
	}
	b.from = "usb"
	if !b.in.State().JavaInFlash {
		t.Error("the original system is in the flash")
	}
	b.env["ihc_flash"] = "1"
	if b.in.State().JavaInFlash {
		t.Error("the original system is gone")
	}
	if !slices.ContainsFunc(b.in.State().Java, func(p JavaPlace) bool { return p.Runs && p.Saved && p.Path == "stock" }) {
		t.Error("the place Java runs from is missing")
	}
}
