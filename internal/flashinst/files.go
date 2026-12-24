package flashinst

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"ihc-fw/internal/kmod"
	"ihc-fw/internal/nand"
	"ihc-fw/internal/stockjava"
	"ihc-fw/internal/yaffs"
)

// flagRel is "stock Java is selected", relative to the data area.
const flagRel = "utcs/controller/storage/" + stockjava.Flag

// skipData: what the data area on the stick has but the flash does not need.
func skipData(rel string) bool {
	base := filepath.Base(rel)
	return rel == "lost+found" || rel == progFile+".prev" || rel == progFile+".new" || rel == updateDir || rel == "stock.new" || rel == kmod.FlashFolder || rel == kmod.FlashFolder+sfxNew || rel == kmod.FlashFolder+sfxPrev || rel == backupDir ||
		// the storage directory shows up here a second time while Java runs
		strings.HasPrefix(rel, "stock/mnt/fsuser-1/utcs/controller/storage/") ||
		(!strings.Contains(rel, "/") && strings.HasPrefix(base, "ihcd-") && strings.HasSuffix(base, ".log"))
}

type copyItem struct {
	rel  string
	info fs.FileInfo
}

type copyPlan struct {
	items []copyItem
	bytes int64
}

// planCopy lists what to copy, directories before their contents. skip is asked
// for every path relative to root (with slashes).
func planCopy(root string, skip func(rel string) bool) (copyPlan, error) {
	var p copyPlan
	top, err := os.Stat(root)
	if err != nil {
		return p, err
	}
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if rel == "." {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			if os.IsNotExist(err) {
				return nil // a temporary file, already gone
			}
			return err
		}
		if skipData(rel) || skip(rel) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() && !sameDevice(top, info) {
			return fmt.Errorf("%s: another file system is mounted there", path)
		}
		switch info.Mode().Type() {
		case 0:
			p.bytes += info.Size()
		case fs.ModeDir, fs.ModeSymlink:
		default:
			return nil // device files, sockets: /dev comes from the kernel
		}
		p.items = append(p.items, copyItem{rel, info})
		return nil
	})
	return p, err
}

// copyAll copies the plan and compares the result with the source. The source
// is in use, so files that changed meanwhile are copied again.
func copyAll(ctx context.Context, r *reporter, p copyPlan, src, dst string, skip func(string) bool) error {
	var done int64
	for _, it := range p.items {
		if err := copyOne(src, dst, it); err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return err
		}
		if it.info.Mode().IsRegular() {
			done += it.info.Size()
			r.progress(done, p.bytes)
		}
	}
	for try := 0; ; try++ {
		now, err := planCopy(src, skip)
		if err != nil {
			return err
		}
		changed := 0
		for _, it := range now.items {
			same, err := sameContent(ctx, src, dst, it)
			if err != nil {
				return err
			}
			if !same {
				changed++
				if err := copyOne(src, dst, it); err != nil && !os.IsNotExist(err) {
					return err
				}
			}
		}
		if changed == 0 {
			r.detail("%d files, %d MB, compared", len(now.items), now.bytes>>20)
			return nil
		}
		if try == 4 {
			return fmt.Errorf("%d files keep changing or do not read back as written", changed)
		}
	}
}

func copyOne(src, dst string, it copyItem) error {
	from, to := filepath.Join(src, it.rel), filepath.Join(dst, it.rel)
	switch {
	case it.info.IsDir():
		if err := os.MkdirAll(to, 0o755); err != nil {
			return err
		}
	case it.info.Mode()&fs.ModeSymlink != 0:
		l, err := os.Readlink(from)
		if err != nil {
			return err
		}
		os.Remove(to)
		return os.Symlink(l, to)
	default:
		f, err := os.Open(from)
		if err != nil {
			return err
		}
		defer f.Close()
		if err := writeStream(to, func(w io.Writer) error { _, err := io.Copy(w, f); return err }); err != nil {
			return err
		}
	}
	return setAttr(to, it.info.Mode().Perm(), ownerOf(it.info), it.info.ModTime())
}

