//go:build !unix || wasip2

package sigdie

import "os"

// Die exits with the status 128 plus n, as a shell reports a death by the
// signal n. This system cannot end a process by a signal.
func Die(n int) {
	os.Exit(128 + n)
}
