// Package web is the native firmware's control-plane HTTP server: a small,
// dependency-free dashboard plus JSON APIs for operating and configuring the
// controller. It replaces the stock Java app's web UI.
//
// Access control is by connection path: a request that arrived over the USB link
// (loopback or the usb0 interface address) is served without a login, while a
// request over WiFi/LAN must pass HTTP Basic Auth. Credentials, the trusted set
// and even the listen address can be changed live (see Reconfigure) so settings
// edits never need a reboot.
//
// The page is self-contained (inline CSS/JS; the only external asset is the
// embedded front-panel photo served from /assets) so it works on a controller
// with no outside connectivity.
package web

import (
	"bytes"
	"context"
	"crypto/subtle"
	_ "embed"
	"encoding/json"
	"io"
	"log"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"ihc-fw/internal/brand"
	"ihc-fw/internal/holiday"
)

//go:embed index.html
var indexHTML string // with marks for brand.Write

//go:embed box.webp
var boxImage []byte

// Status is the controller snapshot shown on the dashboard and returned by
// GET /api/status.
type Status struct {
	Version       string    `json:"version"`
	StartedAt     time.Time `json:"started_at"`
	UptimeSeconds int64     `json:"uptime_seconds"`
	WallClock     time.Time `json:"wall_clock"`
	Serial        string    `json:"serial"` // of the controller's board, "" if unknown

	Project   string `json:"project"`
	Resources int    `json:"resources"`
	Programs  int    `json:"programs"`
	// ProjectChanged reports that the project file was changed since the start.
	ProjectChanged bool `json:"project_changed"`

	HolidayCountry string    `json:"holiday_country"`
	HolidayDays    int       `json:"holiday_days"`
	HolidayUpdated time.Time `json:"holiday_updated"`
	HolidayToday   string    `json:"holiday_today"`

	USB bool `json:"usb"` // this request came over the USB cable
}

// SettingsView is the current configuration for the UI, with secrets reduced to
// booleans so passwords are never sent to the browser.
type SettingsView struct {
	WiFiEnabled    bool   `json:"wifi_enabled"`
	WiFiSSID       string `json:"wifi_ssid"`
	WiFiPSKSet     bool   `json:"wifi_psk_set"`
	WiFiMode       string `json:"wifi_mode"`
	WiFiIP         string `json:"wifi_ip"`
	WiFiNetmask    string `json:"wifi_netmask"`
	WiFiGateway    string `json:"wifi_gateway"`
	WiFiDNS        string `json:"wifi_dns"`
	NetDisableEth0 bool   `json:"net_disable_eth0"`

	NTPEnabled bool   `json:"ntp_enabled"`
	NTPServers string `json:"ntp_servers"`

	NetName string `json:"net_name"`

	HolidayEnabled bool   `json:"holiday_enabled"`
	HolidayCountry string `json:"holiday_country"`

	MQTTEnabled       bool   `json:"mqtt_enabled"`
	MQTTAsk           bool   `json:"mqtt_ask"` // off because the settings were found in the internal memory
	MQTTHost          string `json:"mqtt_host"`
	MQTTPort          int    `json:"mqtt_port"`
	MQTTUser          string `json:"mqtt_user"`
	MQTTPassSet       bool   `json:"mqtt_pass_set"`
	MQTTTLS           bool   `json:"mqtt_tls"`
	HADiscoveryPrefix string `json:"ha_discovery_prefix"`
	HADeviceName      string `json:"ha_device_name"`

	WebAddr     string `json:"web_addr"`
	WebUser     string `json:"web_user"`
	WebPassSet  bool   `json:"web_pass_set"`
	WebLanguage string `json:"web_language"`

	LEDGreen        string `json:"led_green"`
	LEDRed          string `json:"led_red"`
	LEDBlue         string `json:"led_blue"`
	LEDOfflineHours int    `json:"led_offline_hours"`

	IODebug  bool `json:"io_debug"`
	IOSingle bool `json:"io_single"`
}

// SettingsPatch is a partial update: only non-nil fields change. A nil or empty
// password field leaves the stored password unchanged.
type SettingsPatch struct {
	WiFiEnabled    *bool   `json:"wifi_enabled"`
	WiFiSSID       *string `json:"wifi_ssid"`
	WiFiPSK        *string `json:"wifi_psk"`
	WiFiMode       *string `json:"wifi_mode"`
	WiFiIP         *string `json:"wifi_ip"`
	WiFiNetmask    *string `json:"wifi_netmask"`
	WiFiGateway    *string `json:"wifi_gateway"`
	WiFiDNS        *string `json:"wifi_dns"`
	NetDisableEth0 *bool   `json:"net_disable_eth0"`

	NetName *string `json:"net_name"`

	NTPEnabled *bool   `json:"ntp_enabled"`
	NTPServers *string `json:"ntp_servers"`

	HolidayEnabled *bool   `json:"holiday_enabled"`
	HolidayCountry *string `json:"holiday_country"`

	MQTTEnabled       *bool   `json:"mqtt_enabled"`
	MQTTHost          *string `json:"mqtt_host"`
	MQTTPort          *int    `json:"mqtt_port"`
	MQTTUser          *string `json:"mqtt_user"`
	MQTTPass          *string `json:"mqtt_pass"`
	MQTTTLS           *bool   `json:"mqtt_tls"`
	HADiscoveryPrefix *string `json:"ha_discovery_prefix"`
	HADeviceName      *string `json:"ha_device_name"`

	WebAddr     *string `json:"web_addr"`
	WebUser     *string `json:"web_user"`
	WebPass     *string `json:"web_pass"`
	WebLanguage *string `json:"web_language"`

	LEDGreen        *string `json:"led_green"`
	LEDRed          *string `json:"led_red"`
	LEDBlue         *string `json:"led_blue"`
	LEDOfflineHours *int    `json:"led_offline_hours"`

	IODebug  *bool `json:"io_debug"`
	IOSingle *bool `json:"io_single"`
}

