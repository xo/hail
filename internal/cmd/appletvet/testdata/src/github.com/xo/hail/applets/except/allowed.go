// Package except holds uses that an exception of the test allows in this
// file only.
package except

import "os"

// Exit ends the process, which the exception allows here.
func Exit() {
	os.Exit(1)
	go func() {}()
}
