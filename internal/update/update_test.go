package update

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"0.3.1", "0.3.0", true}, {"0.10.0", "0.9.9", true}, {"1.0.0", "0.99.99", true},
		{"0.3.0", "0.3-dev", true}, {"0.4.0", "0.3-dev", true}, {"0.3.0", "0.3.0", false},
		{"0.2.9", "0.3-dev", false}, {"0.3-dev", "0.3.0", false}, {"", "0.3.0", false},
		{"0.3.0", "", false},
		{"0.5.0-beta.1", "0.4.9", true}, {"0.5.0-beta.2", "0.5.0-beta.1", true}, {"0.5.0-beta.10", "0.5.0-beta.9", true},
		{"0.5.0", "0.5.0-beta.9", true}, {"0.5.0-beta.1", "0.5.0", false}, {"0.5.0-beta.1", "0.5-dev", true},
		{"0.5.0-beta.1", "0.5.0-beta.1", false}, {"0.5.0-beta.x", "0.4.0", false}, {"1.x.0", "0.1.0", false}, {"1.2.3.4", "1.0.0", false}, {"-1.0.0", "0.0.0", false},
	} {
		if got := Newer(c.a, c.b); got != c.want {
			t.Errorf("Newer(%q, %q) = %v", c.a, c.b, got)
		}
	}
}

func manifest(archive []byte) Manifest {
	s := sha256.Sum256(archive)
	return Manifest{Version: "0.4.0", Date: "2026-12-24", Build: "#1 X", UBoot: "u1", Notes: []string{"new"},
		File: "ihcore-0.4.0-update.tar.gz", Size: int64(len(archive)), SHA256: hex.EncodeToString(s[:]), Unpacked: 10}
}

