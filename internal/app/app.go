// Package app assembles the native firmware's control plane from its parts: the
// logic engine + hardware runtime, the holiday calendar, the web dashboard and
// the MQTT/Home Assistant northbound. The daemon (cmd/ihcd) opens the drivers and
// hands them here; tests build it with a mock driver and the servers disabled.
package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"ihc-fw/internal/config"
	"ihc-fw/internal/driver"
	"ihc-fw/internal/fblib"
	"ihc-fw/internal/flashinst"
	"ihc-fw/internal/ha"
	"ihc-fw/internal/holiday"
	"ihc-fw/internal/kmod"
	"ihc-fw/internal/logbuf"
	"ihc-fw/internal/mqtt"
	"ihc-fw/internal/netcfg"
	"ihc-fw/internal/northbound"
	"ihc-fw/internal/ntp"
	"ihc-fw/internal/project"
	"ihc-fw/internal/projsrc"
	"ihc-fw/internal/runtime"
	"ihc-fw/internal/stick"
	"ihc-fw/internal/stockjava"
	"ihc-fw/internal/sysstat"
	"ihc-fw/internal/web"
)

const (
	ntpResyncInterval = 6 * time.Hour
	ntpRetryInterval  = 30 * time.Second
	ntpQueryTimeout   = 10 * time.Second
)

// App is the assembled control plane.
type App struct {
	// Controller is set by the daemon on the box: the link supervisor may then
	// configure any network adapter that appears, and a healthy boot resets
	// U-Boot's bootfail. Off in tests and host tools.
	Controller bool

	// Wired is the wired I/O board's adapter, nil if there is none. Set it before
	// Start.
	Wired Wired

	// Dimmers is the master of the RS485 line, nil if there is none. Set it before
	// Start.
	Dimmers Dimmers

	// Restarted tells that the daemon ran before since the controller was switched
	// on: outputs stay as they are. Set it before Start.
	Restarted bool

	mu      sync.Mutex // guards cfg, mq, stopNTP
	cfg     *config.Config
	cfgPath string
	proj    *project.Project
	storage string

	projMu           sync.Mutex // guards the project file and its versions
	startRev, nowRev string     // of the project file: at the start, and now
	projKnown        struct {   // what is wrong in the project of revision rev, and was before
		rev  string
		list []project.Problem
	}
	blocks fblib.Library

	version string

	rt      *runtime.Runtime
	holiday *holiday.Controller
	web     *web.Server
	mq      *mqtt.Client
	nb      *northbound.Bridge

	out   driver.OutputDriver // tapped output, for manual wireless-device control
	wl    Wireless            // RF pairing control (nil when no radio)
	wlReg *wlRegistry

	flash       *flashinst.Installer // installation to the internal flash
	drv         *kmod.Manager        // loadable kernel-module (driver) manager
	netAdapters *netcfg.AdapterStore // per-adapter network config registry

	led      *ledState
	ledStop  chan struct{}
	wlStop   chan struct{}
	roamStop chan struct{}
	mqttStop chan struct{}
	mqttKick chan struct{} // wakes the MQTT supervisor after a settings change
	mqLink   *mqttLink     // the HA bridge's publisher (swapped on reconnect)
	mqEpoch  int           // counts the changes of the MQTT settings
	matter   matterLink
	hue      hueLink

	live map[string]*liveView // pages that show the logic live (only for the engine's goroutine)

	roam     roamer               // WiFi roaming state (roam.go)
	usbReset map[string]time.Time // last USB reset per WiFi adapter (link supervisor only)
	wifiMu   sync.Mutex           // serializes WiFi (re)connects: UI apply, boot, roaming
	clockOK  bool                 // set true after the first successful NTP sync (drives the health LED)

	// Starting without a project, loading another one (setup.go).
	sources   *projsrc.Finder
	stick     stick.Grower
	upd       updates      // guarded by mu
	restartFn func() error // restarts the daemon, nil = not possible
	importMu  sync.Mutex   // guards imported
	imported  importState
	loadMu    sync.Mutex // one project load at a time

	logRing *logbuf.Ring
	ioRec   *logbuf.IORecorder
	sampler *sysstat.Sampler

	stopNTP    chan struct{}
	statesStop chan struct{}
}

// Wired is what the app sets on the wired I/O adapter.
type Wired interface {
	SetSingle(on bool) // send only the output that changes
}

// ioWait is how long the project's logic waits for the wired board's states. A
// board that does not answer is reset once in this time.
const ioWait = 10 * time.Second

