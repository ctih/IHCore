package app

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"ihc-fw/internal/config"
	"ihc-fw/internal/update"
)

// The switch for beta versions is stored, takes back a beta that was offered, and asks
// again at once.
func TestUpdateBeta(t *testing.T) {
	asked := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked[r.URL.Path]++
		http.NotFound(w, r)
	}))
	defer srv.Close()
	a, dir := newApp(t)
	a.cfg.UpdateURL = srv.URL
	for _, on := range []bool{true, false} {
		clear(asked)
		a.upd.latest = &update.Manifest{Version: "0.5.0-beta.1"}
		body := `{"action":"beta","on":false}`
		if on {
			body = `{"action":"beta","on":true}`
		}
		if err := a.updateDo([]byte(body)); err != nil {
			t.Fatal(err)
		}
		c, err := config.Load(filepath.Join(dir, "ihc.conf"))
		if err != nil || c.UpdateBeta != on || (a.upd.latest != nil) != on {
			t.Errorf("%v: %v, stored %v, offered %v", on, err, c.UpdateBeta, a.upd.latest)
		}
		if want := map[bool]int{true: 1}[on]; asked["/latest/download/"+update.Name] != 1 || asked["/releases.json"] != want {
			t.Errorf("%v: asked for %v", on, asked)
		}
	}
	a.upd.latest = &update.Manifest{Version: "0.4.0"}
	if err := a.updateDo([]byte(`{"action":"beta","on":false}`)); err != nil || a.upd.latest == nil {
		t.Errorf("a finished version is no longer offered: %v", err)
	}
}
