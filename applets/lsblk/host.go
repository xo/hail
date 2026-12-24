package lsblk

import (
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
)

// This file shows the devices of a system without /sys, from the part Blocks
// of the host. The attributes that such a device has go into the map
// reader.files, under the names of the files of sysfs, so that the columns
// read them as on Linux. A column that the system says nothing about is
// empty.

// readHost reads the devices of the part Blocks of the host into r.
func (r *reader) readHost() error {
	list, err := r.inv.Host.Blocks.BlockDevices()
	if err != nil {
		return err
	}
	if m := r.inv.Host.Mounts; m != nil {
		if points, err := m.Mounts(); err == nil {
			for _, p := range points {
				r.mounts = append(r.mounts, mount{root: "/", target: p.Target, source: p.Source, fstype: p.Type})
			}
		}
	}
	r.mountsRead = true
	r.files = make(map[string]string)
	byName := make(map[string]*device)
	for i := range list {
		b := &list[i]
		if b.Name == "" || byName[b.Name] != nil {
			continue
		}
		d := &device{r: r, kname: b.Name, name: b.Name, dir: "/sys/block/" + b.Name, maj: b.Major, min: b.Minor, host: b, kidsRead: true}
		byName[b.Name] = d
		r.hostDevs = append(r.hostDevs, d)
		r.setAttributes(d)
		d.props = hostProps(b)
		if d.props.fsType == "" {
			for _, m := range r.mounts {
				if d.isSource(m.source) {
					d.props.fsType = m.fstype
				}
			}
		}
	}
	for _, d := range r.hostDevs {
		for _, name := range d.host.Parents {
			parent := byName[name]
			if parent == nil || parent == d {
				continue
			}
			if d.disk == nil && d.host.Type == "part" {
				d.disk = parent.whole()
			}
			d.below = true
			if !r.o.nodeps && r.majorShown(d.maj) {
				parent.kids = append(parent.kids, d)
			}
		}
	}
	for _, d := range r.hostDevs {
		sortDevices(d.kids)
	}
	return nil
}

// setAttributes sets the attributes of the device d in r.files.
func (r *reader) setAttributes(d *device) {
	b := d.host
	set := func(name, value string) {
		if value != "" {
			r.files[d.dir+"/"+name] = value + "\n"
		}
	}
	number := func(name string, n uint64) {
		if n != 0 {
			set(name, strconv.FormatUint(n, 10))
		}
	}
	flag := func(name string, on bool) {
		if on {
			set(name, "1")
		} else {
			set(name, "0")
		}
	}
	number("size", b.Size/512)
	number("start", b.Start/512)
	flag("ro", b.ReadOnly)
	flag("removable", b.Removable)
	number("queue/logical_block_size", b.Sector)
	set("device/vendor", b.Vendor)
}

// hostProps returns the properties of the device b.
func hostProps(b *applet.BlockDevice) *props {
	p := &props{
		label: b.Label, fsType: b.FSType, ptType: b.PartTable, partType: b.PartType,
		partLabel: b.PartLabel, partUUID: b.PartUUID, model: b.Model, serial: b.Serial,
	}
	if b.PartNumber != 0 {
		p.partN = strconv.FormatUint(b.PartNumber, 10)
	}
	return p
}

// isSource reports whether source, the source of a mount, names the device d
// of the host.
func (d *device) isSource(source string) bool {
	name := strings.TrimPrefix(source, "/dev/")
	return name != "" && (name == d.host.Name || slices.Contains(d.host.Aliases, name))
}

// hostOperand returns the device of the host that the operand arg names, or
// nil after it writes why there is none. The operand is the path of a node,
// or the name of a drive on Windows, where the nodes are no files.
func (r *reader) hostOperand(arg string) *device {
	names := []string{arg}
	if p, err := r.inv.PhysicalPath(arg, true); err == nil {
		names = append(names, p)
	}
	for _, name := range names {
		for _, d := range r.hostDevs {
			if d.isSource(name) && (strings.HasPrefix(name, "/dev/") || strings.HasSuffix(name, ":")) {
				return d
			}
		}
	}
	if _, err := r.inv.Stat(arg); err != nil {
		r.inv.Errorf("%s: %s", arg, applet.ErrorText(err))
		return nil
	}
	r.inv.Errorf("%s: not a block device", arg)
	return nil
}