// Build wires the engine (from the project) to the drivers and constructs the
// holiday controller and web server. It does NOT touch the network or hardware;
// Start does. out/in are the (combined) hardware drivers — or a mock. cfgPath is
// where settings edits are persisted (may be "" in tests); logRing is the daemon
// log buffer shown in the web UI (may be nil).
func Build(cfg *config.Config, p *project.Project, storageDir, cfgPath, version string, out driver.OutputDriver, in driver.InputSource, wl Wireless, logRing *logbuf.Ring) *App {
	a := &App{cfg: cfg, cfgPath: cfgPath, proj: p, storage: storageDir, version: version, wl: wl, logRing: logRing,
		mqttKick: make(chan struct{}, 1), sources: projsrc.Box(), restartFn: restartDaemon}
	a.startRev = a.projectRev()
	a.nowRev = a.startRev
	a.blocks.Dir = filepath.Join(storageDir, "blocks")
	a.stick.Dir = dataDir
	a.stick.Done = func(i stick.Info, err error) {
		log.Printf("stick: data area now %d of %d MB: %v", i.Size>>20, i.Disk>>20, err)
	}
	a.ioRec = logbuf.NewIORecorder(500)
	a.ioRec.SetEnabled(cfg.IODebug)
	a.sampler = sysstat.New(storageDir)
	a.wlReg = newWLRegistry(filepath.Join(storageDir, "wireless.json"), func(serial uint64) string {
		if dev, ok := p.AirlinkBySerial(serial); ok {
			return dev.FriendlyName()
		}
		return ""
	})
	a.wlReg.known = p.Airlink
	a.wlReg.onBattery = func() { go a.matterBatteries() }
	a.drv = kmod.New(filepath.Join(storageDir, "drivers"), filepath.Join(storageDir, "drivers.json"))
	a.netAdapters = netcfg.LoadAdapterStore(filepath.Join(storageDir, "netadapters.json"))
	// Migrate the legacy single-WiFi config into the per-adapter store on first run
	// (the user chose per-adapter WiFi config), so the current network carries over.
	if cfg.WiFiSSID != "" && !a.netAdapters.Has("wlan0") {
		mode := cfg.WiFiMode
		if mode == "" {
			mode = "dhcp"
		}
		_ = a.netAdapters.Seed(netcfg.AdapterConfig{
			Iface: "wlan0", Enabled: cfg.WiFiEnabled, Mode: mode,
			IP: cfg.WiFiIP, Netmask: cfg.WiFiNetmask, Gateway: cfg.WiFiGateway, DNS: cfg.WiFiDNS,
			SSID: cfg.WiFiSSID, PSK: cfg.WiFiPSK,
		})
	}

	// Tap the driver so the web "I/O activity" view can show input/output events,
	// and so wireless events keep the device registry + activity LED current.
	tap := driver.NewTap(out, in, func(dir, bus, addr, val string) {
		a.ioRec.Record(dir, bus, addr, val)
	}, func(ev driver.InputEvent) {
		if ev.Point.Bus == driver.Airlink {
			a.wlReg.seen(ev.Point.Serial, ev.Signal, ev.Battery)
			if !ev.Point.Dimming { // a level is an answer, nobody pressed anything
				a.wlReg.recordActivity(ev.Point.Serial, ev.Point.Channel, ev.Push, ev.On)
				a.ledActivity()
			}
			a.web.Publish("wireless", nil) // push a live-update nudge to the UI
		}
	})
	a.out = tap
	a.rt = runtime.New(p, tap, tap, 0)
	a.loadStates()
	a.holiday = holiday.NewController(a.rt.Eng, storageDir, cfg.HolidayCountry, nil)
	a.holiday.UseLoop(a.rt.Loop.Submit)

	a.flash = &flashinst.Installer{Sys: flashinst.BoxSys(), Data: dataDir, Version: version}
	serial := readSerial(boardChip)
	a.web = web.New(web.Options{
		Addr: cfg.WebAddr, User: cfg.WebUser, Pass: cfg.WebPass,
		TrustedCIDRs: cfg.TrustedCIDRList(), Version: version,
		Holiday: a.holiday,
		StatusFn: func() web.Status {
			return web.Status{
				ProjectChanged: a.projectChanged(),
				Serial:         serial,
				WallClock:      a.rt.Eng.WallClock(),
				Project:        p.Customer,
				Resources:      len(p.Resources),
				Programs:       len(p.Programs),
			}
		},
		SettingsFn:        a.settingsView,
		ApplySettingsFn:   a.applySettings,
		NetworkStatusFn:   a.networkStatus,
		MetricsFn:         a.metrics,
		LogsFn:            a.logs,
		IOEventsFn:        a.ioEvents,
		LEDStateFn:        a.ledStateView,
		WirelessFn:        a.wirelessView,
		WirelessPairFn:    a.wirelessPair,
		WirelessNameFn:    a.wirelessName,
		WirelessCtrlFn:    a.wirelessControl,
		WirelessRemoveFn:  a.wirelessRemove,
		ProjectFileFn:     a.projectGz,
		ProjectSaveFn:     a.projectSave,
		ProjectEditFn:     a.projectEdit,
		ProjectVersionsFn: a.projectVersions,
		LiveFn:            a.liveRun,
		LiveDoFn:          a.liveDo,
		ProjectVersionFn:  a.projectVersion,
		ProjectRestoreFn:  a.projectRestore,
		BlocksFn:          func() any { return a.blocks.List() },
		BlockFn:           a.blocks.Get,
		BlockAddFn:        a.blocks.Add,
		BlockRemoveFn:     a.blocks.Remove,
		ProjectSourcesFn:  a.projectSources,
		ProjectLoadFn:     a.projectLoad,
		RestartFn:         a.restart,
		SetupFn:           a.setupView,
		SetupDoFn:         a.setupDo,
		SSHFn:             a.sshView,
		SSHSetFn:          a.sshSet,
		OutputsFn:         a.outputs,
		OutputSetFn:       a.setOutput,
		HAEntitiesFn:      a.haEntities,
		HABlocksFn:        a.haBlocks,
		HAExposeFn:        a.haSetExpose,
		HAUsualFn:         a.haUsual,
		MatterFn:          a.matterView,
		MatterDoFn:        a.matterDo,
		HueFn:             a.hueView,
		HueDoFn:           a.huePost,
		HueFindFn:         a.hueFind,
		HuePointsFn:       a.huePoints,
		DriversFn:         a.driversView,
		DriverTestFn:      a.driverTest,
		DriverInstallFn:   a.driverInstall,
		DriverRemoveFn:    a.driverRemove,
		DriverRestoreFn:   a.driverRestore,
		DriverPurgeFn:     a.driverPurge,
		DriverUseVersionFn: func(name, id string) error {
			return a.driverPublish(a.drv.UseVersion(name, id))
		},
		DriverDeleteVersionFn: func(name, id string) error {
			return a.driverPublish(a.drv.DeleteVersion(name, id))
		},
		DriverLoadFn:     a.driverLoad,
		DriverUnloadFn:   a.driverUnload,
		DriverAutoloadFn: a.drv.SetAutoload,
		DriverLibraryFn:  func() any { return a.drv.Library() },
		DriverLibLoadFn: func(name string) error {
			return a.driverPublish(a.drv.LibraryLoad(name))
		},
		DriverLibUnloadFn: func(name string) error {
			return a.driverPublish(a.drv.LibraryUnload(name))
		},
		DriverLibCostFn: func(name string) (any, error) { return a.drv.LibraryKeepCost(name) },
		DriverLibKeepFn: func(name string, on bool) error {
			return a.driverPublish(a.drv.LibraryKeep(name, on))
		},
		AdaptersFn:     a.adaptersView,
		ApplyAdapterFn: a.applyAdapter,
		WifiScanFn:     func(iface string) (any, error) { return netcfg.ScanWiFi(iface) },
		WifiAPsFn:      a.wifiAPs,
		WifiRoamFn:     a.wifiRoam,
		FirmwareFn:     func() any { return stockjava.Read(storageDir) },
		FirmwareSwitchFn: func(to string) error {
			if j := a.flash.Job(); j != nil && j.State == "running" {
				return flashinst.ErrBusy
			}
			return stockjava.Switch(to, storageDir)
		},
		StickFn:     func() any { return a.stick.State() },
		StickGrowFn: a.stickGrow,
		UpdateFn:    a.updateView,
		UpdateDoFn:  a.updateDo,
		FlashFn:     func() any { return a.flash.State() },
		FlashDoFn: func(b []byte) error {
			var r flashinst.Request
			if err := json.Unmarshal(b, &r); err != nil {
				return err
			}
			return a.flash.Do(r)
		},
	})
	a.publishOutputEvents() // SSE: push output state changes to the UI instantly
	return a
}

