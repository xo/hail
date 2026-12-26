// Package lsscsi is the applet lsscsi, which follows lsscsi 0.32 (D51). It
// reads the devices of SCSI and of NVMe from /sys of Linux.
//
// A device chooses what it says about itself, and the page of its names is
// binary. Each read of that page has a bound, and no control character
// reaches a terminal.
package lsscsi

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/sysdev"
	"github.com/xo/ox"
)

// Lsscsi is the applet lsscsi.
var Lsscsi = &applet.Command{Name: "lsscsi", Run: run}

// options holds the options. A number counts how often an option came.
type options struct {
	brief, classic, numbers, generic, hosts, kernel bool
	noNVMe, pdt, protection, mode, id               bool
	transport, wwn                                  bool
	long, unit, hex, size, verbose                  int
	// root is the folder of sysfs.
	root   string
	filter filter
}

// lister writes the devices.
type lister struct {
	*options
	sys sysdev.Tree
	dev sysdev.Tree
	out *bufio.Writer
	// nodes holds the names in /dev by the kind and the numbers of the
	// device, after the first use.
	nodes map[node]string
}

// printf writes to the output.
func (l *lister) printf(format string, args ...any) {
	fmt.Fprintf(l.out, format, args...)
}

// run runs lsscsi.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	o := &options{root: "/sys"}
	operands, res, ok := inv.Parse(applet.Spec{
		Usage: "list the devices or the hosts of SCSI and NVMe", Operands: "[H:C:T:L]",
		Flags: o.flags(), HelpShort: "h", VersionShort: "V",
	})
	if !ok {
		return res
	}
	var err error
	if o.filter, err = readFilter(operands); err != nil {
		return inv.Usage(1, "%s", err)
	}
	switch {
	case o.transport && o.unit > 0:
		return inv.Usage(1, "-t and -u do not go together")
	case (o.transport || o.unit > 0) && o.long > 0 && o.long < 3:
		return inv.Usage(1, "-t and -u go with -L, and not with -l")
	case o.hosts && o.unit > 0:
		inv.Errorf("-u has no effect with -H")
	}
	if o.hex == 0 {
		if v := inv.Env.Get("LSSCSI_LUNHEX_OPT"); v != "" {
			o.hex, _ = strconv.Atoi(v)
		}
	}
	l := &lister{options: o, sys: sysdev.Tree{Inv: inv, Root: o.root}, dev: sysdev.Tree{Inv: inv}, out: sysdev.NewWriter(inv)}
	err = l.show(ctx)
	if werr := l.out.Flush(); werr != nil {
		return inv.WriteError(werr)
	}
	switch {
	case ctx.Err() != nil:
		return applet.Canceled(ctx)
	case err != nil:
		inv.Errorf("%s", err)
		return applet.Exit(1)
	}
	return applet.Exit(0)
}

// flags returns the flags of lsscsi.
func (o *options) flags() *ox.FlagSet {
	count := func(n *int, by int) func(*ox.Context) { return func(*ox.Context) { *n += by } }
	return ox.Flags().
		Bool("brief", "show only the numbers and the names of the devices", ox.Bind(&o.brief), ox.Short("b")).
		Bool("classic", "show the devices as /proc/scsi/scsi does", ox.Bind(&o.classic), ox.Short("c")).
		Bool("controllers", "show the hosts and the controllers, as -H", ox.Bind(&o.hosts), ox.Short("C")).
		Bool("device", "show the numbers of the device files", ox.Bind(&o.numbers), ox.Short("d")).
		Bool("generic", "show the generic device files", ox.Bind(&o.generic), ox.Short("g")).
		Bool("hosts", "show the hosts and the controllers", ox.Bind(&o.hosts), ox.Short("H")).
		Bool("kname", "show the names that the kernel gives", ox.Bind(&o.kernel), ox.Short("k")).
		Hook("list", "show an attribute on each line, as -lll", count(&o.long, 3), ox.Short("L")).
		Hook("long", "show more about each device", count(&o.long, 1), ox.Short("l")).
		Hook("long-unit", "show the whole name of the unit, and with -UU its kind", count(&o.unit, 3), ox.Short("U"), ox.Aliases("long_unit")).
		Hook("lunhex", "show the number of the unit in base 16, and with -xx all of it", count(&o.hex, 1), ox.Short("x")).
		Bool("no-nvme", "leave out NVMe", ox.Bind(&o.noNVMe), ox.Short("N"), ox.Aliases("no_nvme")).
		Bool("pdt", "show the type of the device in base 16", ox.Bind(&o.pdt), ox.Short("D")).
		Bool("protection", "show the kinds of protection", ox.Bind(&o.protection), ox.Short("p")).
		Bool("protmode", "show the mode of the protection", ox.Bind(&o.mode), ox.Short("P")).
		Bool("scsi_id", "show the name in /dev/disk/by-id", ox.Bind(&o.id), ox.Short("i"), ox.Aliases("scsi-id")).
		Hook("size", "show the size, with -ss in powers of 1024, and with -sss in blocks", count(&o.size, 1), ox.Short("s")).
		Hook("sz-lbs", "show the size in blocks, and with -SS the size of a block", count(&o.size, 3), ox.Short("S"), ox.Aliases("sz_lbs")).
		String("sysfsroot", "read the files of sysfs below a folder", ox.Bind(&o.root), ox.Short("y"), ox.Spec("PATH")).
		Bool("transport", "show how the device is connected", ox.Bind(&o.transport), ox.Short("t")).
		Hook("unit", "show the name of the unit, with -uu its end, and with -uuu all of it", count(&o.unit, 1), ox.Short("u")).
		Hook("verbose", "show where the information is", count(&o.verbose, 1), ox.Short("v")).
		Bool("wwn", "show the World Wide Name", ox.Bind(&o.wwn), ox.Short("w"))
}

// show writes the devices or the hosts.
func (l *lister) show(ctx context.Context) error {
	if !l.sys.Exists("/bus/scsi/devices") && !l.sys.Exists("/class/nvme") {
		if l.sys.Exists("/class") {
			// Linux without a device of either kind.
			return nil
		}
		if l.root != "/sys" {
			return fmt.Errorf("cannot read the devices in %s", l.sys.Inv.Quote(l.root))
		}
		if bus := l.sys.Inv.Host.SCSI; bus != nil {
			return l.showSystem(bus)
		}
		return errors.New("cannot read the devices of SCSI on this system, because it has no /sys of Linux")
	}
	if l.hosts {
		l.showHosts(ctx)
	} else {
		l.showDevices(ctx)
	}
	if l.noNVMe || l.classic && !l.hosts {
		return nil
	}
	l.showNVMe(ctx)
	return nil
}
