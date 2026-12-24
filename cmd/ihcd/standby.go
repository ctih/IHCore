//go:build linux

package main

import (
	"flag"
	"log"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"

	"ihc-fw/internal/app"
	"ihc-fw/internal/config"
	"ihc-fw/internal/stockjava"
)

// runStandby runs stock Java and looks after the box meanwhile. SIGTERM ends
// both, in that order.
func runStandby(cfg *config.Config, storage string, wd *os.File) {
	debug.SetGCPercent(30) // Java needs the memory more
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)

	a := app.NewStandby(cfg, storage, version)
	a.StartStandby()

	quit, ended := make(chan struct{}), make(chan struct{})
	beat, err := stockjava.OpenHeartbeat(stockjava.Heartbeat)
	if err != nil {
		log.Fatalf("stock java: heartbeat: %v", err)
	}
	s := &stockjava.Supervisor{Start: stockjava.StartJava, Beat: beat}
	s.Defaults()
	s.GiveUp = func() {
		if err := stockjava.Switch("ihcd", storage); err != nil {
			log.Printf("stock java: cannot go back to ihcd: %v", err)
		}
	}
	go func() { s.Run(quit); close(ended) }()

	<-stop
	log.Println("standby: shutting down…")
	close(quit)
	<-ended
	stockjava.Cleanup()
	a.Stop()
	stopWatchdog(wd)
}

// runRecovery serves the page to change between ihcd and stock Java. It runs
// beside both and holds neither the watchdog nor any hardware.
func runRecovery() {
	debug.SetGCPercent(30)
	storage := flag.String("storage", "/mnt/fsuser-1/utcs/controller/storage", "controller storage directory")
	addr := flag.String("addr", ":8099", "listen address")
	flag.Parse()
	p := &stockjava.Page{Storage: *storage, Addr: *addr, WebURL: "http://127.0.0.1/", SwitchFn: stockjava.Switch}
	log.Printf("recovery page on %s", *addr)
	log.Fatal(p.Serve())
}
