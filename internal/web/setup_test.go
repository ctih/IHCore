package web

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const lan, usb = "192.168.1.233", "127.0.0.1"

func guideServer() (*Server, *SetupView) {
	v := &SetupView{User: "admin", Project: SetupProject{Loaded: true, Name: "My house"}}
	var srv *Server
	srv = New(Options{User: "admin", StatusFn: func() Status { return Status{} },
		SetupFn: func() SetupView { return *v },
		SetupDoFn: func(p SetupPatch, trusted bool) error {
			if p.Password != nil {
				if v.PasswordSet && !trusted {
					return errors.New("already chosen")
				}
				v.PasswordSet = true
				srv.Reconfigure(p.User, *p.Password, nil, "")
			}
			v.Done = v.Done || p.Done
			return nil
		},
		ProjectSourcesFn: func() any { return []string{} },
		ProjectLoadFn: func(id string) error {
			if id != "good" {
				return errors.New("no such file")
			}
			return nil
		},
		RestartFn: func() error { return nil },
	})
	return srv, v
}

func post(srv *Server, path, ip, ctype, user, pass, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", path, strings.NewReader(body))
	r = r.WithContext(context.WithValue(r.Context(), localAddrCtxKey, &net.TCPAddr{IP: net.ParseIP(ip)}))
	r.Header.Set("Content-Type", ctype)
	if user != "" {
		r.SetBasicAuth(user, pass)
	}
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, r)
	return rec
}

// Before a password is chosen the network reaches the guide and nothing else.
func TestGuideOverNetwork(t *testing.T) {
	srv, v := guideServer()
	for path, want := range map[string]int{
		"/": 200, "/api/setup": 200, "/assets/logo.svg": 200,
		"/api/status": 403, "/api/settings": 403, "/api/project": 403, "/api/project/load": 403,
		"/api/project/download": 403, "/api/adapters": 403, "/api/restart": 403, "/api/ssh": 403, "/api/setup/x": 403,
	} {
		if rec := serve(srv, "GET", path, lan, ""); rec.Code != want {
			t.Errorf("GET %s = %d, want %d", path, rec.Code, want)
		}
	}
	if b := serve(srv, "GET", "/api/setup", lan, "").Body.String(); strings.Contains(b, "My house") {
		t.Error("the project's name is shown to strangers")
	}
	if b := serve(srv, "GET", "/api/setup", usb, "").Body.String(); !strings.Contains(b, "My house") {
		t.Error("the project's name is missing over USB")
	}
	// An empty password is not a login.
	if rec := post(srv, "/api/restart", lan, "application/json", "admin", "", "{}"); rec.Code != 403 {
		t.Errorf("empty password: %d", rec.Code)
	}
	// A form of another web site
	if rec := post(srv, "/api/setup", lan, "text/plain", "", "", `{"user":"a","password":"12345678"}`); rec.Code != http.StatusUnsupportedMediaType || v.PasswordSet {
		t.Errorf("form: %d", rec.Code)
	}
	if rec := post(srv, "/api/setup", lan, "application/json", "", "", `{"user":"a","password":"12345678"}`); rec.Code != 200 {
		t.Fatalf("set password: %d %s", rec.Code, rec.Body)
	}
	// Now everything needs the login, also the guide.
	if rec := serve(srv, "GET", "/api/setup", lan, ""); rec.Code != 401 {
		t.Errorf("without login: %d", rec.Code)
	}
	if rec := post(srv, "/api/setup", lan, "application/json", "", "", `{"user":"b","password":"abcdefgh"}`); rec.Code != 401 {
		t.Errorf("second password without login: %d", rec.Code)
	}
	if rec := post(srv, "/api/setup", lan, "application/json", "a", "12345678", `{"done":true}`); rec.Code != 200 || !v.Done {
		t.Errorf("done: %d", rec.Code)
	}
}

// Without a password and with the guide completed, only USB helps.
func TestNoPasswordAfterGuide(t *testing.T) {
	srv, v := guideServer()
	v.Done = true
	for _, p := range []string{"/", "/api/setup"} {
		if rec := serve(srv, "GET", p, lan, ""); rec.Code != 403 {
			t.Errorf("%s = %d", p, rec.Code)
		}
		if rec := serve(srv, "GET", p, usb, ""); rec.Code != 200 {
			t.Errorf("usb %s = %d", p, rec.Code)
		}
	}
}

func TestProjectLoad(t *testing.T) {
	srv, _ := guideServer()
	if rec := post(srv, "/api/project/load", usb, "application/json", "", "", `{"id":"bad"}`); rec.Code != 400 {
		t.Errorf("bad: %d", rec.Code)
	}
	if rec := post(srv, "/api/project/load", usb, "application/json", "", "", `{"id":"good"}`); !strings.Contains(rec.Body.String(), `"restarting":true`) {
		t.Errorf("good: %d %s", rec.Code, rec.Body)
	}
	srv.opt.RestartFn = func() error { return ErrRestartByHand }
	if rec := post(srv, "/api/restart", usb, "", "", "", ""); !strings.Contains(rec.Body.String(), `"restarting":false`) {
		t.Errorf("by hand: %d %s", rec.Code, rec.Body)
	}
	if rec := serve(srv, "GET", "/api/restart", usb, ""); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET restart: %d", rec.Code)
	}
}
