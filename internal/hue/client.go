// Package hue connects the controller to a Philips Hue Bridge on the same network, with
// version 2 of the bridge's interface: it reads the sensors and switches once, and then
// the bridge tells about every change by itself (docs/hue.md).
package hue

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"ihc-fw/internal/brand"
)

type client = *http.Client

// What can go wrong in a way the user can do something about.
var (
	ErrButton = errors.New("the button on the bridge has not been pressed")
	ErrKey    = errors.New("the bridge does not know this controller any more")
	ErrOther  = errors.New("another device answers at this address, or the bridge has a new certificate")
	ErrOld    = errors.New("this bridge is too old: it does not have the new interface")
	ErrNone   = errors.New("no Hue Bridge answers at this address")
)

// firstV2 is the first software of the bridge with the interface used here.
const firstV2 = 1948086000

// Access is all it takes to talk to a bridge again.
type Access struct {
	Host string `json:"host"`
	ID   string `json:"id"`
	Name string `json:"name"`
	Key  string `json:"key"`
	Cert string `json:"cert"` // SHA-256 of the certificate it had when it was paired
}

// client returns an HTTP client that talks to this bridge only. The certificate of a
// bridge is made by itself or by its maker, so there is nobody to ask about it; it is
// remembered instead. seen gets it when it is not known yet.
func (a Access) client(seen *string) *http.Client {
	t := &http.Transport{
		DialContext:           (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 15 * time.Second}).DialContext,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 10 * time.Second,
		IdleConnTimeout:       90 * time.Second,
		MaxConnsPerHost:       3, // the bridge refuses more
		TLSClientConfig: &tls.Config{
			MinVersion:         tls.VersionTLS12,
			InsecureSkipVerify: true, // VerifyConnection does it
			VerifyConnection: func(cs tls.ConnectionState) error {
				sum := sha256.Sum256(cs.PeerCertificates[0].Raw)
				cert := hex.EncodeToString(sum[:])
				if a.Cert != "" && cert != a.Cert {
					return ErrOther
				}
				if seen != nil {
					*seen = cert
				}
				return nil
			},
		},
	}
	return &http.Client{Transport: t, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func (a Access) request(ctx context.Context, method, path string, body any) (*http.Request, error) {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, "https://"+a.Host+path, r)
	if err != nil {
		return nil, err
	}
	if a.Key != "" {
		req.Header.Set("hue-application-key", a.Key)
	}
	return req, nil
}

// do sends a request and checks the answer's status.
func do(c *http.Client, req *http.Request) (*http.Response, error) {
	res, err := c.Do(req)
	if err != nil {
		if errors.Is(err, ErrOther) {
			return nil, ErrOther
		}
		var u *url.Error
		if errors.As(err, &u) { // without the address, which the user knows
			err = u.Err
		}
		return nil, err
	}
	switch res.StatusCode {
	case http.StatusOK, http.StatusMultiStatus:
		return res, nil
	case http.StatusUnauthorized, http.StatusForbidden:
		err = ErrKey
	case http.StatusBadRequest, http.StatusNotFound:
		err = fmt.Errorf("%w: %s", errRefused, res.Status)
	default:
		err = fmt.Errorf("the bridge answers %s", res.Status)
	}
	res.Body.Close()
	return nil, err
}

