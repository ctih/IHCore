package openapi

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
)

// This file implements the project UPLOAD path, which lives on the controller's
// ControllerService (not OpenAPIService). IHC Visual uses the same sequence to
// push a .vis: authenticate (OpenAPIService) → enterProjectChangeMode → N×
// storeIHCProjectSegment → exitProjectChangeMode. The controller writes the
// segments to a temporary file and, on the final segment, calls
// setAndParseProject, which parses, activates, and backs up the new project —
// so value-resource caches are rebuilt properly (unlike a raw file swap).
//
// Authentication is shared: the JSESSIONID the controller sets on authenticate
// (path "/") is carried by the same cookie jar to the ControllerService URL.

// EnterProjectChangeMode puts the controller into project-change mode. No-arg
// method: empty body. csURL is the ControllerService endpoint.
func (c *Client) EnterProjectChangeMode(ctx context.Context, csURL string) (bool, []byte, error) {
	return c.boolCall(ctx, csURL, "enterProjectChangeMode", ``)
}

// ExitProjectChangeMode leaves project-change mode. No-arg method.
func (c *Client) ExitProjectChangeMode(ctx context.Context, csURL string) (bool, []byte, error) {
	return c.boolCall(ctx, csURL, "exitProjectChangeMode", ``)
}

// StoreProjectSegment uploads one raw segment. The controller appends segments
// to a temp file; segment is 0-based and total is the segment count. On the
// final segment the controller parses and activates the project, and the return
// boolean reports whether the assembled project parsed.
func (c *Client) StoreProjectSegment(ctx context.Context, csURL, filename string, data []byte, segment, total int) (bool, []byte, error) {
	body := `<utcs:storeIHCProjectSegment1>` +
		`<utcs:data>` + base64.StdEncoding.EncodeToString(data) + `</utcs:data>` +
		`<utcs:filename>` + xmlEscape(filename) + `</utcs:filename>` +
		`</utcs:storeIHCProjectSegment1>` +
		fmt.Sprintf(`<utcs:storeIHCProjectSegment2>%d</utcs:storeIHCProjectSegment2>`, segment) +
		fmt.Sprintf(`<utcs:storeIHCProjectSegment3>%d</utcs:storeIHCProjectSegment3>`, total)
	return c.boolCall(ctx, csURL, "storeIHCProjectSegment", body)
}

// UploadProject pushes a whole project (raw bytes, as served by DownloadProject
// — i.e. the gzip the controller stores as ihcproject.gz) to csURL. It must be
// called on an already-authenticated client. Returns true if the controller
// accepted and parsed the project.
func (c *Client) UploadProject(ctx context.Context, csURL, filename string, data []byte) (bool, error) {
	const chunk = 7500 // getIHCProjectSegmentationSize()
	total := (len(data) + chunk - 1) / chunk
	if total == 0 {
		total = 1
	}

	ok, _, err := c.EnterProjectChangeMode(ctx, csURL)
	if err != nil {
		return false, fmt.Errorf("enterProjectChangeMode: %w", err)
	}
	if !ok {
		return false, fmt.Errorf("enterProjectChangeMode returned false (busy or not authorized)")
	}

	parsed := false
	for i := 0; i < total; i++ {
		lo := i * chunk
		hi := lo + chunk
		if hi > len(data) {
			hi = len(data)
		}
		res, _, err := c.StoreProjectSegment(ctx, csURL, filename, data[lo:hi], i, total)
		if err != nil {
			_, _, _ = c.ExitProjectChangeMode(ctx, csURL)
			return false, fmt.Errorf("storeIHCProjectSegment %d/%d: %w", i, total, err)
		}
		if i == total-1 {
			// The final segment's return value is setAndParseProject's result.
			parsed = res
		} else if !res {
			_, _, _ = c.ExitProjectChangeMode(ctx, csURL)
			return false, fmt.Errorf("storeIHCProjectSegment %d/%d rejected", i, total)
		}
	}

	if _, _, err := c.ExitProjectChangeMode(ctx, csURL); err != nil {
		return parsed, fmt.Errorf("exitProjectChangeMode: %w", err)
	}
	return parsed, nil
}

// boolCall posts a request expected to return a single boolean.
func (c *Client) boolCall(ctx context.Context, url, action, body string) (bool, []byte, error) {
	status, raw, err := c.CallURL(ctx, url, action, body)
	if err != nil {
		return false, raw, err
	}
	if status != http.StatusOK {
		return false, raw, fmt.Errorf("HTTP %d", status)
	}
	m := reBool.FindSubmatch(raw)
	ok := m != nil && (string(m[1]) == "true" || string(m[1]) == "1")
	return ok, raw, nil
}
