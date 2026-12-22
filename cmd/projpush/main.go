// Command projpush uploads a project file to a controller using the same
// ControllerService segmented-store sequence IHC Visual uses. It authenticates
// against the OpenAPIService endpoint, then streams the project to the
// ControllerService endpoint; the controller parses and activates it.
//
// Usage:
//
//	projpush <host> <user> <pass> <gzfile>
//
// Example (load the project pulled from prod onto the test controller):
//
//	projpush 192.168.1.11 admin admin /tmp/prod.gz
//
// The password is never printed.
package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"ihc-fw/internal/openapi"
)

func main() {
	if len(os.Args) < 5 {
		fmt.Fprintln(os.Stderr, "usage: projpush <host> <user> <pass> <gzfile>")
		os.Exit(2)
	}
	host, user, pass, gzfile := os.Args[1], os.Args[2], os.Args[3], os.Args[4]
	openAPIURL := "https://" + host + "/ws/OpenAPIService"
	ctrlURL := "https://" + host + "/ws/ControllerService"

	data, err := os.ReadFile(gzfile)
	if err != nil {
		fmt.Printf("read %s ERROR: %v\n", gzfile, err)
		os.Exit(1)
	}
	fmt.Printf("host: %s\nfile: %s (%d bytes)\n", host, gzfile, len(data))

	c := openapi.New(openAPIURL)
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()

	ok, _, err := c.Authenticate(ctx, user, pass)
	if err != nil {
		fmt.Printf("authenticate ERROR: %v\n", err)
		os.Exit(1)
	}
	if !ok {
		fmt.Println("authenticate: rejected")
		os.Exit(1)
	}
	fmt.Println("authenticated: true")

	// Show the project revision before, so the change is visible.
	if pi, _, err := c.GetProjectInfo(ctx); err == nil {
		fmt.Printf("before: revision=%d.%d customer=%q\n",
			pi.ProjectMajorRevision, pi.ProjectMinorRevision, pi.CustomerName)
	}

	fmt.Println("uploading (enter change mode -> segments -> exit)...")
	parsed, err := c.UploadProject(ctx, ctrlURL, "ihcproject.gz", data)
	if err != nil {
		fmt.Printf("upload ERROR: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("project parsed/activated: %v\n", parsed)
	if !parsed {
		fmt.Println("WARNING: controller reported the project did not parse")
		os.Exit(3)
	}

	// Confirm the new revision/customer took effect.
	time.Sleep(2 * time.Second)
	if pi, _, err := c.GetProjectInfo(ctx); err == nil {
		fmt.Printf("after:  revision=%d.%d customer=%q installer=%q\n",
			pi.ProjectMajorRevision, pi.ProjectMinorRevision, pi.CustomerName, pi.InstallerName)
	}
	fmt.Println("OK")
}