// CleanHost takes what a user types as an address.
func CleanHost(s string) (string, error) {
	s = strings.TrimSpace(s)
	for _, p := range []string{"https://", "http://"} {
		s = strings.TrimPrefix(s, p)
	}
	s = strings.TrimSuffix(s, "/")
	host, port, err := net.SplitHostPort(s)
	if err != nil {
		host, port = s, ""
	}
	ok := host != "" && len(host) < 254
	for _, r := range host {
		ok = ok && (r == '.' || r == '-' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z')
	}
	if n, err := strconv.Atoi(port); port != "" && (err != nil || n < 1 || n > 65535) {
		ok = false
	}
	if !ok {
		return "", errors.New("this is not an address")
	}
	return s, nil
}

// Info is what a bridge tells everybody about itself.
type Info struct {
	Host  string `json:"host"`
	ID    string `json:"id"`
	Name  string `json:"name"`
	Model string `json:"model"`
	Old   bool   `json:"old"` // without the interface used here
	cert  string
}

// Look asks the device at an address whether it is a bridge.
func Look(ctx context.Context, host string) (Info, error) {
	a, in := Access{Host: host}, Info{Host: host}
	c := a.client(&in.cert)
	defer c.CloseIdleConnections()
	req, err := a.request(ctx, "GET", "/api/0/config", nil)
	if err != nil {
		return in, err
	}
	res, err := do(c, req)
	if err != nil {
		return in, ErrNone
	}
	defer res.Body.Close()
	var v struct{ Name, BridgeID, ModelID, SWVersion string }
	if json.NewDecoder(io.LimitReader(res.Body, 1<<16)).Decode(&v) != nil || v.BridgeID == "" {
		return in, ErrNone
	}
	sw, _ := strconv.Atoi(v.SWVersion)
	in.ID, in.Name, in.Model, in.Old = strings.ToLower(v.BridgeID), v.Name, v.ModelID, v.ModelID == "BSB001" || sw < firstV2
	return in, nil
}

// Pair gets a key from the bridge, which gives one for half a minute after its button
// was pressed; ErrButton means to try again.
func Pair(ctx context.Context, host string) (Access, error) {
	in, err := Look(ctx, host)
	if err != nil {
		return Access{}, err
	}
	if in.Old {
		return Access{}, ErrOld
	}
	a := Access{Host: host, ID: in.ID, Name: in.Name, Cert: in.cert}
	c := a.client(nil)
	defer c.CloseIdleConnections()
	req, err := a.request(ctx, "POST", "/api", map[string]string{"devicetype": strings.ToLower(brand.Name) + "#controller"})
	if err != nil {
		return a, err
	}
	res, err := do(c, req)
	if err != nil {
		return a, err
	}
	defer res.Body.Close()
	var v []struct {
		Success struct{ Username string }
		Error   struct {
			Type        int
			Description string
		}
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<16)).Decode(&v); err != nil || len(v) == 0 {
		return a, ErrNone
	}
	switch {
	case v[0].Success.Username != "":
		a.Key = v[0].Success.Username
		return a, nil
	case v[0].Error.Type == 101:
		return a, ErrButton
	}
	return a, errors.New(v[0].Error.Description)
}

// read fetches the resources of the bridge, without those that are of no use here. The
// answer of a big house is long, so it is taken apart while it comes in.
func (a Access) read(ctx context.Context, c *http.Client) ([]*resource, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := a.request(ctx, "GET", "/clip/v2/resource", nil)
	if err != nil {
		return nil, err
	}
	res, err := do(c, req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	d := json.NewDecoder(res.Body)
	if err := toList(d, "data"); err != nil {
		return nil, fmt.Errorf("the bridge's answer is not understood: %w", err)
	}
	var all []*resource
	for d.More() {
		r := new(resource)
		if err := decode(d, r); err != nil {
			return nil, err
		}
		if used[r.Type] {
			all = append(all, r)
		}
	}
	if _, err := d.Token(); err != nil { // cut off?
		return nil, err
	}
	_, _ = io.Copy(io.Discard, res.Body) // so that the connection can be used again
	return all, nil
}

// toList moves d into the list with this name of the object it is before.
func toList(d *json.Decoder, name string) error {
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return errors.Join(err, errors.New("no object"))
	}
	for d.More() {
		t, err := d.Token()
		if err != nil {
			return err
		}
		if t == name {
			if t, err := d.Token(); err != nil || t != json.Delim('[') {
				return errors.Join(err, errors.New("no list"))
			}
			return nil
		}
		var skip json.RawMessage
		if err := d.Decode(&skip); err != nil {
			return err
		}
	}
	return errors.New("no " + name)
}

// decode reads one value. A field that is not of the type expected stays empty: the same
// name can mean something else in resources that are not used here.
func decode(d *json.Decoder, v any) error {
	var other *json.UnmarshalTypeError
	if err := d.Decode(v); err != nil && !errors.As(err, &other) {
		return err
	}
	return nil
}

// change is something the bridge tells about.
type change struct {
	Type string // add, update, delete, error
	Data []*resource
}

// maxLine is the longest message of the bridge that is taken.
const maxLine = 4 << 20

// listen opens the bridge's stream of changes and hands them on until it ends. opened is
// called when it is open.
func (a Access) listen(ctx context.Context, c *http.Client, opened func(), got func([]change)) error {
	req, err := a.request(ctx, "GET", "/eventstream/clip/v2", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "text/event-stream")
	res, err := do(c, req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	opened()
	sc := bufio.NewScanner(res.Body)
	sc.Buffer(make([]byte, 0, 16<<10), maxLine)
	for sc.Scan() {
		data, ok := bytes.CutPrefix(sc.Bytes(), []byte("data:"))
		if !ok {
			continue
		}
		var cs []change
		if err := decode(json.NewDecoder(bytes.NewReader(data)), &cs); err != nil {
			return fmt.Errorf("a message of the bridge is not understood: %w", err)
		}
		got(cs)
	}
	if err := sc.Err(); err != nil {
		return err
	}
	return io.EOF
}
