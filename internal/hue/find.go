package hue

import (
	"bytes"
	"context"
	"net"
	"slices"
	"strings"
	"sync"
	"time"
)

// query is the question "who is a Hue Bridge" (multicast DNS), with a wish to be
// answered directly.
var query = append([]byte{0, 0, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0}, "\x04_hue\x04_tcp\x05local\x00\x00\x0c\x80\x01"...)

// Find looks for bridges on every network the controller is in.
func Find(ctx context.Context) []Info {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	var mu sync.Mutex
	hosts := map[string]bool{}
	var all sync.WaitGroup
	for _, ip := range ownAddresses() {
		// The system sends from the interface that has the address.
		c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: ip})
		if err != nil {
			continue
		}
		all.Go(func() {
			defer c.Close()
			to := &net.UDPAddr{IP: net.IPv4(224, 0, 0, 251), Port: 5353}
			buf := make([]byte, 9000)
			for range 3 { // a question may get lost
				_, _ = c.WriteToUDP(query, to)
				_ = c.SetReadDeadline(time.Now().Add(time.Second))
				for {
					n, from, err := c.ReadFromUDP(buf)
					if err != nil {
						break
					}
					if isBridge(buf[:n]) {
						mu.Lock()
						hosts[from.IP.String()] = true
						mu.Unlock()
					}
				}
			}
		})
	}
	all.Wait()

	found := []Info{}
	for h := range hosts {
		all.Go(func() {
			in, err := Look(ctx, h)
			if err != nil {
				return
			}
			mu.Lock()
			defer mu.Unlock()
			if !slices.ContainsFunc(found, func(o Info) bool { return o.ID == in.ID }) {
				found = append(found, in)
			}
		})
	}
	all.Wait()
	slices.SortFunc(found, func(a, b Info) int { return strings.Compare(a.Host, b.Host) })
	return found
}

// isBridge reports whether p is an answer about a Hue Bridge. What it says is checked
// afterwards, by asking the device itself.
func isBridge(p []byte) bool {
	return len(p) > 12 && p[2]&0x80 != 0 && bytes.Contains(bytes.ToLower(p), []byte("\x04_hue\x04_tcp"))
}

// ownAddresses returns the IPv4 addresses of the controller's networks.
func ownAddresses() (ips []net.IP) {
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		if i.Flags&net.FlagUp == 0 || i.Flags&net.FlagMulticast == 0 || i.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil {
				ips = append(ips, n.IP)
			}
		}
	}
	return ips
}
