package applet

import (
	"fmt"
	"runtime"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// procRelations is the call that gives the cores, the packages, the NUMA
// nodes and the caches.
var procRelations = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetLogicalProcessorInformationEx")

// relationAll asks for every relation, and maxRelations bounds the answer.
const (
	relationAll  = 0xffff
	maxRelations = 16 << 20
)

// cpuInfo describes the processors with CPUID, with the registry and with
// GetLogicalProcessorInformationEx.
func cpuInfo() (CPUInfo, error) {
	b, err := readRelations()
	if err != nil {
		return CPUInfo{}, fmt.Errorf("GetLogicalProcessorInformationEx: %w", err)
	}
	c := baseCPUs(runtime.NumCPU())
	k := &c.Kinds[0]
	if key, err := registry.OpenKey(registry.LOCAL_MACHINE, `HARDWARE\DESCRIPTION\System\CentralProcessor\0`, registry.QUERY_VALUE); err == nil {
		defer key.Close()
		if s, _, err := key.GetStringValue("ProcessorNameString"); err == nil {
			k.Name = strings.TrimSpace(s)
		}
		if s, _, err := key.GetStringValue("VendorIdentifier"); err == nil && c.Vendor == "" {
			c.Vendor = strings.TrimSpace(s)
		}
		if s, _, err := key.GetStringValue("Identifier"); err == nil && c.Family == "" {
			c.Family, c.Model, c.Stepping = windowsIdentifier(s)
		}
		if n, _, err := key.GetIntegerValue("~MHz"); err == nil {
			k.MHz = float64(n)
		}
		// The version is in the last four bytes.
		if v, _, err := key.GetBinaryValue("Update Revision"); err == nil && len(v) == 8 {
			c.Microcode = fmt.Sprintf("%#x", number(v[4:]))
		}
	}
	rel := decodeRelations(b)
	rel.fill(&c)
	return c, nil
}

// readRelations returns the answer of GetLogicalProcessorInformationEx.
func readRelations() ([]byte, error) {
	size := uint32(1 << 12)
	for {
		b := make([]byte, size)
		ok, _, err := procRelations.Call(relationAll, uintptr(unsafe.Pointer(&b[0])), uintptr(unsafe.Pointer(&size)))
		switch {
		case ok != 0:
			return b[:min(int(size), len(b))], nil
		case err != windows.ERROR_INSUFFICIENT_BUFFER || size > maxRelations || int(size) <= len(b):
			return nil, err
		}
	}
}