// ApplyResult reports what a settings change did. Everything is applied live, so
// there is no "restart required"; warnings are cosmetic (e.g. a reconnect note).
type ApplyResult struct {
	Applied  []string `json:"applied"`
	Warnings []string `json:"warnings"`
}

// AdapterPatch is a partial per-adapter network update from the UI; only non-nil
// fields change. SSID/PSK apply to wlan interfaces (per-adapter WiFi); a nil or
// empty PSK keeps the stored password.
type AdapterPatch struct {
	Enabled *bool   `json:"enabled"`
	Mode    *string `json:"mode"` // dhcp | static
	IP      *string `json:"ip"`
	Netmask *string `json:"netmask"`
	Gateway *string `json:"gateway"`
	DNS     *string `json:"dns"`
	SSID    *string `json:"ssid"`
	PSK     *string `json:"psk"`
}

// RoamPatch updates a wlan adapter's roaming settings (nil = unchanged) and/or
// asks for an immediate reconnect to the strongest access point.
type RoamPatch struct {
	Enabled   *bool `json:"enabled"`
	Threshold *int  `json:"threshold"` // dBm
	Gain      *int  `json:"gain"`      // dB
	Reconnect bool  `json:"reconnect"`
}

// Options configures the server. The *Fn callbacks keep this package decoupled
// from app/config/sysstat/logbuf/netcfg.
type Options struct {
	Addr         string
	User         string
	Pass         string
	TrustedCIDRs []string
	Version      string

	Holiday         *holiday.Controller
	StatusFn        func() Status
	SettingsFn      func() SettingsView
	ApplySettingsFn func(SettingsPatch) (ApplyResult, error)
	NetworkStatusFn func() any
	MetricsFn       func() any
	LogsFn          func(level string) any
	IOEventsFn      func() any

	// Status LEDs and IHC Wireless (pairing). All optional.
	LEDStateFn       func() any
	WirelessFn       func() any
	WirelessPairFn   func(start bool) error
	WirelessNameFn   func(serial uint64, name string) error
	WirelessCtrlFn   func(serial uint64, dimming, on bool, level int) error
	WirelessRemoveFn func(serial uint64) error

	// IHC project view, download/upload and per-resource rename. All optional.
	ProjectFn       func() any                      // structured view (GET /api/project)
	ProjectRawFn    func() (string, error)          // decompressed .vis (download)
	ProjectSaveFn   func(xml string) error          // replace whole project (upload)
	ProjectRenameFn func(id int, name string) error // rename one resource or room

	// First-start guide, loading a project from the controller or a stick, SSH key.
	// All optional.
	SetupFn          func() SetupView
	SetupDoFn        func(p SetupPatch, trusted bool) error // trusted: USB, or logged in
	ProjectSourcesFn func() any                             // projects that can be loaded
	ProjectLoadFn    func(id string) error                  // store one of them
	RestartFn        func() error                           // restart the daemon; may return ErrRestartByHand
	SSHFn            func() any
	SSHSetFn         func(key string) error

	// Output control (Control tab) and Home Assistant exposure. All optional.
	OutputsFn func() any // physical outputs + on/off state
	// OutputSetFn drives one output on/off; level (percent) is for dimmers, may be nil
	OutputSetFn  func(id int, on bool, level *int) error
	HAEntitiesFn func() any                      // exposable entities + include flags
	HABlocksFn   func() any                      // variables of function blocks, the same
	HAExposeFn   func(id int, expose bool) error // include/exclude one from HA
	HAUsualFn    func() error                    // only lamps, outlets and fans
	MatterFn     func() any
	MatterDoFn   func(body []byte) error

	// Philips Hue: how it is, a request, and the search for bridges.
	HueFn     func() any
	HueDoFn   func(body []byte) error
	HueFindFn func(ctx context.Context) any
	// HuePointsFn lists what of the project can be connected with it.
	HuePointsFn func() any

	// Driver manager (loadable kernel modules). All optional.
	DriversFn             func() any                                // installed + loaded drivers (GET)
	DriverTestFn          func(name string, ko []byte) (any, error) // /tmp volatile test-load
	DriverInstallFn       func(name string) error                   // keep a tested driver (persist + autoload)
	DriverRemoveFn        func(name string) error                   // unload + park the .ko on the SD card (reversible)
	DriverRestoreFn       func(name string) error                   // move a removed driver back home
	DriverPurgeFn         func(name string) error                   // permanently delete a removed driver
	DriverUseVersionFn    func(name, id string) error               // make a stored older version the installed one
	DriverDeleteVersionFn func(name, id string) error               // delete a stored older version
	DriverLoadFn          func(name string) error                   // load a kept driver now
	DriverUnloadFn        func(name string) error                   // unload a module now
	DriverAutoloadFn      func(name string, on bool) error          // toggle load-at-boot
	DriverLibraryFn       func() any                                // kernel module library (GET)
	DriverLibLoadFn       func(name string) error                   // modprobe a library module
	DriverLibUnloadFn     func(name string) error                   // modprobe -r a library module
	DriverLibCostFn       func(name string) (any, error)            // what a copy in the internal memory takes
	DriverLibKeepFn       func(name string, on bool) error          // copy a library module to the internal memory, or remove that copy

	// Multi-adapter network. All optional.
	AdaptersFn     func() any // every interface + state (GET)
	ApplyAdapterFn func(iface string, p AdapterPatch) (ApplyResult, error)
	WifiScanFn     func(iface string) (any, error) // scan nearby WiFi networks
	WifiAPsFn      func(iface string) (any, error) // every access point (BSSID) + roaming state
	WifiRoamFn     func(iface string, p RoamPatch) (any, error)

	// Changing to the stock Java application. Optional.
	FirmwareFn       func() any            // which one is selected, what is possible (GET)
	FirmwareSwitchFn func(to string) error // "java" or "ihcd"; stops this daemon shortly after

	// The USB stick's unused room. Optional.
	StickFn     func() any
	StickGrowFn func() (any, error)

	// UpdateFn and UpdateDoFn show and control updates (JSON; see internal/app/update.go).
	UpdateFn   func() any
	UpdateDoFn func(body []byte) error

	// Installation to the internal flash. Optional.
	FlashFn   func() any              // situation, backups, running job (GET)
	FlashDoFn func(body []byte) error // start or cancel a job (POST)
}