// ledStateView reports each front-panel LED's configured function and its live
// resolved effect (off/on/blink/fast/heartbeat) for the web UI, so the dashboard
// "digital twin" mirrors exactly what the physical LEDs are doing.
func (a *App) ledStateView() any {
	a.mu.Lock()
	g, r, b := a.cfg.LEDGreen, a.cfg.LEDRed, a.cfg.LEDBlue
	hrs := a.cfg.LEDOfflineHours
	a.mu.Unlock()
	// Note: ledEffect may re-acquire a.mu (health/alarm checks), so compute it
	// only after releasing the lock above.
	return map[string]any{
		"green":         map[string]any{"fn": g, "effect": a.ledEffect(g)},
		"red":           map[string]any{"fn": r, "effect": a.ledEffect(r)},
		"blue":          map[string]any{"fn": b, "effect": a.ledEffect(b)},
		"offline_hours": hrs,
	}
}

// Start runs the runtime loop and holiday controller, brings WiFi up from the
// stored config, and (when enabled) the web server, time sync and MQTT northbound.
func (a *App) Start() {
	if a.Wired != nil {
		a.Wired.SetSingle(a.cfg.IOSingle)
		a.rt.WaitForIO = ioWait
	}
	a.rt.Eng.KeepOutputs = a.Restarted
	if a.Dimmers != nil {
		a.startDimmers()
	}
	a.rt.Start()
	a.statesStop = make(chan struct{})
	go a.keepStates(a.statesStop)
	a.holiday.Start()
	a.startLED()
	if a.wl != nil {
		a.wlStop = make(chan struct{})
		go a.drainDetected(a.wlStop)
		go a.askDimmers(a.wlStop)
	}

	a.startNetwork()
	if a.Controller {
		go a.updateLoop(a.roamStop)
		go a.activeLoop(a.roamStop)
		go a.firstLoop(a.roamStop)
	}

	if a.cfg.NTPEnabled {
		a.startNTPLoop()
	} else if a.cfg.HolidayEnabled {
		go a.refreshHoliday()
	}

	if a.cfg.WebEnabled {
		go func() {
			log.Printf("web server on %s", a.cfg.WebAddr)
			if err := a.web.ListenAndServe(); err != nil && err != http.ErrServerClosed {
				log.Printf("web server: %v", err)
			}
		}()
	}

	// MQTT/HA northbound: the supervisor connects (retrying until WiFi/the broker
	// is reachable) and reconnects after any drop; it idles while MQTT is off.
	a.mqttStop = make(chan struct{})
	go a.superviseMQTT(a.mqttStop)
	go a.startMatter()
	go a.startHue()

	// Crash-loop guard: once we've run healthy for a while, clear the boot-attempt
	// counter the boot switcher (deploy/switch.sh) maintains, so a later crash
	// starts counting fresh and a transient failure never trips the auto-revert
	// to stock firmware after exactly the 3rd consecutive failed start.
	go a.clearBootCountWhenHealthy()
}

