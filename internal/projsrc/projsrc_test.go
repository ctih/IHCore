package projsrc

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ihc-fw/internal/nand"
	"ihc-fw/internal/nand/nandsim"
	"ihc-fw/internal/project"
	"ihc-fw/internal/yaffs"
)

const xmlDoc = `<?xml version="1.0"?><utcs_project/>`

func gz(s string) []byte {
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	_, _ = z.Write([]byte(s))
	z.Close()
	return b.Bytes()
}

// flash writes a yaffs2 file system with these files (small ones: one page each).
func flash(t *testing.T, files map[string]string) func() (nand.Dev, error) {
	t.Helper()
	s := nandsim.New("userFS", 4)
	pg, id := 0, uint32(256)
	page := func(data []byte, obj, chunk, n uint32) {
		oob := bytes.Repeat([]byte{0xff}, 64)
		le := binary.LittleEndian
		le.PutUint32(oob[2:], uint32(0x1001+pg/64))
		le.PutUint32(oob[6:], obj)
		le.PutUint32(oob[10:], chunk)
		le.PutUint32(oob[14:], n)
		full := bytes.Repeat([]byte{0xff}, 2048)
		copy(full, data)
		if err := s.WritePage(pg/64, pg%64, full, oob); err != nil {
			t.Fatal(err)
		}
		pg++
	}
	hdr := func(obj, typ, parent uint32, name string, size int) {
		h := bytes.Repeat([]byte{0xff}, 512)
		le := binary.LittleEndian
		le.PutUint32(h[0:], typ)
		le.PutUint32(h[4:], parent)
		copy(h[10:266], append([]byte(name), 0))
		le.PutUint32(h[268:], 0o100644)
		le.PutUint32(h[292:], uint32(size))
		le.PutUint32(h[504:], 0xffffffff)
		page(h, obj|typ<<28, 0x80000000|parent, uint32(size))
	}
	dirs := map[string]uint32{"": 1}
	var mkdir func(p string) uint32
	mkdir = func(p string) uint32 {
		if n, ok := dirs[p]; ok {
			return n
		}
		up, base := "", p
		if i := strings.LastIndexByte(p, '/'); i >= 0 {
			up, base = p[:i], p[i+1:]
		}
		parent := mkdir(up)
		n := id
		id++
		dirs[p] = n
		hdr(n, yaffs.Dir, parent, base, 0)
		return n
	}
	for name, content := range files {
		i := strings.LastIndexByte(name, '/')
		parent := mkdir(name[:i])
		n := id
		id++
		hdr(n, yaffs.File, parent, name[i+1:], 0)
		page([]byte(content), n, 1, uint32(len(content)))
		hdr(n, yaffs.File, parent, name[i+1:], len(content))
	}
	s.SetReadOnly()
	return func() (nand.Dev, error) { return s, nil }
}

func ok([]byte) error { return nil }

func same(b []byte) []byte { return b }

func TestImportStock(t *testing.T) {
	st := "utcs/controller/storage/"
	f := &Finder{OpenFlash: flash(t, map[string]string{
		st + "ihcproject.gz":             string(gz(xmlDoc)),
		st + "users.xml":                 "users",
		st + "ihc.conf":                  "from flash",
		st + "project-values/a.props":    "v",
		st + "drivers/usbnet.ko":         "old kernel",
		st + "drivers.json":              "{}",
		st + "ihcproject.gz.bak-minimal": "x",
		st + "usererror.log":             "x",
		"utcs/other.xml":                 "x",
	})}
	dst := t.TempDir()
	if err := os.WriteFile(filepath.Join(dst, "ihc.conf"), []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := f.ImportStock(dst, nil, func(b []byte) error {
		if string(b) != xmlDoc {
			t.Errorf("check got %q", b)
		}
		return nil
	}, same); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	_ = filepath.Walk(dst, func(p string, i os.FileInfo, _ error) error {
		if !i.IsDir() {
			b, _ := os.ReadFile(p)
			rel, _ := filepath.Rel(dst, p)
			got[filepath.ToSlash(rel)] = string(b)
		}
		return nil
	})
	want := map[string]string{"ihcproject.gz": string(gz(xmlDoc)), "users.xml": "users", "ihc.conf": "mine", "project-values/a.props": "v"}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: %q, want %q", k, got[k], v)
		}
		delete(got, k)
	}
	for k := range got {
		t.Error("should not be there:", k)
	}
	b, err := f.Read("flash", nil)
	if err != nil || string(b) != xmlDoc {
		t.Errorf("Read: %q, %v", b, err)
	}
}

