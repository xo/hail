//go:build !windows && !tinygo && !js

package applet

import "net"

// refusedUDP returns c. The system reports a port that no program reads.
func refusedUDP(c net.Conn) net.Conn {
	return c
}