// startNetwork loads the kept drivers, brings the network up from the stored
// config and keeps it up; on the box it also marks the boot as healthy.
func (a *App) startNetwork() {
	// Load kept kernel-module drivers first (self-healing; a driver that hung a
	// previous boot is quarantined), since one may create the very interface the
	// adapter config below configures (e.g. a USB Ethernet dongle → eth1). Then
	// enforce the onboard eth0 state and apply every stored per-adapter config
	// (wlan WiFi association + DHCP/static, and wired adapters).
	a.mu.Lock()
	disableEth0, name := a.cfg.NetDisableEth0, a.cfg.NetName
	a.mu.Unlock()
	a.setNetName(name)
	e0 := a.eth0Cfg()
	a.roamStop = make(chan struct{})
	netStop := a.roamStop
	go func() {
		a.drv.LoadAutoAtBoot()
		// eth0 enforcement (PHY power + its own DHCP/static address config) runs on
		// its own so it can't delay WiFi bring-up. It is not in the ApplyAdapter loop
		// below (that path rejects eth0), so skip any eth0 entry there.
		go netcfg.ApplyEth0(disableEth0, e0.Mode, e0.IP, e0.Netmask, e0.Gateway, e0.DNS)
		for _, c := range a.netAdapters.All() {
			if c.Iface == "eth0" {
				continue // handled by ApplyEth0 above
			}
			a.wifiMu.Lock()
			err := netcfg.ApplyAdapter(c)
			a.wifiMu.Unlock()
			if err != nil {
				log.Printf("network: adapter %s apply failed: %v", c.Iface, err)
			} else {
				log.Printf("network: adapter %s applied (%s)", c.Iface, c.Mode)
			}
		}
		// From here on, keep every adapter usable: plugged, re-plugged, link
		// lost, DHCP lease (see linkwatch.go).
		if a.Controller {
			a.linkWatch(netStop)
		}
	}()
	go a.startRoamer(netStop)
	if a.Controller {
		go a.markBootHealthy(netStop)
	}
}

func (a *App) setNetName(name string) {
	if !a.Controller {
		return // not on the computer that runs the tests
	}
	if err := netcfg.SetName(name); err != nil {
		log.Printf("network: name %q: %v", name, err)
	}
}

// clearBootCountWhenHealthy removes the switcher's .bootcount marker after an
// uptime that proves this start was good. No-op when storage is unset (tests).
func (a *App) clearBootCountWhenHealthy() {
	if a.storage == "" {
		return
	}
	time.Sleep(60 * time.Second)
	p := filepath.Join(a.storage, ".bootcount")
	if err := os.Remove(p); err != nil {
		if !os.IsNotExist(err) {
			log.Printf("bootcount: clear failed: %v", err)
		}
		return
	}
	if d, err := os.Open(a.storage); err == nil { // fsync dir so it survives a power cut
		d.Sync()
		d.Close()
	}
	log.Printf("bootcount: cleared after healthy start")
}

// ---- web callbacks -------------------------------------------------------

