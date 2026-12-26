package lspci

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/sysdev"
)

// sysfsSource gives the devices of /sys/bus/pci of Linux.
type sysfsSource struct {
	tree sysdev.Tree
	// details asks for what -k, -v and -m show, and vital for the vital
	// product data.
	details, vital bool
	// whole asks for the extended space of each device, for -xxxx.
	whole bool
	// busView leaves out what the kernel corrects.
	busView bool
}

// devices reads the devices. A file that is not there leaves its value out.
func (s sysfsSource) devices(want int, keep func(*device) bool) ([]*device, error) {
	names, err := s.tree.Names("/devices")
	if err != nil {
		return nil, fmt.Errorf("sysfs: Cannot open %s: %s", s.tree.At("/devices"), reason(err))
	}
	var slots map[string]string
	if s.details {
		slots = s.slots()
	}
	var devs []*device
	for _, name := range names {
		a, ok := parseAddress(name)
		if !ok || len(devs) == maxDevices {
			continue
		}
		dir := "/devices/" + name + "/"
		conf, _ := s.tree.Read(dir+"config", headerSize)
		short := len(conf) < headerSize
		for len(conf) < headerSize {
			conf = append(conf, 0xff)
		}
		d := newDevice(a, conf)
		d.known, d.unreadable = true, short
		if !s.busView {
			s.identity(d, dir)
		}
		devs = append(devs, d)
		if !keep(d) {
			continue
		}
		if want > headerSize {
			s.grow(d, dir, want)
		}
		if s.details {
			s.describe(d, dir)
			d.slot = slots[fmt.Sprintf("%04x:%s", a.domain, a)]
			if d.slot == "" {
				d.slot = slots[fmt.Sprintf("%04x:%02x:%02x", a.domain, a.bus, a.dev)]
			}
		}
	}
	return devs, nil
}

// grow reads want bytes of the configuration space of d. It reads more than
// 256 bytes only from a device of PCI Express, or after -xxxx, because some
// other devices do not bear it.
func (s sysfsSource) grow(d *device, dir string, want int) {
	if b, _ := s.tree.Read(dir+"config", min(want, standardSize)); len(b) > len(d.conf) {
		d.conf = b
	}
	if want > standardSize && (s.whole || d.expressKind() >= 0) {
		if b, _ := s.tree.Read(dir+"config", want); len(b) > len(d.conf) {
			d.conf = b
		}
	}
}

// identity reads the numbers of the device, which the kernel can correct.
func (s sysfsSource) identity(d *device, dir string) {
	number := func(name string, to *uint32) bool {
		n, ok := s.tree.Uint(dir+name, 16)
		if ok {
			*to = uint32(n)
		}
		return ok
	}
	number("vendor", &d.vendor)
	number("device", &d.device)
	number("revision", &d.revision)
	class := d.class<<8 | d.progIf
	number("class", &class)
	d.class, d.progIf = class>>8&0xffff, class&0xff
	d.hasCard = number("subsystem_vendor", &d.subVendor) && number("subsystem_device", &d.subDevice)
}

// describe reads what the kernel knows about the device.
func (s sysfsSource) describe(d *device, dir string) {
	if n, ok := s.tree.Uint(dir+"irq", 10); ok {
		d.irq = int(min(n, 1<<31-1))
	}
	if b, err := s.tree.Read(dir+"resource", 1<<16); err == nil {
		d.resources(string(b))
	}
	d.label, _ = s.tree.Text(dir + "label")
	if text, ok := s.tree.Text(dir + "numa_node"); ok {
		if n, err := strconv.Atoi(strings.TrimSpace(text)); err == nil {
			d.numa = n
		}
	}
	d.iommu = s.tree.LinkName(dir + "iommu_group")
	d.driver = s.tree.LinkName(dir + "driver")
	d.modalias, _ = s.tree.Text(dir + "modalias")
	if names, err := s.tree.Names(dir + "msi_irqs"); err == nil {
		for _, name := range names {
			if n, err := strconv.ParseUint(name, 10, 31); err == nil {
				d.msi = append(d.msi, int(n))
			}
		}
	}
	if s.vital {
		d.vpd, _ = s.tree.Read(dir+"vpd", maxVital)
	}
}

// slots returns the names of the slots of the board by the address in each,
// which has no function when the slot holds each function of a device.
func (s sysfsSource) slots() map[string]string {
	slots := make(map[string]string)
	names, _ := s.tree.Names("/slots")
	for _, name := range names {
		if a, ok := s.tree.Text("/slots/" + name + "/address"); ok && a != "" {
			if _, ok := slots[a]; !ok {
				slots[a] = name
			}
		}
	}
	return slots
}

// resources reads the text of the file resource of a device: a line for each
// region with its start, its end and its flags. The regions 0 to 5 come
// first, then the ROM, then those of SR-IOV when the kernel knows it, and
// then the windows of a bridge.
func (d *device) resources(text string) {
	var list []resource
	for line := range strings.Lines(text) {
		f := strings.Fields(line)
		if len(f) != 3 || len(list) == 32 {
			break
		}
		var n [3]uint64
		for i, s := range f {
			v, err := strconv.ParseUint(strings.TrimPrefix(s, "0x"), 16, 64)
			if err != nil {
				return
			}
			n[i] = v
		}
		r := resource{start: n[0], flags: n[2]}
		if n[1] > n[0] || n[1] == n[0] && n[0] != 0 {
			r.size = n[1] - n[0] + 1
		}
		list = append(list, r)
	}
	d.hasRegions = len(list) > 0
	copy(d.bars[:], list)
	if len(list) > 6 {
		d.rom, d.hasROM = list[6], true
	}
	// The windows are the last lines but one: the kernel gives a bridge
	// four windows, and the fourth is for CardBus.
	switch len(list) {
	case 11:
		d.hasWindows = true
		copy(d.windows[:], list[7:])
	case 17:
		d.hasWindows = true
		copy(d.windows[:], list[13:])
	}
}

