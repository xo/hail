//go:build !wasip2

package applet

// cpuInfo fails, because Linux describes its processors in files.
func cpuInfo() (CPUInfo, error) {
	return CPUInfo{}, ErrCPUFiles
}