func (a *App) settingsView() web.SettingsView {
	a.mu.Lock()
	defer a.mu.Unlock()
	c := a.cfg
	return web.SettingsView{
		WiFiEnabled: c.WiFiEnabled, WiFiSSID: c.WiFiSSID, WiFiPSKSet: c.WiFiPSK != "",
		WiFiMode: c.WiFiMode, WiFiIP: c.WiFiIP, WiFiNetmask: c.WiFiNetmask,
		WiFiGateway: c.WiFiGateway, WiFiDNS: c.WiFiDNS, NetDisableEth0: c.NetDisableEth0, NetName: c.NetName,
		NTPEnabled: c.NTPEnabled, NTPServers: c.NTPServers,
		HolidayEnabled: c.HolidayEnabled, HolidayCountry: c.HolidayCountry,
		MQTTEnabled: c.MQTTEnabled, MQTTAsk: c.MQTTAsk,
		MQTTHost: c.MQTTHost, MQTTPort: c.MQTTPort, MQTTUser: c.MQTTUser,
		MQTTPassSet: c.MQTTPass != "", MQTTTLS: c.MQTTTLS,
		HADiscoveryPrefix: c.HADiscoveryPrefix, HADeviceName: c.HADeviceName,
		WebAddr: c.WebAddr, WebUser: c.WebUser, WebPassSet: c.WebPass != "", WebLanguage: c.WebLanguage,
		LEDGreen: c.LEDGreen, LEDRed: c.LEDRed, LEDBlue: c.LEDBlue, LEDOfflineHours: c.LEDOfflineHours,
		IODebug: c.IODebug, IOSingle: c.IOSingle,
	}
}

// applySettings merges a patch, persists it, and applies every change live.
func (a *App) applySettings(p web.SettingsPatch) (web.ApplyResult, error) {
	a.mu.Lock()
	c := a.cfg
	err := checkWebPatch(c, p)
	if err == nil && p.NetName != nil && !config.ValidName(*p.NetName) {
		err = errors.New("the name can only have the letters a-z, digits and hyphens")
	}
	if err != nil {
		a.mu.Unlock()
		return web.ApplyResult{}, err
	}

	var netChg, ntpChg, mqttChg, holChg, webChg, addrChg, ioChg, ledChg bool
	netChg = setB(&c.WiFiEnabled, p.WiFiEnabled) || netChg
	netChg = setS(&c.WiFiSSID, p.WiFiSSID) || netChg
	netChg = setSecret(&c.WiFiPSK, p.WiFiPSK) || netChg
	netChg = setS(&c.WiFiMode, p.WiFiMode) || netChg
	netChg = setS(&c.WiFiIP, p.WiFiIP) || netChg
	netChg = setS(&c.WiFiNetmask, p.WiFiNetmask) || netChg
	netChg = setS(&c.WiFiGateway, p.WiFiGateway) || netChg
	netChg = setS(&c.WiFiDNS, p.WiFiDNS) || netChg
	netChg = setB(&c.NetDisableEth0, p.NetDisableEth0) || netChg
	nameChg := setS(&c.NetName, p.NetName)

	ntpChg = setB(&c.NTPEnabled, p.NTPEnabled) || ntpChg
	ntpChg = setS(&c.NTPServers, p.NTPServers) || ntpChg

	holChg = setB(&c.HolidayEnabled, p.HolidayEnabled) || holChg
	holChg = setUpper(&c.HolidayCountry, p.HolidayCountry) || holChg

	if p.MQTTEnabled != nil {
		c.MQTTAsk = false // the user has decided
	}
	mqttChg = setB(&c.MQTTEnabled, p.MQTTEnabled) || mqttChg
	mqttChg = setS(&c.MQTTHost, p.MQTTHost) || mqttChg
	mqttChg = setI(&c.MQTTPort, p.MQTTPort) || mqttChg
	mqttChg = setS(&c.MQTTUser, p.MQTTUser) || mqttChg
	mqttChg = setSecret(&c.MQTTPass, p.MQTTPass) || mqttChg
	mqttChg = setB(&c.MQTTTLS, p.MQTTTLS) || mqttChg
	mqttChg = setS(&c.HADiscoveryPrefix, p.HADiscoveryPrefix) || mqttChg
	mqttChg = setS(&c.HADeviceName, p.HADeviceName) || mqttChg

	addrChg = setS(&c.WebAddr, p.WebAddr)
	webChg = addrChg
	webChg = setS(&c.WebUser, p.WebUser) || webChg
	webChg = setSecret(&c.WebPass, p.WebPass) || webChg
	setLower(&c.WebLanguage, p.WebLanguage) // stored for the UI; no live action

	ioChg = setB(&c.IODebug, p.IODebug)
	singleChg := setB(&c.IOSingle, p.IOSingle)

	ledChg = setLower(&c.LEDGreen, p.LEDGreen) || ledChg
	ledChg = setLower(&c.LEDRed, p.LEDRed) || ledChg
	ledChg = setLower(&c.LEDBlue, p.LEDBlue) || ledChg
	ledChg = setI(&c.LEDOfflineHours, p.LEDOfflineHours) || ledChg

	var saveErr error
	if a.cfgPath != "" {
		saveErr = c.Save(a.cfgPath)
	}
	snap := *c
	a.mu.Unlock()

	if saveErr != nil {
		return web.ApplyResult{}, fmt.Errorf("save config: %w", saveErr)
	}

	var res web.ApplyResult
	applied := func(s string) { res.Applied = append(res.Applied, s) }

	if ntpChg {
		a.mu.Lock()
		a.stopNTPLoopLocked()
		if snap.NTPEnabled {
			a.startNTPLoopLocked()
		}
		a.mu.Unlock()
		applied("time")
	}
	if holChg {
		_ = a.holiday.SetCountry(snap.HolidayCountry)
		go a.refreshHoliday()
		applied("holiday")
	}
	if mqttChg {
		a.reconnectMQTT()
		applied("home-assistant")
	}
	if ioChg {
		a.ioRec.SetEnabled(snap.IODebug)
		applied("io-debug")
	}
	if singleChg && a.Wired != nil {
		a.Wired.SetSingle(snap.IOSingle)
		applied("wired-io")
	}
	if ledChg {
		a.ledReapply()
		applied("leds")
	}
	if nameChg {
		a.setNetName(snap.NetName)
		applied("name")
	}
	if netChg {
		e0 := a.eth0Cfg()
		go netcfg.ApplyEth0(snap.NetDisableEth0, e0.Mode, e0.IP, e0.Netmask, e0.Gateway, e0.DNS)
		applied("network")
	}
	if webChg {
		a.web.Reconfigure(snap.WebUser, snap.WebPass, snap.TrustedCIDRList(), snap.WebAddr)
		applied("web")
		if addrChg {
			res.Warnings = append(res.Warnings, "Listening address changed; reopen the page at the new address/port.")
		}
	}
	return res, nil
}