type authConfig struct {
	user, pass string
	trusted    []*net.IPNet
}

// Server is the controller web server.
type Server struct {
	opt     Options
	start   time.Time
	handler http.Handler

	mu   sync.Mutex
	http *http.Server
	auth authConfig
	addr string

	hub *eventHub // server-sent events fan-out (live UI updates)
}

type ctxKey int

const localAddrCtxKey ctxKey = 0

// New builds the server and its routes. Call ListenAndServe to run it.
func New(opt Options) *Server {
	if opt.Addr == "" {
		opt.Addr = ":80"
	}
	s := &Server{opt: opt, start: time.Now(), addr: opt.Addr, hub: newEventHub()}
	s.auth = authConfig{user: opt.User, pass: opt.Pass, trusted: buildTrusted(opt.TrustedCIDRs)}

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
	mux.HandleFunc("/api/status", s.handleStatus)
	mux.HandleFunc("/api/settings", s.handleSettings)
	mux.HandleFunc("/api/network", s.handleNetwork)
	mux.HandleFunc("/api/metrics", s.handleMetrics)
	mux.HandleFunc("/api/logs", s.handleLogs)
	mux.HandleFunc("/api/io", s.handleIO)
	mux.HandleFunc("/api/leds", s.handleLEDs)
	mux.HandleFunc("/api/wireless", s.handleWireless)
	mux.HandleFunc("/api/wireless/pair", s.handleWirelessPair)
	mux.HandleFunc("/api/wireless/name", s.handleWirelessName)
	mux.HandleFunc("/api/wireless/control", s.handleWirelessControl)
	mux.HandleFunc("/api/wireless/remove", s.handleWirelessRemove)
	mux.HandleFunc("/api/project", s.handleProject)
	mux.HandleFunc("/api/project/download", s.handleProjectDownload)
	mux.HandleFunc("/api/project/upload", s.handleProjectUpload)
	mux.HandleFunc("/api/project/rename", s.handleProjectRename)
	mux.HandleFunc("/api/project/load", s.handleProjectLoad)
	mux.HandleFunc("/api/setup", s.handleSetup)
	mux.HandleFunc("/api/restart", s.handleRestart)
	mux.HandleFunc("/api/ssh", s.handleSSH)
	mux.HandleFunc("/api/update", s.handleUpdate)
	mux.HandleFunc("/api/outputs", s.handleOutputs)
	mux.HandleFunc("/api/outputs/set", s.handleOutputSet)
	mux.HandleFunc("/api/ha/entities", s.handleHAEntities)
	mux.HandleFunc("GET /api/ha/blocks", s.handleHABlocks)
	mux.HandleFunc("/api/ha/expose", s.handleHAExpose)
	mux.HandleFunc("/api/ha/usual", s.handleHAUsual)
	mux.HandleFunc("/api/matter", s.handleMatter)
	mux.HandleFunc("/api/hue", s.handleHue)
	mux.HandleFunc("GET /api/hue/find", s.handleHueFind)
	mux.HandleFunc("GET /api/hue/points", func(w http.ResponseWriter, _ *http.Request) { jsonFromFn(w, s.opt.HuePointsFn) })
	mux.HandleFunc("/api/drivers", s.handleDrivers)
	mux.HandleFunc("/api/drivers/upload", s.handleDriverUpload)
	mux.HandleFunc("/api/drivers/install", s.handleDriverInstall)
	mux.HandleFunc("/api/drivers/remove", s.handleDriverRemove)
	mux.HandleFunc("/api/drivers/restore", s.handleDriverRestore)
	mux.HandleFunc("/api/drivers/purge", s.handleDriverPurge)
	mux.HandleFunc("/api/drivers/use-version", s.handleDriverUseVersion)
	mux.HandleFunc("/api/drivers/delete-version", s.handleDriverDeleteVersion)
	mux.HandleFunc("/api/drivers/load", s.handleDriverLoad)
	mux.HandleFunc("/api/drivers/unload", s.handleDriverUnload)
	mux.HandleFunc("/api/drivers/autoload", s.handleDriverAutoload)
	mux.HandleFunc("/api/drivers/library", s.handleDriverLibrary)
	mux.HandleFunc("/api/drivers/library/load", s.handleDriverLibLoad)
	mux.HandleFunc("/api/drivers/library/unload", s.handleDriverLibUnload)
	mux.HandleFunc("/api/drivers/library/keep", s.handleDriverLibKeep)
	mux.HandleFunc("/api/adapters", s.handleAdapters)
	mux.HandleFunc("/api/adapters/apply", s.handleAdapterApply)
	mux.HandleFunc("/api/wifi/scan", s.handleWifiScan)
	mux.HandleFunc("/api/wifi/aps", s.handleWifiAPs)
	mux.HandleFunc("/api/wifi/roam", s.handleWifiRoam)
	mux.HandleFunc("/api/firmware", s.handleFirmware)
	mux.HandleFunc("/api/stick", s.handleStick)
	mux.HandleFunc("/api/flash", s.handleFlash)
	mux.HandleFunc("/api/events", s.handleEvents)
	mux.HandleFunc("/assets/box.webp", s.handleBoxImage)
	mux.HandleFunc("/assets/logo.svg", s.handleLogo)
	if opt.Holiday != nil {
		mux.Handle("/api/holidays/", http.StripPrefix("/api/holidays", opt.Holiday.Handler()))
	}
	mux.HandleFunc("/", s.handleHome)

	s.handler = s.withAuth(mux)
	s.http = s.newHTTPServer(opt.Addr)
	return s
}

