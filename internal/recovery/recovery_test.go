package recovery

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ihc-fw/internal/brand"
)

func newTestServer(t *testing.T) *Server {
	t.Helper()
	return &Server{Storage: t.TempDir(), Addr: ":0"}
}

func TestFlagWriteRemove(t *testing.T) {
	s := newTestServer(t)
	if s.has(FlagAutostart) {
		t.Fatal("fresh storage should have no flag")
	}
	if err := s.writeFlag(FlagAutostart); err != nil {
		t.Fatalf("writeFlag: %v", err)
	}
	if !s.has(FlagAutostart) {
		t.Fatal("flag should exist after write")
	}
	if err := s.removeFlag(FlagAutostart); err != nil {
		t.Fatalf("removeFlag: %v", err)
	}
	if s.has(FlagAutostart) {
		t.Fatal("flag should be gone after remove")
	}
	// removing a missing flag is not an error
	if err := s.removeFlag(FlagAutostart); err != nil {
		t.Fatalf("removeFlag(missing): %v", err)
	}
}

func post(t *testing.T, s *Server, to string) *httptest.ResponseRecorder {
	t.Helper()
	body := strings.NewReader(url.Values{"to": {to}}.Encode())
	r := httptest.NewRequest(http.MethodPost, "/switch", body)
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	return w
}

func TestSwitchCustom(t *testing.T) {
	s := newTestServer(t)
	// seed a stale bootcount + stock-once that "custom" must clear
	os.WriteFile(filepath.Join(s.Storage, FileBootCount), []byte("2"), 0o644)
	s.writeFlag(FlagStockOnce)

	w := post(t, s, "custom")
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d, body %s", w.Code, w.Body.String())
	}
	if !s.has(FlagAutostart) {
		t.Error("autostart flag should be set")
	}
	if s.has(FlagStockOnce) {
		t.Error("stock-once should be cleared by a custom switch")
	}
	if _, err := os.Stat(filepath.Join(s.Storage, FileBootCount)); !os.IsNotExist(err) {
		t.Error("bootcount should be reset by a deliberate custom switch")
	}
}

func TestSwitchStock(t *testing.T) {
	s := newTestServer(t)
	s.writeFlag(FlagAutostart)
	if w := post(t, s, "stock"); w.Code != http.StatusOK {
		t.Fatalf("code = %d", w.Code)
	}
	if s.has(FlagAutostart) {
		t.Error("autostart should be cleared for sticky stock")
	}
}

func TestSwitchStockOnce(t *testing.T) {
	s := newTestServer(t)
	s.writeFlag(FlagAutostart)
	if w := post(t, s, "stock-once"); w.Code != http.StatusOK {
		t.Fatalf("code = %d", w.Code)
	}
	if !s.has(FlagStockOnce) {
		t.Error("stock-once flag should be set")
	}
	if !s.has(FlagAutostart) {
		t.Error("stock-once must NOT disable sticky autostart")
	}
}

func TestSwitchRejectsGET(t *testing.T) {
	s := newTestServer(t)
	r := httptest.NewRequest(http.MethodGet, "/switch?to=custom", nil)
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET /switch should be 405, got %d", w.Code)
	}
	if s.has(FlagAutostart) {
		t.Fatal("GET must not change any flag")
	}
}

func TestFwStatus(t *testing.T) {
	// A stock-like web UI: serves "/" but has NO /healthz (404). The probe must
	// still report up — any HTTP answer on :80 counts, in stock or custom mode.
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	u, err := url.Parse(ts.URL)
	if err != nil {
		t.Fatalf("parse test url: %v", err)
	}
	s := &Server{Storage: t.TempDir(), FirmwarePort: u.Port()}

	// Up: a web UI is answering on the port (even without /healthz).
	r := httptest.NewRequest(http.MethodGet, "/fwstatus", nil)
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	if !strings.Contains(w.Body.String(), `"up":true`) {
		t.Fatalf("want up:true while serving, got %q", w.Body.String())
	}

	// Down: once it's gone, the port refuses connections.
	ts.Close()
	r2 := httptest.NewRequest(http.MethodGet, "/fwstatus", nil)
	w2 := httptest.NewRecorder()
	s.Handler().ServeHTTP(w2, r2)
	if !strings.Contains(w2.Body.String(), `"up":false`) {
		t.Fatalf("want up:false when down, got %q", w2.Body.String())
	}
}

func TestIndexRenders(t *testing.T) {
	s := newTestServer(t)
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("index code = %d", w.Code)
	}
	body := w.Body.String()
	for _, want := range []string{brand.Name, "<svg", "custom firmware", "Stock firmware"} {
		if !strings.Contains(body, want) {
			t.Errorf("index missing %q", want)
		}
	}
}