func (a *App) networkStatus() any {
	st, _ := netcfg.ReadStatus(a.networkConfig().Iface)
	return st
}

// ---- driver manager + multi-adapter callbacks ---------------------------

func (a *App) driversView() any { return a.drv.List() }

func (a *App) driverTest(name string, ko []byte) (any, error) {
	return a.drv.Test(name, ko)
}

func (a *App) driverInstall(name string) error {
	_, err := a.drv.Install(name)
	if err == nil {
		a.web.Publish("drivers", nil)
	}
	return err
}

func (a *App) driverRemove(name string) error {
	err := a.drv.Remove(name)
	if err == nil {
		a.web.Publish("drivers", nil)
	}
	return err
}

func (a *App) driverRestore(name string) error {
	err := a.drv.Restore(name)
	if err == nil {
		a.web.Publish("drivers", nil)
	}
	return err
}

func (a *App) driverPurge(name string) error {
	err := a.drv.Purge(name)
	if err == nil {
		a.web.Publish("drivers", nil)
	}
	return err
}

// driverPublish tells open pages to refresh the driver list after a successful change.
func (a *App) driverPublish(err error) error {
	if err == nil {
		a.web.Publish("drivers", nil)
	}
	return err
}

func (a *App) driverLoad(name string) error {
	err := a.drv.Load(name)
	if err == nil {
		a.web.Publish("drivers", nil)
	}
	return err
}

func (a *App) driverUnload(name string) error {
	err := a.drv.Unload(name)
	if err == nil {
		a.web.Publish("drivers", nil)
	}
	return err
}

func (a *App) adaptersView() any {
	list := netcfg.Adapters(a.netAdapters)
	a.mu.Lock()
	eth0Enabled := !a.cfg.NetDisableEth0
	a.mu.Unlock()
	netcfg.SetOnboardEnabled(list, eth0Enabled) // eth0 state is the global setting, not the store
	return list
}

// eth0Cfg returns eth0's stored address config (mode/ip/...), defaulting to DHCP.
// eth0's enable state is the global NetDisableEth0; only its IP config is in the
// adapter store.
func (a *App) eth0Cfg() netcfg.AdapterConfig {
	if c, ok := a.netAdapters.Get("eth0"); ok {
		if c.Mode == "" {
			c.Mode = "dhcp"
		}
		return c
	}
	return netcfg.AdapterConfig{Iface: "eth0", Mode: "dhcp"}
}