func (s *Server) newHTTPServer(addr string) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           s.handler,
		ReadHeaderTimeout: 10 * time.Second,
		ConnContext: func(ctx context.Context, c net.Conn) context.Context {
			return context.WithValue(ctx, localAddrCtxKey, c.LocalAddr())
		},
	}
}

// Handler exposes the routed handler (for tests via httptest).
func (s *Server) Handler() http.Handler { return s.handler }

// ListenAndServe serves until the listener fails or Shutdown is called.
func (s *Server) ListenAndServe() error {
	s.mu.Lock()
	srv := s.http
	s.mu.Unlock()
	ln, err := Listen(srv.Addr)
	if err != nil {
		return err
	}
	return srv.Serve(ln)
}

// Listen opens the web pages on IPv4 only, unless the address is one of IPv6. Matter
// turns IPv6 on, and with it a controller may get an address that the whole internet can
// reach.
func Listen(addr string) (net.Listener, error) {
	if strings.HasPrefix(addr, "[") {
		return net.Listen("tcp6", addr)
	}
	return net.Listen("tcp4", addr)
}

// Shutdown gracefully stops the server.
func (s *Server) Shutdown(ctx context.Context) error {
	s.mu.Lock()
	srv := s.http
	s.mu.Unlock()
	return srv.Shutdown(ctx)
}

// Reconfigure applies new credentials / trusted CIDRs live, and relaunches the
// listener if addr changed — so web settings take effect without a restart.
func (s *Server) Reconfigure(user, pass string, trustedCIDRs []string, addr string) {
	s.mu.Lock()
	s.auth = authConfig{user: user, pass: pass, trusted: buildTrusted(trustedCIDRs)}
	addrChanged := addr != "" && addr != s.addr
	s.mu.Unlock()
	if addrChanged {
		go s.restartListener(addr)
	}
}

// restartListener binds the new address, swaps it in, then shuts the old one
// down. The triggering request has already been answered by the old listener.
func (s *Server) restartListener(addr string) {
	time.Sleep(300 * time.Millisecond) // let the response flush
	ln, err := Listen(addr)
	if err != nil {
		log.Printf("web: cannot move to %s: %v (staying on current address)", addr, err)
		return
	}
	newSrv := s.newHTTPServer(addr)
	s.mu.Lock()
	old := s.http
	s.http = newSrv
	s.addr = addr
	s.mu.Unlock()
	log.Printf("web: now listening on %s", addr)
	go func() {
		if err := newSrv.Serve(ln); err != nil && err != http.ErrServerClosed {
			log.Printf("web: listener on %s: %v", addr, err)
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = old.Shutdown(ctx)
}

func (s *Server) handleHome(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache") // revalidate: a firmware update ships a new page
	_ = brand.Write(w, indexHTML)
}

// handleBoxImage serves the embedded front-panel photo used by the dashboard's
// live "digital twin". It is static, so it is cacheable for a long time.
func (s *Server) handleBoxImage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "image/webp")
	w.Header().Set("Cache-Control", "public, max-age=604800, immutable")
	http.ServeContent(w, r, "box.webp", s.start, bytes.NewReader(boxImage))
}

// handleLogo serves the logo as the browser tab's icon.
func (s *Server) handleLogo(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "image/svg+xml")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = io.WriteString(w, brand.Logo)
}

