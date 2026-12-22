// Command rfinfo exercises the native RF driver (internal/rf) against the live
// Airlink gateway: it reads the gateway software version AND serial number —
// two independent gateway-level queries — proving our pure-Go driver owns the
// RF coprocessor end to end (framing + two different reply parsers).
//
// /dev/ttyS2 is owned by the stock app; run only with it stopped (and the
// watchdog petted — see cmd/wdpet).
package main

import (
	"fmt"
	"os"
	"time"

	"ihc-fw/internal/rf"
)

func main() {
	dev := "/dev/ttyS2"
	if len(os.Args) > 1 {
		dev = os.Args[1]
	}

	p, err := rf.Open(dev)
	if err != nil {
		fmt.Printf("open ERROR: %v\n", err)
		os.Exit(1)
	}
	defer p.Close()
	fmt.Printf("opened %s, 38400 8N1 raw\n", dev)
	p.Drain()

	ver, raw, err := p.GetSWVersion(2 * time.Second)
	if err != nil {
		fmt.Printf("getSWVersion ERROR: %v (raw % x)\n", err, raw)
		os.Exit(2)
	}
	fmt.Printf("gateway SW version: %s\n", ver)

	p.Drain()
	serial, raw2, err := p.GetGatewaySerial(2 * time.Second)
	if err != nil {
		fmt.Printf("getGatewaySerial ERROR: %v (raw % x)\n", err, raw2)
		os.Exit(3)
	}
	fmt.Printf("gateway serial: %s\n", serial)

	fmt.Println("OK: native RF driver read version + serial from the live gateway.")
}
