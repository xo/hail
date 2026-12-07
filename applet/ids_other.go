//go:build !unix || wasip2

package applet

import "fmt"

// processIDs fails, because this platform has no IDs of Unix.
func processIDs() (IDs, error) {
	return IDs{}, fmt.Errorf("ids: %w", unsupported)
}