// handleFirmware reports (GET) or changes (POST {"to":"java"}) which firmware
// controls the house.
func (s *Server) handleFirmware(w http.ResponseWriter, r *http.Request) {
	switch {
	case s.opt.FirmwareFn == nil || s.opt.FirmwareSwitchFn == nil:
		http.Error(w, "not available", http.StatusNotImplemented)
	case r.Method == http.MethodGet:
		writeJSON(w, s.opt.FirmwareFn())
	case r.Method == http.MethodPost:
		var body struct {
			To string `json:"to"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&body); err != nil {
			http.Error(w, "bad request: "+err.Error(), http.StatusBadRequest)
			return
		}
		if err := s.opt.FirmwareSwitchFn(body.To); err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		writeJSON(w, map[string]bool{"ok": true})
	default:
		http.Error(w, "GET or POST", http.StatusMethodNotAllowed)
	}
}

// handleStick reports (GET) how much of the USB stick is used and gives the data area
// the rest of it (POST).
func (s *Server) handleStick(w http.ResponseWriter, r *http.Request) {
	switch {
	case s.opt.StickFn == nil || s.opt.StickGrowFn == nil:
		http.Error(w, "not available", http.StatusNotImplemented)
	case r.Method == http.MethodGet:
		writeJSON(w, s.opt.StickFn())
	case r.Method == http.MethodPost:
		v, err := s.opt.StickGrowFn()
		if err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		writeJSON(w, v)
	default:
		http.Error(w, "GET or POST", http.StatusMethodNotAllowed)
	}
}

// handleUpdate reports (GET) or controls (POST) updates.
func (s *Server) handleUpdate(w http.ResponseWriter, r *http.Request) {
	switch {
	case s.opt.UpdateFn == nil || s.opt.UpdateDoFn == nil:
		http.Error(w, "not available", http.StatusNotImplemented)
	case r.Method == http.MethodGet:
		writeJSON(w, s.opt.UpdateFn())
	case r.Method == http.MethodPost:
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<10))
		if err == nil {
			err = s.opt.UpdateDoFn(body)
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		writeJSON(w, s.opt.UpdateFn())
	default:
		http.Error(w, "GET or POST", http.StatusMethodNotAllowed)
	}
}

// handleFlash reports (GET) or controls (POST) the installation to flash.
func (s *Server) handleFlash(w http.ResponseWriter, r *http.Request) {
	handleJob(w, r, s.opt.FlashFn, s.opt.FlashDoFn)
}

// handleMatter reports (GET) or controls (POST) the connection to apps over Matter.
func (s *Server) handleMatter(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store") // the setup code
	handleJob(w, r, s.opt.MatterFn, s.opt.MatterDoFn)
}

// handleHue reports (GET) or controls (POST) the connection to a Philips Hue Bridge.
func (s *Server) handleHue(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	handleJob(w, r, s.opt.HueFn, s.opt.HueDoFn)
}

// handleHueFind looks for bridges in the network, which takes some seconds.
func (s *Server) handleHueFind(w http.ResponseWriter, r *http.Request) {
	if s.opt.HueFindFn == nil {
		http.Error(w, "not available", http.StatusNotImplemented)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, s.opt.HueFindFn(r.Context()))
}

func handleJob(w http.ResponseWriter, r *http.Request, view func() any, do func([]byte) error) {
	switch {
	case view == nil || do == nil:
		http.Error(w, "not available", http.StatusNotImplemented)
	case r.Method == http.MethodGet:
		writeJSON(w, view())
	case r.Method == http.MethodPost:
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<14))
		if err == nil {
			err = do(body)
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		writeJSON(w, map[string]bool{"ok": true})
	default:
		http.Error(w, "GET or POST", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	var st Status
	if s.opt.StatusFn != nil {
		st = s.opt.StatusFn()
	}
	st.Version = s.opt.Version
	st.USB = contains(usbNets(), localIPFromCtx(r.Context()))
	st.StartedAt = s.start
	st.UptimeSeconds = int64(time.Since(s.start).Seconds())
	wall := st.WallClock
	if wall.IsZero() {
		wall = time.Now()
		st.WallClock = wall
	}
	if h := s.opt.Holiday; h != nil {
		if cal := h.Calendar(); cal != nil {
			st.HolidayCountry = cal.Country
			st.HolidayDays = len(cal.Days)
			st.HolidayUpdated = cal.UpdatedAt
			st.HolidayToday = cal.Name(wall)
		}
	}
	writeJSON(w, st)
}

func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		if s.opt.SettingsFn == nil {
			http.Error(w, "settings unavailable", http.StatusNotImplemented)
			return
		}
		writeJSON(w, s.opt.SettingsFn())
	case http.MethodPost:
		if s.opt.ApplySettingsFn == nil {
			http.Error(w, "settings read-only", http.StatusNotImplemented)
			return
		}
		var p SettingsPatch
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&p); err != nil {
			http.Error(w, "bad request: "+err.Error(), http.StatusBadRequest)
			return
		}
		res, err := s.opt.ApplySettingsFn(p)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, res)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleNetwork(w http.ResponseWriter, _ *http.Request) {
	jsonFromFn(w, s.opt.NetworkStatusFn)
}
func (s *Server) handleMetrics(w http.ResponseWriter, _ *http.Request) {
	jsonFromFn(w, s.opt.MetricsFn)
}
func (s *Server) handleIO(w http.ResponseWriter, _ *http.Request) {
	jsonFromFn(w, s.opt.IOEventsFn)
}
func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	if s.opt.LogsFn == nil {
		http.Error(w, "unavailable", http.StatusNotImplemented)
		return
	}
	writeJSON(w, s.opt.LogsFn(r.URL.Query().Get("level")))
}

func jsonFromFn(w http.ResponseWriter, fn func() any) {
	if fn == nil {
		http.Error(w, "unavailable", http.StatusNotImplemented)
		return
	}
	writeJSON(w, fn())
}

func (s *Server) handleLEDs(w http.ResponseWriter, _ *http.Request) {
	jsonFromFn(w, s.opt.LEDStateFn)
}

func (s *Server) handleWireless(w http.ResponseWriter, _ *http.Request) {
	jsonFromFn(w, s.opt.WirelessFn)
}

func (s *Server) handleProject(w http.ResponseWriter, _ *http.Request) {
	jsonFromFn(w, s.opt.ProjectFn)
}

// handleProjectDownload serves the decompressed project as a downloadable .vis
// file (the plain utcs_project XML, in its original ISO-8859-1 encoding).
func (s *Server) handleProjectDownload(w http.ResponseWriter, _ *http.Request) {
	if s.opt.ProjectRawFn == nil {
		http.Error(w, "unavailable", http.StatusNotImplemented)
		return
	}
	xml, err := s.opt.ProjectRawFn()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/xml; charset=iso-8859-1")
	w.Header().Set("Content-Disposition", `attachment; filename="ihcproject.vis"`)
	_, _ = w.Write([]byte(xml))
}

// handleProjectUpload replaces the whole project with an uploaded .vis file (raw
// request body). The callback validates, backs up and stores it; it takes effect
// when the daemon restarts (/api/restart).
func (s *Server) handleProjectUpload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.opt.ProjectSaveFn == nil {
		http.Error(w, "project read-only", http.StatusNotImplemented)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 16<<20)) // 16 MB cap
	if err != nil {
		http.Error(w, "read: "+err.Error(), http.StatusBadRequest)
		return
	}
	if err := s.opt.ProjectSaveFn(string(body)); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, map[string]any{"ok": true, "restart_required": true})
}

// handleProjectRename renames one resource or room (by decimal id) in the stored .vis.
// The edit is saved to the file and applies on the next restart.
func (s *Server) handleProjectRename(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		ID   int    `json:"id"`
		Name string `json:"name"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	if s.opt.ProjectRenameFn == nil {
		http.Error(w, "project read-only", http.StatusNotImplemented)
		return
	}
	if err := s.opt.ProjectRenameFn(body.ID, body.Name); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, map[string]any{"ok": true, "restart_required": true})
}

func (s *Server) handleOutputs(w http.ResponseWriter, _ *http.Request) {
	jsonFromFn(w, s.opt.OutputsFn)
}

// handleOutputSet drives one physical output on or off.
func (s *Server) handleOutputSet(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		ID    int   `json:"id"`
		On    *bool `json:"on"`
		Level *int  `json:"level"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	if body.On == nil && body.Level != nil {
		on := *body.Level > 0
		body.On = &on
	}
	if s.opt.OutputSetFn == nil {
		http.Error(w, "unavailable", http.StatusNotImplemented)
		return
	}
	if body.On == nil {
		http.Error(w, "missing 'on'", http.StatusBadRequest)
		return
	}
	if err := s.opt.OutputSetFn(body.ID, *body.On, body.Level); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, map[string]any{"ok": true, "id": body.ID, "on": *body.On})
}

func (s *Server) handleHAEntities(w http.ResponseWriter, _ *http.Request) {
	jsonFromFn(w, s.opt.HAEntitiesFn)
}

func (s *Server) handleHABlocks(w http.ResponseWriter, _ *http.Request) {
	jsonFromFn(w, s.opt.HABlocksFn)
}

// handleHAExpose includes or excludes one entity from Home Assistant.
func (s *Server) handleHAExpose(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		ID     int   `json:"id"`
		Expose *bool `json:"expose"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	if s.opt.HAExposeFn == nil {
		http.Error(w, "unavailable", http.StatusNotImplemented)
		return
	}
	if body.Expose == nil {
		http.Error(w, "missing 'expose'", http.StatusBadRequest)
		return
	}
	if err := s.opt.HAExposeFn(body.ID, *body.Expose); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, map[string]any{"ok": true, "id": body.ID, "expose": *body.Expose})
}

