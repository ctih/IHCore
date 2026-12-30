package app

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"ihc-fw/internal/project"
	"ihc-fw/internal/projsrc"
	"ihc-fw/internal/web"
)

// The IHC project on the web page: the editor there gets the file as it is and sends back
// a complete new one. Nothing in the running logic changes before the next restart.

// projectFile is the gzip'd utcs_project XML the daemon loads at boot.
func (a *App) projectFile() string { return filepath.Join(a.storage, "ihcproject.gz") }

// projectDir holds the versions before this one.
func (a *App) projectDir() string { return filepath.Join(a.storage, "projects") }

const (
	keepVersions = 10
	maxProject   = 16 << 20
)

// projectRev identifies the content of the project file, "" if there is none. Call it
// with a.projMu held.
func (a *App) projectRev() string {
	b, err := os.ReadFile(a.projectFile())
	if err != nil {
		return ""
	}
	return revOf(b)
}

func revOf(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:8])
}

// projectChanged reports whether the project file is another than at the start.
func (a *App) projectChanged() bool {
	a.projMu.Lock()
	defer a.projMu.Unlock()
	return a.nowRev != a.startRev
}

// projectGz returns the project file as it is stored, and its revision.
func (a *App) projectGz() ([]byte, string, error) {
	a.projMu.Lock()
	defer a.projMu.Unlock()
	b, err := os.ReadFile(a.projectFile())
	if err != nil {
		return nil, "", err
	}
	return b, revOf(b), nil
}

// projectRaw returns the decompressed utcs_project XML.
func (a *App) projectRaw() (string, error) {
	b, _, err := a.projectGz()
	if err != nil {
		return "", err
	}
	return gunzip(b)
}

func gunzip(b []byte) (string, error) {
	zr, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return "", fmt.Errorf("gunzip: %w", err)
	}
	defer zr.Close()
	var s strings.Builder
	n, err := io.Copy(&s, io.LimitReader(zr, maxProject+1))
	if err == nil && n > maxProject {
		err = errors.New("the project is too large")
	}
	return s.String(), err
}

// projectSave stores a whole project that comes from outside. It must parse and have
// resources, so a broken file cannot replace a working project.
func (a *App) projectSave(doc string) error {
	plain, err := projsrc.Plain([]byte(doc)) // an uploaded ihcproject.gz is fine too
	if err != nil {
		return err
	}
	doc = string(plain)
	if _, err := parseProject(doc); err != nil {
		return err
	}
	a.projMu.Lock()
	defer a.projMu.Unlock()
	return a.projectWrite(doc)
}

// projectEdit stores the project from the editor. base is the revision it was made from:
// if the file is another one by now, nothing is written.
func (a *App) projectEdit(base string, body []byte) (web.ProjectEdit, error) {
	a.projMu.Lock()
	defer a.projMu.Unlock()
	if a.projectRev() != base {
		return web.ProjectEdit{Conflict: true}, nil
	}
	plain, err := projsrc.Plain(body)
	if err != nil {
		return web.ProjectEdit{}, err
	}
	doc := string(plain)
	bad, known := project.CheckChange(doc, func() []project.Problem {
		if a.projKnown.rev != base { // seconds on the controller, so only once
			b, _ := os.ReadFile(a.projectFile())
			old, _ := gunzip(b)
			a.projKnown.rev, a.projKnown.list = base, project.Check(old)
		}
		return a.projKnown.list
	})
	if len(bad) > 0 {
		return web.ProjectEdit{Problems: bad}, nil
	}
	// The check is stricter than the reader of the logic, which takes the controller three
	// times as long. What is left is whether there is anything to control.
	if !strings.Contains(doc, "<dataline_") && !strings.Contains(doc, "<airlink_") && !strings.Contains(doc, "<resource_") {
		return web.ProjectEdit{}, errNothing
	}
	if bytes.HasPrefix(body, []byte("\x1f\x8b")) { // the browser has compressed it already
		err = a.projectReplace(body)
	} else {
		err = a.projectWrite(doc)
	}
	if err != nil {
		return web.ProjectEdit{}, err
	}
	a.projKnown.rev, a.projKnown.list = a.nowRev, known
	return web.ProjectEdit{OK: true, Rev: a.nowRev, Known: known}, nil
}

