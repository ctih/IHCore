package flashinst

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Stock Java can be kept in three places. Java itself can only run from the data area
// the system uses (the USB stick's or the internal flash's): a directory with links and
// access rights. The SD card and the stick's boot partition are FAT, which has neither;
// there it is one archive file.

const (
	stockDir    = "stock"     // on the data area
	stockNew    = "stock.new" // not complete yet
	stockOld    = "stock.old" // being removed
	javaArchive = "ihc-java/original-java.tar.gz"
	javaReserve = 5 << 20 // stays free
)

// javaNeeds: without these the copy is not complete.
var javaNeeds = []string{"mnt/fsuser-1/j8/bin/java", "mnt/fsuser-1/utcs/controller/controller.jar", "lib/libc.so.6", "bin/sh"}

// JavaPlace is a place for the stock Java files.
type JavaPlace struct {
	ID    string `json:"id"`   // "usb", "sd", "nand"
	Path  string `json:"path"` // on that medium, for the user
	Runs  bool   `json:"runs"` // Java can be started from here
	Saved bool   `json:"saved"`
	Free  int64  `json:"free"`
	// Old is a copy that can be used and removed; new ones do not go there.
	Old bool `json:"old,omitempty"`

	file string // archive
	dir  string // root of the medium
}

func (in *Installer) haveJava() bool {
	return exists(filepath.Join(in.Data, stockDir, javaNeeds[0]))
}

// javaPlaces lists the places there are now, the one Java runs from first.
func (in *Installer) javaPlaces() []JavaPlace {
	onStick := in.Sys.DataOnStick()
	own := JavaPlace{ID: "nand", Path: stockDir, Runs: true, Saved: in.haveJava(), dir: in.Data}
	if onStick {
		own.ID = "usb"
	}
	ps := []JavaPlace{own}
	add := func(id, dir string) {
		if dir == "" {
			return
		}
		p := JavaPlace{ID: id, Path: javaArchive, dir: dir, file: filepath.Join(dir, filepath.FromSlash(javaArchive))}
		p.Saved = exists(p.file)
		p.Old = id == own.ID
		if !p.Old || p.Saved {
			ps = append(ps, p)
		}
	}
	add("sd", in.Sys.SDCard())
	add("usb", in.Sys.Stick())
	for i := range ps {
		ps[i].Free = in.Sys.Free(ps[i].dir)
	}
	return ps
}

// javaInFlash: the internal flash still has the original system to fetch Java from.
func (in *Installer) javaInFlash() bool {
	if in.Sys.BootedFrom() != "usb" {
		return false
	}
	env, err := in.Sys.EnvGet()
	return err == nil && env["ihc_flash"] != "1"
}

// SaveJava puts the stock Java files in a place ("" = where Java can run). They come
// from a place that has them, else from the original system in the internal flash.
// With move all other copies are removed once the new one has been read back.
func (in *Installer) SaveJava(target string, move bool) error {
	places := in.javaPlaces()
	i := slices.IndexFunc(places, func(p JavaPlace) bool { return !p.Old && (p.ID == target || target == "" && p.Runs) })
	if i < 0 {
		return fmt.Errorf("original Java cannot be saved to %q now", target)
	}
	to := places[i]
	others := slices.DeleteFunc(slices.Clone(places), func(p JavaPlace) bool { return !p.Saved || p.ID == to.ID && p.Old == to.Old })
	if to.Saved && (!move || len(others) == 0) {
		return errors.New("original Java is saved there already")
	}
	if move && !to.Runs && places[0].Saved {
		if err := in.javaIdle(); err != nil {
			return err
		}
	}
	steps, err := in.javaSteps(to, places)
	if err != nil {
		return err
	}
	if move {
		if to.Saved { // not just written: is it still good?
			steps = append(steps, step{name: "Check the copy that stays", run: func(ctx context.Context, r *reporter) error {
				if to.Runs {
					return checkStock(filepath.Join(to.dir, stockDir))
				}
				_, err := in.checkArchive(ctx, r, to.file, "")
				return err
			}})
		}
		for _, p := range others {
			steps = append(steps, step{name: "Remove the other copy (" + placeName(p) + ")", critical: true, run: func(context.Context, *reporter) error {
				return in.removeJava(p)
			}})
		}
	}
	return in.start("java", steps)
}

func placeName(p JavaPlace) string {
	return map[string]string{"usb": "USB stick", "sd": "SD card", "nand": "internal flash"}[p.ID]
}

