package stockjava

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ihc-fw/internal/brand"
)

func TestPage(t *testing.T) {
	web := httptest.NewServer(http.NotFoundHandler())
	var got []string
	p := &Page{Storage: t.TempDir(), WebURL: web.URL, SwitchFn: func(to, _ string) error {
		if to != "java" && to != "ihcd" {
			return errors.New("unknown")
		}
		got = append(got, to)
		return nil
	}}
	do := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		p.Handler().ServeHTTP(w, r)
		return w
	}
	if w := do("POST", "/switch", "to=java"); w.Code != http.StatusSeeOther {
		t.Errorf("switch: code %d", w.Code)
	}
	if w := do("POST", "/switch", "to=stock"); w.Code != http.StatusConflict {
		t.Errorf("unknown target: code %d", w.Code)
	}
	if w := do("GET", "/switch?to=java", ""); w.Code != http.StatusMethodNotAllowed || len(got) != 1 {
		t.Errorf("GET: code %d, switches %v", w.Code, got)
	}
	b := do("GET", "/", "").Body.String()
	if !strings.Contains(b, `val-cust">`+brand.Name+"<") || strings.Contains(b, ">Back to "+brand.Name+"<") || strings.Contains(b, "{{") {
		t.Error("page with ihcd selected is wrong")
	}
	os.WriteFile(filepath.Join(p.Storage, Flag), nil, 0o644)
	if b := do("GET", "/", "").Body.String(); !strings.Contains(b, ">Back to "+brand.Name+"<") {
		t.Error("no way back while Java is selected")
	}
	if b := do("GET", "/status", "").Body.String(); !strings.Contains(b, `"selected":true`) || !strings.Contains(b, `"up":true`) {
		t.Error("status:", b)
	}
	web.Close()
	if b := do("GET", "/status", "").Body.String(); !strings.Contains(b, `"up":false`) {
		t.Error("status:", b)
	}
}
