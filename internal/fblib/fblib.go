// Package fblib keeps the function blocks (.ifb files) that the user imported. IHCore's own
// are part of the web page, see internal/web/editor/blocks.js.
package fblib

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"ihc-fw/internal/project"
)

// Limits of the imported blocks. The original library has 72 blocks of up to 200 KB.
const (
	maxFile  = 2 << 20
	maxFiles = 500
	maxName  = 120
)

// Block is one function block in the library.
type Block struct {
	ID      string `json:"id"`
	Folder  string `json:"folder"` // "a/b"
	Name    string `json:"name"`
	Version string `json:"version,omitempty"`
	Note    string `json:"note,omitempty"`
}

// Library is the blocks in Dir.
type Library struct {
	Dir string

	mu   sync.Mutex
	seen map[string]Block // by file name: what is in the files of Dir
}

// List returns all blocks, sorted by folder and name.
func (l *Library) List() []Block {
	out := []Block{}
	l.mu.Lock()
	defer l.mu.Unlock()
	seen := map[string]Block{}
	for _, name := range l.files() {
		blk, ok := l.seen[name]
		if !ok {
			b, err := l.read(name)
			if err != nil {
				continue
			}
			blk = describe(b)
			full, _ := url.PathUnescape(strings.TrimSuffix(name, ".gz"))
			blk.ID = name
			if blk.Folder = path.Dir(full); blk.Folder == "." {
				blk.Folder = ""
			}
			if blk.Name == "" {
				blk.Name = strings.TrimSuffix(path.Base(full), path.Ext(full))
			}
		}
		seen[name] = blk
		out = append(out, blk)
	}
	l.seen = seen
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Folder != b.Folder {
			return a.Folder < b.Folder
		}
		return a.Name < b.Name
	})
	return out
}

func (l *Library) files() []string {
	var out []string
	entries, _ := os.ReadDir(l.Dir)
	for _, e := range entries {
		if e.Type().IsRegular() && strings.HasSuffix(e.Name(), ".gz") {
			out = append(out, e.Name())
		}
	}
	return out
}

func (l *Library) read(name string) ([]byte, error) {
	b, err := os.ReadFile(filepath.Join(l.Dir, name))
	if err != nil {
		return nil, err
	}
	zr, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	return io.ReadAll(io.LimitReader(zr, maxFile))
}

func describe(b []byte) Block {
	h, err := project.ReadBlock(string(b))
	if err != nil {
		return Block{}
	}
	return Block{Name: h.Name, Version: h.Version, Note: h.Note}
}

// Get returns the file of one block.
func (l *Library) Get(id string) ([]byte, error) {
	if !valid(id) {
		return nil, fs.ErrNotExist
	}
	return l.read(id)
}

// valid reports whether an id can be the name of a file in Dir.
func valid(id string) bool {
	return id == filepath.Base(id) && !strings.ContainsAny(id, `/\`) && strings.HasSuffix(id, ".gz")
}

// Add stores a block under a path such as "Lighting/On and off.ifb". One with the same
// path is replaced.
func (l *Library) Add(name string, b []byte) error {
	var parts []string
	for _, p := range strings.Split(strings.ReplaceAll(name, `\`, "/"), "/") {
		if p = strings.TrimSpace(p); p != "" && p != "." && p != ".." {
			parts = append(parts, p)
		}
	}
	name = strings.Join(parts, "/")
	switch {
	case name == "" || len([]rune(name)) > maxName:
		return errors.New("the name is missing or too long")
	case len(b) > maxFile:
		return errors.New("the file is too large")
	}
	if _, err := project.ReadBlock(string(b)); err != nil {
		return err
	}
	file := url.PathEscape(name) + ".gz"
	if len(file) > 240 {
		return errors.New("the name is too long")
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, err := os.Stat(filepath.Join(l.Dir, file)); err != nil && len(l.files()) >= maxFiles {
		return errors.New("there are too many function blocks")
	}
	if err := os.MkdirAll(l.Dir, 0o755); err != nil {
		return err
	}
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	_, _ = zw.Write(b)
	_ = zw.Close()
	tmp := filepath.Join(l.Dir, "new.tmp")
	if err := os.WriteFile(tmp, buf.Bytes(), 0o644); err != nil {
		return err
	}
	delete(l.seen, file)
	return os.Rename(tmp, filepath.Join(l.Dir, file))
}

// Remove deletes an imported block. Projects that use it keep their copy.
func (l *Library) Remove(id string) error {
	if !valid(id) {
		return fs.ErrNotExist
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.seen, id)
	return os.Remove(filepath.Join(l.Dir, id))
}