func TestSignature(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(nil)
	pub2, priv2, _ := ed25519.GenerateKey(nil)
	text, err := Sign(manifest([]byte("archive")), priv)
	if err != nil {
		t.Fatal(err)
	}
	m, err := Open(text, []ed25519.PublicKey{pub2, pub})
	if err != nil || m.Version != "0.4.0" || m.Notes[0] != "new" {
		t.Fatalf("%+v, %v", m, err)
	}
	bad := map[string][]byte{
		"changed":      bytes.Replace(text, []byte("0.4.0"), []byte("0.5.0"), 1),
		"other key":    nil,
		"no signature": text[bytes.IndexByte(text, '\n')+1:],
		"cut off":      text[:len(text)-5],
		"empty":        {},
		"one line":     []byte(sigPrefix),
		"more":         append(bytes.Clone(text), ' '),
	}
	bad["other key"], _ = Sign(manifest([]byte("archive")), priv2)
	for name, b := range bad {
		if _, err := Open(b, []ed25519.PublicKey{pub}); !errors.Is(err, ErrSignature) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := Open(text, nil); !errors.Is(err, ErrSignature) {
		t.Errorf("without a key: %v", err)
	}
	// Signed, but nonsense.
	body := []byte(`{"version":"../../x"}`)
	b := append([]byte(sigPrefix+base64.StdEncoding.EncodeToString(ed25519.Sign(priv, body))+"\n"), body...)
	if _, err := Open(b, []ed25519.PublicKey{pub}); err == nil {
		t.Error("nonsense accepted")
	}
}

func TestKeys(t *testing.T) {
	pub, _, _ := ed25519.GenerateKey(nil)
	k := parseKeys("# comment\n\n" + base64.StdEncoding.EncodeToString(pub) + "\nshort\nAAAA\n")
	if len(k) != 1 || !k[0].Equal(pub) {
		t.Errorf("%v", k)
	}
	for _, l := range strings.Split(keysTxt, "\n") { // the real file has no broken line
		if l = strings.TrimSpace(l); l != "" && l[0] != '#' && len(parseKeys(l)) != 1 {
			t.Errorf("keys.txt: %q", l)
		}
	}
}

func TestClient(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(nil)
	archive := bytes.Repeat([]byte("archive"), 30000)
	m := manifest(archive)
	text, _ := Sign(m, priv)
	serve, agent := archive, ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		agent = r.UserAgent()
		switch r.URL.Path {
		case "/rel/latest/download/" + Name:
			http.Redirect(w, r, "/files/text", http.StatusFound) // as GitHub does
		case "/files/text":
			_, _ = w.Write(text)
		case "/rel/download/v0.4.0/" + m.File:
			_, _ = w.Write(serve)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := &Client{URL: srv.URL + "/rel/", Keys: []ed25519.PublicKey{pub}}
	got, err := c.Latest(t.Context(), false)
	if err != nil || got.SHA256 != m.SHA256 || agent != "IHCore" {
		t.Fatalf("%+v, %v, agent %q", got, err, agent)
	}
	dst := filepath.Join(t.TempDir(), "a")
	var done int64
	if err := c.Download(t.Context(), got, dst, func(d, _ int64) { done = d }); err != nil || done != m.Size {
		t.Fatal(err, done)
	}
	if b, _ := os.ReadFile(dst); !bytes.Equal(b, archive) {
		t.Error("other content")
	}
	damaged := bytes.Clone(archive)
	damaged[5000] ^= 1
	for name, b := range map[string][]byte{"damaged": damaged, "too long": append(bytes.Clone(archive), 1), "too short": archive[:len(archive)-1]} {
		serve = b
		if err := c.Download(t.Context(), got, dst, nil); err == nil {
			t.Errorf("%s: accepted", name)
		}
		if _, err := os.Stat(dst); err == nil {
			t.Errorf("%s: the file is still there", name)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := c.Download(ctx, got, dst, nil); err == nil {
		t.Error("cancelled, but no error")
	}
	c.URL = srv.URL + "/nothing"
	if _, err := c.Latest(t.Context(), false); !errors.Is(err, ErrNone) {
		t.Errorf("no release: %v", err)
	}
	text = bytes.Repeat([]byte("x"), maxText+10)
	c.URL = srv.URL + "/rel"
	if _, err := c.Latest(t.Context(), false); !errors.Is(err, ErrSignature) {
		t.Errorf("huge text: %v", err)
	}
}

func TestArchive(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	if err := os.WriteFile(src, []byte("content"), 0o600); err != nil {
		t.Fatal(err)
	}
	var a, b bytes.Buffer
	files := []File{{"ihcd", src}, {"ihc/uImage", src}, {"Drivers/wifi/x y.ko", src}}
	n, err := Pack(&a, files)
	if err != nil || n != 21 {
		t.Fatal(n, err)
	}
	if _, err := Pack(&b, files); err != nil || !bytes.Equal(a.Bytes(), b.Bytes()) {
		t.Error("not the same twice")
	}
	name := filepath.Join(dir, "u.tar.gz")
	out := filepath.Join(dir, "out")
	place := func(n string) string {
		if n == "ihc/uImage" {
			return ""
		}
		return filepath.Join(out, filepath.FromSlash(n))
	}
	_ = os.WriteFile(name, a.Bytes(), 0o600)
	sums, err := Unpack(t.Context(), name, place, nil)
	if err != nil || len(sums) != 2 {
		t.Fatal(sums, err)
	}
	if b, _ := os.ReadFile(filepath.Join(out, "Drivers", "wifi", "x y.ko")); string(b) != "content" {
		t.Errorf("%q", b)
	}
	_ = os.WriteFile(name, a.Bytes()[:a.Len()-20], 0o600)
	if _, err := Unpack(t.Context(), name, place, nil); err == nil {
		t.Error("cut off, but no error")
	}

	for _, h := range []tar.Header{
		{Name: "../evil"}, {Name: "/etc/passwd"}, {Name: "Drivers/../../evil"}, {Name: "ihc/a/b"}, {Name: "other"},
		{Name: "Drivers//x"}, {Name: "ihcd", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd"}, {Name: "Drivers/", Typeflag: tar.TypeDir},
	} {
		var buf bytes.Buffer
		z := gzip.NewWriter(&buf)
		w := tar.NewWriter(z)
		if h.Typeflag == 0 {
			h.Typeflag = tar.TypeReg
		}
		_ = w.WriteHeader(&h)
		w.Close()
		z.Close()
		_ = os.WriteFile(name, buf.Bytes(), 0o600)
		if _, err := Unpack(t.Context(), name, func(string) string { t.Errorf("%s was placed", h.Name); return "" }, nil); err == nil {
			t.Errorf("%s: accepted", h.Name)
		}
		if _, err := Pack(&buf, []File{{h.Name, src}}); err == nil && h.Name != "ihcd" {
			t.Errorf("%s: packed", h.Name)
		}
	}
}

// Which version is offered, with and without betas.
func TestBetas(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(nil)
	files := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s, ok := files[r.URL.Path]; ok {
			_, _ = w.Write([]byte(s))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	text := func(v string) string {
		m := manifest([]byte("archive"))
		m.Version, m.File = v, "ihcore-"+v+"-update.tar.gz"
		b, err := Sign(m, priv)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	c := &Client{URL: srv.URL, Keys: []ed25519.PublicKey{pub}}
	for name, x := range map[string]struct {
		latest      string   // finished version, "" = none
		list        string   // "" = no list
		have        []string // releases with an update
		plain, beta string   // what is offered
		badBeta     bool     // the betas could not be looked up
	}{
		"nothing":            {},
		"no betas":           {latest: "0.4.0", list: `[{"tag_name":"v0.4.0"}]`, plain: "0.4.0", beta: "0.4.0"},
		"no list":            {latest: "0.4.0", plain: "0.4.0", beta: "0.4.0"},
		"newer beta":         {latest: "0.4.0", list: `[{"tag_name":"v0.5.0-beta.2"},{"tag_name":"v0.5.0-beta.10"},{"tag_name":"v0.4.0"}]`, have: []string{"0.5.0-beta.2", "0.5.0-beta.10"}, plain: "0.4.0", beta: "0.5.0-beta.10"},
		"finished is newer":  {latest: "0.5.0", list: `[{"tag_name":"v0.5.0-beta.2"}]`, have: []string{"0.5.0-beta.2"}, plain: "0.5.0", beta: "0.5.0"},
		"only a beta":        {list: `[{"tag_name":"v0.5.0-beta.1"}]`, have: []string{"0.5.0-beta.1"}, beta: "0.5.0-beta.1"},
		"beta without files": {latest: "0.4.0", list: `[{"tag_name":"v0.6.0-beta.1"},{"tag_name":"v0.5.0-beta.1"}]`, have: []string{"0.5.0-beta.1"}, plain: "0.4.0", beta: "0.5.0-beta.1"},
		"draft, odd names":   {latest: "0.4.0", list: `[{"tag_name":"v0.5.0-beta.1","draft":true},{"tag_name":"v0.6.0-beta.1/x"},{"tag_name":"test"}]`, have: []string{"0.5.0-beta.1"}, plain: "0.4.0", beta: "0.4.0"},
		"list is damaged":    {latest: "0.4.0", list: `{"message":"x"}`, plain: "0.4.0", beta: "0.4.0", badBeta: true},
		"beta as latest":     {latest: "0.5.0-beta.1", list: `[{"tag_name":"v0.5.0-beta.1"}]`, have: []string{"0.5.0-beta.1"}, beta: "0.5.0-beta.1"},
	} {
		clear(files)
		if x.latest != "" {
			files["/latest/download/"+Name] = text(x.latest)
		}
		if x.list != "" {
			files["/releases.json"] = x.list
		}
		for _, v := range x.have {
			files["/download/v"+v+"/"+Name] = text(v)
		}
		for _, on := range []bool{false, true} {
			want, bad := x.plain, false
			if on {
				want, bad = x.beta, x.badBeta
			}
			m, err := c.Latest(t.Context(), on)
			if m.Version != want || errors.Is(err, ErrNone) != (want == "") || bad != (err != nil && !errors.Is(err, ErrNone)) {
				t.Errorf("%s, beta %v: %q, %v; want %q", name, on, m.Version, err, want)
			}
		}
	}
	// An older signed version in the place of a new one, and one that is not signed.
	clear(files)
	files["/releases.json"] = `[{"tag_name":"v0.6.0-beta.1"}]`
	for _, s := range []string{text("0.5.0-beta.1"), "x"} {
		files["/download/v0.6.0-beta.1/"+Name] = s
		if m, err := c.Latest(t.Context(), true); !errors.Is(err, ErrSignature) || m.Version != "" {
			t.Errorf("%q, %v", m.Version, err)
		}
	}
	c.URL = ""
	if u := c.listURL(); u != "https://api.github.com/repos/ctih/IHCore/releases?per_page=20" {
		t.Error(u)
	}
}
