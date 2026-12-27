// Package lspci is the applet lspci, which follows lspci of pciutils 3.15.0
// (D51). It reads the devices from /sys/bus/pci or /proc/bus/pci of Linux,
// from a file that lspci -x wrote, or from the part PCI of the host on a
// system without those files.
//
// The configuration space of a device can hold any byte. The type config
// bounds each read of it, and the chains of capabilities end at the first
// place that comes back. The registers and their bits come from the
// specifications of PCI and of PCI Express, and the text from the output of
// the reference.
package lspci

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/sysdev"
	"github.com/xo/hail/applets/internal/sysdev/pciids"
	"github.com/xo/ox"
)

// Lspci is the applet lspci.
var Lspci = &applet.Command{Name: "lspci", Run: run}

// The names of the ways to reach the devices.
const (
	methodSysfs = "linux-sysfs"
	methodProc  = "linux-proc"
	methodDump  = "dump"
)

// options holds the options.
type options struct {
	verbosity, hex, numeric, machineForm, paths int

	busView, domains, kernel, showTree bool

	method   string
	params   map[string]string
	list     string
	filter   filter
	slots    int
	idGroups int
}

// lister writes the devices.
type lister struct {
	*options
	out *bufio.Writer
	inv *applet.Invocation
	ids ids
	// all holds each device, and bridges those with a bus behind them. above
	// holds the bridge to each bus.
	all, bridges []*device
	above        map[busKey]*device
	// far tells that a device is in another domain than 0.
	far bool
}

// printf writes to the output.
func (l *lister) printf(format string, args ...any) {
	fmt.Fprintf(l.out, format, args...)
}

// warnf writes a line to the standard error, after what the output holds.
func (l *lister) warnf(format string, args ...any) {
	_ = l.out.Flush()
	fmt.Fprintf(l.inv.Stderr, format+"\n", args...)
}

// parameter is a parameter of the access to the devices, for -O.
type parameter struct {
	name, value, text string
}

// parameters holds the parameters that hail has.
var parameters = []parameter{
	{"dump.name", "", "the file that -F reads"},
	{"hwdb.disable", "0", "accepted, because hail reads no names from udev"},
	{"proc.path", "/proc/bus/pci", "the folder of the devices in procfs"},
	{"sysfs.path", "/sys/bus/pci", "the folder of the devices in sysfs"},
}

// strangers holds the parameters of the reference that hail does not have.
var strangers = []string{
	"devmem.path", "ecam.acpimcfg", "ecam.addrs", "ecam.efisystab", "ecam.x86bios", "mmio-conf1-ext.addrs",
	"mmio-conf1.addrs", "net.cache_name", "net.domain",
}

// stop writes an error and ends the parse with the status 1.
func stop(inv *applet.Invocation, format string, args ...any) error {
	inv.Errorf(format, args...)
	return &applet.Stop{Status: 1}
}

// run runs lspci.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	o := &options{params: make(map[string]string)}
	operands, res, ok := inv.Parse(applet.Spec{
		Usage: "list the devices of PCI",
		Flags: o.flags(inv),
	})
	if !ok {
		return res
	}
	if len(operands) > 0 {
		return inv.Usage(1, "extra operand %s", inv.Quote(operands[0]))
	}
	if o.slots > 1 {
		fmt.Fprintln(inv.Stderr, "Multiple -s options are given, only the last one has effect.")
	}
	if o.idGroups > 1 {
		fmt.Fprintln(inv.Stderr, "Multiple -d options are given, only the last one has effect.")
	}
	l := &lister{options: o, inv: inv, out: sysdev.NewWriter(inv), above: make(map[busKey]*device)}
	err := l.show(ctx)
	if werr := l.out.Flush(); werr != nil {
		return inv.WriteError(werr)
	}
	if ctx.Err() != nil {
		return applet.Canceled(ctx)
	}
	if err != nil {
		inv.Errorf("%s", err)
		return applet.Exit(1)
	}
	return applet.Exit(0)
}

