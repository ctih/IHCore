package matter

import (
	"net"
	"syscall"
)

const (
	ipMulticastAll   = 49 // IP_MULTICAST_ALL
	ipv6MulticastAll = 29 // IPV6_MULTICAST_ALL
)

// multicastOptions: programs on this computer hear us too, packets are marked as local
// (255), and only what comes in over the interface of the socket is wanted.
func multicastOptions(c *net.UDPConn, v6 bool) {
	raw, err := c.SyscallConn()
	if err != nil {
		return
	}
	raw.Control(func(fd uintptr) {
		set := func(level, option, value int) { syscall.SetsockoptInt(int(fd), level, option, value) }
		if v6 {
			set(syscall.IPPROTO_IPV6, syscall.IPV6_MULTICAST_LOOP, 1)
			set(syscall.IPPROTO_IPV6, syscall.IPV6_MULTICAST_HOPS, 255)
			set(syscall.IPPROTO_IPV6, syscall.IPV6_UNICAST_HOPS, 255)
			set(syscall.IPPROTO_IPV6, ipv6MulticastAll, 0)
			return
		}
		set(syscall.IPPROTO_IP, syscall.IP_MULTICAST_LOOP, 1)
		set(syscall.IPPROTO_IP, syscall.IP_MULTICAST_TTL, 255)
		set(syscall.IPPROTO_IP, syscall.IP_TTL, 255)
		set(syscall.IPPROTO_IP, ipMulticastAll, 0)
	})
}
