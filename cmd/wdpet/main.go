// Command wdpet keeps the controller's watchdog alive while the stock app is
// stopped, so Phase-2 hardware bring-up doesn't trigger the ~20 s KLK software
// watchdog reboot (see memory ihc-phase0-build). It opens /dev/watchdog, writes
// a keepalive byte every few seconds, and on SIGTERM/SIGINT writes the magic
// 'V' and closes (the Linux "magic close" that disarms the watchdog, so the
// stock app can restart and re-arm it without a reboot in between).
//
// Run detached:  setsid /tmp/wdpet < /dev/null > /tmp/wdpet.log 2>&1 &
// Stop it:       kill <pid>   (magic close disarms the watchdog)
package main

import (
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"
)

const watchdogDev = "/dev/watchdog"

func main() {
	f, err := os.OpenFile(watchdogDev, os.O_WRONLY, 0)
	if err != nil {
		fmt.Printf("open %s ERROR: %v\n", watchdogDev, err)
		os.Exit(1)
	}
	fmt.Printf("wdpet: holding %s open, petting every 4s (pid %d)\n", watchdogDev, os.Getpid())

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT)

	ticker := time.NewTicker(4 * time.Second)
	defer ticker.Stop()

	// Pet immediately, then on each tick.
	pet := func() {
		if _, err := f.Write([]byte{0}); err != nil {
			fmt.Printf("wdpet: keepalive write failed: %v\n", err)
		}
	}
	pet()

	for {
		select {
		case <-ticker.C:
			pet()
		case s := <-sig:
			fmt.Printf("wdpet: got %v, magic-closing to disarm\n", s)
			// 'V' before close = magic close (disarm) on Linux watchdogs.
			if _, err := f.Write([]byte{'V'}); err != nil {
				fmt.Printf("wdpet: magic-close write failed: %v\n", err)
			}
			f.Close()
			return
		}
	}
}