// procSource gives the devices of /proc/bus/pci of Linux.
type procSource struct {
	tree sysdev.Tree
}

// devices reads the file devices, which has a line for each device: its bus
// and its place, its numbers, its interrupt, the start of 7 regions, their
// sizes, and its driver.
func (s procSource) devices(want int, keep func(*device) bool) ([]*device, error) {
	b, err := s.tree.Read("/devices", 16<<20)
	if err != nil {
		return nil, fmt.Errorf("Cannot open %s: %s", s.tree.At("/devices"), reason(err))
	}
	var devs []*device
	for line := range strings.Lines(string(b)) {
		f := strings.Fields(line)
		if len(f) < 17 || len(devs) == maxDevices {
			continue
		}
		var n [17]uint64
		ok := true
		for i := range n {
			var err error
			n[i], err = strconv.ParseUint(f[i], 16, 64)
			ok = ok && err == nil
		}
		if !ok {
			return nil, errors.New("proc: parse error of " + s.tree.At("/devices"))
		}
		a := address{bus: uint8(n[0] >> 8), dev: uint8(n[0] >> 3 & 0x1f), fn: uint8(n[0] & 7)}
		name := fmt.Sprintf("/%02x/%02x.%x", a.bus, a.dev, a.fn)
		conf, _ := s.tree.Read(name, headerSize)
		short := len(conf) < headerSize
		for len(conf) < headerSize {
			conf = append(conf, 0xff)
		}
		d := newDevice(a, conf)
		d.known, d.unreadable = true, short
		d.vendor, d.device, d.irq = uint32(n[1]>>16&0xffff), uint32(n[1]&0xffff), int(n[2]&0xffff)
		for i := range d.bars {
			// The low bits are those of the register.
			r := resource{start: n[3+i] &^ 0xf, size: n[10+i]}
			if low := n[3+i]; low&1 != 0 {
				r.start, r.flags = low&^3, flagIO
			} else {
				r.flags = low&4/4*flagMem64 | low&8/8*flagPrefetch
			}
			d.bars[i] = r
		}
		d.hasRegions, d.hasROM = true, true
		d.rom = resource{start: n[9] &^ 1, size: n[16]}
		if len(f) > 17 {
			d.driver = f[17]
		}
		devs = append(devs, d)
		if want > headerSize && keep(d) {
			if b, _ := s.tree.Read(name, want); len(b) > len(d.conf) {
				d.conf = b
			}
		}
	}
	return devs, nil
}

// moduleList holds the names of the modules of the running kernel by the
// devices that they drive.
type moduleList struct {
	// files holds the modules in files, and builtin those in the kernel.
	files, builtin []moduleAlias
}

// maxModules is the longest list of modules that lspci reads.
const maxModules = 64 << 20

// moduleAliases reads the lists of the modules of the running kernel.
func moduleAliases(inv *applet.Invocation) moduleList {
	var list moduleList
	release, ok := sysdev.Tree{Inv: inv}.Text("/proc/sys/kernel/osrelease")
	if !ok || release == "" || strings.Contains(release, "/") {
		return list
	}
	dir := "/lib/modules/" + release
	if f, err := inv.Open(dir + "/modules.alias"); err == nil {
		list.files = parseAliases(f)
		f.Close()
	}
	if f, err := inv.Open(dir + "/modules.builtin.modinfo"); err == nil {
		list.builtin = parseBuiltin(f)
		f.Close()
	}
	return list
}

// parseAliases reads the lines of modules.alias for PCI, such as
// "alias pci:v00008086d*sv*sd*bc*sc*i* e1000".
func parseAliases(r io.Reader) []moduleAlias {
	var list []moduleAlias
	scan := bufio.NewScanner(io.LimitReader(r, maxModules))
	for scan.Scan() {
		if rest, ok := strings.CutPrefix(scan.Text(), "alias pci:"); ok {
			if pattern, module, ok := strings.Cut(rest, " "); ok {
				list = append(list, moduleAlias{"pci:" + pattern, module})
			}
		}
	}
	return list
}

// parseBuiltin reads the entries of modules.builtin.modinfo for PCI, such as
// "ahci.alias=pci:v*d*sv*sd*bc01sc06i01*". A zero byte ends each.
func parseBuiltin(r io.Reader) []moduleAlias {
	var list []moduleAlias
	in := bufio.NewReader(io.LimitReader(r, maxModules))
	for {
		entry, err := in.ReadString(0)
		if err != nil {
			return list
		}
		if module, pattern, ok := strings.Cut(strings.TrimSuffix(entry, "\x00"), ".alias=pci:"); ok {
			list = append(list, moduleAlias{"pci:" + pattern, module})
		}
	}
}

// moduleAlias is a module and the devices that it drives.
type moduleAlias struct {
	pattern, module string
}

// find returns the modules for the device with the alias alias. A module in
// the kernel counts only when no file has one.
func (l moduleList) find(alias string) []string {
	if names := findModules(l.files, alias); len(names) > 0 {
		return names
	}
	return findModules(l.builtin, alias)
}

// findModules returns the modules for the device with the alias alias.
func findModules(list []moduleAlias, alias string) []string {
	if alias == "" {
		return nil
	}
	var names []string
	for _, a := range list {
		if ok, err := path.Match(a.pattern, alias); err == nil && ok && !slices.Contains(names, a.module) {
			names = append(names, a.module)
		}
	}
	return names
}
