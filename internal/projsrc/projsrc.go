// Package projsrc finds IHC projects to load: the one of the stock system in the
// controller's internal flash, and .vis files on the SD card and on USB sticks.
// Everything is only read.
package projsrc

import (
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"ihc-fw/internal/nand"
	"ihc-fw/internal/yaffs"
)

// Kinds of places.
const (
	Flash = "flash" // the stock system in the internal flash
	SD    = "sd"    // SD card
	Stick = "stick" // the USB stick this system started from
	USB   = "usb"   // another USB stick
)

const (
	maxSize  = 16 << 20 // of one project
	maxFiles = 100      // listed per place
	maxDepth = 4        // folders below the root

	storage   = "utcs/controller/storage/" // in the stock system's userFS
	projectGz = "ihcproject.gz"
	confFile  = "ihc.conf"
)

// Source is one project that can be loaded.
type Source struct {
	ID    string    `json:"id"`
	Place string    `json:"place"` // flash, sd, stick, usb
	Name  string    `json:"name"`  // path of the file, "" for flash
	Size  int64     `json:"size,omitempty"`
	Time  time.Time `json:"time,omitzero"`
}

// Volume is a file system that may hold projects. Open makes its files readable
// in dir until done is called.
type Volume struct {
	Kind string
	Name string // distinguishes the volumes, e.g. "sda1"
	Open func() (dir string, done func(), err error)
}

// Finder looks for projects. OpenFlash may be nil: the stock system is not there.
type Finder struct {
	OpenFlash func() (nand.Dev, error)
	Volumes   func() []Volume
}

const flashID = "flash"

// List returns what can be loaded, the internal flash first. The flash is not
// read here (that takes a while).
func (f *Finder) List() []Source {
	out := []Source{}
	if f.OpenFlash != nil {
		out = append(out, Source{ID: flashID, Place: Flash})
	}
	for _, v := range f.volumes() {
		out = append(out, scan(v)...)
	}
	return out
}

func (f *Finder) volumes() []Volume {
	if f.Volumes == nil {
		return nil
	}
	return f.Volumes()
}

func scan(v Volume) []Source {
	dir, done, err := v.Open()
	if err != nil {
		return nil // empty, or a file system we don't know
	}
	defer done()
	var out []Source
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if d != nil && d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		rel, _ := filepath.Rel(dir, p)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if rel != "." && (strings.HasPrefix(d.Name(), ".") || strings.Count(rel, "/") >= maxDepth ||
				strings.EqualFold(d.Name(), "Drivers") || strings.EqualFold(d.Name(), "System Volume Information")) {
				return filepath.SkipDir
			}
			return nil
		}
		// "._x.vis" is what a Mac leaves beside x.vis
		if !d.Type().IsRegular() || !strings.EqualFold(path.Ext(rel), ".vis") || strings.HasPrefix(d.Name(), "._") {
			return nil
		}
		s := Source{ID: v.Name + ":" + rel, Place: v.Kind, Name: rel}
		if i, err := d.Info(); err == nil {
			s.Size, s.Time = i.Size(), i.ModTime()
		}
		out = append(out, s)
		if len(out) >= maxFiles {
			return filepath.SkipAll
		}
		return nil
	})
	sort.SliceStable(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out
}

// Read returns the project file of a Source from List, as plain XML. Only files
// List finds can be read.
func (f *Finder) Read(id string, p nand.Progress) ([]byte, error) {
	if id == flashID {
		if f.OpenFlash == nil {
			return nil, ErrNoStock
		}
		var buf bytes.Buffer
		err := f.stock(p, func(fsys *yaffs.FS, e yaffs.Entry, name string) error {
			if name != projectGz {
				return nil
			}
			return fsys.WriteTo(&buf, e)
		})
		if err != nil {
			return nil, err
		}
		if buf.Len() == 0 {
			return nil, ErrNoProject
		}
		return Plain(buf.Bytes())
	}
	vol, name, _ := strings.Cut(id, ":")
	for _, v := range f.volumes() {
		if v.Name != vol {
			continue
		}
		for _, s := range scan(v) {
			if s.Name == name {
				dir, done, err := v.Open()
				if err != nil {
					return nil, err
				}
				defer done()
				b, err := readFile(filepath.Join(dir, filepath.FromSlash(name)))
				if err != nil {
					return nil, err
				}
				return Plain(b)
			}
		}
	}
	return nil, errors.New("the file is no longer there")
}

