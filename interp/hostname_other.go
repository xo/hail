//go:build !unix || wasip2

package interp

// This file reads the name of the host where the system has no uname.

import "os"

// hostName returns the name of the host, or "".
func hostName() string {
	name, err := os.Hostname()
	if err != nil {
		return ""
	}
	return name
}