// applyAdapter merges the UI patch into the stored config, applies it live, and
// persists it only on success (so a refused or broken config is not retried at
// boot). The onboard eth0 is an enable/disable toggle governed by the global
// config; wlan interfaces carry per-adapter WiFi credentials.
func (a *App) applyAdapter(iface string, p web.AdapterPatch) (web.ApplyResult, error) {
	if iface == "eth0" {
		if p.Enabled == nil {
			return web.ApplyResult{}, fmt.Errorf("missing 'enabled' for %s", iface)
		}
		// eth0's enable state lives in the global config (NetDisableEth0, read at
		// boot); its address config (DHCP/static) is merged into the adapter store,
		// like the other wired adapters.
		ec := a.eth0Cfg()
		ec.Iface = "eth0"
		ec.Enabled = *p.Enabled
		if p.Mode != nil {
			ec.Mode = strings.ToLower(strings.TrimSpace(*p.Mode))
		}
		if p.IP != nil {
			ec.IP = strings.TrimSpace(*p.IP)
		}
		if p.Netmask != nil {
			ec.Netmask = strings.TrimSpace(*p.Netmask)
		}
		if p.Gateway != nil {
			ec.Gateway = strings.TrimSpace(*p.Gateway)
		}
		if p.DNS != nil {
			ec.DNS = strings.TrimSpace(*p.DNS)
		}
		if ec.Mode == "" {
			ec.Mode = "dhcp"
		}
		a.mu.Lock()
		a.cfg.NetDisableEth0 = !*p.Enabled
		disable := a.cfg.NetDisableEth0
		var saveErr error
		if a.cfgPath != "" {
			saveErr = a.cfg.Save(a.cfgPath)
		}
		a.mu.Unlock()
		if saveErr != nil {
			return web.ApplyResult{}, fmt.Errorf("save config: %w", saveErr)
		}
		if err := a.netAdapters.Put(ec); err != nil {
			return web.ApplyResult{}, fmt.Errorf("applied but could not save adapter config: %w", err)
		}
		// Async: when disabling, ApplyEth0 waits (read-only) for the port to link
		// before powering the PHY down, which can take several seconds — don't
		// block the HTTP response. The UI already reflects the new state from the
		// saved config (adaptersView), so this is enforcement only.
		go netcfg.ApplyEth0(disable, ec.Mode, ec.IP, ec.Netmask, ec.Gateway, ec.DNS)
		res := web.ApplyResult{Applied: []string{iface}}
		if !disable && ec.Mode == "dhcp" {
			res.Warnings = append(res.Warnings, "Requested a DHCP lease on eth0.")
		}
		return res, nil
	}

	cfg, ok := a.netAdapters.Get(iface)
	if !ok {
		cfg = netcfg.AdapterConfig{Iface: iface, Enabled: true, Mode: "dhcp"}
	}
	cfg.Iface = iface
	if p.Enabled != nil {
		cfg.Enabled = *p.Enabled
	}
	if p.Mode != nil {
		cfg.Mode = strings.ToLower(strings.TrimSpace(*p.Mode))
	}
	if p.IP != nil {
		cfg.IP = strings.TrimSpace(*p.IP)
	}
	if p.Netmask != nil {
		cfg.Netmask = strings.TrimSpace(*p.Netmask)
	}
	if p.Gateway != nil {
		cfg.Gateway = strings.TrimSpace(*p.Gateway)
	}
	if p.DNS != nil {
		cfg.DNS = strings.TrimSpace(*p.DNS)
	}
	if p.SSID != nil {
		cfg.SSID = strings.TrimSpace(*p.SSID)
	}
	if p.PSK != nil && *p.PSK != "" { // blank keeps the stored password
		cfg.PSK = *p.PSK
	}
	if cfg.Mode == "" {
		cfg.Mode = "dhcp"
	}

	a.wifiMu.Lock()
	err := netcfg.ApplyAdapter(cfg)
	a.wifiMu.Unlock()
	if err != nil {
		return web.ApplyResult{}, err
	}
	if err := a.netAdapters.Put(cfg); err != nil {
		return web.ApplyResult{}, fmt.Errorf("applied but could not save adapter config: %w", err)
	}

	res := web.ApplyResult{Applied: []string{iface}}
	if cfg.Enabled && cfg.Mode == "dhcp" {
		res.Warnings = append(res.Warnings, "Requested a DHCP lease on "+iface+".")
	}
	return res, nil
}

// dataDir is where the data area is mounted: project, settings, programs.
const dataDir = "/mnt/fsuser-1"

// stickGrow gives the data area on the USB stick the unused rest of the stick.
func (a *App) stickGrow() (any, error) {
	if j := a.flash.Job(); j != nil && j.State == "running" {
		return nil, flashinst.ErrBusy
	}
	return a.stick.Start(), nil
}

func (a *App) metrics() any { return a.sampler.Sample() }

func (a *App) logs(level string) any {
	if a.logRing == nil {
		return []logbuf.Line{}
	}
	lines := a.logRing.Lines(0)
	if level == "" || level == "all" {
		return lines
	}
	out := make([]logbuf.Line, 0, len(lines))
	for _, l := range lines {
		if l.Level == level {
			out = append(out, l)
		}
	}
	return out
}

func (a *App) ioEvents() any { return a.ioRec.Events(0) }

func (a *App) networkConfig() netcfg.Config {
	a.mu.Lock()
	defer a.mu.Unlock()
	return networkConfigOf(a.cfg)
}

func networkConfigOf(c *config.Config) netcfg.Config {
	return netcfg.Config{
		Enabled: c.WiFiEnabled, SSID: c.WiFiSSID, PSK: c.WiFiPSK, Mode: c.WiFiMode,
		IP: c.WiFiIP, Netmask: c.WiFiNetmask, Gateway: c.WiFiGateway, DNS: c.WiFiDNS,
		DisableEth0: c.NetDisableEth0,
	}
}

// ---- NTP / holiday / MQTT lifecycle --------------------------------------

func (a *App) startNTPLoop() {
	a.mu.Lock()
	a.startNTPLoopLocked()
	a.mu.Unlock()
}