func writeStream(name string, fill func(io.Writer) error) error {
	f, err := os.OpenFile(name, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if err := fill(f); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func setAttr(name string, mode os.FileMode, o owner, t time.Time) error {
	if err := chown(name, o); err != nil {
		return err
	}
	if err := os.Chmod(name, mode); err != nil {
		return err
	}
	return os.Chtimes(name, t, t)
}

func sameContent(ctx context.Context, src, dst string, it copyItem) (bool, error) {
	from, to := filepath.Join(src, it.rel), filepath.Join(dst, it.rel)
	ti, err := os.Lstat(to)
	if err != nil {
		return false, nil
	}
	switch {
	case it.info.IsDir():
		return ti.IsDir(), nil
	case it.info.Mode()&fs.ModeSymlink != 0:
		a, _ := os.Readlink(from)
		b, _ := os.Readlink(to)
		return a == b, nil
	}
	a, _, err := hashFile(ctx, from, nil)
	if os.IsNotExist(err) {
		return true, nil // removed meanwhile
	} else if err != nil {
		return false, err
	}
	b, _, err := hashFile(ctx, to, nil)
	return err == nil && a == b, ctx.Err()
}

// ---- stock Java files --------------------------------------------------------

// javaFile maps a file of the stock system to its place under stock/, "" to
// leave it out. Only this box's own files are used; they are never shipped.
func javaFile(part, p string) string {
	under := func(dir string) bool { return p == dir || strings.HasPrefix(p, dir+"/") }
	if part == "rootFS" {
		switch {
		case under("lib/modules"), under("knet"), under("lost+found"), under("mnt"),
			strings.HasPrefix(p, "var/log/"), strings.HasSuffix(p, "_history"):
			return ""
		}
		return p
	}
	switch {
	case under("utcs/controller/storage"): // the real one is mounted there
		return ""
	case under("j8"), under("utcs"), under("serialized"), under("fw_loader"), p == "dota", p == "production_complete":
		return "mnt/fsuser-1/" + p
	}
	return ""
}

// FetchJava copies the stock Java application and the libraries it needs from
// the internal flash to the data area. Reading only.
func (in *Installer) FetchJava() error {
	dst := filepath.Join(in.Data, "stock")
	tmp := dst + ".new"
	steps := []step{{name: "Prepare", run: func(context.Context, *reporter) error {
		if in.Sys.BootedFrom() != "usb" {
			return fmt.Errorf("this needs a start from the USB stick")
		}
		if exists(dst) {
			return fmt.Errorf("%s exists already", dst)
		}
		if err := os.RemoveAll(tmp); err != nil {
			return err
		}
		return os.MkdirAll(tmp, 0o755)
	}}}
	for _, part := range []string{"rootFS", "userFS"} {
		steps = append(steps, step{name: "Fetch from " + part, run: func(ctx context.Context, r *reporter) error {
			d, err := in.Sys.Open(part, false)
			if err != nil {
				return err
			}
			defer d.Close()
			return fetch(ctx, r, d, part, tmp)
		}})
	}
	steps = append(steps, step{name: "Finish", run: func(context.Context, *reporter) error {
		for _, f := range []string{"mnt/fsuser-1/j8/bin/java", "mnt/fsuser-1/utcs/controller/controller.jar", "lib/libc.so.6", "bin/sh"} {
			if _, err := os.Lstat(filepath.Join(tmp, f)); err != nil {
				return fmt.Errorf("the stock system is not complete: %w", err)
			}
		}
		syncAll()
		return os.Rename(tmp, dst)
	}})
	return in.start("java", steps)
}

func fetch(ctx context.Context, r *reporter, d nand.Dev, part, dst string) error {
	fsys, err := yaffs.Open(d, r.progress)
	if err != nil {
		return err
	}
	files, bytes := 0, int64(0)
	links := map[string]string{} // hard links wait until their file is there
	es := fsys.Entries()
	sort.SliceStable(es, func(i, j int) bool { return es[i].Pos() < es[j].Pos() }) // directories first
	for _, e := range es {
		if err := ctx.Err(); err != nil {
			return err
		}
		rel := javaFile(part, e.Path)
		if rel == "" {
			continue
		}
		to := filepath.Join(dst, rel)
		if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
			return err
		}
		switch e.Type {
		case yaffs.Dir:
			err = os.MkdirAll(to, 0o755)
		case yaffs.Symlink:
			if err := os.Symlink(e.Link, to); err != nil {
				return err
			}
			continue
		case yaffs.File:
			err = writeStream(to, func(w io.Writer) error { return fsys.WriteTo(w, e) })
			files++
			bytes += e.Size
		case yaffs.Hardlink:
			if t := javaFile(part, e.Link); t != "" {
				links[to] = filepath.Join(dst, t)
			}
			continue
		default:
			continue // device files
		}
		if err != nil {
			return err
		}
		if err := setAttr(to, e.Mode, owner{e.UID, e.GID}, time.Unix(e.Time, 0)); err != nil {
			return err
		}
	}
	for to, from := range links {
		if err := os.Link(from, to); err != nil {
			return err
		}
	}
	r.detail("%d files, %d MB", files, bytes>>20)
	return nil
}
