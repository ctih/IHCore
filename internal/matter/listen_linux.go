package matter

import (
	"context"
	"fmt"
	"net"
	"syscall"
)

// listenBoth listens on IPv6 and IPv4 with one socket. Go itself does so only if there
// was IPv6 when the program started, and here it may have been turned on later.
func listenBoth(port int) (*net.UDPConn, error) {
	lc := net.ListenConfig{Control: func(_, _ string, raw syscall.RawConn) (err error) {
		err2 := raw.Control(func(fd uintptr) {
			err = syscall.SetsockoptInt(int(fd), syscall.IPPROTO_IPV6, syscall.IPV6_V6ONLY, 0)
		})
		if err == nil {
			err = err2
		}
		return err
	}}
	c, err := lc.ListenPacket(context.Background(), "udp6", fmt.Sprintf("[::]:%d", port))
	if err != nil {
		return nil, err
	}
	return c.(*net.UDPConn), nil
}