// ErrNoStock: the stock system has been replaced. ErrNoProject: it has no project.
var (
	ErrNoStock   = errors.New("the internal memory no longer holds the original system")
	ErrNoProject = errors.New("the internal memory holds no project")
)

func readFile(name string) ([]byte, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return limited(f)
}

func limited(r io.Reader) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, maxSize+1))
	if err == nil && len(b) > maxSize {
		err = errors.New("the file is too large for a project")
	}
	return b, err
}

// Plain unpacks a project if it is compressed.
func Plain(b []byte) ([]byte, error) {
	if len(b) < 2 || b[0] != 0x1f || b[1] != 0x8b {
		return b, nil
	}
	z, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	return limited(z)
}

// stock calls fn for every regular file in the stock system's storage directory.
func (f *Finder) stock(p nand.Progress, fn func(fsys *yaffs.FS, e yaffs.Entry, name string) error) error {
	d, err := f.OpenFlash()
	if err != nil {
		return err
	}
	defer d.Close()
	fsys, err := yaffs.Open(d, p)
	if err != nil {
		return err
	}
	for _, e := range fsys.Entries() {
		if name, ok := strings.CutPrefix(e.Path, storage); ok && e.Type == yaffs.File && e.Size <= maxSize {
			if err := fn(fsys, e, name); err != nil {
				return err
			}
		}
	}
	return nil
}

// leaveOut: files of the stock system's storage directory that are of no use on
// another kernel or belong to its own start.
func leaveOut(name string) bool {
	switch {
	case strings.Contains(name, ".bak"), strings.HasSuffix(name, ".log"), strings.HasSuffix(name, ".tmp"),
		strings.HasPrefix(name, "drivers"), strings.HasPrefix(name, "project-backup/"),
		name == "autostart.enabled", name == "run-stock-java", name == ".bootcount",
		name == "rebootCounter.properties", name == "holidays.ics":
		return true
	}
	return false
}

// ImportStock copies the stock system's project and settings (users, time, and the
// settings of an earlier IHCore on the stock system) to dst. Files that are
// already there stay as they are. The project comes last: when it is there, the
// import is complete. check is asked before the project is stored. conf changes the
// settings of an earlier IHCore before they are stored; nil leaves them out.
func (f *Finder) ImportStock(dst string, p nand.Progress, check func(xml []byte) error, conf func([]byte) []byte) error {
	if f.OpenFlash == nil {
		return ErrNoStock
	}
	var gz []byte
	total := int64(0)
	err := f.stock(p, func(fsys *yaffs.FS, e yaffs.Entry, name string) error {
		if leaveOut(name) || !filepath.IsLocal(filepath.FromSlash(name)) {
			return nil
		}
		if total += e.Size; total > 2*maxSize {
			return errors.New("the original system's settings are unexpectedly large")
		}
		var buf bytes.Buffer
		if err := fsys.WriteTo(&buf, e); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if name == projectGz {
			gz = buf.Bytes()
			return nil
		}
		b := buf.Bytes()
		if name == confFile {
			if b = conf(b); b == nil {
				return nil
			}
		}
		return putNew(filepath.Join(dst, filepath.FromSlash(name)), b, e.Mode)
	})
	if err != nil {
		return err
	}
	if len(gz) == 0 {
		return ErrNoProject
	}
	xml, err := Plain(gz)
	if err == nil {
		err = check(xml)
	}
	if err != nil {
		return fmt.Errorf("the project in the internal memory: %w", err)
	}
	return putNew(filepath.Join(dst, projectGz), gz, 0o644)
}

// putNew writes a file that is not there yet. A power cut leaves it whole or not
// there at all.
func putNew(name string, b []byte, mode os.FileMode) error {
	if _, err := os.Lstat(name); err == nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		return err
	}
	tmp := name + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode&0o777|0o600)
	if err != nil {
		return err
	}
	if _, err = f.Write(b); err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, name)
}
