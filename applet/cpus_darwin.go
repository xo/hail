package applet

import (
	"fmt"
	"runtime"
	"strconv"

	"golang.org/x/sys/unix"
)

// cpuInfo describes the processors with the parameters hw and machdep.cpu of
// the kernel, and on Intel with CPUID.
func cpuInfo() (CPUInfo, error) {
	b, err := sysctlTable("hw.logicalcpu_max")
	if err != nil {
		return CPUInfo{}, err
	}
	count := int(number(b))
	c := baseCPUs(count)
	if online := int(sysctlNumber("hw.logicalcpu")); online == count {
		for id := range count {
			c.Online = append(c.Online, id)
		}
	}
	base := &c.Kinds[0]
	if s, err := unix.Sysctl("machdep.cpu.brand_string"); err == nil {
		base.Name = s
	}
	sockets := int(sysctlNumber("hw.packages"))
	if runtime.GOARCH == "arm64" {
		c.Vendor, c.Modes = "Apple", "64-bit"
	} else {
		if n := sysctlNumber("machdep.cpu.microcode_version"); n > 0 {
			c.Microcode = fmt.Sprintf("%#x", n)
		}
		base.MaxMHz = float64(sysctlNumber("hw.cpufrequency_max")) / 1e6
		base.MinMHz = float64(sysctlNumber("hw.cpufrequency_min")) / 1e6
	}
	levels := int(sysctlNumber("hw.nperflevels"))
	if levels < 1 || levels > maxPerfLevels {
		cores := int(sysctlNumber("hw.physicalcpu_max"))
		base.setCounts(count, cores, sockets)
		return c, nil
	}
	kinds := make([]CPUKind, levels)
	var caches []CPUCache
	for i := range kinds {
		at := "hw.perflevel" + strconv.Itoa(i) + "."
		kinds[i] = *base
		logical, cores := int(sysctlNumber(at+"logicalcpu_max")), int(sysctlNumber(at+"physicalcpu_max"))
		kinds[i].setCounts(logical, cores, sockets)
		if name, err := unix.Sysctl(at + "name"); err == nil && levels > 1 {
			kinds[i].Name = perfName(base.Name, name)
		}
		for _, k := range []struct {
			level  int
			typ    string
			size   string
			sharer string
		}{
			{1, cacheData, "l1dcachesize", ""},
			{1, cacheInstruction, "l1icachesize", ""},
			{2, cacheUnified, "l2cachesize", "cpusperl2"},
			{3, cacheUnified, "l3cachesize", "cpusperl3"},
		} {
			size := sysctlNumber(at + k.size)
			n := cores
			if k.sharer != "" {
				share := int(sysctlNumber(at + k.sharer))
				if share < 1 {
					continue
				}
				n = (logical + share - 1) / share
			}
			if size > 0 && n > 0 {
				caches = append(caches, CPUCache{Level: k.level, Type: k.typ, Size: size, Line: sysctlNumber("hw.cachelinesize"), Count: n})
			}
		}
	}
	c.Kinds = kinds
	// CPUID gives the ways and the sets too. The kernel gives the counts.
	for i := range caches {
		for _, o := range c.Caches {
			if o.Level == caches[i].Level && o.Type == caches[i].Type && o.Size == caches[i].Size {
				caches[i].Ways, caches[i].Sets = o.Ways, o.Sets
			}
		}
	}
	if len(caches) > 0 {
		c.Caches = caches
	}
	return c, nil
}
