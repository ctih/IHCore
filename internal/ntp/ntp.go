// Package ntp is a tiny, dependency-free SNTP client (RFC 4330) plus the
// platform glue to set the system clock from it. The stock Java app used to keep
// the controller's clock in step (ntpdate on boot + /etc/ntp.conf); once ihcd
// replaces it, nothing does, and the RTC on these boards drifts to ~2010 — which
// breaks TLS (modern certs' notBefore is after 2010), the holiday fetch (wrong
// year) and every Time/Date/Weekday schedule. So the daemon syncs time itself.
//
// Query/QueryAny are portable (plain UDP) and host-testable; actually setting the
// clock is Linux-only (see clock_linux.go / clock_other.go).
package ntp

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"
)

// ntpUnixEpochOffset is the number of seconds between the NTP epoch (1 Jan 1900)
// and the Unix epoch (1 Jan 1970).
const ntpUnixEpochOffset = 2208988800

// DefaultServers is the fallback server list when the config names none.
var DefaultServers = []string{
	"0.pool.ntp.org", "1.pool.ntp.org", "2.pool.ntp.org", "3.pool.ntp.org",
}

// Query asks one NTP server for the current time over SNTP (RFC 4330, client
// mode). server may be "host" or "host:port" (port 123 is assumed).
func Query(server string, timeout time.Duration) (time.Time, error) {
	addr := server
	if !strings.Contains(addr, ":") {
		addr += ":123"
	}
	conn, err := net.DialTimeout("udp", addr, timeout)
	if err != nil {
		return time.Time{}, err
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(timeout)); err != nil {
		return time.Time{}, err
	}

	req := make([]byte, 48)
	req[0] = 0x23 // LI=0, VN=4, Mode=3 (client)
	if _, err := conn.Write(req); err != nil {
		return time.Time{}, err
	}

	resp := make([]byte, 48)
	n, err := conn.Read(resp)
	if err != nil {
		return time.Time{}, err
	}
	if n < 48 {
		return time.Time{}, fmt.Errorf("short NTP reply (%d bytes)", n)
	}

	// Transmit timestamp: seconds at bytes 40..43, fraction at 44..47 (big-endian).
	secs := binary.BigEndian.Uint32(resp[40:44])
	frac := binary.BigEndian.Uint32(resp[44:48])
	if secs == 0 {
		return time.Time{}, errors.New("NTP reply has a zero transmit timestamp")
	}
	nsec := (int64(frac) * 1e9) >> 32
	return time.Unix(int64(secs)-ntpUnixEpochOffset, nsec).UTC(), nil
}

// QueryAny tries each server in turn and returns the first plausible time and the
// server that answered. A reply before 2020 is rejected as implausible.
func QueryAny(servers []string, timeout time.Duration) (time.Time, string, error) {
	if len(servers) == 0 {
		servers = DefaultServers
	}
	var last error
	for _, s := range servers {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		t, err := Query(s, timeout)
		if err != nil {
			last = err
			continue
		}
		if t.Year() < 2020 {
			last = fmt.Errorf("%s returned an implausible time %v", s, t)
			continue
		}
		return t, s, nil
	}
	if last == nil {
		last = errors.New("no NTP servers configured")
	}
	return time.Time{}, "", last
}
