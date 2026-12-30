package web

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"io/fs"
	"net/http/httptest"
	"strings"
	"testing"

	"ihc-fw/internal/project"
)

func TestProjectOverWeb(t *testing.T) {
	var gz bytes.Buffer
	zw := gzip.NewWriter(&gz)
	_, _ = zw.Write([]byte("<project/>"))
	_ = zw.Close()
	none, base, sent, added := false, "", "", ""
	srv := New(Options{
		ProjectFileFn: func() ([]byte, string, error) {
			if none {
				return nil, "", fs.ErrNotExist
			}
			return gz.Bytes(), "r1", nil
		},
		ProjectEditFn: func(b string, body []byte) (ProjectEdit, error) {
			base, sent = b, string(body)
			switch sent {
			case "error":
				return ProjectEdit{}, errors.New("no room")
			case "bad":
				return ProjectEdit{Problems: []project.Problem{{Code: "dup", ID: 5}}}, nil
			}
			return ProjectEdit{OK: true, Rev: "r2"}, nil
		},
		ProjectVersionFn: func(id string) ([]byte, error) {
			if id != "7" {
				return nil, fs.ErrNotExist
			}
			return gz.Bytes(), nil
		},
		ProjectRestoreFn: func(id string) error {
			if id != "7" {
				return fs.ErrNotExist
			}
			return nil
		},
		BlockFn: func(id string) ([]byte, error) {
			if id != "a.gz" {
				return nil, fs.ErrNotExist
			}
			return []byte("<functionblock/>"), nil
		},
		BlockAddFn:    func(name string, b []byte) error { added = name + "=" + string(b); return nil },
		BlockRemoveFn: func(id string) error { return fs.ErrNotExist },
	})
	do := func(method, path, body string, head ...string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.RemoteAddr = "127.0.0.1:1"
		for i := 0; i+1 < len(head); i += 2 {
			r.Header.Set(head[i], head[i+1])
		}
		return serveReq(srv, r)
	}

	rec := do("GET", "/api/project/download", "", "Accept-Encoding", "gzip")
	if zr, err := gzip.NewReader(rec.Body); err != nil || rec.Header().Get("Content-Encoding") != "gzip" || rec.Header().Get("X-Project-Rev") != "r1" {
		t.Fatalf("%v %v", err, rec.Header())
	} else if b, _ := io.ReadAll(zr); string(b) != "<project/>" {
		t.Errorf("%q", b)
	}
	if rec = do("GET", "/api/project/download", "", "If-None-Match", `"r1"`); rec.Code != 304 || rec.Body.Len() != 0 {
		t.Error("sent again", rec.Code)
	}
	if rec = do("GET", "/api/project/download", ""); rec.Body.String() != "<project/>" || rec.Header().Get("Content-Encoding") != "" {
		t.Errorf("%q", rec.Body)
	}
	if rec = do("POST", "/api/project/save", "new", "X-Project-Rev", "r1"); base != "r1" || sent != "new" || !strings.Contains(rec.Body.String(), `"rev":"r2"`) {
		t.Errorf("%q %q %s", base, sent, rec.Body)
	}
	if rec = do("POST", "/api/project/save", "bad"); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"code":"dup"`) {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}
	for _, c := range []struct {
		method, path, body string
		code               int
	}{
		{"POST", "/api/project/save", "error", 400}, {"POST", "/api/project/save", strings.Repeat("x", maxProjectBody+1), 400},
		{"GET", "/api/project/version?id=7", "", 200}, {"GET", "/api/project/version?id=8", "", 404},
		{"POST", "/api/project/version", `{"id":"7"}`, 200}, {"POST", "/api/project/version", `{"id":"8"}`, 404},
		{"GET", "/api/blocks/file?id=a.gz", "", 200}, {"GET", "/api/blocks/file?id=b.gz", "", 404},
		{"DELETE", "/api/blocks?id=b.gz", "", 404},
		{"GET", "/assets/project.js", "", 200}, {"GET", "/assets/vis.js", "", 200}, {"GET", "/assets/project.css", "", 200},
		{"GET", "/assets/sample.mjs", "", 404}, {"GET", "/assets/%2e%2e%2findex.html", "", 404},
	} {
		if rec := do(c.method, c.path, c.body); rec.Code != c.code {
			t.Errorf("%s %s: %d %s", c.method, c.path, rec.Code, rec.Body)
		}
	}
	if do("POST", "/api/blocks?name=Lys%2Fa.ifb", "block"); added != "Lys/a.ifb=block" {
		t.Errorf("%q", added)
	}
	none = true
	if rec = do("GET", "/api/project/download", ""); rec.Code != 404 {
		t.Errorf("no project: %d", rec.Code)
	}
	// a browser asks again whether a script has changed
	tag := do("GET", "/assets/vis.js", "").Header().Get("ETag")
	if rec = do("GET", "/assets/vis.js", "", "If-None-Match", tag); tag == "" || rec.Code != 304 {
		t.Errorf("%q %d", tag, rec.Code)
	}
}
