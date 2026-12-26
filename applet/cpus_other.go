//go:build (!darwin && !freebsd && !linux && !netbsd && !openbsd && !windows) || wasip2

package applet

import (
	"errors"
	"fmt"
	"runtime"
)

// cpuInfo fails, because the system says nothing about its processors.
func cpuInfo() (CPUInfo, error) {
	return CPUInfo{}, fmt.Errorf("%w on %s", errors.ErrUnsupported, runtime.GOOS)
}
