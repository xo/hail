package applet

// dontFragment is 0: DragonFly has no option for the flag of IPv4.
const dontFragment = 0

// pingDevice does nothing: pingSource gives the socket the address of the
// interface.
func pingDevice(int, PingOptions) error { return nil }