// The settings are changed before they are stored, or left out.
func TestImportSettings(t *testing.T) {
	st := "utcs/controller/storage/"
	f := &Finder{OpenFlash: flash(t, map[string]string{st + "ihcproject.gz": string(gz(xmlDoc)), st + "ihc.conf": "old"})}
	for _, want := range []string{"new", ""} {
		dst := t.TempDir()
		if err := f.ImportStock(dst, nil, ok, func(b []byte) []byte {
			if string(b) != "old" {
				t.Errorf("got %q", b)
			}
			if want == "" {
				return nil
			}
			return []byte(want)
		}); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(filepath.Join(dst, "ihc.conf"))
		if string(b) != want || (err != nil) != (want == "") {
			t.Errorf("%q, %v; want %q", b, err, want)
		}
	}
}

func TestImportRefusals(t *testing.T) {
	st := "utcs/controller/storage/"
	for name, c := range map[string]struct {
		f     *Finder
		check func([]byte) error
		want  error
	}{
		"no stock system": {&Finder{}, ok, ErrNoStock},
		"no project":      {&Finder{OpenFlash: flash(t, map[string]string{st + "users.xml": "u"})}, ok, ErrNoProject},
		"damaged":         {&Finder{OpenFlash: flash(t, map[string]string{st + "ihcproject.gz": "\x1f\x8bnot gzip"})}, ok, nil},
		"not a project":   {&Finder{OpenFlash: flash(t, map[string]string{st + "ihcproject.gz": string(gz("x"))})}, func([]byte) error { return errors.New("no") }, nil},
	} {
		dst := t.TempDir()
		err := c.f.ImportStock(dst, nil, c.check, same)
		if err == nil || (c.want != nil && !errors.Is(err, c.want)) {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := os.Stat(filepath.Join(dst, "ihcproject.gz")); err == nil {
			t.Errorf("%s: a project was stored", name)
		}
	}
}

func TestVolumes(t *testing.T) {
	dir := t.TempDir()
	write := func(name, s string) {
		p := filepath.Join(dir, name)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("House.VIS", xmlDoc)
	write("Projects/old one.vis", string(gz(xmlDoc)))
	write("Projects/readme.txt", "no")
	write("Projects/._old one.vis", "Mac")
	write("Drivers/x.vis", "no")
	write("a/b/c/d/e/deep.vis", "no")
	write("secret.txt", "secret")
	_ = os.Symlink(filepath.Join(dir, "secret.txt"), filepath.Join(dir, "link.vis"))
	open := 0
	f := &Finder{Volumes: func() []Volume {
		return []Volume{
			{Kind: USB, Name: "sdz1", Open: func() (string, func(), error) { return "", nil, errors.New("unknown file system") }},
			{Kind: Stick, Name: "sda1", Open: func() (string, func(), error) { open++; return dir, func() { open-- }, nil }},
		}
	}}
	l := f.List()
	if len(l) != 2 || l[0].ID != "sda1:House.VIS" || l[1].Name != "Projects/old one.vis" || l[1].Place != Stick {
		t.Fatalf("%+v", l)
	}
	for _, s := range l {
		if b, err := f.Read(s.ID, nil); err != nil || string(b) != xmlDoc {
			t.Errorf("%s: %q, %v", s.ID, b, err)
		}
	}
	for _, id := range []string{"sda1:secret.txt", "sda1:link.vis", "sda1:../x.vis", "sda1:Projects/../secret.txt", "sdb1:House.VIS", "flash", ""} {
		if _, err := f.Read(id, nil); err == nil {
			t.Errorf("%q could be read", id)
		}
	}
	if open != 0 {
		t.Errorf("%d volumes left open", open)
	}
}

// With a real backup: IHC_USERFS=…/userFS.nand
func TestRealBackup(t *testing.T) {
	file := os.Getenv("IHC_USERFS")
	if file == "" {
		t.Skip("IHC_USERFS not set")
	}
	f := &Finder{OpenFlash: func() (nand.Dev, error) { return nand.OpenBackup(file, "userFS", 128<<10, 2048, 64) }}
	dst := t.TempDir()
	if err := f.ImportStock(dst, nil, func(b []byte) error {
		p, err := project.Parse(bytes.NewReader(b))
		if err == nil {
			t.Logf("%d resources, %d programs", len(p.Resources), len(p.Programs))
		}
		return err
	}, same); err != nil {
		t.Fatal(err)
	}
	es, _ := os.ReadDir(dst)
	for _, e := range es {
		t.Log(e.Name())
	}
}
