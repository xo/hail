package applet

// Machine returns the name and the speed of the processors.
func (systemCounters) Machine() (Machine, error) {
	m := Machine{CPU: sysctlText("machdep.cpu_brand")}
	if m.CPU == "" {
		m.CPU = sysctlText("hw.model")
	}
	m.MHz = oneSpeed(float64(sysctlNumber("machdep.cpu.frequency.current")))
	if len(m.MHz) == 0 {
		m.MHz = oneSpeed(float64(sysctlNumber("machdep.tsc_freq")) / 1e6)
	}
	return m, nil
}
