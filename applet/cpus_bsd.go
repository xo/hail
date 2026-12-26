//go:build freebsd || netbsd || openbsd

package applet

import (
	"runtime"
	"strings"

	"golang.org/x/sys/unix"
)

// cpuInfo describes the processors with CPUID, and with the parameters of
// the kernel. These systems do not say where each logical processor is, so
// the counts are all that there is.
func cpuInfo() (CPUInfo, error) {
	name := "hw.ncpu"
	if runtime.GOOS == "openbsd" {
		// hw.ncpu leaves out the processors that hw.smt turns off.
		name = "hw.ncpufound"
	}
	b, err := sysctlTable(name)
	if err != nil {
		return CPUInfo{}, err
	}
	count := int(number(b))
	c := baseCPUs(count)
	online := count
	if runtime.GOOS != "freebsd" {
		online = int(sysctlNumber("hw.ncpuonline"))
	}
	if online == count {
		for id := range count {
			c.Online = append(c.Online, id)
		}
	}
	k := &c.Kinds[0]
	if k.Name == "" {
		if s, err := unix.Sysctl("hw.model"); err == nil {
			k.Name = strings.TrimSpace(s)
		}
	}
	switch runtime.GOOS {
	case "freebsd":
		// The kernel counted the cores while it started them.
		threads, cores := int(sysctlNumber("kern.smp.threads_per_core")), int(sysctlNumber("kern.smp.cores"))
		if k.Sockets > 0 && threads > 0 && cores >= k.Sockets {
			k.Threads, k.Cores = threads, cores/k.Sockets
		}
		k.MHz = float64(sysctlNumber("dev.cpu.0.freq"))
		if s, err := unix.Sysctl("dev.cpu.0.freq_levels"); err == nil {
			k.MaxMHz, k.MinMHz = freqLevels(s)
		}
	case "openbsd":
		k.MHz = float64(sysctlNumber("hw.cpuspeed"))
	}
	return c, nil
}
