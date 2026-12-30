package web

import (
	"bytes"
	"compress/gzip"
	"embed"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"

	"ihc-fw/internal/project"
)

// The project editor's scripts and styles. The page loads them when the project is opened.
//
//go:embed editor/*.js editor/*.css
var editorFiles embed.FS

// ProjectEdit is the answer to a project from the editor.
type ProjectEdit struct {
	OK       bool              `json:"ok"`
	Rev      string            `json:"rev,omitempty"`      // of the project now
	Conflict bool              `json:"conflict,omitempty"` // it was changed elsewhere meanwhile
	Problems []project.Problem `json:"problems,omitempty"` // why it was refused
	Known    []project.Problem `json:"known,omitempty"`    // was wrong before already
}

const maxProjectBody = 16 << 20

func (s *Server) handleAsset(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("file")
	b, err := editorFiles.ReadFile("editor/" + name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	typ := "text/javascript; charset=utf-8"
	if path.Ext(name) == ".css" {
		typ = "text/css; charset=utf-8"
	}
	w.Header().Set("Content-Type", typ)
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("ETag", `"`+s.opt.Version+"-"+s.start.UTC().Format(time.RFC3339)+`"`)
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(b))
}

// handleProjectDownload serves the project as a .vis file: the plain utcs_project XML in
// its original ISO-8859-1 encoding. It is stored compressed, so a browser gets it that way.
func (s *Server) handleProjectDownload(w http.ResponseWriter, r *http.Request) {
	if s.opt.ProjectFileFn == nil {
		http.Error(w, "unavailable", http.StatusNotImplemented)
		return
	}
	gz, rev, err := s.opt.ProjectFileFn()
	if errors.Is(err, fs.ErrNotExist) {
		http.Error(w, "there is no project", http.StatusNotFound)
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("X-Project-Rev", rev)
	if r.Header.Get("If-None-Match") == `"`+rev+`"` { // the page has it already
		w.WriteHeader(http.StatusNotModified)
		return
	}
	serveVis(w, r, gz)
}

func serveVis(w http.ResponseWriter, r *http.Request, gz []byte) {
	h := w.Header()
	h.Set("Content-Type", "application/xml; charset=iso-8859-1")
	h.Set("Content-Disposition", `attachment; filename="ihcproject.vis"`)
	h.Set("Cache-Control", "no-store")
	h.Set("Vary", "Accept-Encoding")
	if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		h.Set("Content-Encoding", "gzip")
		_, _ = w.Write(gz)
		return
	}
	zr, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	_, _ = io.Copy(w, zr)
}

func readProject(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxProjectBody))
	if err != nil {
		http.Error(w, "read: "+err.Error(), http.StatusBadRequest)
		return nil, false
	}
	return body, true
}

// handleProjectEdit takes a changed project from the editor. X-Project-Rev is the
// revision that it was made from.
func (s *Server) handleProjectEdit(w http.ResponseWriter, r *http.Request) {
	if s.opt.ProjectEditFn == nil {
		http.Error(w, "project read-only", http.StatusNotImplemented)
		return
	}
	body, ok := readProject(w, r)
	if !ok {
		return
	}
	res, err := s.opt.ProjectEditFn(r.Header.Get("X-Project-Rev"), body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, res)
}

func (s *Server) handleProjectVersion(w http.ResponseWriter, r *http.Request) {
	if s.opt.ProjectVersionFn == nil {
		http.Error(w, "unavailable", http.StatusNotImplemented)
		return
	}
	gz, err := s.opt.ProjectVersionFn(r.URL.Query().Get("id"))
	if err != nil {
		http.Error(w, "there is no such version", http.StatusNotFound)
		return
	}
	serveVis(w, r, gz)
}

func (s *Server) handleProjectRestore(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID string `json:"id"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	if s.opt.ProjectRestoreFn == nil {
		http.Error(w, "unavailable", http.StatusNotImplemented)
		return
	}
	answer(w, s.opt.ProjectRestoreFn(body.ID))
}

func answer(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		http.Error(w, "it is not there any more", http.StatusNotFound)
	case err != nil:
		http.Error(w, err.Error(), http.StatusBadRequest)
	default:
		writeJSON(w, map[string]bool{"ok": true})
	}
}

// ---- the library of function blocks ----------------------------------------

func (s *Server) handleBlock(w http.ResponseWriter, r *http.Request) {
	if s.opt.BlockFn == nil {
		http.Error(w, "unavailable", http.StatusNotImplemented)
		return
	}
	b, err := s.opt.BlockFn(r.URL.Query().Get("id"))
	if err != nil {
		http.Error(w, "there is no such function block", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/xml; charset=iso-8859-1")
	w.Header().Set("Content-Disposition", `attachment; filename="block.ifb"`)
	_, _ = w.Write(b)
}

func (s *Server) handleBlockAdd(w http.ResponseWriter, r *http.Request) {
	if s.opt.BlockAddFn == nil {
		http.Error(w, "unavailable", http.StatusNotImplemented)
		return
	}
	if body, ok := readProject(w, r); ok {
		answer(w, s.opt.BlockAddFn(r.URL.Query().Get("name"), body))
	}
}

func (s *Server) handleBlockRemove(w http.ResponseWriter, r *http.Request) {
	if s.opt.BlockRemoveFn == nil {
		http.Error(w, "unavailable", http.StatusNotImplemented)
		return
	}
	answer(w, s.opt.BlockRemoveFn(r.URL.Query().Get("id")))
}
