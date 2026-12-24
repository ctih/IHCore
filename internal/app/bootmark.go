package app

import (
	"log"
	"os"
	"strings"
	"time"

	"ihc-fw/internal/ubootenv"
)

// Healthy-boot mark.
//
// The stock boot script increments U-Boot's "bootfail" on every boot (before
// it even looks at the USB stick) and switches to rescue mode once it reaches
// "max_bootfail" (5). Stock resets it from /etc/rc.d/rc.local. On the new
// kernel nothing else does, so ihcd resets it once it has run for
// healthyAfter: a build that keeps crashing before that falls back to the
// stock rescue system after five boots.

const healthyAfter = 60 * time.Second

// isStockKernel reports whether we run on the stock 2.6 kernel, whose
// rc.local already resets bootfail.
func isStockKernel(release string) bool { return strings.HasPrefix(release, "2.") }

func (a *App) markBootHealthy(stop <-chan struct{}) {
	rel, _ := os.ReadFile("/proc/sys/kernel/osrelease")
	if isStockKernel(strings.TrimSpace(string(rel))) {
		return
	}
	select {
	case <-stop:
		return
	case <-time.After(healthyAfter):
	}
	// An update that is being tried is accepted first: the next start is then normal.
	if err := a.flash.Commit(); err != nil {
		log.Printf("update: %v", err)
	}
	env, err := ubootenv.Get()
	if err != nil {
		log.Printf("boot: cannot read the U-Boot environment: %v", err)
		return
	}
	was := env["bootfail"]
	if was == "0" {
		return
	}
	if _, err := ubootenv.Set(map[string]string{"bootfail": "0"}); err != nil {
		log.Printf("boot: could not reset U-Boot bootfail (%s): %v", was, err)
		return
	}
	log.Printf("boot: healthy — U-Boot bootfail %s → 0", was)
}
