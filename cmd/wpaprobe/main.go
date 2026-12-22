// Command wpaprobe is a dev tool: send wpa_supplicant control commands (like
// wpa_cli, which the controller lacks). Usage: wpaprobe [-i wlan0] CMD [ARGS...]
package main

import (
	"flag"
	"fmt"
	"os"
	"strings"

	"ihc-fw/internal/netcfg"
)

func main() {
	iface := flag.String("i", "wlan0", "interface")
	flag.Parse()
	r, err := netcfg.WPARequest(*iface, strings.Join(flag.Args(), " "))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Print(r)
}
