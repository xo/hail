package applet

// DiskCounters reads the table of the disks of the kernel.
func (hostDiskIO) DiskCounters() ([]DiskCounter, error) {
	// The number after the name is the size of a record.
	b, err := sysctlTable("hw.iostats", netbsdDiskSize)
	if err != nil {
		return nil, err
	}
	return decodeNetBSDDisks(b)
}