// projectWrite keeps the current project as a version and stores the new one. Call it with
// a.projMu held.
func (a *App) projectWrite(doc string) error {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write([]byte(doc)); err != nil {
		return err
	}
	if err := zw.Close(); err != nil {
		return err
	}
	return a.projectReplace(buf.Bytes())
}

func (a *App) projectReplace(gz []byte) error {
	cur := a.projectFile()
	old, err := os.ReadFile(cur)
	if err == nil && bytes.Equal(old, gz) {
		return nil
	}
	if err == nil {
		if err := a.keepVersion(old); err != nil {
			return fmt.Errorf("the current project could not be kept: %w", err)
		}
	}
	if err := writeSync(cur, gz); err != nil {
		return err
	}
	a.nowRev = revOf(gz)
	return nil
}

// ---- earlier versions -----------------------------------------------------

type projVersion struct {
	ID   string    `json:"id"`
	Time time.Time `json:"time"` // when it was stored
	Size int64     `json:"size"`
	Rev  string    `json:"-"`
}

// keepVersion stores what is about to be replaced under the time it was written.
func (a *App) keepVersion(gz []byte) error {
	dir := a.projectDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	at := time.Now()
	if fi, err := os.Stat(a.projectFile()); err == nil {
		at = fi.ModTime()
	}
	list := a.versions()
	for _, v := range list { // going back and forth must not push the others out
		if b, err := os.ReadFile(a.versionFile(v.ID)); err == nil && bytes.Equal(b, gz) {
			_ = os.Remove(a.versionFile(v.ID))
		}
	}
	id := at.Unix()
	for ; ; id++ {
		if _, err := os.Stat(a.versionFile(strconv.FormatInt(id, 10))); err != nil {
			break
		}
	}
	if err := writeSync(a.versionFile(strconv.FormatInt(id, 10)), gz); err != nil {
		return err
	}
	for i, v := range a.versions() {
		if i >= keepVersions {
			_ = os.Remove(a.versionFile(v.ID))
		}
	}
	return nil
}

func (a *App) versionFile(id string) string { return filepath.Join(a.projectDir(), id+".gz") }

// versions lists the stored versions, the newest first.
func (a *App) versions() []projVersion {
	out := []projVersion{}
	entries, _ := os.ReadDir(a.projectDir())
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".gz")
		sec, err := strconv.ParseInt(id, 10, 64)
		fi, ferr := e.Info()
		if !ok || err != nil || ferr != nil || !fi.Mode().IsRegular() {
			continue
		}
		out = append(out, projVersion{ID: id, Time: time.Unix(sec, 0), Size: fi.Size()})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Time.After(out[j].Time) })
	return out
}

// EarlierProjects lists the files of the earlier versions, the newest first. The last one
// is the copy that IHCore made before it kept versions.
func EarlierProjects(storage string) []string {
	a := App{storage: storage}
	var out []string
	for _, v := range a.versions() {
		out = append(out, a.versionFile(v.ID))
	}
	return append(out, a.projectFile()+".bak")
}

func (a *App) projectVersions() any {
	a.projMu.Lock()
	defer a.projMu.Unlock()
	return a.versions()
}

// projectVersion returns one of them as it is stored.
func (a *App) projectVersion(id string) ([]byte, error) {
	if _, err := strconv.ParseInt(id, 10, 64); err != nil {
		return nil, os.ErrNotExist
	}
	return os.ReadFile(a.versionFile(id))
}

// projectRestore makes an earlier version the project again.
func (a *App) projectRestore(id string) error {
	a.projMu.Lock()
	defer a.projMu.Unlock()
	b, err := a.projectVersion(id)
	if err != nil {
		return err
	}
	// it was checked when it came; the checksum in the file tells whether it is still whole
	if _, err := gunzip(b); err != nil {
		return err
	}
	return a.projectReplace(b)
}
