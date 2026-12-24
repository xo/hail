//go:build (!unix && !windows) || wasip2

package applet

import "fmt"

// uname fails, because this platform has no uname(2).
func uname() (Uname, error) {
	return Uname{}, fmt.Errorf("uname: %w", unsupported)
}
