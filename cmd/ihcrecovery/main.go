// Command ihcrecovery is the tiny firmware-switch recovery server. The boot
// switcher launches it in BOTH firmware modes so there is always a way back to
// the custom firmware (or to stock) without SSH. It never holds the watchdog and
// never touches hardware — it only reads/writes flag files and reboots.
package main

import (
	"flag"
	"log"

	"ihc-fw/internal/recovery"
)

func main() {
	storage := flag.String("storage", "/mnt/fsuser-1/utcs/controller/storage", "controller storage dir (where flags live)")
	addr := flag.String("addr", ":8099", "listen address")
	fwport := flag.String("fwport", "80", "custom firmware web UI port to probe for readiness")
	flag.Parse()

	s := &recovery.Server{Storage: *storage, Addr: *addr, FirmwarePort: *fwport}
	log.Printf("ihcrecovery: serving firmware switch on %s (storage %s)", *addr, *storage)
	log.Fatal(s.Serve())
}
