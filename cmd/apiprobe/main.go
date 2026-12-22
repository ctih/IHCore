// Command apiprobe validates the Phase 1 southbound transport: it connects to
// the controller's local Open API over HTTPS and calls getAPIVersion, which
// needs no login (only the "openapi" access right, which localhost holds). This
// proves the :443 server, TLS, access control, and our SOAP framing — all
// read-only, touching no hardware and not disturbing the stock app.
//
// Usage:
//
//	apiprobe [endpoint] [user] [pass]
//
// endpoint defaults to https://127.0.0.1/OpenAPIService. If user+pass are
// given, it also tries authenticate (for the operator to test their own
// credentials); the password is never printed.
package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"ihc-fw/internal/openapi"
)

func main() {
	endpoint := "https://127.0.0.1/OpenAPIService"
	if len(os.Args) > 1 {
		endpoint = os.Args[1]
	}
	c := openapi.New(endpoint)
	fmt.Printf("endpoint: %s\n", endpoint)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	ver, raw, err := c.GetAPIVersion(ctx)
	fmt.Println("== getAPIVersion ==")
	if err != nil {
		fmt.Printf("ERROR: %v\n", err)
		fmt.Printf("raw (first 600B): %s\n", head(raw, 600))
		os.Exit(1)
	}
	fmt.Printf("API VERSION: %d\n", ver)
	fmt.Printf("raw (first 300B): %s\n", head(raw, 300))

	if len(os.Args) > 3 {
		user, pass := os.Args[2], os.Args[3]
		ctx2, cancel2 := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel2()
		ok, raw2, err := c.Authenticate(ctx2, user, pass)
		fmt.Println("== authenticate ==")
		fmt.Printf("raw (first 800B): %s\n", head(raw2, 800))
		if err != nil {
			fmt.Printf("ERROR: %v\n", err)
			os.Exit(2)
		}
		fmt.Printf("authenticated: %v\n", ok)
	}
	fmt.Println("OK")
}

func head(b []byte, n int) string {
	if len(b) > n {
		return string(b[:n]) + "…"
	}
	return string(b)
}
