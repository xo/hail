// Package lsusb is the applet lsusb, which follows lsusb of usbutils 020
// (D51). It reads the devices from /sys/bus/usb of Linux, or from the part
// USB of the host on a system without it.
//
// The descriptors come from the devices, and a device can send any byte. The
// type desc bounds each read of them. The fields and their bits come from
// the specifications of USB and of its classes, and the text from the output
// of the reference.
package lsusb

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"path"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/sysdev"
	"github.com/xo/hail/applets/internal/sysdev/usbids"
	"github.com/xo/ox"
)

// Lsusb is the applet lsusb.
var Lsusb = &applet.Command{Name: "lsusb", Run: run}

// options holds the options.
type options struct {
	verbosity int
	tree      bool
	// node is the file of -D.
	node string
	// bus, address, vendor and product choose devices. A value below 0
	// chooses each.
	bus, address, vendor, product int
}

// lister writes the devices.
type lister struct {
	*options
	inv  *applet.Invocation
	out  *bufio.Writer
	list *sysdev.List
}

// printf writes to the output.
func (l *lister) printf(format string, args ...any) {
	fmt.Fprintf(l.out, format, args...)
}

// run runs lsusb.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	o := &options{bus: -1, address: -1, vendor: -1, product: -1}
	operands, res, ok := inv.Parse(applet.Spec{
		Usage: "list the devices of USB",
		Flags: o.flags(inv), HelpShort: "h", VersionShort: "V",
	})
	if !ok {
		return res
	}
	if len(operands) > 0 {
		return inv.Usage(1, "extra operand %s", inv.Quote(operands[0]))
	}
	l := &lister{options: o, inv: inv, out: sysdev.NewWriter(inv)}
	found, err := l.show(ctx)
	if werr := l.out.Flush(); werr != nil {
		return inv.WriteError(werr)
	}
	var node nodeError
	switch {
	case ctx.Err() != nil:
		return applet.Canceled(ctx)
	case errors.As(err, &node):
		fmt.Fprintln(inv.Stderr, node)
		return applet.Exit(1)
	case err != nil:
		inv.Errorf("%s", err)
		return applet.Exit(1)
	case !found:
		return applet.Exit(1)
	}
	return applet.Exit(0)
}

// flags returns the flags of lsusb.
func (o *options) flags(inv *applet.Invocation) *ox.FlagSet {
	return ox.Flags().
		Hook("verbose", "show the descriptors, or with -t the names and the files", func(*ox.Context) { o.verbosity++ }, ox.Short("v")).
		Var("slot", "show the devices of a bus or with a number, in base 10", ox.HookT, ox.Short("s"), ox.ShortOnly(), ox.Spec("[[BUS]:][DEVICE]"),
			ox.Default(func(_ *ox.Context, v string) error {
				bus, address, ok := strings.Cut(v, ":")
				if !ok {
					bus, address = "", v
				}
				address, _, _ = strings.Cut(address, ":")
				choose(&o.bus, decimal(bus))
				choose(&o.address, decimal(address))
				return nil
			})).
		Var("device", "show the devices with these numbers, in base 16", ox.HookT, ox.Short("d"), ox.ShortOnly(), ox.Spec("VENDOR:[PRODUCT]"),
			ox.Default(func(_ *ox.Context, v string) error {
				vendor, product, ok := strings.Cut(v, ":")
				if !ok {
					inv.Errorf("-d needs a colon: %s", inv.Quote(v))
					return &applet.Stop{Status: 1}
				}
				choose(&o.vendor, hexadecimal(vendor))
				choose(&o.product, hexadecimal(product))
				return nil
			})).
		String("file", "show the device of a file such as /dev/bus/usb/001/001", ox.Bind(&o.node), ox.Short("D"), ox.ShortOnly(), ox.Spec("FILE")).
		Bool("tree", "show the devices as a tree", ox.Bind(&o.tree), ox.Short("t"))
}

// choose sets a choice, unless an option left it out. A later option then
// keeps what an earlier one chose.
func choose(to *int, n int) {
	if n >= 0 {
		*to = n
	}
}

// decimal returns the number that s starts with, 0 when it starts with none,
// and -1 when s is empty.
func decimal(s string) int {
	if s == "" {
		return -1
	}
	n := 0
	for i := 0; i < len(s) && s[i] >= '0' && s[i] <= '9' && n < 1<<20; i++ {
		n = 10*n + int(s[i]-'0')
	}
	return n
}

