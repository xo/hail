package applet

// hostCPUs is the part CPUs of the system.
type hostCPUs struct{}

func (hostCPUs) CPUInfo() (CPUInfo, error) {
	return cpuInfo()
}

func (hostCPUs) Hypervisor() string {
	if f := hostCPUID(); f != nil {
		return decodeHypervisor(f)
	}
	return ""
}

// baseCPUs returns what CPUID says about a system with count logical
// processors, or only their count where there is no CPUID.
func baseCPUs(count int) CPUInfo {
	if f := hostCPUID(); f != nil {
		return decodeCPUID(f, count)
	}
	return CPUInfo{Count: count, Kinds: []CPUKind{{}}}
}