// javaSteps says how to get the files to a place that does not have them yet.
func (in *Installer) javaSteps(to JavaPlace, places []JavaPlace) ([]step, error) {
	if to.Saved {
		return nil, nil
	}
	own := places[0]
	var steps []step
	a := slices.IndexFunc(places, func(p JavaPlace) bool { return p.Saved && p.file != "" })
	switch {
	case to.Runs && a >= 0:
		return in.unpackSteps(places[a].file), nil
	case to.Runs || !own.Saved && a < 0:
		if !in.javaInFlash() {
			return nil, errors.New("there is no copy of original Java, and the internal flash does not have the original system")
		}
		steps = in.fetchSteps()
		if to.Runs {
			return steps, nil
		}
		steps = append(steps, in.packStep(to), step{name: "Tidy up", critical: true, run: func(context.Context, *reporter) error {
			return in.removeJava(own)
		}})
		return steps, nil
	case own.Saved:
		return []step{in.packStep(to)}, nil
	}
	from := places[a]
	return []step{{name: "Copy to the " + placeName(to), run: func(ctx context.Context, r *reporter) error {
		st, err := os.Stat(from.file)
		if err != nil {
			return err
		}
		if err := room(to, st.Size()); err != nil {
			return err
		}
		return in.writeArchive(ctx, r, to, "", func(w io.Writer) error {
			f, err := os.Open(from.file)
			if err != nil {
				return err
			}
			defer f.Close()
			_, err = io.Copy(w, &meter{f, ctx, 0, func(n int64) { r.progress(n, st.Size()) }})
			return err
		})
	}}}, nil
}

func room(p JavaPlace, need int64) error {
	if p.Free < need+javaReserve {
		return fmt.Errorf("%s has %d MB free, %d MB are needed", placeName(p), p.Free>>20, (need+javaReserve)>>20)
	}
	return nil
}

