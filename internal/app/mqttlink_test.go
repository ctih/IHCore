package app

import (
	"bufio"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"ihc-fw/internal/config"
	"ihc-fw/internal/driver"
	"ihc-fw/internal/project"
)

// readMQTTPacket reads one MQTT control packet (type nibble + body).
func readMQTTPacket(r *bufio.Reader) (byte, []byte, error) {
	h, err := r.ReadByte()
	if err != nil {
		return 0, nil, err
	}
	n, mul := 0, 1
	for {
		b, err := r.ReadByte()
		if err != nil {
			return 0, nil, err
		}
		n += int(b&0x7f) * mul
		if b&0x80 == 0 {
			break
		}
		mul *= 128
	}
	body := make([]byte, n)
	_, err = io.ReadFull(r, body)
	return h >> 4, body, err
}

// TestMQTTSupervisorReconnects: the broker drops the first session right after
// the bridge subscribed; the supervisor must redial and resubscribe on the same
// bridge (no rebuild, so no duplicate change publishers).
func TestMQTTSupervisorReconnects(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	var mu sync.Mutex
	conns, subs := 0, 0
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			conns++
			n := conns
			mu.Unlock()
			go func(c net.Conn, n int) {
				defer c.Close()
				r := bufio.NewReader(c)
				for {
					typ, _, err := readMQTTPacket(r)
					if err != nil {
						return
					}
					switch typ {
					case 1: // CONNECT
						_, _ = c.Write([]byte{0x20, 0x02, 0x00, 0x00})
					case 8: // SUBSCRIBE
						mu.Lock()
						subs++
						mu.Unlock()
						if n == 1 {
							return // drop the first session
						}
					case 12: // PINGREQ
						_, _ = c.Write([]byte{0xd0, 0x00})
					}
				}
			}(c, n)
		}
	}()

	p := &project.Project{Resources: []project.Resource{{ID: 4, Kind: "dataline_output", Name: "Relay", Addr: 9}}}
	port := ln.Addr().(*net.TCPAddr).Port
	cfg := &config.Config{HolidayCountry: "DK", MQTTEnabled: true, MQTTHost: "127.0.0.1", MQTTPort: port, HADiscoveryPrefix: "homeassistant"}
	if !cfg.HasMQTT() {
		t.Fatal("test config should enable MQTT")
	}
	mock := driver.NewMock()
	a := Build(cfg, p, t.TempDir(), "", "test", mock, mock, nil, nil)
	a.Start()
	defer a.Stop()

	var firstNB any
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		a.mu.Lock()
		nb := a.nb
		a.mu.Unlock()
		if firstNB == nil && nb != nil {
			firstNB = nb
		}
		mu.Lock()
		c, s := conns, subs
		mu.Unlock()
		if c >= 2 && s >= 2 {
			a.mu.Lock()
			same := any(a.nb) == firstNB && a.mq != nil
			a.mu.Unlock()
			if !same {
				t.Fatal("bridge was rebuilt or not connected after reconnect")
			}
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	t.Fatalf("no reconnect: conns=%d subs=%d", conns, subs)
}

// Every controller has its own name at the broker.
func TestClientID(t *testing.T) {
	for mac, want := range map[string]string{
		"02:00:00:0a:0b:0c\n": "ihc-controller-0a0b0c", "02:00:00:0a:0b:0d": "ihc-controller-0a0b0d",
		"": "ihc-controller", "nonsense": "ihc-controller",
	} {
		if got := clientIDFor(mac); got != want {
			t.Errorf("%q: %q, want %q", mac, got, want)
		}
	}
}
