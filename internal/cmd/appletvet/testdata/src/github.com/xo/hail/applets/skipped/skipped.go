// Package skipped is an applet that the policy of the test skips.
package skipped

import "os"

// Exit ends the process.
func Exit() {
	os.Exit(1)
}
