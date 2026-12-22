// Command projpull downloads the controller's project file over the Open API
// and writes it to disk. The project is served in segments (base64) which this
// tool concatenates into the raw bytes the controller stores as
// storage/ihcproject.gz.
//
// Usage:
//
//	projpull <endpoint> <user> <pass> <outfile>
//
// Example (run ON the test controller, pulling from the one in daily use):
//
//	projpull https://192.168.1.10/ws/OpenAPIService admin admin /tmp/prod.gz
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
		fmt.Fprintln(os.Stderr, "usage: projpull <endpoint> <user> <pass> <outfile>")
		os.Exit(2)
	}
	endpoint, user, pass, outfile := os.Args[1], os.Args[2], os.Args[3], os.Args[4]

	c := openapi.New(endpoint)
	fmt.Printf("endpoint: %s\n", endpoint)

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	ok, _, err := c.Authenticate(ctx, user, pass)
	if err != nil {
		fmt.Printf("authenticate ERROR: %v\n", err)
		os.Exit(1)
	}
	if !ok {
		fmt.Println("authenticate: rejected (wrong credentials?)")
		os.Exit(1)
	}
	fmt.Println("authenticated: true")

	pi, _, err := c.GetProjectInfo(ctx)
	if err != nil {
		fmt.Printf("getProjectInfo ERROR: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("project: visual=%d.%d revision=%d.%d customer=%q installer=%q\n",
		pi.VisualMajorVersion, pi.VisualMinorVersion,
		pi.ProjectMajorRevision, pi.ProjectMinorRevision,
		pi.CustomerName, pi.InstallerName)

	n, err := c.GetProjectNumberOfSegments(ctx)
	if err != nil {
		fmt.Printf("numberOfSegments ERROR: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("segments: %d\n", n)

	if os.Getenv("IHC_DEBUG") != "" {
		type combo struct{ idx, maj, min int }
		combos := []combo{
			{0, pi.VisualMajorVersion, pi.VisualMinorVersion},
			{1, pi.VisualMajorVersion, pi.VisualMinorVersion},
			{1, 0, 0},
			{0, 0, 0},
			{1, pi.VisualMinorVersion, pi.VisualMajorVersion},
		}
		for _, cb := range combos {
			_, raw, err := c.GetProjectSegmentRaw(ctx, cb.idx, cb.maj, cb.min)
			nilResp := bytesHas(raw, `nil="true"`)
			fmt.Printf("idx=%d maj=%d min=%d -> len=%d nil=%v err=%v\n",
				cb.idx, cb.maj, cb.min, len(raw), nilResp, err)
			if !nilResp && err == nil {
				fmt.Printf("  first 1400B:\n%s\n", head(raw, 1400))
				break
			}
		}
		os.Exit(0)
	}

	data, filename, err := c.DownloadProject(ctx)
	if err != nil {
		fmt.Printf("download ERROR: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("downloaded: %d bytes (server filename %q)\n", len(data), filename)

	if err := os.WriteFile(outfile, data, 0o644); err != nil {
		fmt.Printf("write ERROR: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("wrote: %s\n", outfile)
	fmt.Println("OK")
}

func bytesHas(b []byte, s string) bool {
	return len(s) == 0 || (len(b) >= len(s) && indexOf(b, s) >= 0)
}

func indexOf(b []byte, s string) int {
	sb := []byte(s)
	for i := 0; i+len(sb) <= len(b); i++ {
		if string(b[i:i+len(sb)]) == s {
			return i
		}
	}
	return -1
}

func head(b []byte, n int) string {
	if len(b) > n {
		return string(b[:n]) + "…"
	}
	return string(b)
}
