//go:build linux

// Command ihcd is the native IHC firmware daemon — the replacement for the stock
// Java controller app. It loads the project, builds the logic engine, opens the
// RF gateway and the wired SPI coprocessor, and runs everything on one interpreter
// loop, while serving the web dashboard and the MQTT/Home Assistant northbound. It
// also pets the hardware watchdog so the board does not reboot once Java is gone.
//
// Typical use on the controller (with the stock app stopped):
//
//	ihcd -config /mnt/user/ihc.conf -storage /mnt/user
package main

import (
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	"flag"

	"ihc-fw/internal/app"
	"ihc-fw/internal/config"
	"ihc-fw/internal/driver"
	"ihc-fw/internal/flashinst"
	"ihc-fw/internal/logbuf"
	"ihc-fw/internal/project"
	"ihc-fw/internal/rf"
	"ihc-fw/internal/rs485"
	"ihc-fw/internal/spi"
)

// version is set by the release build (-ldflags "-X main.version=1.2.3").
var version = "0.3-dev"

func main() {
	// An update asks the new program for its version before it is used.
	if len(os.Args) == 2 && os.Args[1] == "-version" {
		fmt.Println(version)
		return
	}
	// The 6.18 image starts the same program under this name as its recovery
	// page: a second binary would cost another 8 MB of flash.
	if filepath.Base(os.Args[0]) == "ihcrecovery" {
		runRecovery()
		return
	}
	// And under this one as the installer for the internal flash.
	if filepath.Base(os.Args[0]) == "ihcflash" {
		flashinst.Main("/mnt/fsuser-1", version)
	}
	// Here /init asks about an update that is being tried.
	if filepath.Base(os.Args[0]) == "ihcupdate" {
		os.Exit(flashinst.UpdateMain("/mnt/fsuser-1", version, os.Args[1:], os.Stdout))
	}
	cfgPath := flag.String("config", "", "config file (key=value)")
	storage := flag.String("storage", ".", "storage directory (project gz, holidays.json)")
	projPath := flag.String("project", "", "project file (default <storage>/ihcproject.gz)")
	rfDev := flag.String("rf", "/dev/ttyS2", "RF gateway serial device")
	spiDev := flag.String("spi", "/dev/spidev0.0", "wired coprocessor spidev node")
	rs485Dev := flag.String("rs485", "/dev/ttyS4", "RS485 serial device (LED dimmers)")
	noWatchdog := flag.Bool("no-watchdog", false, "do not pet /dev/watchdog")
	standby := flag.Bool("standby", false, "run stock Java and only look after network, clock and watchdog")
	flag.Parse()

	// Capture logs into a ring buffer so the web UI can show them, while still
	// printing to stderr. Do this first so early log lines are captured too.
	logRing := logbuf.NewRing(500)
	log.SetOutput(io.MultiWriter(os.Stderr, logRing))

	// Config lives in the storage dir by default so web-UI edits persist across
	// reboot. A missing file is fine: defaults are used and the file is written on
	// the first save from the web UI.
	resolvedCfg := *cfgPath
	if resolvedCfg == "" {
		resolvedCfg = filepath.Join(*storage, "ihc.conf")
	}
	cfg := config.Default()
	if c, err := config.Load(resolvedCfg); err == nil {
		cfg = c
		log.Printf("config: loaded %s", resolvedCfg)
	} else {
		log.Printf("config: %v (using defaults; will be created on first save)", err)
	}

	// Watchdog: once Java is gone, nothing else pets it (see memory ihc-phase0-build).
	var wd *os.File
	if !*noWatchdog {
		wd = startWatchdog()
	}

	if *standby {
		runStandby(cfg, *storage, wd)
		return
	}
	debug.SetGCPercent(50) // the box has 64 MB, and little garbage is made

	// Project.
	pp := *projPath
	if pp == "" {
		pp = *storage + "/ihcproject.gz"
	}
	p, perr := loadProject(pp)
	if perr != nil && !os.IsNotExist(perr) {
		log.Printf("load project %s: %v; trying the versions before it", pp, perr)
		for _, old := range app.EarlierProjects(*storage) {
			if q, err := loadProject(old); err == nil {
				p, perr = q, nil
				break
			}
		}
	}
	if perr != nil {
		// Start anyway: the web page can then load a project.
		log.Printf("load project %s: %v", pp, perr)
		p = &project.Project{}
	}
	log.Printf("project %q: %d resources, %d links, %d programs",
		p.Customer, len(p.Resources), len(p.Links), len(p.Programs))

	// Drivers: combine the RF and wired buses. Tolerate a bus that won't open.
	multi := driver.NewMulti()
	var wl app.Wireless // RF pairing control, passed to the app (nil if no radio)
	if port, err := rf.Open(*rfDev); err == nil {
		a := rf.NewAdapter(port)
		multi.AddOutput(driver.Airlink, a)
		multi.AddSource(a)
		wl = a
		go a.Run()
		log.Printf("RF gateway open on %s", *rfDev)
	} else {
		log.Printf("RF gateway: %v (Airlink disabled)", err)
	}
	var wired app.Wired
	if dev, err := spi.Open(*spiDev); err == nil {
		a := spi.NewAdapter(dev, 0)
		a.SetSensors(p.Sensors())
		multi.AddOutput(driver.Wired, a)
		wired = a
		multi.AddSource(a)
		go a.Run()
		log.Printf("wired coprocessor open on %s", *spiDev)
	} else {
		log.Printf("wired coprocessor: %v (Wired disabled)", err)
	}
	var dimmers app.Dimmers
	if n := len(p.LEDDimmers); n > 0 {
		if port, err := rs485.Open(*rs485Dev); err == nil {
			a := rs485.NewAdapter(port)
			multi.AddOutput(driver.Rs485, a)
			multi.AddSource(a)
			dimmers = a
			log.Printf("RS485 line open on %s for %d LED dimmer channels", *rs485Dev, n)
		} else {
			log.Printf("RS485 line: %v (LED dimmers disabled)", err)
		}
	}
	multi.Run()

	// Assemble and start.
	a := app.Build(cfg, p, *storage, resolvedCfg, version, multi, multi, wl, logRing)
	a.Controller = true // the daemon owns this box's network adapters and boot environment
	a.Wired = wired
	a.Dimmers = dimmers
	a.Restarted = startedBefore()
	a.Start()
	log.Printf("ihcd %s running", version)
	switch {
	case os.IsNotExist(perr):
		a.ImportProject() // a new stick: use the project the controller already has
	case perr != nil:
		a.ProjectError(perr) // never replaced without being asked
	}

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop

	log.Println("shutting down…")
	a.Stop()
	_ = multi.Close()
	stopWatchdog(wd)
}

// startedBefore reports whether the daemon was started before since the controller
// was switched on. /tmp is in memory.
func startedBefore() bool {
	f, err := os.OpenFile("/tmp/ihcd.started", os.O_CREATE|os.O_EXCL, 0o644)
	if err == nil {
		f.Close()
	}
	return os.IsExist(err)
}

func startWatchdog() *os.File {
	f, err := os.OpenFile("/dev/watchdog", os.O_WRONLY, 0)
	if err != nil {
		log.Printf("watchdog: cannot open (%v) — continuing without", err)
		return nil
	}
	go func() {
		t := time.NewTicker(4 * time.Second)
		defer t.Stop()
		f.Write([]byte{0})
		for range t.C {
			f.Write([]byte{0})
		}
	}()
	log.Println("watchdog: petting /dev/watchdog every 4s")
	return f
}

func stopWatchdog(f *os.File) {
	if f != nil {
		f.Write([]byte{'V'}) // magic close: disarm the watchdog
		f.Close()
	}
}

func loadProject(path string) (*project.Project, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if strings.HasSuffix(path, ".gz") || strings.HasSuffix(path, ".bak") {
		return project.ParseGzip(f)
	}
	return project.Parse(f)
}
