package app

import (
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"time"
	"unicode"

	"ihc-fw/internal/config"
	"ihc-fw/internal/flashinst"
	"ihc-fw/internal/project"
	"ihc-fw/internal/projsrc"
	"ihc-fw/internal/stockjava"
	"ihc-fw/internal/web"
)

// Starting without a project, the first-start guide, and loading another project.

// Import states.
const (
	importRunning = "running"
	importFailed  = "failed" // Error says why
	importNone    = "none"   // there is nothing to import
	importDone    = "done"   // the daemon restarts with it
)

type importState struct {
	state       string // "" = not started: there is a project
	err         string
	done, total int64
}

// ImportProject fetches the stock system's project and settings from the internal
// flash and restarts the daemon with them. For a start without any project; it
// returns at once.
func (a *App) ImportProject() {
	a.setImport(func(s *importState) { *s = importState{state: importRunning} })
	go func() {
		log.Print("project: none yet, reading the internal memory")
		err := a.sources.ImportStock(a.storage, a.importProgress, checkProject, importedConf)
		switch {
		case errors.Is(err, projsrc.ErrNoStock), errors.Is(err, projsrc.ErrNoProject):
			log.Printf("project: %v", err)
			a.setImport(func(s *importState) { *s = importState{state: importNone} })
			return
		case err != nil:
			log.Printf("project: %v", err)
			a.setImport(func(s *importState) { *s = importState{state: importFailed, err: err.Error()} })
			return
		}
		log.Print("project: copied from the internal memory")
		a.setImport(func(s *importState) { s.state = importDone })
		if err := a.restart(); err != nil {
			log.Printf("project: restart: %v", err)
		}
	}()
}

// importedConf goes through the settings of an earlier version that come along with
// the project. The login everybody knows is dropped: the guide then asks for a real
// one. Home Assistant stays off until the user turns it on: the settings may be a
// copy of those of a controller in use, and two of them would both report and
// switch the same lights.
func importedConf(b []byte) []byte {
	c, err := config.Parse(b)
	if err != nil {
		log.Printf("project: settings left out: %v", err)
		return nil
	}
	if c.WebPass == "admin" {
		c.WebPass, c.SetupDone = "", false
	}
	if c.HasMQTT() {
		c.MQTTEnabled, c.MQTTAsk = false, true
	}
	return c.Bytes()
}

func (a *App) setImport(fn func(*importState)) {
	a.importMu.Lock()
	defer a.importMu.Unlock()
	fn(&a.imported)
}

func (a *App) importProgress(done, total int64) {
	a.setImport(func(s *importState) { s.done, s.total = done, total })
}

// ProjectError tells the web page why the stored project could not be used.
func (a *App) ProjectError(err error) {
	a.setImport(func(s *importState) { *s = importState{state: importFailed, err: err.Error()} })
}

func checkProject(xml []byte) error {
	_, err := parseProject(string(xml))
	return err
}

var errNothing = errors.New("not a usable IHC project: it has no inputs or outputs")

func parseProject(xml string) (*project.Project, error) {
	p, err := project.Parse(strings.NewReader(xml))
	if err != nil {
		return nil, fmt.Errorf("not a valid IHC project: %w", err)
	}
	if len(p.Resources) == 0 {
		return nil, errNothing
	}
	return p, nil
}

// restart restarts the daemon, if this system can do that.
func (a *App) restart() error {
	if a.restartFn == nil {
		return web.ErrRestartByHand
	}
	if j := a.flash.Job(); j != nil && j.State == "running" {
		return flashinst.ErrBusy
	}
	return a.restartFn()
}

// restartDaemon is the restart on the 6.18 system: a script that outlives us.
func restartDaemon() error {
	if _, err := os.Stat(stockjava.DaemonCmd); err != nil {
		return web.ErrRestartByHand
	}
	return stockjava.StartDetached(stockjava.DaemonCmd, "restart")
}

// projectLoad replaces the project with one of projectSources.
func (a *App) projectLoad(id string) error {
	if !a.loadMu.TryLock() {
		return errors.New("a project is already being loaded")
	}
	defer a.loadMu.Unlock()
	xml, err := a.sources.Read(id, a.importProgress)
	if err != nil {
		return err
	}
	return a.projectSave(string(xml))
}

// ---- the guide -------------------------------------------------------------

func (a *App) setupView() web.SetupView {
	a.mu.Lock()
	v := web.SetupView{Done: a.cfg.SetupDone && a.cfg.WebPass != "", PasswordSet: a.cfg.WebPass != "", User: a.cfg.WebUser, Language: a.cfg.WebLanguage,
		Stick: a.flash.Sys.BootedFrom != nil && a.flash.Sys.BootedFrom() == "usb"}
	a.mu.Unlock()
	a.importMu.Lock()
	defer a.importMu.Unlock()
	v.Project = web.SetupProject{Loaded: len(a.proj.Resources) > 0, Name: a.proj.Customer, Resources: len(a.proj.Resources),
		Import: a.imported.state, Error: a.imported.err, Done: a.imported.done, Total: a.imported.total}
	return v
}

