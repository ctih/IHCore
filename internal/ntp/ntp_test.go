package ntp

import (
	"encoding/binary"
	"net"
	"testing"
	"time"
)

// fakeServer replies to one SNTP request on a loopback UDP socket with the given
// transmit timestamp, then stops. Returns the address to query.
func fakeServer(t *testing.T, reply time.Time) string {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	go func() {
		defer pc.Close()
		buf := make([]byte, 48)
		_ = pc.SetReadDeadline(time.Now().Add(3 * time.Second))
		n, addr, err := pc.ReadFrom(buf)
		if err != nil || n < 48 {
			return
		}
		resp := make([]byte, 48)
		resp[0] = 0x24 // LI=0, VN=4, Mode=4 (server)
		secs := uint32(reply.Unix() + ntpUnixEpochOffset)
		binary.BigEndian.PutUint32(resp[40:44], secs)
		binary.BigEndian.PutUint32(resp[44:48], 0x80000000) // .5 s fraction
		_, _ = pc.WriteTo(resp, addr)
	}()
	return pc.LocalAddr().String()
}

func TestQueryDecodesTransmitTimestamp(t *testing.T) {
	want := time.Date(2026, 12, 17, 10, 30, 0, 0, time.UTC)
	addr := fakeServer(t, want)

	got, err := Query(addr, 2*time.Second)
	if err != nil {
		t.Fatalf("Query: %v", err)
	}
	// Expect want + 0.5s fraction, within a small tolerance.
	diff := got.Sub(want)
	if diff < 400*time.Millisecond || diff > 600*time.Millisecond {
		t.Fatalf("got %v, want ~%v (+0.5s); diff %v", got, want, diff)
	}
}

func TestQueryAnyRejectsImplausibleTime(t *testing.T) {
	old := time.Date(2010, 10, 11, 0, 0, 0, 0, time.UTC)
	addr := fakeServer(t, old)

	if _, _, err := QueryAny([]string{addr}, 2*time.Second); err == nil {
		t.Fatal("expected QueryAny to reject a pre-2020 timestamp")
	}
}

func TestQueryAnyFallsThrough(t *testing.T) {
	want := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	good := fakeServer(t, want)
	// First server is a dead port (nothing listening) -> should fall through.
	_, srv, err := QueryAny([]string{"127.0.0.1:1", good}, 2*time.Second)
	if err != nil {
		t.Fatalf("QueryAny: %v", err)
	}
	if srv != good {
		t.Fatalf("answered by %q, want %q", srv, good)
	}
}
