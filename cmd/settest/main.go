// Command settest safely validates the setValues wire format: it authenticates,
// finds the wired outputs, reads the first output's current value, and writes
// that SAME value back (a no-op — no physical actuation) to confirm the
// controller accepts our setValues XML. It changes nothing on the installation.
package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"ihc-fw/internal/config"
	"ihc-fw/internal/openapi"
)

func main() {
	confPath := "/mnt/fsuser-1/ihcbridge/bridge.conf"
	if len(os.Args) > 1 {
		confPath = os.Args[1]
	}
	cfg, err := config.Load(confPath)
	if err != nil || !cfg.HasOpenAPICreds() {
		fmt.Fprintf(os.Stderr, "config/creds: %v\n", err)
		os.Exit(1)
	}
	c := openapi.New(cfg.OpenAPIEndpoint)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	if ok, _, err := c.Authenticate(ctx, cfg.OpenAPIUser, cfg.OpenAPIPass); err != nil || !ok {
		fmt.Fprintf(os.Stderr, "auth: ok=%v err=%v\n", ok, err)
		os.Exit(2)
	}
	outs, _, err := c.GetDatalineOutputIDs(ctx)
	if err != nil || len(outs) == 0 {
		fmt.Fprintf(os.Stderr, "no outputs: %v\n", err)
		os.Exit(3)
	}
	id := outs[0].ResourceID

	vals, _, err := c.GetValues(ctx, []int{id})
	if err != nil || len(vals) == 0 || vals[0].Bool == nil {
		fmt.Fprintf(os.Stderr, "read output %d failed: %v\n", id, err)
		os.Exit(4)
	}
	cur := *vals[0].Bool
	fmt.Printf("output id %d current value = %v\n", id, cur)
	fmt.Printf("writing the SAME value back (no-op)...\n")

	accepted, err := c.SetBoolean(ctx, id, cur)
	if err != nil {
		fmt.Fprintf(os.Stderr, "setValues error: %v\n", err)
		os.Exit(5)
	}
	fmt.Printf("setValues accepted = %v\n", accepted)

	// read back to confirm unchanged
	vals2, _, _ := c.GetValues(ctx, []int{id})
	if len(vals2) > 0 && vals2[0].Bool != nil {
		fmt.Printf("readback value = %v (unchanged: %v)\n", *vals2[0].Bool, *vals2[0].Bool == cur)
	}
	if accepted {
		fmt.Println("OK: setValues wire format works — command path is valid.")
	}
}
