//go:build (!freebsd && !linux && !netbsd && !openbsd && !windows) || wasip2

package applet

import (
	"errors"
	"fmt"
	"runtime"
)

// DiskCounters fails. macOS counts the requests in IOKit, which hail does
// not read (D90), and WebAssembly has no disks.
func (hostDiskIO) DiskCounters() ([]DiskCounter, error) {
	return nil, fmt.Errorf("%w on %s", errors.ErrUnsupported, runtime.GOOS)
}
