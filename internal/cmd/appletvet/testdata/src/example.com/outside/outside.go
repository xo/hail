// Package outside is not an applet, and appletvet does not check it.
package outside

import "os"

// Exit ends the process.
func Exit() {
	os.Exit(1)
}