func (s *Server) handleHAUsual(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.opt.HAUsualFn == nil {
		http.Error(w, "unavailable", http.StatusNotImplemented)
		return
	}
	if err := s.opt.HAUsualFn(); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) handleDrivers(w http.ResponseWriter, _ *http.Request) {
	jsonFromFn(w, s.opt.DriversFn)
}

// handleDriverUpload receives a raw .ko body (?name=<file>) and safety-tests it by
// loading it from /tmp (volatile): the test result (loaded? + insmod/dmesg output)
// is returned. Nothing is persisted here — the client calls install to keep it.
func (s *Server) handleDriverUpload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.opt.DriverTestFn == nil {
		http.Error(w, "unavailable", http.StatusNotImplemented)
		return
	}
	name := r.URL.Query().Get("name")
	if name == "" {
		http.Error(w, "missing 'name'", http.StatusBadRequest)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 8<<20)) // 8 MB cap
	if err != nil {
		http.Error(w, "read: "+err.Error(), http.StatusBadRequest)
		return
	}
	res, err := s.opt.DriverTestFn(name, body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, res)
}

func (s *Server) handleDriverInstall(w http.ResponseWriter, r *http.Request) {
	s.driverAction(w, r, s.opt.DriverInstallFn)
}
func (s *Server) handleDriverRemove(w http.ResponseWriter, r *http.Request) {
	s.driverAction(w, r, s.opt.DriverRemoveFn)
}
func (s *Server) handleDriverRestore(w http.ResponseWriter, r *http.Request) {
	s.driverAction(w, r, s.opt.DriverRestoreFn)
}
func (s *Server) handleDriverPurge(w http.ResponseWriter, r *http.Request) {
	s.driverAction(w, r, s.opt.DriverPurgeFn)
}
func (s *Server) handleDriverLoad(w http.ResponseWriter, r *http.Request) {
	s.driverAction(w, r, s.opt.DriverLoadFn)
}
func (s *Server) handleDriverUnload(w http.ResponseWriter, r *http.Request) {
	s.driverAction(w, r, s.opt.DriverUnloadFn)
}

func (s *Server) handleDriverUseVersion(w http.ResponseWriter, r *http.Request) {
	s.driverVersionAction(w, r, s.opt.DriverUseVersionFn)
}
func (s *Server) handleDriverDeleteVersion(w http.ResponseWriter, r *http.Request) {
	s.driverVersionAction(w, r, s.opt.DriverDeleteVersionFn)
}

