// Command hello is the Phase 0 bring-up smoke test for the IHC firmware project.
//
// It proves that a statically linked, CGO-free Go binary cross-compiled for
// ARMv5 (GOARCH=arm, GOARM=5) actually executes on the LK IHC Visual Controller
// (Atmel AT91SAM9G20, ARM926EJ-S, kernel 2.6.38.8). It touches no hardware and
// no files the stock application uses, so it is completely safe to run on a
// live controller.
package main

import (
	"fmt"
	"os"
	"runtime"
	"strings"
	"time"
)

// firstLine returns the first line of a /proc file, or "?" if unreadable.
func readField(path, key string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return "?"
	}
	for _, line := range strings.Split(string(b), "\n") {
		if key == "" {
			return strings.TrimSpace(line)
		}
		if strings.HasPrefix(line, key) {
			if i := strings.IndexByte(line, ':'); i >= 0 {
				return strings.TrimSpace(line[i+1:])
			}
		}
	}
	return "?"
}

func main() {
	host, _ := os.Hostname()
	fmt.Println("=== IHC firmware Phase 0 — hello from Go ===")
	fmt.Printf("time         : %s\n", time.Now().Format(time.RFC3339))
	fmt.Printf("go runtime   : %s\n", runtime.Version())
	fmt.Printf("GOOS/GOARCH  : %s/%s\n", runtime.GOOS, runtime.GOARCH)
	fmt.Printf("num CPU      : %d\n", runtime.NumCPU())
	fmt.Printf("hostname     : %s\n", host)
	fmt.Printf("uptime       : %s\n", readField("/proc/uptime", ""))
	fmt.Printf("cpu model    : %s\n", readField("/proc/cpuinfo", "Processor"))
	fmt.Printf("hardware     : %s\n", readField("/proc/cpuinfo", "Hardware"))
	fmt.Printf("kernel       : %s\n", readField("/proc/version", ""))
	// MemFree gives a quick read on the tight RAM budget (~7 MB free).
	fmt.Printf("mem free     : %s\n", readField("/proc/meminfo", "MemFree"))
	fmt.Println("=== binary is native ARMv5, statically linked, no JVM ===")
}