// minPassword is the least number of characters of a web password.
const minPassword = 8

func (a *App) setupDo(p web.SetupPatch, trusted bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	c := *a.cfg
	if p.Password != nil {
		// Somebody else in the network may have been first.
		if c.WebPass != "" && !trusted {
			return errors.New("a password has already been chosen")
		}
		if err := checkLogin(p.User, *p.Password); err != nil {
			return err
		}
		c.WebUser, c.WebPass = p.User, *p.Password
	}
	if p.Language == "en" || p.Language == "da" {
		c.WebLanguage = p.Language
	}
	if p.Done {
		if c.WebPass == "" {
			return errors.New("choose a password first")
		}
		c.SetupDone = true
	}
	if a.cfgPath != "" {
		if err := c.Save(a.cfgPath); err != nil {
			return fmt.Errorf("save settings: %w", err)
		}
	}
	*a.cfg = c
	a.web.Reconfigure(c.WebUser, c.WebPass, c.TrustedCIDRList(), "")
	return nil
}

func checkLogin(user, pass string) error {
	bad := func(s string) bool {
		return s != strings.TrimSpace(s) || strings.IndexFunc(s, unicode.IsControl) >= 0
	}
	switch {
	case user == "" || strings.Contains(user, ":") || bad(user):
		return errors.New("choose a user name without spaces at the ends and without a colon")
	case len([]rune(pass)) < minPassword:
		return fmt.Errorf("the password must have at least %d characters", minPassword)
	case bad(pass):
		return errors.New("the password cannot begin or end with a space")
	}
	return nil
}

// checkWebPatch holds a login changed under System to the same rules. An unchanged
// one may be older than the rules.
func checkWebPatch(c *config.Config, p web.SettingsPatch) error {
	user, pass := c.WebUser, strings.Repeat("x", minPassword)
	if p.WebUser != nil {
		user = *p.WebUser
	}
	changed := user != c.WebUser
	if p.WebPass != nil && *p.WebPass != "" && *p.WebPass != c.WebPass {
		pass, changed = *p.WebPass, true
	}
	if !changed {
		return nil
	}
	return checkLogin(user, pass)
}

// ---- SSH key ----------------------------------------------------------------

const (
	sshKept = "/mnt/fsuser-1/ihc/ssh/authorized_keys" // /init installs it at every start
	sshUsed = "/root/.ssh/authorized_keys"
)

func sshSupported() bool {
	_, err := os.Stat(stockjava.DaemonCmd) // 6.18: the stock system has its own SSH
	return err == nil
}

func (a *App) sshView() any {
	b, _ := os.ReadFile(sshUsed)
	keys := []string{}
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Fields(l); len(f) >= 2 {
			name := f[0]
			if len(f) > 2 {
				name += " " + strings.Join(f[2:], " ")
			}
			keys = append(keys, name)
		}
	}
	return map[string]any{"supported": sshSupported(), "keys": keys}
}

// sshSet replaces the allowed key; "" removes it.
func (a *App) sshSet(key string) error {
	if !sshSupported() {
		return errors.New("not on this system")
	}
	line, err := sshKeyLine(key)
	if err != nil {
		return err
	}
	for _, f := range []string{sshKept, sshUsed} {
		if err := os.MkdirAll(f[:strings.LastIndexByte(f, '/')], 0o700); err != nil {
			return err
		}
		if err := writeSync(f, []byte(line)); err != nil {
			return err
		}
		if err := os.Chmod(f, 0o600); err != nil {
			return err
		}
	}
	return nil
}

// sshKeyLine checks one public key: type, base64 and an optional comment. Options
// in front of the type are not accepted.
func sshKeyLine(key string) (string, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return "", nil
	}
	bad := errors.New("this is not an SSH public key (one line that starts with ssh-ed25519, ssh-rsa or ecdsa-sha2)")
	if strings.ContainsAny(key, "\r\n") {
		return "", bad
	}
	f := strings.Fields(key)
	if len(f) < 2 || len(f[1]) < 40 || len(key) > 4096 {
		return "", bad
	}
	switch f[0] {
	case "ssh-ed25519", "ssh-rsa", "ecdsa-sha2-nistp256", "ecdsa-sha2-nistp384", "ecdsa-sha2-nistp521":
	default:
		return "", bad
	}
	if strings.Trim(f[1], "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/=") != "" {
		return "", bad
	}
	return key + "\n", nil
}

// sourcesTimeout is how long the page waits for the files on slow sticks.
const sourcesTimeout = 20 * time.Second

func (a *App) projectSources() any {
	got := make(chan []projsrc.Source, 1)
	go func() { got <- a.sources.List() }()
	select {
	case l := <-got:
		return l
	case <-time.After(sourcesTimeout):
		return []projsrc.Source{}
	}
}
