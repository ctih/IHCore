// Package certs carries a CA certificate bundle embedded into the firmware
// binary, so the controller can verify TLS server certificates even though the
// bare embedded root filesystem ships no system CA store (Go's default roots are
// empty there, which makes every HTTPS fetch fail with "certificate signed by
// unknown authority"). Anything in the firmware that speaks HTTPS — the holiday
// feed today, future cloud/API calls — should dial through HTTPClient or set
// Pool() as its tls.Config.RootCAs.
package certs

import (
	"crypto/tls"
	"crypto/x509"
	_ "embed"
	"net"
	"net/http"
	"sync"
	"time"
)

//go:embed cacert.pem
var caPEM []byte

var (
	poolOnce sync.Once
	pool     *x509.CertPool
)

// Pool returns a certificate pool built once from the embedded CA bundle.
// It never returns nil; a parse failure just yields an empty pool.
func Pool() *x509.CertPool {
	poolOnce.Do(func() {
		pool = x509.NewCertPool()
		pool.AppendCertsFromPEM(caPEM)
	})
	return pool
}

// HTTPClient returns an *http.Client that verifies TLS against the embedded CA
// bundle, with timeouts suited to a flaky WiFi/USB uplink. timeout bounds the
// whole request; zero means no overall deadline (the dial/handshake timeouts
// still apply).
func HTTPClient(timeout time.Duration) *http.Client {
	tr := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		TLSClientConfig:       &tls.Config{RootCAs: Pool()},
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 15 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		ForceAttemptHTTP2:     true,
	}
	return &http.Client{Timeout: timeout, Transport: tr}
}