// hexadecimal returns the number s in base 16, 0 when s holds none, and -1
// when s is empty.
func hexadecimal(s string) int {
	if s == "" {
		return -1
	}
	s = strings.TrimPrefix(strings.ToLower(s), "0x")
	n, err := strconv.ParseUint(s, 16, 31)
	if err != nil {
		return 0
	}
	return int(n)
}

// keep reports whether the options choose the device d.
func (o *options) keep(d *device) bool {
	return (o.bus < 0 || o.bus == d.bus) && (o.address < 0 || o.address == d.address) &&
		(o.vendor < 0 || o.vendor == d.vendor) && (o.product < 0 || o.product == d.product)
}

// show reads the devices and writes them. It returns false when it wrote
// none.
func (l *lister) show(ctx context.Context) (bool, error) {
	bus, address, ok := nodeNumbers(l.node)
	if l.node != "" && !ok {
		return false, nodeError(l.node)
	}
	src := l.source()
	if src == nil {
		return false, fmt.Errorf("cannot read the devices of USB on this system")
	}
	devs, err := src.devices()
	if err != nil {
		return false, err
	}
	l.list = sysdev.FindList(l.inv, "usb.ids", usbids.Read)
	switch {
	case l.tree:
		return true, l.showTree(ctx, devs)
	case l.node != "":
		return l.showNode(devs, bus, address)
	}
	found := false
	for _, d := range devs {
		if ctx.Err() != nil {
			return found, nil
		}
		// Windows and macOS give no address and no descriptors for a root hub.
		// A root hub of NetBSD has the address 0, and descriptors.
		if d.address == 0 && len(d.descriptors) == 0 || !l.keep(d) {
			continue
		}
		found = true
		if l.verbosity > 0 {
			l.printf("\n")
		}
		l.printf("Bus %03d Device %03d: ", d.bus, d.address)
		l.name(d)
		if l.verbosity > 0 {
			l.verbose(d)
		}
	}
	return found, nil
}

// name writes the numbers and the names of a device.
func (l *lister) name(d *device) {
	l.printf("ID %s:%s %s %s\n", hex4(d.vendor), hex4(d.product), d.vendorName(l.list), d.productName(l.list))
}

// nodeError is the path of a file that is not a device of USB.
type nodeError string

// Error returns the line of the error, which starts without the name of the
// applet, as in the reference.
func (e nodeError) Error() string { return "Cannot open " + string(e) }

// nodeNumbers returns the bus and the device of the file of -D, which are the
// last two elements of its path.
func nodeNumbers(node string) (bus, address int, ok bool) {
	node = strings.TrimRight(node, "/")
	bus, err := strconv.Atoi(path.Base(path.Dir(node)))
	address, err2 := strconv.Atoi(path.Base(node))
	return bus, address, err == nil && err2 == nil
}

// showNode writes the device of the file of -D.
func (l *lister) showNode(devs []*device, bus, address int) (bool, error) {
	for _, d := range devs {
		if d.bus == bus && d.address == address {
			l.printf("Device: ")
			l.name(d)
			l.verbose(d)
			return true, nil
		}
	}
	return false, nodeError(l.node)
}

// speeds holds the names of the speeds in megabits a second.
var speeds = map[string]string{
	"1.5": "Low Speed (1Mbps)", "12": "Full Speed (12Mbps)", "480": "High Speed (480Mbps)", "5000": "SuperSpeed (5Gbps)",
	"10000": "SuperSpeed+ (10Gbps)", "20000": "SuperSpeed++ (20Gbps)",
}

// verbose writes the descriptors of a device.
func (l *lister) verbose(d *device) {
	speed := speeds[d.speed]
	if speed == "" {
		speed = "Unknown"
	}
	l.printf("Negotiated speed: %s\n", speed)
	if len(d.descriptors) < deviceSize || d.descriptors.u8(1) != typeDevice {
		_ = l.out.Flush()
		l.inv.Errorf("the descriptors of the bus %d, device %d are not there", d.bus, d.address)
		return
	}
	p := &printer{out: l.out, list: l.list, dev: d}
	p.device(d.descriptors)
}