// fetchSteps copies the stock Java application and the libraries it needs from the
// internal flash to the data area. The flash is only read.
func (in *Installer) fetchSteps() []step {
	dst := filepath.Join(in.Data, stockDir)
	tmp := filepath.Join(in.Data, stockNew)
	steps := []step{{name: "Prepare", run: func(context.Context, *reporter) error {
		return in.emptyStock(tmp)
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
	return append(steps, step{name: "Finish", run: func(context.Context, *reporter) error { return finishStock(tmp, dst) }})
}

// emptyStock makes the empty directory for new files.
func (in *Installer) emptyStock(tmp string) error {
	if d := filepath.Join(in.Data, stockDir); exists(d) {
		return fmt.Errorf("%s exists already", d)
	}
	for _, d := range []string{tmp, filepath.Join(in.Data, stockOld)} { // left by an interrupted job
		if err := in.removeTree(d); err != nil {
			return err
		}
	}
	return os.MkdirAll(tmp, 0o755)
}

func finishStock(tmp, dst string) error {
	if err := checkStock(tmp); err != nil {
		return err
	}
	syncAll()
	if err := os.Rename(tmp, dst); err != nil {
		return err
	}
	syncDir(filepath.Dir(dst))
	return nil
}

func checkStock(dir string) error {
	for _, f := range javaNeeds {
		if _, err := os.Lstat(filepath.Join(dir, f)); err != nil {
			return fmt.Errorf("the stock system is not complete: %w", err)
		}
	}
	return nil
}

// ---- archive ----------------------------------------------------------------

func onlyStock(rel string) bool { return rel != stockDir && !strings.HasPrefix(rel, stockDir+"/") }

// packStep writes the directory on the data area to an archive.
func (in *Installer) packStep(to JavaPlace) step {
	return step{name: "Save on the " + placeName(to), run: func(ctx context.Context, r *reporter) error {
		if err := in.javaIdle(); err != nil {
			return err
		}
		plan, err := planCopy(in.Data, onlyStock)
		if err != nil {
			return err
		}
		if err := room(to, plan.bytes); err != nil {
			return err
		}
		return in.writeArchive(ctx, r, to, filepath.Join(in.Data, stockDir), func(w io.Writer) error {
			return pack(ctx, r, w, in.Data, plan)
		})
	}}
}

func pack(ctx context.Context, r *reporter, w io.Writer, root string, plan copyPlan) error {
	gz, err := gzip.NewWriterLevel(w, gzip.BestSpeed)
	if err != nil {
		return err
	}
	tw := tar.NewWriter(gz)
	var done int64
	one := func(it copyItem) error {
		from, link := filepath.Join(root, filepath.FromSlash(it.rel)), ""
		var err error
		if it.info.Mode()&fs.ModeSymlink != 0 {
			if link, err = os.Readlink(from); err != nil {
				return err
			}
		}
		h, err := tar.FileInfoHeader(it.info, link)
		if err != nil {
			return err
		}
		h.Name, h.Uname, h.Gname, h.ModTime = it.rel, "", "", it.info.ModTime().Truncate(time.Second)
		if it.info.IsDir() {
			h.Name += "/"
		}
		if err := tw.WriteHeader(h); err != nil || h.Typeflag != tar.TypeReg {
			return err
		}
		f, err := os.Open(from)
		if err != nil {
			return err
		}
		defer f.Close()
		n, err := io.Copy(tw, &meter{f, ctx, 0, func(n int64) { r.progress(done+n, plan.bytes) }})
		done += n
		return err
	}
	for _, it := range plan.items {
		if err := one(it); err != nil {
			return fmt.Errorf("%s: %w", it.rel, err)
		}
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return gz.Close()
}

// writeArchive writes the archive under another name, reads it back (and compares it
// with the files in dir) and only then gives it its name.
func (in *Installer) writeArchive(ctx context.Context, r *reporter, to JavaPlace, dir string, fill func(io.Writer) error) error {
	write := func(root string) error {
		name := filepath.Join(root, filepath.FromSlash(javaArchive))
		tmp := name + sfxNew
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			return err
		}
		err := func() error {
			f, err := os.Create(tmp)
			if err != nil {
				return err
			}
			defer f.Close()
			if err := fill(f); err != nil {
				return err
			}
			if err := f.Sync(); err != nil {
				return err
			}
			if err := f.Close(); err != nil {
				return err
			}
			in.Sys.DropCache()
			if _, err := in.checkArchive(ctx, r, tmp, dir); err != nil {
				return err
			}
			return os.Rename(tmp, name)
		}()
		if err != nil {
			os.Remove(tmp)
			return err
		}
		syncDir(filepath.Dir(name))
		return nil
	}
	if to.ID == "usb" { // its boot partition is normally read-only
		return in.Sys.StickWrite(write)
	}
	return write(to.dir)
}

// eachEntry reads an archive to its end, which also checks its checksum.
func eachEntry(ctx context.Context, r *reporter, name string, f func(rel string, h *tar.Header, rd io.Reader) error) error {
	fh, err := os.Open(name)
	if err != nil {
		return err
	}
	defer fh.Close()
	st, err := fh.Stat()
	if err != nil {
		return err
	}
	gz, err := gzip.NewReader(&meter{fh, ctx, 0, func(n int64) { r.progress(n, st.Size()) }})
	if err != nil {
		return fmt.Errorf("the copy of original Java is damaged: %w", err)
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			// what follows the last entry, up to the checksum
			if _, err := io.Copy(io.Discard, gz); err != nil {
				return fmt.Errorf("the copy of original Java is damaged: %w", err)
			}
			return nil
		}
		if err != nil {
			return fmt.Errorf("the copy of original Java is damaged: %w", err)
		}
		rel := path.Clean(h.Name)
		if rel == stockDir {
			continue
		}
		rel, ok := strings.CutPrefix(rel, stockDir+"/")
		if !ok || !filepath.IsLocal(rel) {
			return fmt.Errorf("%q does not belong in a copy of original Java", h.Name)
		}
		if err := f(rel, h, tr); err != nil {
			return fmt.Errorf("%s: %w", rel, err)
		}
	}
}

// checkArchive reads a whole archive, compares it with the files in dir (if given) and
// returns the size of its files.
func (in *Installer) checkArchive(ctx context.Context, r *reporter, name, dir string) (int64, error) {
	var size int64
	files, found := 0, map[string]bool{}
	differs := errors.New("does not read back as written")
	a, b := make([]byte, 64<<10), make([]byte, 64<<10)
	err := eachEntry(ctx, r, name, func(rel string, h *tar.Header, rd io.Reader) error {
		found[rel] = true
		size += h.Size
		if h.Typeflag == tar.TypeReg {
			files++
		}
		if dir == "" {
			return nil
		}
		at := filepath.Join(dir, filepath.FromSlash(rel))
		st, err := os.Lstat(at)
		if err != nil {
			return err
		}
		switch h.Typeflag {
		case tar.TypeSymlink:
			if l, _ := os.Readlink(at); l != h.Linkname {
				return differs
			}
			return nil
		case tar.TypeDir:
			if !st.IsDir() {
				return differs
			}
			return nil
		}
		if !st.Mode().IsRegular() || st.Size() != h.Size || st.Mode().Perm() != h.FileInfo().Mode().Perm() {
			return differs
		}
		f, err := os.Open(at)
		if err != nil {
			return err
		}
		defer f.Close()
		for {
			n, err := io.ReadFull(rd, a)
			if n > 0 {
				if _, err := io.ReadFull(f, b[:n]); err != nil || !bytes.Equal(a[:n], b[:n]) {
					return differs
				}
			}
			if err == io.EOF || err == io.ErrUnexpectedEOF {
				return nil
			}
			if err != nil {
				return err
			}
		}
	})
	if err != nil {
		return 0, err
	}
	for _, f := range javaNeeds {
		if !found[f] {
			return 0, fmt.Errorf("the copy of original Java is not complete: %s is missing", f)
		}
	}
	r.detail("%d files, %d MB, compared", files, size>>20)
	return size, nil
}

// unpackSteps puts the files of an archive where Java can run.
func (in *Installer) unpackSteps(name string) []step {
	dst := filepath.Join(in.Data, stockDir)
	tmp := filepath.Join(in.Data, stockNew)
	return []step{
		{name: "Check the saved copy", run: func(ctx context.Context, r *reporter) error {
			if err := in.emptyStock(tmp); err != nil {
				return err
			}
			size, err := in.checkArchive(ctx, r, name, "")
			if err != nil {
				return err
			}
			own := in.javaPlaces()[0]
			return room(own, size)
		}},
		{name: "Unpack original Java", run: func(ctx context.Context, r *reporter) error {
			root, err := os.OpenRoot(tmp) // nothing in the archive can get out of it
			if err != nil {
				return err
			}
			defer root.Close()
			err = eachEntry(ctx, r, name, func(rel string, h *tar.Header, rd io.Reader) error { return unpackOne(root, rel, h, rd) })
			if err != nil {
				_ = in.removeTree(tmp)
			}
			return err
		}},
		{name: "Read it back and compare", run: func(ctx context.Context, r *reporter) error {
			in.Sys.DropCache()
			if _, err := in.checkArchive(ctx, r, name, tmp); err != nil {
				_ = in.removeTree(tmp)
				return err
			}
			return finishStock(tmp, dst)
		}},
	}
}

func unpackOne(root *os.Root, rel string, h *tar.Header, rd io.Reader) error {
	if d := path.Dir(rel); d != "." {
		if err := root.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	switch h.Typeflag {
	case tar.TypeSymlink:
		return root.Symlink(h.Linkname, rel)
	case tar.TypeDir:
		if err := root.MkdirAll(rel, 0o755); err != nil {
			return err
		}
	case tar.TypeReg:
		f, err := root.OpenFile(rel, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
		if err != nil {
			return err
		}
		if _, err := io.Copy(f, rd); err != nil {
			f.Close()
			return err
		}
		if err := f.Close(); err != nil {
			return err
		}
	default:
		return errors.New("unexpected kind of file")
	}
	if os.Geteuid() == 0 {
		if err := root.Lchown(rel, h.Uid, h.Gid); err != nil {
			return err
		}
	}
	if err := root.Chmod(rel, h.FileInfo().Mode().Perm()); err != nil {
		return err
	}
	return root.Chtimes(rel, h.ModTime, h.ModTime)
}

// ---- remove -----------------------------------------------------------------

// javaIdle: Java must not run or be about to, and its directory must not have anything
// mounted. While Java runs, the project and settings are mounted in there.
func (in *Installer) javaIdle() error {
	if exists(filepath.Join(in.Data, filepath.FromSlash(flagRel))) {
		return errors.New("original Java is in use now")
	}
	if in.Sys.MountedIn(filepath.Join(in.Data, stockDir)) {
		return errors.New("original Java was in use; restart the controller first")
	}
	return nil
}

func (in *Installer) removeJava(p JavaPlace) error {
	if !p.Runs {
		remove := func(root string) error {
			name := filepath.Join(root, filepath.FromSlash(javaArchive))
			if err := os.Remove(name); err != nil && !os.IsNotExist(err) {
				return err
			}
			os.Remove(filepath.Dir(name)) // only when it is empty
			return nil
		}
		if p.ID == "usb" {
			return in.Sys.StickWrite(remove)
		}
		return remove(p.dir)
	}
	if err := in.javaIdle(); err != nil {
		return err
	}
	old := filepath.Join(in.Data, stockOld)
	if err := in.removeTree(old); err != nil {
		return err
	}
	if err := os.Rename(filepath.Join(in.Data, stockDir), old); err != nil {
		return err
	}
	return in.removeTree(old)
}

// removeTree deletes a directory of stock files, never anything mounted in it.
func (in *Installer) removeTree(dir string) error {
	if in.Sys.MountedIn(dir) {
		return fmt.Errorf("something is mounted in %s", dir)
	}
	return os.RemoveAll(dir)
}

// meter counts what is read and stops when the job is cancelled.
type meter struct {
	io.Reader
	ctx context.Context
	n   int64
	cb  func(int64)
}

func (m *meter) Read(b []byte) (int, error) {
	if err := m.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := m.Reader.Read(b)
	m.n += int64(n)
	m.cb(m.n)
	return n, err
}
