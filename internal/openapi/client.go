// Package openapi is a minimal, dependency-free SOAP client for the LK IHC
// controller's Open API (service "OpenAPIService", namespace "utcs"), served
// over HTTPS on :443. It is the Phase 1 southbound: the HA bridge uses it to
// read/subscribe to resource values from the stock app and to push commands,
// without touching the hardware the stock app owns.
//
// The WSDL uses gSOAP document/literal with numbered message parts
// (authenticate1/2 = user/pass, getValues1 = int[] ids, waitForEvents1 = int
// timeout, etc.). Dispatch is by the SOAPAction header.
package openapi

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"regexp"
	"strconv"
	"strings"
)

const (
	nsEnvelope = "http://schemas.xmlsoap.org/soap/envelope/"
	xmlHeader  = `<?xml version="1.0" encoding="UTF-8"?>`
)

// Client talks to one OpenAPIService endpoint. A cookie jar carries the session
// established by Authenticate across subsequent calls.
type Client struct {
	Endpoint string
	HTTP     *http.Client
}

// New builds a client. The stock controller's web server is a 2017-era Java
// stack that only negotiates legacy TLS (old protocol versions and RSA/CBC
// cipher suites), so the client is configured for maximum backward
// compatibility: MinVersion TLS 1.0 and the legacy cipher suites explicitly
// enabled. The certificate is self-signed, so verification is skipped (the
// connection is to localhost on-box, or a device the operator trusts).
//
// This legacy posture is a Phase-1-only concession for talking to the STOCK
// app; our own firmware serves modern TLS 1.3 (see FIRMWARE-DESIGN.md §4.4).
func New(endpoint string) *Client {
	jar, _ := cookiejar.New(nil)
	return &Client{
		Endpoint: endpoint,
		HTTP: &http.Client{
			Jar: jar,
			Transport: &http.Transport{
				TLSClientConfig: &tls.Config{
					InsecureSkipVerify: true,
					MinVersion:         tls.VersionTLS10,
					CipherSuites:       legacyCipherSuites(),
				},
			},
		},
	}
}

// legacyCipherSuites returns every cipher suite Go still implements (secure and
// "insecure"), so the handshake can match whatever the old server offers.
func legacyCipherSuites() []uint16 {
	var ids []uint16
	for _, s := range tls.CipherSuites() {
		ids = append(ids, s.ID)
	}
	for _, s := range tls.InsecureCipherSuites() {
		ids = append(ids, s.ID)
	}
	return ids
}

// Call posts one SOAP request to the client's default Endpoint.
func (c *Client) Call(ctx context.Context, soapAction, body string) (int, []byte, error) {
	return c.CallURL(ctx, c.Endpoint, soapAction, body)
}

// CallURL posts one SOAP request to an explicit URL, reusing this client's
// cookie jar and TLS config. This lets a single authenticated session (the
// JSESSIONID the controller sets on authenticate, path "/") span both the
// OpenAPIService and the ControllerService endpoints on the same host.
func (c *Client) CallURL(ctx context.Context, url, soapAction, body string) (int, []byte, error) {
	env := xmlHeader +
		`<SOAP-ENV:Envelope xmlns:SOAP-ENV="` + nsEnvelope + `"` +
		` xmlns:utcs="utcs" xmlns:utcsv="utcs.values"` +
		` xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance"` +
		` xmlns:xsd="http://www.w3.org/2001/XMLSchema">` +
		`<SOAP-ENV:Body>` + body + `</SOAP-ENV:Body></SOAP-ENV:Envelope>`

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(env))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "text/xml; charset=utf-8")
	req.Header.Set("SOAPAction", `"`+soapAction+`"`)

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	return resp.StatusCode, data, err
}

var reInt = regexp.MustCompile(`>\s*(-?\d+)\s*<`)
var reBool = regexp.MustCompile(`>\s*(true|false|1|0)\s*<`)

// GetAPIVersion calls getAPIVersion. Returns the integer API version (expected
// 5). getAPIVersion takes no parameters: the Wingfoot router dispatches no-arg
// methods by the SOAPAction header alone and requires an EMPTY SOAP Body (a
// body wrapper element would route into the parameter-matching path, which has
// nothing to match for a no-arg method).
func (c *Client) GetAPIVersion(ctx context.Context) (int, []byte, error) {
	status, raw, err := c.Call(ctx, "getAPIVersion", ``)
	if err != nil {
		return 0, raw, err
	}
	if status != http.StatusOK {
		return 0, raw, fmt.Errorf("HTTP %d", status)
	}
	m := reInt.FindSubmatch(raw)
	if m == nil {
		return 0, raw, fmt.Errorf("no integer in response")
	}
	v, _ := strconv.Atoi(string(m[1]))
	return v, raw, nil
}

// Authenticate logs in; the resulting session cookie is stored in the jar.
// authenticate1=user, authenticate2=pass; response authenticate3 is a boolean.
func (c *Client) Authenticate(ctx context.Context, user, pass string) (bool, []byte, error) {
	body := `<utcs:authenticate1>` + xmlEscape(user) + `</utcs:authenticate1>` +
		`<utcs:authenticate2>` + xmlEscape(pass) + `</utcs:authenticate2>`
	status, raw, err := c.Call(ctx, "authenticate", body)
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

func xmlEscape(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;")
	return r.Replace(s)
}
