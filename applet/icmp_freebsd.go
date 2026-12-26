package applet

import "golang.org/x/sys/unix"

// dontFragment is the option of a socket of IPv4 that sets the flag "don't
// fragment".
const dontFragment = unix.IP_DONTFRAG

// pingDevice does nothing: pingSource gives the socket the address of the
// interface.
func pingDevice(int, PingOptions) error { return nil }
