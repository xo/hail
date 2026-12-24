//go:build dragonfly || freebsd

package applet

// clearMIB returns the numbers of the parameter that empties the buffer of
// the messages.
func clearMIB() ([]int32, error) {
	return nameMIB("kern.msgbuf_clear")
}
