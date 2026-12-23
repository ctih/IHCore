package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ihc-fw/internal/config"
	"ihc-fw/internal/driver"
	"ihc-fw/internal/project"
	"ihc-fw/internal/projsrc"
	"ihc-fw/internal/web"
)

func newApp(t *testing.T) (*App, string) {
	t.Helper()
	dir := t.TempDir()
	c := config.Default()
	c.WebEnabled, c.NTPEnabled = false, false
	m := driver.NewMock()
	a := Build(c, &project.Project{}, dir, filepath.Join(dir, "ihc.conf"), "test", m, m, nil, nil)
	return a, dir
}

// Without a project everything starts; the web page then offers to load one.
func TestStartWithoutProject(t *testing.T) {
	a, _ := newApp(t)
	a.sources = &projsrc.Finder{} // nothing to import either
	a.Start()
	defer a.Stop()
	a.ImportProject()
	for i := 0; a.setupView().Project.Import != importNone; i++ {
		if i > 100 {
			t.Fatalf("%+v", a.setupView())
		}
		time.Sleep(10 * time.Millisecond)
	}
	if v := a.setupView(); v.Done || v.PasswordSet || v.Project.Loaded {
		t.Errorf("%+v", v)
	}
	_ = a.projectView()
	_ = a.outputs()
	_ = a.haEntities()
}

const small = `<?xml version="1.0" encoding="ISO-8859-1"?><utcs_project id1="1" id2="2"><groups><group name="Hall"><product_dataline name="Lamp"><dataline_output id="_0x5a" name="Out" address_dataline="_0x3"/></product_dataline></group></groups></utcs_project>`