func (a *App) startNTPLoopLocked() {
	a.stopNTP = make(chan struct{})
	go a.syncClockLoop(a.stopNTP)
}

func (a *App) stopNTPLoopLocked() {
	if a.stopNTP != nil {
		close(a.stopNTP)
		a.stopNTP = nil
	}
}

func (a *App) refreshHoliday() {
	a.mu.Lock()
	enabled := a.cfg.HolidayEnabled
	a.mu.Unlock()
	if !enabled || a.holiday == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := a.holiday.Refresh(ctx); err != nil {
		log.Printf("holiday: refresh failed: %v", err)
	}
}

// syncClockLoop keeps the system clock in step over SNTP. stop is captured at
// launch so a reconfigure can replace the loop cleanly.
func (a *App) syncClockLoop(stop chan struct{}) {
	a.mu.Lock()
	servers := a.cfg.NTPServerList()
	a.mu.Unlock()

	first := true
	for {
		t, srv, err := ntp.QueryAny(servers, ntpQueryTimeout)
		if err != nil {
			log.Printf("ntp: sync failed: %v", err)
			if !sleepOrStop(ntpRetryInterval, stop) {
				return
			}
			continue
		}

		before := time.Now()
		if err := ntp.SetSystemClock(t); err != nil {
			log.Printf("ntp: got %v from %s but cannot set clock: %v", t.Format(time.RFC3339), srv, err)
		} else {
			log.Printf("ntp: clock set to %s from %s (was off by %s)", t.Format(time.RFC3339), srv, offsetString(t.Sub(before)))
			if err := ntp.PersistRTC(); err != nil {
				log.Printf("ntp: could not persist to RTC: %v", err)
			}
			if a.rt != nil { // no engine in standby
				a.rt.Loop.Submit(func() { a.rt.Eng.SetWallClock(time.Now()) })
			}
			a.mu.Lock()
			a.clockOK = true
			a.mu.Unlock()
			a.evalLEDs() // a freshly healthy clock may light the health LED
		}

		if first {
			first = false
			go a.refreshHoliday()
		}
		if !sleepOrStop(ntpResyncInterval, stop) {
			return
		}
	}
}

func sleepOrStop(d time.Duration, stop chan struct{}) bool {
	select {
	case <-time.After(d):
		return true
	case <-stop:
		return false
	}
}

func offsetString(d time.Duration) string {
	if d < 0 {
		d = -d
	}
	if d > 48*time.Hour {
		return fmt.Sprintf("~%dd", d/(24*time.Hour))
	}
	return d.Round(time.Second).String()
}

// Stop shuts everything down.
func (a *App) Stop() {
	a.mu.Lock()
	a.stopNTPLoopLocked()
	if a.ledStop != nil {
		close(a.ledStop)
		a.ledStop = nil
	}
	if a.wlStop != nil {
		close(a.wlStop)
		a.wlStop = nil
	}
	states := a.statesStop != nil
	if states {
		close(a.statesStop)
		a.statesStop = nil
	}
	if a.roamStop != nil {
		close(a.roamStop)
		a.roamStop = nil
	}
	if a.mqttStop != nil {
		close(a.mqttStop)
		a.mqttStop = nil
	}
	mq := a.mq
	a.mq = nil
	a.mu.Unlock()
	if states {
		a.saveStates()
	}
	if a.wl != nil {
		a.wl.StopPairing()
	}

	a.stopMatter()
	a.hue.op.Lock()
	a.stopHue()
	a.hue.op.Unlock()
	if mq != nil {
		_ = mq.Publish(ha.StatusTopic, []byte(ha.Offline), true)
		_ = mq.Close()
	}
	if a.web != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = a.web.Shutdown(ctx)
	}
	if a.rt != nil {
		a.rt.Stop()
	}
}

// Engine exposes the engine (for diagnostics/tests).
func (a *App) Engine() *runtime.Runtime { return a.rt }

// ---- patch helpers (return true when the destination changed) ------------

func setS(dst *string, src *string) bool {
	if src != nil && *src != *dst {
		*dst = *src
		return true
	}
	return false
}

// setSecret is like setS but a blank value means "keep the existing secret".
func setSecret(dst *string, src *string) bool {
	if src != nil && *src != "" && *src != *dst {
		*dst = *src
		return true
	}
	return false
}

func setLower(dst *string, src *string) bool {
	if src != nil {
		if v := strings.ToLower(*src); v != *dst {
			*dst = v
			return true
		}
	}
	return false
}

func setUpper(dst *string, src *string) bool {
	if src != nil {
		if v := strings.ToUpper(*src); v != *dst {
			*dst = v
			return true
		}
	}
	return false
}

func setB(dst *bool, src *bool) bool {
	if src != nil && *src != *dst {
		*dst = *src
		return true
	}
	return false
}

func setI(dst *int, src *int) bool {
	if src != nil && *src != *dst {
		*dst = *src
		return true
	}
	return false
}
