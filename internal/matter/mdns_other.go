//go:build !linux

package matter

import "net"

func multicastOptions(*net.UDPConn, bool) {}
