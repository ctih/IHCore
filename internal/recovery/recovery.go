// Package recovery is a tiny, self-contained HTTP control plane for switching
// the controller between the custom firmware (ihcd) and the stock LK IHC Java
// app. It runs in BOTH modes (launched by the boot switcher), so there is always
// a way back to custom firmware without SSH or the custom firmware running.
//
// It deliberately does the absolute minimum: read/write a few flag files in the
// storage dir and reboot. It never holds the watchdog and never touches hardware.
//
// Flags (presence-based, in the storage dir):
//
//	autostart.enabled   sticky: boot custom firmware
//	boot-stock-once     one-shot: boot stock this once, then auto-return to custom
//	.bootcount          crash-loop guard counter (managed by switcher + ihcd)
package recovery

import (
	"html/template"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"ihc-fw/internal/brand"
)

const (
	FlagAutostart = "autostart.enabled"
	FlagStockOnce = "boot-stock-once"
	FileBootCount = ".bootcount"
)

// Server is the recovery control plane.
type Server struct {
	Storage      string // controller storage dir (where the flags live)
	Addr         string // listen address, e.g. ":8099"
	FirmwarePort string // web UI port to probe for readiness (default "80"; custom dashboard or stock web UI)
}

// State is what the page renders.
type State struct {
	RunningCustom bool // is ihcd running right now
	Autostart     bool // autostart.enabled present
	StockOnce     bool // boot-stock-once pending
}

func (s *Server) state() State {
	return State{
		RunningCustom: ihcdRunning(),
		Autostart:     s.has(FlagAutostart),
		StockOnce:     s.has(FlagStockOnce),
	}
}

func (s *Server) has(name string) bool {
	_, err := os.Stat(filepath.Join(s.Storage, name))
	return err == nil
}

// writeFlag creates an empty flag file and fsyncs the directory so it survives a
// power cut / watchdog reboot (the crash-loop guard depends on this durability).
func (s *Server) writeFlag(name string) error {
	p := filepath.Join(s.Storage, name)
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	f.Close()
	return fsyncDir(s.Storage)
}

func (s *Server) removeFlag(name string) error {
	if err := os.Remove(filepath.Join(s.Storage, name)); err != nil && !os.IsNotExist(err) {
		return err
	}
	return fsyncDir(s.Storage)
}

// Handler returns the HTTP routes (exposed for testing without a live listener).
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.handleIndex)
	mux.HandleFunc("/switch", s.handleSwitch)
	mux.HandleFunc("/fwstatus", s.handleFwStatus)
	return mux
}

// handleFwStatus reports whether the web UI on :80 is accepting requests yet.
// The page polls this (same-origin) to gate the "Open web interface" button,
// because whichever firmware is booting takes longer to come up than this
// recovery helper does. Checked server-side to avoid cross-origin fetch limits.
func (s *Server) handleFwStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if s.webUp() {
		_, _ = w.Write([]byte(`{"up":true}`))
	} else {
		_, _ = w.Write([]byte(`{"up":false}`))
	}
}

// webUp reports whether SOMETHING is serving HTTP on the web UI port (:80). True
// in BOTH modes — the custom ihcd dashboard and the stock LK Java landing page
// both answer there — so the "Open web interface" button works either way; false
// only while nothing is bound yet (early boot). Any HTTP response counts as up;
// we don't care about the status code, only that a server answered.
func (s *Server) webUp() bool {
	port := s.FirmwarePort
	if port == "" {
		port = "80"
	}
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get("http://127.0.0.1:" + port + "/")
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return true
}

// Serve binds Addr and blocks. It never returns nil.
func (s *Server) Serve() error {
	srv := &http.Server{
		Addr:              s.Addr,
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	ln, err := net.Listen("tcp4", s.Addr) // no login here: nothing that the internet could reach over IPv6
	if err != nil {
		return err
	}
	return srv.Serve(ln)
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = pageTmpl.Execute(w, s.state())
}

// handleSwitch applies a transition then reboots. Form field "to" is one of:
// custom | stock | stock-once. GET is rejected so a stray link can't reboot.
func (s *Server) handleSwitch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST required", http.StatusMethodNotAllowed)
		return
	}
	var action, msg string
	switch r.FormValue("to") {
	case "custom":
		s.removeFlag(FlagStockOnce)
		s.removeFlag(FileBootCount) // reset crash-loop guard for a deliberate switch
		if err := s.writeFlag(FlagAutostart); err != nil {
			http.Error(w, "could not set flag: "+err.Error(), 500)
			return
		}
		action, msg = "custom", "Switching to "+brand.Name+"."
	case "stock":
		if err := s.removeFlag(FlagAutostart); err != nil {
			http.Error(w, "could not clear flag: "+err.Error(), 500)
			return
		}
		s.removeFlag(FlagStockOnce)
		action, msg = "stock", "Staying on stock firmware (autostart disabled)."
	case "stock-once":
		if err := s.writeFlag(FlagStockOnce); err != nil {
			http.Error(w, "could not set flag: "+err.Error(), 500)
			return
		}
		action, msg = "stock-once", "Booting stock firmware once; next reboot returns to custom."
	default:
		http.Error(w, "unknown action", http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = rebootTmpl.Execute(w, map[string]string{"action": action, "msg": msg})
	// Reboot shortly after the response is flushed.
	go func() { time.Sleep(1500 * time.Millisecond); _ = sysReboot() }()
}

var pageTmpl = template.Must(template.New("p").Parse(brand.Fill(pageHTML)))
var rebootTmpl = template.Must(template.New("r").Parse(rebootHTML))
