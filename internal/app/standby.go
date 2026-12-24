package app

import (
	"log"
	"path/filepath"

	"ihc-fw/internal/config"
	"ihc-fw/internal/flashinst"
	"ihc-fw/internal/kmod"
	"ihc-fw/internal/netcfg"
)

// NewStandby returns an App that only looks after the box while the stock Java
// application controls the house: drivers, network, clock and the healthy-boot
// mark. It has no engine, no web server and no MQTT, and does not touch the
// radio, the wired I/O or the LEDs: those are Java's then.
func NewStandby(cfg *config.Config, storageDir, version string) *App {
	return &App{
		cfg: cfg, storage: storageDir, Controller: true, version: version,
		flash:       &flashinst.Installer{Sys: flashinst.BoxSys(), Data: dataDir, Version: version},
		drv:         kmod.New(filepath.Join(storageDir, "drivers"), filepath.Join(storageDir, "drivers.json")),
		netAdapters: netcfg.LoadAdapterStore(filepath.Join(storageDir, "netadapters.json")),
	}
}

// StartStandby starts the services of a NewStandby app. Stop ends them.
func (a *App) StartStandby() {
	log.Print("standby: looking after network and clock while stock Java runs")
	a.startNetwork()
	if a.cfg.NTPEnabled {
		a.startNTPLoop()
	}
}
