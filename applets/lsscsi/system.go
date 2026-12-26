package lsscsi

import (
	"fmt"
	"slices"

	"github.com/xo/hail/applet"
)

// showSystem writes the devices that the part SCSI of the host gives, for a
// system without /sys. It knows the lines of the devices, and not the hosts
// or the details.
func (l *lister) showSystem(bus applet.SCSIBus) error {
	for _, o := range []struct {
		set  bool
		name string
	}{
		{l.hosts, "-H"}, {l.long > 0, "-l"}, {l.unit > 0, "-u"}, {l.wwn, "-w"}, {l.id, "-i"},
		{l.generic, "-g"}, {l.protection, "-p"}, {l.mode, "-P"}, {l.numbers, "-d"},
	} {
		if o.set {
			return fmt.Errorf("%s needs /sys of Linux", o.name)
		}
	}
	list, err := bus.SCSIDevices()
	if err != nil {
		return err
	}
	at := func(d applet.SCSIDevice) address {
		return address{host: d.Host, channel: d.Channel, target: d.Target, lun: d.LUN}
	}
	var devs []applet.SCSIDevice
	for _, d := range list {
		if l.filter.keep(at(d)) {
			devs = append(devs, d)
		}
	}
	slices.SortStableFunc(devs, func(a, b applet.SCSIDevice) int { return at(a).compare(at(b)) })
	if l.classic {
		l.printf("Attached devices: \n")
	}
	for _, d := range devs {
		kind := int(d.Type & 0x1f)
		if l.classic {
			l.printf("Host: scsi%d Channel: %02d Target: %02d Lun: %02d\n", d.Host, d.Channel, d.Target, d.LUN)
			l.printf("  Vendor: %-8s Model: %-16s Rev: %-4s\n", cut(d.Vendor, 8), cut(d.Model, 16), cut(d.Revision, 4))
			l.printf("  Type:   %s\n", types[kind].long)
			continue
		}
		l.printf("%s", l.tupleText(at(d)))
		if !l.brief || l.pdt {
			l.printf("%s", l.kindText(kind))
		}
		switch {
		case l.transport:
			l.printf("%-30s  ", d.Transport)
		case !l.brief:
			l.printf("%-8s %-16s %-4s  ", cut(d.Vendor, 8), cut(d.Model, 16), cut(d.Revision, 4))
		}
		l.printf("%-9s", "/dev/"+d.Name)
		l.sizeOf(d.Size, max(d.Sector, 1), d.Size > 0)
		l.printf("\n")
	}
	return nil
}
