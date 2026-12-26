package lscpu

import (
	"encoding/binary"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// The types of virtualization.
const (
	virtNone      = "none"
	virtPara      = "para"
	virtFull      = "full"
	virtContainer = "container"
)

// hypervisors gives the vendor for the signature that a hypervisor puts in
// the leaf 0x40000000 of CPUID. Each vendor documents its own.
var hypervisors = map[string]string{
	"KVMKVMKVM":    "KVM",
	"Microsoft Hv": "Microsoft",
	"VMwareVMware": "VMware",
	"XenVMMXenVMM": "Xen",
}

// pciHypervisors gives the vendor for a device of PCI that only a virtual
// machine has, as a vendor and a device in hexadecimal.
var pciHypervisors = map[string]string{
	"80eebeef": "Oracle",
	"15ad0710": "VMware",
	"58530001": "Xen",
}

// readHypervisor finds the hypervisor that the system runs under. signature
// is the text of CPUID, and is empty for a system below --sysroot.
func (s *sysfs) readHypervisor(m *machine, signature string) {
	release, _ := s.text("/proc/sys/kernel/osrelease")
	switch {
	case strings.Contains(release, "Microsoft"):
		m.hypervisorVendor, m.virtType = "Windows Subsystem for Linux", virtContainer
	case s.exists("/proc/xen"):
		m.hypervisorVendor, m.virtType = "Xen", virtPara
		if t, _ := s.text("/proc/xen/capabilities"); strings.Contains(t, "control_d") {
			m.virtType = virtNone
		}
	case hypervisors[signature] != "":
		m.hypervisorVendor, m.virtType = hypervisors[signature], virtFull
	case s.pciVendor() != "":
		m.hypervisorVendor, m.virtType = s.pciVendor(), virtFull
	case s.exists("/proc/vz") && !s.exists("/proc/bc"):
		m.hypervisorVendor, m.virtType = "Parallels", virtContainer
	default:
		if t, _ := s.text("/proc/self/status"); strings.Contains("\n"+t, "\nVxID:") {
			m.hypervisorVendor, m.virtType = "Linux-VServer", virtContainer
		}
	}
}

// pciVendor returns the hypervisor that a device of PCI names, or "".
func (s *sysfs) pciVendor() string {
	b, err := s.read("/proc/bus/pci/devices")
	if err != nil {
		return ""
	}
	for line := range strings.Lines(string(b)) {
		if f := strings.Fields(line); len(f) > 1 && pciHypervisors[f[1]] != "" {
			return pciHypervisors[f[1]]
		}
	}
	return ""
}

// readBIOS reads the tables of the firmware, which only root can read. Only a
// system of ARM shows the texts of the firmware for its processor, as
// util-linux does.
func (s *sysfs) readBIOS(m *machine) {
	b, err := s.read("/sys/firmware/dmi/tables/DMI")
	if err != nil {
		return
	}
	d := decodeDMI(b)
	if m.hypervisorVendor == "" {
		switch {
		case d.systemMaker == "innotek GmbH":
			m.hypervisorVendor, m.virtType = "Innotek GmbH", virtFull
		case strings.HasPrefix(d.biosVendor, "Parallels"):
			m.hypervisorVendor, m.virtType = "Parallels", virtFull
		}
	}
	if isARM(m.arch) {
		m.biosVendor, m.biosModel, m.biosFamily = d.cpuMaker, d.cpuModel, d.cpuFamily
	}
}

// dmi is what the tables of the firmware say.
type dmi struct {
	biosVendor, systemMaker       string
	cpuMaker, cpuModel, cpuFamily string
}

// The structures of SMBIOS that lscpu reads, from the specification DSP0134
// of DMTF.
const (
	dmiBIOS      = 0
	dmiSystem    = 1
	dmiProcessor = 4
	dmiEnd       = 127
)

// decodeDMI reads the structures of SMBIOS in b. Each one has a type, a
// length and a handle, then its fields, then its strings, and two NUL bytes.
func decodeDMI(b []byte) dmi {
	var d dmi
	for len(b) >= 4 {
		size := int(b[1])
		if size < 4 || size > len(b) || b[0] == dmiEnd {
			break
		}
		rec, rest := b[:size], b[size:]
		var texts []string
		for {
			i := slices.Index(rest, 0)
			if i < 0 {
				return d
			}
			if i == 0 {
				break
			}
			texts = append(texts, string(rest[:i]))
			rest = rest[i+1:]
		}
		// The strings end with an empty one. A structure without strings
		// has two NUL bytes.
		if len(texts) == 0 {
			rest = rest[1:]
		}
		if len(rest) == 0 {
			return d
		}
		b = rest[1:]
		text := func(at int) string {
			if at >= len(rec) || rec[at] == 0 || int(rec[at]) > len(texts) {
				return ""
			}
			return texts[rec[at]-1]
		}
		word := func(at int) int {
			if at+2 > len(rec) {
				return 0
			}
			return int(binary.LittleEndian.Uint16(rec[at:]))
		}
		switch {
		case rec[0] == dmiBIOS && d.biosVendor == "":
			d.biosVendor = text(0x04)
		case rec[0] == dmiSystem && d.systemMaker == "":
			d.systemMaker = text(0x04)
		case rec[0] == dmiProcessor && d.cpuFamily == "" && size > 0x17:
			d.cpuMaker = text(0x07)
			mhz := max(word(0x14), word(0x16))
			d.cpuModel = fmt.Sprintf("%s %s CPU @ %d.%dGHz", text(0x10), text(0x22), mhz/1000, mhz%1000/100)
			family := int(rec[0x06])
			if family == 0xfe {
				// The number is in the field Processor Family 2.
				family = word(0x28)
			}
			d.cpuFamily = strconv.Itoa(family)
		}
	}
	return d
}
