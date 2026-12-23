package kmod

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// A Drivers folder (made by system/board/ihc/drivers.py) is on the USB stick, on the
// SD card, or, with only the drivers somebody chose, in the internal memory. The
// drivers in it fit one kernel build, named in stampFile.
const (
	stampFile = "ihc-build-id"
	keptFile  = "kept.json" // internal memory only: the drivers that were chosen
)

// FlashFolder is the Drivers folder in the internal memory, relative to the data area.
const FlashFolder = "ihc/Drivers"

// Need is what a set of drivers takes: their files with everything they depend on.
type Need struct {
	Files []string // relative to the Drivers folder, with slashes
	Bytes int64
}

// FolderNeed lists the files the named drivers need: the drivers they use, their
// firmware and the index files.
func FolderNeed(dir string, names []string) (Need, error) {
	var n Need
	dep, err := os.ReadFile(filepath.Join(dir, "modules.dep"))
	if err != nil {
		return n, err
	}
	deps := map[string][]string{} // module → its file and those it depends on
	for _, l := range strings.Split(string(dep), "\n") {
		if f, rest, ok := strings.Cut(l, ":"); ok {
			deps[moduleName(filepath.Base(f))] = append([]string{f}, strings.Fields(rest)...)
		}
	}
	seen := map[string]bool{}
	add := func(rel string) error {
		if seen[rel] {
			return nil
		}
		fi, err := os.Stat(filepath.Join(dir, filepath.FromSlash(rel)))
		if err != nil {
			return err
		}
		seen[rel] = true
		n.Files = append(n.Files, rel)
		n.Bytes += fi.Size()
		return nil
	}
	for _, name := range names {
		files := deps[strings.ReplaceAll(name, "-", "_")]
		if files == nil {
			return n, fmt.Errorf("%s is not in the Drivers folder", name)
		}
		for _, f := range files {
			if !filepath.IsLocal(f) {
				return n, fmt.Errorf("modules.dep: bad path %q", f)
			}
			if err := add(f); err != nil {
				return n, err
			}
			mi, err := parseModInfoFile(filepath.Join(dir, f))
			if err != nil {
				return n, fmt.Errorf("%s: %w", f, err)
			}
			for _, fw := range mi.Firmware {
				// Some files are for other models or not included: take what is there.
				if filepath.IsLocal(fw) {
					_ = add("firmware/" + fw)
				}
			}
		}
	}
	idx, _ := filepath.Glob(filepath.Join(dir, "modules.*"))
	for _, f := range idx {
		if err := add(filepath.Base(f)); err != nil {
			return n, err
		}
	}
	if err := add(stampFile); err != nil {
		return n, err
	}
	slices.Sort(n.Files)
	return n, nil
}

// Kept returns the drivers chosen for the Drivers folder in the internal memory.
func Kept(dst string) []string {
	var names []string
	if b, err := os.ReadFile(filepath.Join(dst, keptFile)); err == nil {
		_ = json.Unmarshal(b, &names)
	}
	return names
}

// BuildOf names the kernel build a Drivers folder is for, "" if dir is none.
func BuildOf(dir string) string { return stamp(dir) }

func stamp(dir string) string {
	b, _ := os.ReadFile(filepath.Join(dir, stampFile))
	return strings.TrimSpace(string(b))
}

// SetKept makes dst hold exactly the named drivers with what they need, copied from
// src. No names: dst is removed. dst may be the running kernel's folder, so files
// are replaced one by one and what is still needed stays in place.
func SetKept(src, dst string, names []string) error {
	names = slices.Compact(slices.Sorted(slices.Values(names)))
	if len(names) == 0 {
		return os.RemoveAll(dst)
	}
	same := stamp(dst) != "" && stamp(dst) == stamp(src)
	need, err := FolderNeed(src, names)
	if err != nil {
		return err
	}
	if !same {
		// Drivers of another kernel: without the stamp nobody uses them any more.
		if err := os.Remove(filepath.Join(dst, stampFile)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	for _, rel := range need.Files {
		if rel == stampFile {
			continue
		}
		from, to := filepath.Join(src, rel), filepath.Join(dst, rel)
		if a, err := os.Stat(to); err == nil && same {
			if b, err := os.Stat(from); err == nil && a.Size() == b.Size() {
				continue
			}
		}
		if err := copySync(from, to); err != nil {
			return err
		}
	}
	b, _ := json.Marshal(names)
	if err := writeSync(filepath.Join(dst, keptFile), strings.NewReader(string(b)+"\n")); err != nil {
		return err
	}
	// Last: only now the folder is complete.
	if !same {
		if err := copySync(filepath.Join(src, stampFile), filepath.Join(dst, stampFile)); err != nil {
			return err
		}
	}
	return prune(dst, need.Files)
}

// prune removes the files that are not in keep, and empty directories.
func prune(dst string, keep []string) error {
	var dirs []string
	err := filepath.WalkDir(dst, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dst, p)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			dirs = append(dirs, p)
			return nil
		}
		if rel != keptFile && !slices.Contains(keep, rel) {
			return os.Remove(p)
		}
		return nil
	})
	for _, d := range slices.Backward(dirs) {
		_ = os.Remove(d) // only if it is empty
	}
	return err
}

// CopyFile copies one file so that it is either complete or not there.
func CopyFile(from, to string) error { return copySync(from, to) }

func copySync(from, to string) error {
	f, err := os.Open(from)
	if err != nil {
		return err
	}
	defer f.Close()
	return writeSync(to, f)
}

// writeSync writes a file in one piece: a new one replaces the old one at the end.
func writeSync(to string, r io.Reader) error {
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	f, err := os.Create(to + ".new")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name()) // no-op after the rename
	defer f.Close()
	if _, err := io.Copy(f, r); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), to)
}
