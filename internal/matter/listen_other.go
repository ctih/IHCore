//go:build !linux

package matter

import "net"

func listenBoth(port int) (*net.UDPConn, error) {
	return net.ListenUDP("udp", &net.UDPAddr{Port: port})
}