// flags returns the flags of lspci.
func (o *options) flags(inv *applet.Invocation) *ox.FlagSet {
	count := func(n *int) func(*ox.Context) { return func(*ox.Context) { *n++ } }
	refuse := func(format string, args ...any) func(*ox.Context) error {
		return func(*ox.Context) error { return stop(inv, format, args...) }
	}
	fs := ox.Flags()
	counted := func(name, short, text string, n *int) {
		fs = fs.Hook(name, text, count(n), ox.Short(short), ox.ShortOnly())
	}
	counted("machine", "m", "write a form for programs. -mm is the form to use", &o.machineForm)
	fs = fs.Bool("tree", "show the buses as a tree", ox.Bind(&o.showTree), ox.Short("t"), ox.ShortOnly())
	counted("verbose", "v", "show details. -vv and -vvv show more", &o.verbosity)
	fs = fs.Bool("kernel", "show the driver and the modules of each device", ox.Bind(&o.kernel), ox.Short("k"), ox.ShortOnly())
	counted("hex", "x", "show the header in base 16. -xxx shows 256 bytes, and -xxxx 4096", &o.hex)
	fs = fs.Bool("bus", "show the addresses and the interrupts that the bus sees", ox.Bind(&o.busView), ox.Short("b"), ox.ShortOnly())
	fs = fs.Bool("domain", "always show the domain", ox.Bind(&o.domains), ox.Short("D"), ox.ShortOnly())
	counted("path", "P", "show the bridges to each device. -PP shows their buses too", &o.paths)
	counted("numeric", "n", "show numbers. -nn shows names and numbers", &o.numeric)
	const noNet = "-%s is not supported, because it asks a server on the internet for names"
	fs = fs.Hook("query", "ask a server for names, which hail does not do", refuse(noNet, "q"), ox.Short("q"), ox.ShortOnly())
	fs = fs.Hook("query-all", "ask a server for all names, which hail does not do", refuse(noNet, "Q"), ox.Short("Q"), ox.ShortOnly())
	fs = fs.Var("slot", "show the devices in a slot", ox.HookT, ox.Short("s"), ox.ShortOnly(), ox.Spec("[[[DOMAIN:]BUS:][SLOT][.FUNC]"),
		ox.Default(func(_ *ox.Context, v string) error {
			o.slots++
			if err := o.filter.slot(v); err != nil {
				return stop(inv, "-s: %s", err)
			}
			return nil
		}))
	fs = fs.Var("device", "show the devices with these numbers", ox.HookT, ox.Short("d"), ox.ShortOnly(), ox.Spec("[VENDOR]:[DEVICE][:CLASS[:PROGIF]]"),
		ox.Default(func(_ *ox.Context, v string) error {
			o.idGroups++
			if err := o.filter.id(v); err != nil {
				return stop(inv, "-d: %s", err)
			}
			return nil
		}))
	fs = fs.String("ids", "read the names from a file", ox.Bind(&o.list), ox.Short("i"), ox.ShortOnly(), ox.Spec("FILE"))
	fs = fs.Hook("map", "map the buses, which hail does not do",
		refuse("-M is not supported, because it needs access to the hardware"), ox.Short("M"), ox.ShortOnly())
	fs = fs.Hook("debug", "write messages about the access, which hail does not do",
		refuse("-G is not supported"), ox.Short("G"), ox.ShortOnly())
	fs = fs.Var("pcimap", "read the modules from an old list, which hail does not do", ox.HookT, ox.Short("p"), ox.ShortOnly(), ox.Spec("FILE"),
		ox.Default(func(*ox.Context, string) error { return stop(inv, "-p is not supported") }))
	fs = fs.Var("access", "choose the way to the devices, or help", ox.HookT, ox.Short("A"), ox.ShortOnly(), ox.Spec("METHOD"),
		ox.Default(func(_ *ox.Context, v string) error { return o.access(inv, v) }))
	fs = fs.Var("option", "set a parameter of the access, or help", ox.HookT, ox.Short("O"), ox.ShortOnly(), ox.Spec("PARAMETER=VALUE"),
		ox.Default(func(_ *ox.Context, v string) error { return o.param(inv, v) }))
	fs = fs.Var("hardware", "read the ports of the hardware, which hail does not do", ox.HookT, ox.Short("H"), ox.ShortOnly(), ox.Spec("MODE"),
		ox.Default(func(*ox.Context, string) error {
			return stop(inv, "-H is not supported, because it needs access to the hardware")
		}))
	return fs.Var("file", "read the devices from a file that lspci -x wrote", ox.HookT, ox.Short("F"), ox.ShortOnly(), ox.Spec("FILE"),
		ox.Default(func(_ *ox.Context, v string) error {
			o.method, o.params["dump.name"] = methodDump, v
			return nil
		}))
}

// methods returns the names of the ways to the devices that this system has.
func methods(inv *applet.Invocation) []string {
	list := []string{methodSysfs, methodProc, methodDump}
	if b := inv.Host.PCI; b != nil {
		list = append([]string{b.PCIMethod()}, list...)
	}
	return list
}

// access reads the value of -A.
func (o *options) access(inv *applet.Invocation, name string) error {
	if name == "help" {
		fmt.Fprintf(inv.Stdout, "Known PCI access methods:\n\n%s\n", strings.Join(methods(inv), "\n"))
		return &applet.Stop{Status: 0}
	}
	if !slices.Contains(methods(inv), name) {
		return stop(inv, "No such PCI access method: %s (see `-A help' for a list)", name)
	}
	o.method = name
	return nil
}

