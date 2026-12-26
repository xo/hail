package applet

// Machine returns the name and the speed of the processors.
func (systemCounters) Machine() (Machine, error) {
	return Machine{CPU: sysctlText("hw.model"), MHz: oneSpeed(float64(sysctlNumber("hw.cpuspeed")))}, nil
}
