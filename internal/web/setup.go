package web

import (
	"errors"
	"mime"
	"net/http"
)

// The first-start guide. Until a password has been chosen, a client from the
// network reaches only the page itself and /api/setup.

// SetupView is what the guide shows. A stranger can read it before a password is
// chosen, so it says nothing about the house until then.
type SetupView struct {
	Done        bool         `json:"done"`
	PasswordSet bool         `json:"password_set"`
	User        string       `json:"user"`
	Language    string       `json:"language"`
	Stick       bool         `json:"stick"` // running from the USB stick
	Project     SetupProject `json:"project"`
}

// SetupProject is the state of the project.
type SetupProject struct {
	Loaded    bool   `json:"loaded"`
	Name      string `json:"name,omitempty"`
	Resources int    `json:"resources,omitempty"`
	Import    string `json:"import,omitempty"` // running, failed, none, done; "" = not needed
	Error     string `json:"error,omitempty"`
	Done      int64  `json:"bytes_done,omitempty"`
	Total     int64  `json:"bytes_total,omitempty"`
}

// SetupPatch is one step of the guide.
type SetupPatch struct {
	Language string  `json:"language"`
	User     string  `json:"user"`
	Password *string `json:"password"`
	Done     bool    `json:"done"`
}

// ErrRestartByHand: this system cannot restart only the daemon.
var ErrRestartByHand = errors.New("restart the controller to use the change")

// openForSetup reports whether a request without login is part of the guide.
func (s *Server) openForSetup(r *http.Request) bool {
	switch r.URL.Path {
	case "/", "/api/setup", "/assets/box.webp", "/assets/logo.svg":
		return s.opt.SetupFn != nil && !s.opt.SetupFn().Done
	}
	return false
}

func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request) {
	if s.opt.SetupFn == nil || s.opt.SetupDoFn == nil {
		http.Error(w, "not available", http.StatusNotImplemented)
		return
	}
	trusted := s.trusted(localIPFromCtx(r.Context()))
	if r.Method == http.MethodGet {
		v := s.opt.SetupFn()
		if !v.PasswordSet && !trusted {
			v.Project = SetupProject{}
		}
		writeJSON(w, v)
		return
	}
	// Another web site can send a plain form from the user's browser, but not this
	// content type.
	if ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); ct != "application/json" {
		http.Error(w, "send application/json", http.StatusUnsupportedMediaType)
		return
	}
	var p SetupPatch
	if !decodeBody(w, r, &p) {
		return
	}
	// Past withAuth without trust: either logged in or no password yet.
	_, _, login := r.BasicAuth()
	if err := s.opt.SetupDoFn(p, trusted || (login && s.passwordSet())); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

func (s *Server) passwordSet() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.auth.pass != ""
}

// handleProjectLoad lists (GET) the projects that can be loaded or loads one
// (POST {"id":…}) and restarts the daemon with it.
func (s *Server) handleProjectLoad(w http.ResponseWriter, r *http.Request) {
	if s.opt.ProjectSourcesFn == nil || s.opt.ProjectLoadFn == nil {
		http.Error(w, "not available", http.StatusNotImplemented)
		return
	}
	if r.Method == http.MethodGet {
		writeJSON(w, s.opt.ProjectSourcesFn())
		return
	}
	var body struct {
		ID string `json:"id"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	if err := s.opt.ProjectLoadFn(body.ID); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.replyRestart(w)
}

// handleRestart restarts the daemon so that a changed project is used.
func (s *Server) handleRestart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	s.replyRestart(w)
}

func (s *Server) replyRestart(w http.ResponseWriter) {
	err := ErrRestartByHand
	if s.opt.RestartFn != nil {
		err = s.opt.RestartFn()
	}
	if err != nil && !errors.Is(err, ErrRestartByHand) {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	writeJSON(w, map[string]bool{"ok": true, "restarting": err == nil})
}

// handleSSH shows (GET) or replaces (POST {"key":…}) the key that may log in.
func (s *Server) handleSSH(w http.ResponseWriter, r *http.Request) {
	if s.opt.SSHFn == nil || s.opt.SSHSetFn == nil {
		http.Error(w, "not available", http.StatusNotImplemented)
		return
	}
	if r.Method != http.MethodGet {
		var body struct {
			Key string `json:"key"`
		}
		if !decodeBody(w, r, &body) {
			return
		}
		if err := s.opt.SSHSetFn(body.Key); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}
	writeJSON(w, s.opt.SSHFn())
}