// param reads the value of -O.
func (o *options) param(inv *applet.Invocation, v string) error {
	if v == "help" {
		fmt.Fprint(inv.Stdout, "Known PCI access parameters:\n\n")
		for _, p := range parameters {
			fmt.Fprintf(inv.Stdout, "%-20s %s (%s)\n", p.name, p.text, p.value)
		}
		return &applet.Stop{Status: 0}
	}
	name, value, ok := strings.Cut(v, "=")
	switch {
	case !ok:
		return stop(inv, "Invalid PCI access parameter syntax: %s", v)
	case slices.Contains(strangers, name):
		return stop(inv, "The PCI access parameter %s is not supported", name)
	case !slices.ContainsFunc(parameters, func(p parameter) bool { return p.name == name }):
		return stop(inv, "Unrecognized PCI access parameter: %s (see `-O help' for a list)", name)
	}
	o.params[name] = value
	return nil
}

// value returns the value of the parameter name.
func (o *options) value(name string) string {
	if v, ok := o.params[name]; ok {
		return v
	}
	i := slices.IndexFunc(parameters, func(p parameter) bool { return p.name == name })
	return parameters[i].value
}

// source returns the way to the devices that the options choose, or the
// first that works.
func (l *lister) source() (source, error) {
	sysfs := sysfsSource{
		tree:    sysdev.Tree{Inv: l.inv, Root: l.value("sysfs.path")},
		details: l.verbosity > 0 || l.kernel, vital: l.verbosity > 1, busView: l.busView,
		whole: l.hex >= 4,
	}
	proc := procSource{tree: sysdev.Tree{Inv: l.inv, Root: l.value("proc.path")}}
	switch {
	case l.method == methodDump:
		return dumpSource{l.inv, l.value("dump.name")}, nil
	case l.method == methodSysfs, l.method == "" && sysfs.tree.Exists("/devices"):
		return sysfs, nil
	case l.method == methodProc, l.method == "" && proc.tree.Exists("/devices"):
		return proc, nil
	case l.inv.Host.PCI != nil:
		return hostSource{l.inv.Host.PCI}, nil
	}
	return nil, errors.New("Cannot find any working access method.")
}

// want returns the number of bytes of the configuration space that the
// options need.
func (l *lister) want() int {
	switch {
	case l.hex >= 4 || l.verbosity > 0 && l.machineForm == 0:
		return extendedSize
	case l.hex >= 3 || l.kernel || l.machineForm > 0:
		return standardSize
	case l.hex > 0:
		return cardbusSize
	}
	return headerSize
}

// show reads the devices and writes them.
func (l *lister) show(ctx context.Context) error {
	src, err := l.source()
	if err != nil {
		return err
	}
	if l.all, err = src.devices(l.want(), l.filter.keep); err != nil {
		return err
	}
	sortDevices(l.all)
	if l.numeric != 1 || l.verbosity > 0 {
		if l.ids, err = l.names(); err != nil {
			return err
		}
	}
	l.ids.numeric = l.numeric
	var list []*device
	for _, d := range l.all {
		l.far = l.far || d.addr.domain != 0
		if d.isBridge() {
			l.bridges = append(l.bridges, d)
		}
		if l.filter.keep(d) {
			list = append(list, d)
		}
	}
	if l.showTree {
		l.tree(list)
		return nil
	}
	if l.kernel || l.verbosity > 0 && l.machineForm == 0 {
		if slices.ContainsFunc(list, func(d *device) bool { return d.modalias != "" }) {
			aliases := moduleAliases(l.inv)
			for _, d := range list {
				d.modules = aliases.find(d.modalias)
			}
		}
	}
	for _, d := range list {
		if ctx.Err() != nil {
			return nil
		}
		l.device(d)
	}
	return nil
}

// names reads the list of names.
func (l *lister) names() (ids, error) {
	if l.list == "" {
		return ids{list: sysdev.FindList(l.inv, "pci.ids", pciids.Read)}, nil
	}
	// The reference shows numbers when it cannot read the file of -i.
	list, err := sysdev.ReadList(l.inv, l.list)
	if err != nil {
		return ids{}, nil
	}
	return ids{list: list}, nil
}

// device writes the device d in the form that the options ask for.
func (l *lister) device(d *device) {
	if l.machineForm > 0 {
		l.machine(d)
	} else {
		l.line(d)
		if l.verbosity > 0 {
			l.verbose(d)
		} else if l.kernel {
			l.card(d)
		}
		if l.verbosity > 0 || l.kernel {
			l.drivers(d)
		}
	}
	if l.hex > 0 {
		l.bytes(d)
	}
	if l.verbosity > 0 || l.hex > 0 {
		l.printf("\n")
	}
}
