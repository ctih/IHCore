package app

import (
	"bufio"
	"io"
	"net"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"ihc-fw/internal/config"
	"ihc-fw/internal/driver"
	"ihc-fw/internal/northbound"
	"ihc-fw/internal/project"
	"ihc-fw/internal/web"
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

// Turned off, MQTT leaves nothing behind: the broker hears that the controller is gone,
// and the bridge is out of the engine and out of the memory. A broker that is still
// being called when that happens is not used any more.
func TestMQTTOffUnloads(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	var mu sync.Mutex
	var connect []byte
	last := map[string]string{}
	open := 0
	answer := make(chan bool, 2) // lets the broker answer CONNECT
	answer <- true
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				r := bufio.NewReader(c)
				for {
					typ, body, err := readMQTTPacket(r)
					if err != nil {
						return
					}
					switch typ {
					case 1:
						mu.Lock()
						open++
						connect = body
						mu.Unlock()
						<-answer
						_, _ = c.Write([]byte{0x20, 0x02, 0x00, 0x00})
					case 3:
						n := int(body[0])<<8 | int(body[1])
						mu.Lock()
						last[string(body[2:2+n])] = string(body[2+n:])
						mu.Unlock()
					}
				}
			}()
		}
	}()
	status := func() string { mu.Lock(); defer mu.Unlock(); return last["ihc/status"] }
	wait := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal(what)
			}
		}
	}

	p := &project.Project{Resources: []project.Resource{{ID: 4, Kind: "dataline_output", Name: "Relay", Addr: 9}}}
	cfg := &config.Config{HolidayCountry: "DK", MQTTEnabled: true, MQTTHost: "127.0.0.1", MQTTPort: ln.Addr().(*net.TCPAddr).Port, HADiscoveryPrefix: "homeassistant"}
	mock := driver.NewMock()
	a := Build(cfg, p, t.TempDir(), "", "test", mock, mock, nil, nil)
	a.Start()
	defer a.Stop()
	wait("not connected", func() bool { return status() == "online" })
	mu.Lock()
	if !strings.Contains(string(connect), "ihc/status\x00\x07offline") {
		t.Errorf("no last will: %q", connect)
	}
	mu.Unlock()
	gone := make(chan bool)
	a.mu.Lock()
	runtime.SetFinalizer(a.nb, func(*northbound.Bridge) { close(gone) })
	a.mu.Unlock()

	off, on := false, true
	if _, err := a.applySettings(web.SettingsPatch{MQTTEnabled: &off}); err != nil {
		t.Fatal(err)
	}
	wait("no goodbye", func() bool { return status() == "offline" })
	wait("the bridge is still in the memory", func() bool {
		runtime.GC()
		select {
		case <-gone:
			return true
		default:
			return false
		}
	})

	// on and off again before the broker answers
	if _, err := a.applySettings(web.SettingsPatch{MQTTEnabled: &on}); err != nil {
		t.Fatal(err)
	}
	wait("no second call", func() bool { mu.Lock(); defer mu.Unlock(); return open == 2 })
	if _, err := a.applySettings(web.SettingsPatch{MQTTEnabled: &off}); err != nil {
		t.Fatal(err)
	}
	answer <- true
	time.Sleep(200 * time.Millisecond)
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.mq != nil || a.nb != nil || status() != "offline" {
		t.Errorf("connected although it is off: %v %v %s", a.mq != nil, a.nb != nil, status())
	}
}