func TestLoadFromStick(t *testing.T) {
	a, dir := newApp(t)
	stick := t.TempDir()
	for name, s := range map[string]string{"good.vis": small, "bad.vis": "<html>", "empty.vis": "<utcs_project/>"} {
		if err := os.WriteFile(filepath.Join(stick, name), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	a.sources = &projsrc.Finder{Volumes: func() []projsrc.Volume {
		return []projsrc.Volume{{Kind: projsrc.USB, Name: "sdb1", Open: func() (string, func(), error) { return stick, func() {}, nil }}}
	}}
	if l := a.projectSources().([]projsrc.Source); len(l) != 3 {
		t.Fatalf("%+v", l)
	}
	old := filepath.Join(dir, "ihcproject.gz")
	_ = os.WriteFile(old, []byte("old"), 0o644)
	for _, id := range []string{"sdb1:bad.vis", "sdb1:empty.vis", "sdb1:gone.vis"} {
		if err := a.projectLoad(id); err == nil {
			t.Errorf("%s accepted", id)
		}
		if b, _ := os.ReadFile(old); string(b) != "old" {
			t.Fatalf("%s replaced the project", id)
		}
	}
	if err := a.projectLoad("sdb1:good.vis"); err != nil {
		t.Fatal(err)
	}
	if raw, err := a.projectRaw(); err != nil || raw != small {
		t.Errorf("%q, %v", raw, err)
	}
	if b, _ := os.ReadFile(old + ".bak"); string(b) != "old" {
		t.Error("the old project was not kept")
	}
}

func TestGuidePassword(t *testing.T) {
	a, dir := newApp(t)
	pw := func(s string) *string { return &s }
	for _, p := range []web.SetupPatch{
		{User: "admin", Password: pw("short")}, {User: "", Password: pw("long enough")},
		{User: "a:b", Password: pw("long enough")}, {User: "admin", Password: pw(" long enough")},
		{User: "admin", Password: pw("long\nenough")}, {Done: true},
	} {
		if err := a.setupDo(p, true); err == nil {
			t.Errorf("accepted: %+v", p)
		}
	}
	if err := a.setupDo(web.SetupPatch{User: "me", Password: pw("lang nok æøå"), Language: "da"}, false); err != nil {
		t.Fatal(err)
	}
	if err := a.setupDo(web.SetupPatch{User: "x", Password: pw("another one")}, false); err == nil {
		t.Error("a stranger could change the password")
	}
	if err := a.setupDo(web.SetupPatch{Done: true}, true); err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(filepath.Join(dir, "ihc.conf"))
	if err != nil || c.WebUser != "me" || c.WebPass != "lang nok æøå" || c.WebLanguage != "da" || !c.SetupDone {
		t.Errorf("%+v, %v", c, err)
	}
}

// There is no way around a password: not under System, and not with a settings file
// that says the guide is done.
func TestPasswordNeeded(t *testing.T) {
	a, _ := newApp(t)
	s := func(s string) *string { return &s }
	a.cfg.SetupDone = true
	if a.setupView().Done {
		t.Error("the guide is done without a password")
	}
	a.cfg.WebPass = "old"
	for _, p := range []web.SettingsPatch{{WebPass: s("short")}, {WebUser: s("")}, {WebUser: s("a:b")}} {
		if _, err := a.applySettings(p); err == nil || a.cfg.WebPass != "old" || a.cfg.WebUser != "admin" {
			t.Errorf("accepted: %+v", p)
		}
	}
	for _, p := range []web.SettingsPatch{{WebUser: s("admin"), WebPass: s("")}, {WebUser: s("me")}, {WebPass: s("long enough")}} {
		if _, err := a.applySettings(p); err != nil {
			t.Errorf("%+v: %v", p, err)
		}
	}
	if a.cfg.WebUser != "me" || a.cfg.WebPass != "long enough" {
		t.Errorf("%q %q", a.cfg.WebUser, a.cfg.WebPass)
	}
}

func TestNetName(t *testing.T) {
	a, dir := newApp(t)
	name := func(s string) web.SettingsPatch { return web.SettingsPatch{NetName: &s} }
	for _, s := range []string{"", "my house", "a.b"} {
		if _, err := a.applySettings(name(s)); err == nil || a.settingsView().NetName != "IHCore" {
			t.Errorf("%q accepted", s)
		}
	}
	if _, err := a.applySettings(name("Summerhouse")); err != nil {
		t.Fatal(err)
	}
	if c, err := config.Load(filepath.Join(dir, "ihc.conf")); err != nil || c.NetName != "Summerhouse" {
		t.Errorf("%v", err)
	}
}

func TestDropDefaultLogin(t *testing.T) {
	f := filepath.Join(t.TempDir(), "ihc.conf")
	for pass, want := range map[string]string{"admin": "", "a real one": "a real one"} {
		if err := os.WriteFile(f, []byte("web.user = admin\nweb.pass = "+pass+"\nmqtt.host = ha\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		dropDefaultLogin(f)
		c, err := config.Load(f)
		if err != nil || c.WebPass != want || c.SetupDone != (want != "") || c.MQTTHost != "ha" {
			t.Errorf("%s: %+v, %v", pass, c, err)
		}
	}
	dropDefaultLogin(filepath.Join(t.TempDir(), "none"))
}

func TestSSHKeyLine(t *testing.T) {
	good := "ssh-ed25519 " + strings.Repeat("A", 68)
	for _, k := range []string{good, " " + good + " me@pc \n", ""} {
		if l, err := sshKeyLine(k); err != nil || (k != "" && !strings.HasPrefix(l, "ssh-ed25519 ")) {
			t.Errorf("%q: %q, %v", k, l, err)
		}
	}
	for _, k := range []string{"hello", "ssh-ed25519", "ssh-ed25519 short", `command="sh" ` + good, good + "\n" + good,
		"-----BEGIN OPENSSH " + strings.Repeat("A", 60), "ssh-ed25519 " + strings.Repeat("$", 68)} {
		if _, err := sshKeyLine(k); err == nil {
			t.Errorf("accepted %q", k)
		}
	}
}