// driverVersionAction runs an operation on one stored version of a driver
// ({"name","id"}) and returns the refreshed list.
func (s *Server) driverVersionAction(w http.ResponseWriter, r *http.Request, fn func(name, id string) error) {
	var body struct {
		Name string `json:"name"`
		ID   string `json:"id"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	if fn == nil {
		http.Error(w, "unavailable", http.StatusNotImplemented)
		return
	}
	if body.Name == "" || body.ID == "" {
		http.Error(w, "missing 'name' or 'id'", http.StatusBadRequest)
		return
	}
	if err := fn(body.Name, body.ID); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	jsonFromFn(w, s.opt.DriversFn)
}

// driverAction runs a name-keyed driver operation and returns the refreshed list.
func (s *Server) driverAction(w http.ResponseWriter, r *http.Request, fn func(string) error) {
	var body struct {
		Name string `json:"name"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	if fn == nil {
		http.Error(w, "unavailable", http.StatusNotImplemented)
		return
	}
	if body.Name == "" {
		http.Error(w, "missing 'name'", http.StatusBadRequest)
		return
	}
	if err := fn(body.Name); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	jsonFromFn(w, s.opt.DriversFn)
}

// handleDriverLibrary lists the kernel module library (the optional drivers).
func (s *Server) handleDriverLibrary(w http.ResponseWriter, _ *http.Request) {
	jsonFromFn(w, s.opt.DriverLibraryFn)
}

func (s *Server) handleDriverLibLoad(w http.ResponseWriter, r *http.Request) {
	s.libAction(w, r, s.opt.DriverLibLoadFn)
}
func (s *Server) handleDriverLibUnload(w http.ResponseWriter, r *http.Request) {
	s.libAction(w, r, s.opt.DriverLibUnloadFn)
}

// handleDriverLibKeep tells what a copy of a driver in the internal memory takes
// (GET ?name=), makes it or removes it (POST name, on).
func (s *Server) handleDriverLibKeep(w http.ResponseWriter, r *http.Request) {
	if s.opt.DriverLibCostFn == nil || s.opt.DriverLibKeepFn == nil {
		http.Error(w, "unavailable", http.StatusNotImplemented)
		return
	}
	if r.Method == http.MethodGet {
		c, err := s.opt.DriverLibCostFn(r.URL.Query().Get("name"))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, c)
		return
	}
	var body struct {
		Name string `json:"name"`
		On   *bool  `json:"on"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	if body.Name == "" || body.On == nil {
		http.Error(w, "missing 'name' or 'on'", http.StatusBadRequest)
		return
	}
	if err := s.opt.DriverLibKeepFn(body.Name, *body.On); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	jsonFromFn(w, s.opt.DriverLibraryFn)
}

// libAction runs a name-keyed library operation and returns the refreshed library.
func (s *Server) libAction(w http.ResponseWriter, r *http.Request, fn func(string) error) {
	var body struct {
		Name string `json:"name"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	if fn == nil {
		http.Error(w, "unavailable", http.StatusNotImplemented)
		return
	}
	if body.Name == "" {
		http.Error(w, "missing 'name'", http.StatusBadRequest)
		return
	}
	if err := fn(body.Name); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	jsonFromFn(w, s.opt.DriverLibraryFn)
}

// handleDriverAutoload toggles whether a kept driver loads at boot.
func (s *Server) handleDriverAutoload(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
		On   *bool  `json:"on"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	if s.opt.DriverAutoloadFn == nil {
		http.Error(w, "unavailable", http.StatusNotImplemented)
		return
	}
	if body.Name == "" {
		http.Error(w, "missing 'name'", http.StatusBadRequest)
		return
	}
	if body.On == nil {
		http.Error(w, "missing 'on'", http.StatusBadRequest)
		return
	}
	if err := s.opt.DriverAutoloadFn(body.Name, *body.On); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	jsonFromFn(w, s.opt.DriversFn)
}

func (s *Server) handleAdapters(w http.ResponseWriter, _ *http.Request) {
	jsonFromFn(w, s.opt.AdaptersFn)
}

// handleWifiScan lists nearby WiFi networks for a wlan interface (?iface=).
func (s *Server) handleWifiScan(w http.ResponseWriter, r *http.Request) {
	if s.opt.WifiScanFn == nil {
		http.Error(w, "unavailable", http.StatusNotImplemented)
		return
	}
	iface := r.URL.Query().Get("iface")
	res, err := s.opt.WifiScanFn(iface)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, res)
}

// handleWifiAPs lists every access point a wlan interface sees (?iface=) with
// the roaming settings/state.
func (s *Server) handleWifiAPs(w http.ResponseWriter, r *http.Request) {
	if s.opt.WifiAPsFn == nil {
		http.Error(w, "unavailable", http.StatusNotImplemented)
		return
	}
	res, err := s.opt.WifiAPsFn(r.URL.Query().Get("iface"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, res)
}

// handleWifiRoam saves roaming settings and/or starts a reconnect (POST).
func (s *Server) handleWifiRoam(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Iface string `json:"iface"`
		RoamPatch
	}
	if !decodeBody(w, r, &body) {
		return
	}
	if s.opt.WifiRoamFn == nil {
		http.Error(w, "unavailable", http.StatusNotImplemented)
		return
	}
	res, err := s.opt.WifiRoamFn(body.Iface, body.RoamPatch)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, res)
}

// handleAdapterApply saves and applies one adapter's config, returning what changed.
func (s *Server) handleAdapterApply(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Iface string `json:"iface"`
		AdapterPatch
	}
	if !decodeBody(w, r, &body) {
		return
	}
	if s.opt.ApplyAdapterFn == nil {
		http.Error(w, "unavailable", http.StatusNotImplemented)
		return
	}
	if body.Iface == "" {
		http.Error(w, "missing 'iface'", http.StatusBadRequest)
		return
	}
	res, err := s.opt.ApplyAdapterFn(body.Iface, body.AdapterPatch)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, res)
}

func (s *Server) handleWirelessPair(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Action string `json:"action"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	if s.opt.WirelessPairFn == nil {
		http.Error(w, "unavailable", http.StatusNotImplemented)
		return
	}
	if err := s.opt.WirelessPairFn(body.Action != "stop"); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	jsonFromFn(w, s.opt.WirelessFn)
}

func (s *Server) handleWirelessName(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Serial string `json:"serial"`
		Name   string `json:"name"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	serial, ok := parseSerial(w, body.Serial)
	if !ok {
		return
	}
	if s.opt.WirelessNameFn == nil {
		http.Error(w, "unavailable", http.StatusNotImplemented)
		return
	}
	if err := s.opt.WirelessNameFn(serial, body.Name); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	jsonFromFn(w, s.opt.WirelessFn)
}

func (s *Server) handleWirelessControl(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Serial string `json:"serial"`
		On     *bool  `json:"on"`
		Level  *int   `json:"level"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	serial, ok := parseSerial(w, body.Serial)
	if !ok {
		return
	}
	if s.opt.WirelessCtrlFn == nil {
		http.Error(w, "unavailable", http.StatusNotImplemented)
		return
	}
	var err error
	if body.Level != nil {
		err = s.opt.WirelessCtrlFn(serial, true, false, *body.Level)
	} else {
		on := body.On != nil && *body.On
		err = s.opt.WirelessCtrlFn(serial, false, on, 0)
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

func (s *Server) handleWirelessRemove(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Serial string `json:"serial"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	serial, ok := parseSerial(w, body.Serial)
	if !ok {
		return
	}
	if s.opt.WirelessRemoveFn == nil {
		http.Error(w, "unavailable", http.StatusNotImplemented)
		return
	}
	if err := s.opt.WirelessRemoveFn(serial); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	jsonFromFn(w, s.opt.WirelessFn)
}

// decodeBody reads a small JSON request body; it writes an error and returns
// false on failure. A POST is required.
func decodeBody(w http.ResponseWriter, r *http.Request, v any) bool {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return false
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(v); err != nil {
		http.Error(w, "bad request: "+err.Error(), http.StatusBadRequest)
		return false
	}
	return true
}

func parseSerial(w http.ResponseWriter, s string) (uint64, bool) {
	v, err := strconv.ParseUint(s, 16, 64)
	if err != nil {
		http.Error(w, "bad serial", http.StatusBadRequest)
		return 0, false
	}
	return v, true
}

// withAuth serves USB/loopback clients without a login and requires HTTP Basic
// Auth for everyone else.
func (s *Server) withAuth(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.trusted(localIPFromCtx(r.Context())) {
			h.ServeHTTP(w, r)
			return
		}
		s.mu.Lock()
		a := s.auth
		s.mu.Unlock()
		if a.user == "" || a.pass == "" { // no password chosen yet
			if s.openForSetup(r) {
				h.ServeHTTP(w, r)
				return
			}
			http.Error(w, "choose a password in the web interface first (always possible over the USB connection)", http.StatusForbidden)
			return
		}
		u, p, ok := r.BasicAuth()
		userOK := subtle.ConstantTimeCompare([]byte(u), []byte(a.user)) == 1
		passOK := subtle.ConstantTimeCompare([]byte(p), []byte(a.pass)) == 1
		if !ok || !userOK || !passOK {
			// Not the product name: browsers file the saved password under this.
			w.Header().Set("WWW-Authenticate", `Basic realm="IHC Controller"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		h.ServeHTTP(w, r)
	})
}

// trusted reports whether a request on local IP may skip authentication
// (loopback, the usb0 interface, or a configured CIDR).
func (s *Server) trusted(ip net.IP) bool {
	if ip == nil {
		return false
	}
	if ip.IsLoopback() {
		return true
	}
	s.mu.Lock()
	nets := s.auth.trusted
	s.mu.Unlock()
	return contains(nets, ip)
}

func contains(nets []*net.IPNet, ip net.IP) bool {
	for _, n := range nets {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

func localIPFromCtx(ctx context.Context) net.IP {
	a, ok := ctx.Value(localAddrCtxKey).(net.Addr)
	if !ok || a == nil {
		return nil
	}
	if ta, ok := a.(*net.TCPAddr); ok {
		return ta.IP
	}
	host, _, err := net.SplitHostPort(a.String())
	if err != nil {
		return net.ParseIP(a.String())
	}
	return net.ParseIP(host)
}

// usbNets are the controller's own addresses on the USB cable. A variable for tests.
var usbNets = func() []*net.IPNet {
	var out []*net.IPNet
	if ifi, err := net.InterfaceByName("usb0"); err == nil {
		if addrs, err := ifi.Addrs(); err == nil {
			for _, a := range addrs {
				if ipn, ok := a.(*net.IPNet); ok {
					bits := 32
					if ipn.IP.To4() == nil {
						bits = 128
					}
					out = append(out, &net.IPNet{IP: ipn.IP, Mask: net.CIDRMask(bits, bits)})
				}
			}
		}
	}
	return out
}

// buildTrusted builds the no-auth network set: the usb0 interface addresses plus
// any configured CIDRs. Loopback is always trusted (handled in trusted()).
func buildTrusted(cidrs []string) []*net.IPNet {
	out := usbNets()
	for _, c := range cidrs {
		if _, n, err := net.ParseCIDR(c); err == nil {
			out = append(out, n)
		}
	}
	return out
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(v)
}
