package applet

import (
	"fmt"
	"net"
	"net/netip"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// procGetSystemPowerStatus is a function that golang.org/x/sys/windows does
// not wrap.
var procGetSystemPowerStatus = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetSystemPowerStatus")

// ioctlPerformance is IOCTL_DISK_PERFORMANCE. It needs no right on the
// device.
const ioctlPerformance = 0x00070020

// systemCounters is the part Counters of Windows.
type systemCounters struct{}

// hostCounters returns the part Counters of the system.
func hostCounters() Counters {
	return systemCounters{}
}

// Disks returns the counters of the drives that have a letter.
func (systemCounters) Disks() ([]DiskCounter, error) {
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return nil, fmt.Errorf("GetLogicalDrives: %w", err)
	}
	var disks []DiskCounter
	for i := range 26 {
		drive := string(rune('A'+i)) + ":"
		if mask&(1<<i) == 0 {
			continue
		}
		root, err := windows.UTF16PtrFromString(drive + `\`)
		if err != nil || windows.GetDriveType(root) != windows.DRIVE_FIXED && windows.GetDriveType(root) != windows.DRIVE_REMOVABLE {
			// A drive of the network does not answer the question.
			continue
		}
		h, err := openDevice(`\\.\` + drive)
		if err != nil {
			continue
		}
		if d, ok := decodeDiskPerformance(drive, control(h, ioctlPerformance, nil, winPerformanceSize)); ok {
			disks = append(disks, d)
		}
		_ = windows.CloseHandle(h)
	}
	return disks, nil
}

// maxLinks bounds the interfaces that Nets reads. Windows lists many
// filters beside each interface.
const maxLinks = 1 << 14

// Nets returns the counters of the interfaces. The filters that sit on an
// interface count its bytes again, so the list leaves them out.
func (systemCounters) Nets() ([]NetCounter, error) {
	var table *windows.MibIfTable2
	if err := windows.GetIfTable2Ex(windows.MibIfEntryNormal, &table); err != nil {
		return nil, fmt.Errorf("GetIfTable2Ex: %w", err)
	}
	defer windows.FreeMibTable(unsafe.Pointer(table))
	const filter = 1 << 1 // FilterInterface of InterfaceAndOperStatusFlags
	addrs := make(map[int][]netip.Addr)
	if list, err := net.Interfaces(); err == nil {
		for _, i := range list {
			as, _ := i.Addrs()
			for _, a := range as {
				if p, err := netip.ParsePrefix(a.String()); err == nil {
					addrs[i.Index] = append(addrs[i.Index], p.Addr())
				}
			}
		}
	}
	var nets []NetCounter
	rows := unsafe.Slice(&table.Table[0], min(table.NumEntries, maxLinks))
	for i := range rows {
		r := &rows[i]
		if r.InterfaceAndOperStatusFlags&filter != 0 {
			continue
		}
		nets = append(nets, NetCounter{
			Name:     windows.UTF16ToString(r.Alias[:]),
			Up:       r.OperStatus == windows.IfOperStatusUp,
			Loopback: r.Type == windows.IF_TYPE_SOFTWARE_LOOPBACK,
			Received: r.InOctets, Sent: r.OutOctets,
			Addrs: sortAddrs(addrs[int(r.InterfaceIndex)]),
		})
	}
	return nets, nil
}

// Machine returns the name and the speed of the processors from the
// registry, and the battery.
func (systemCounters) Machine() (Machine, error) {
	m := Machine{NoLoad: true}
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, `HARDWARE\DESCRIPTION\System\CentralProcessor\0`, registry.QUERY_VALUE)
	if err != nil {
		return m, fmt.Errorf("the processors: %w", err)
	}
	defer key.Close()
	if s, _, err := key.GetStringValue("ProcessorNameString"); err == nil {
		m.CPU = strings.TrimSpace(s)
	}
	if v, _, err := key.GetIntegerValue("~MHz"); err == nil && v > 0 {
		m.MHz = []float64{float64(v)}
	}
	var status [3]uint32
	if r, _, _ := procGetSystemPowerStatus.Call(uintptr(unsafe.Pointer(&status[0]))); r != 0 {
		m.Battery = decodePowerStatus(unsafe.Slice((*byte)(unsafe.Pointer(&status[0])), unsafe.Sizeof(status)))
	}
	return m, nil
}
