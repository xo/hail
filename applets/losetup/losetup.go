// Package losetup is the applet losetup, which follows losetup of util-linux
// 2.42.4 (D51). It lists, sets up and detaches the loop devices of Linux. The
// part Loops of the host changes a device, and applets/internal/loops reads
// the devices from /sys.
//
// No other system of hail has loop devices of this kind. losetup says so
// there, and names the program of the system that makes a device of a file.
package losetup

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/loops"
	"github.com/xo/hail/applets/internal/mounts"
	"github.com/xo/hail/applets/internal/sysdev"
	"github.com/xo/hail/applets/internal/ulopt"
	"github.com/xo/ox"
)

// Losetup is the applet losetup.
var Losetup = &applet.Command{Name: "losetup", Run: run}

// action is what losetup does.
type action int

const (
	actNone action = iota
	actShow
	actShowOne
	actDetach
	actDetachAll
	actFind
	actCreate
	actCapacity
	actDirectIO
	actSectorSize
	actRemove
)

// options holds the flags of losetup.
type options struct {
	action                       action
	associated                   string
	hasAssociated                bool
	offset, sizeLimit, sector    uint64
	hasOffset, hasLimit          bool
	hasSector                    bool
	partScan, readOnly, showName bool
	noOverlap                    bool
	directIO, hasDirectIO        bool
	ref                          string
	json, list, noHeadings, raw  bool
	columns                      string
	hasColumns, allColumns       bool
	// seen holds the first flag of each group of excl.
	seen [len(excl)]string
}

// excl holds the groups of flags that cannot be combined.
var excl = [...][]string{
	{"--detach-all", "--all", "--set-capacity", "--detach", "--find", "--associated", "--remove"},
	{"--detach-all", "--set-capacity", "--detach", "--find", "--list", "--remove"},
	{"--detach-all", "--set-capacity", "--detach", "--find", "--output", "--remove"},
	{"--json", "--raw"},
}

// stop writes a message, and returns the error that ends the parse.
func stop(inv *applet.Invocation, format string, args ...any) error {
	inv.Errorf(format, args...)
	return &applet.Stop{Status: 1}
}

// check stops the parse with a message when the flag name cannot be combined
// with one before it.
func (o *options) check(inv *applet.Invocation, name string) error {
	for i, g := range excl {
		if !slices.Contains(g, name) {
			continue
		}
		if o.seen[i] == "" {
			o.seen[i] = name
		}
		if first := o.seen[i]; first != name {
			return stop(inv, "options %s and %s cannot be combined", first, name)
		}
	}
	return nil
}

// flags returns the flags of losetup, which fill o.
func (o *options) flags(inv *applet.Invocation) *ox.FlagSet {
	act := func(name string, a action) func(*ox.Context) error {
		return func(*ox.Context) error {
			o.action = a
			return o.check(inv, "--"+name)
		}
	}
	flag := func(name string, b *bool) func(*ox.Context) error {
		return func(*ox.Context) error {
			*b = true
			return o.check(inv, "--"+name)
		}
	}
	value := func(f func(string) error) ox.Option {
		return ox.Default(func(_ *ox.Context, s string) error { return f(s) })
	}
	size := func(what string, to *uint64, has *bool) ox.Option {
		return value(func(s string) error {
			n, err := ulopt.Size(inv.Numbers().Swap(s))
			if err != nil {
				return stop(inv, "failed to parse %s: '%s': %s", what, s, applet.ErrorText(err))
			}
			*to, *has = n, true
			return nil
		})
	}
	return ox.Flags().
		Hook("all", "show every loop device that has a file", act("all", actShow), ox.Short("a")).
		Hook("detach", "disconnect the file of each DEVICE", act("detach", actDetach), ox.Short("d")).
		Hook("detach-all", "disconnect the files of all loop devices", act("detach-all", actDetachAll), ox.Short("D")).
		Hook("find", "find a free loop device, and connect FILE to it", act("find", actFind), ox.Short("f")).
		Hook("set-capacity", "read the size of the file of DEVICE again", act("set-capacity", actCapacity), ox.Short("c")).
		Var("associated", "show the loop devices of FILE", ox.HookT, ox.Short("j"), ox.Spec("FILE"), value(func(s string) error {
			o.action, o.associated, o.hasAssociated = actShow, s, true
			return o.check(inv, "--associated")
		})).
		Bool("nooverlap", "use the device that shows the same part of FILE already, with --find", ox.Short("L"), ox.Bind(&o.noOverlap)).
		Hook("remove", "remove each DEVICE from the system", act("remove", actRemove)).
		Var("offset", "start at the byte NUM of FILE", ox.HookT, ox.Short("o"), ox.Spec("NUM"), size("offset", &o.offset, &o.hasOffset)).
		Var("sizelimit", "use only NUM bytes of FILE", ox.HookT, ox.Spec("NUM"), size("size", &o.sizeLimit, &o.hasLimit)).
		Var("sector-size", "set the size of a sector to NUM bytes", ox.HookT, ox.Short("b"), ox.Spec("NUM"), size("logical block size", &o.sector, &o.hasSector)).
		Bool("partscan", "make the kernel read the table of partitions", ox.Short("P"), ox.Bind(&o.partScan)).
		Bool("read-only", "make a device that cannot be written", ox.Short("r"), ox.Bind(&o.readOnly)).
		Var("direct-io", "read FILE without the cache of the kernel, or with it after =off", ox.HookT, ox.NoArg(true, ""), ox.OptionalValue("on|off"), value(func(s string) error {
			switch s = strings.TrimPrefix(s, "="); s {
			case "", "on", "off":
			default:
				return stop(inv, "unsupported argument: %s", s)
			}
			o.directIO, o.hasDirectIO = s != "off", true
			return nil
		})).
		Var("loop-ref", "give the device the name REF, which the column REF shows", ox.HookT, ox.Spec("REF"), value(func(s string) error {
			o.ref = s
			return nil
		})).
		Bool("show", "write the name of the new device", ox.Bind(&o.showName)).
		Hook("json", "write the list as JSON", flag("json", &o.json), ox.Short("J")).
		Hook("list", "show the devices in a table", flag("list", &o.list), ox.Short("l")).
		Bool("noheadings", "write no line of headings", ox.Short("n"), ox.Bind(&o.noHeadings)).
		Var("output", "show the columns in LIST: "+columnNames(), ox.HookT, ox.Short("O"), ox.Spec("LIST"), value(func(s string) error {
			o.columns, o.hasColumns = s, true
			return o.check(inv, "--output")
		})).
		Bool("output-all", "show every column", ox.Bind(&o.allColumns)).
		Hook("raw", "write the table as raw lines", flag("raw", &o.raw))
}

func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	var o options
	operands, res, ok := ulopt.Parse(inv, applet.Spec{
		Usage:    "show and set up loop devices, whose content is a file",
		Operands: "[DEVICE [FILE]]",
		Flags:    o.flags(inv),
		LongOptions: []string{
			"all", "set-capacity", "detach", "detach-all", "find", "nooverlap", "associated", "json", "list",
			"sector-size", "noheadings", "offset", "output", "output-all", "sizelimit", "partscan", "read-only",
			"loop-ref", "direct-io", "raw", "remove", "show", "help", "version",
		},
	})
	if !ok {
		return res
	}
	c := &caller{options: &o, ctx: ctx, inv: inv, out: sysdev.NewWriter(inv)}
	st := c.run(operands)
	if ctx.Err() != nil {
		return applet.Canceled(ctx)
	}
	if err := c.out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(st)
}

// others names the program that makes a device of a file on a system.
var others = map[string]string{
	"Darwin":  ". Use hdiutil",
	"FreeBSD": ". Use mdconfig",
	"NetBSD":  ". Use vnconfig",
	"OpenBSD": ". Use vnconfig",
}

// caller is one run of losetup.
type caller struct {
	*options
	ctx context.Context
	inv *applet.Invocation
	out *bufio.Writer
}

// show returns s for a message. A terminal gets no control character of it
// (D82).
func (c *caller) show(s string) string {
	if c.inv.IsTerminal(2) {
		return sysdev.Clean(s, "")
	}
	return s
}

func (c *caller) fail(format string, args ...any) int {
	c.inv.Errorf(format, args...)
	return 1
}

// plan finds the action and the device or the file for it, and checks the
// flags. It returns the status of a wrong use.
func (c *caller) plan(operands []string) (device, file string, status int) {
	// The table is the default form of the list only without another flag.
	c.list = c.list || c.hasColumns || c.allColumns
	if len(c.inv.Args) == 1 || len(c.inv.Args) == 2 && (c.raw || c.json) {
		c.action, c.list = actShow, true
	}
	if c.action == actNone && c.list && len(operands) == 0 {
		c.action = actShow
	}
	if c.action == actFind && len(operands) > 0 {
		if len(operands) > 1 {
			return "", "", c.fail("unexpected arguments")
		}
		c.action, file = actCreate, operands[0]
		operands = nil
	}
	if c.action == actNone {
		switch {
		case len(operands) == 0:
		case len(operands) > 1:
			c.action, file = actCreate, operands[1]
		case c.hasDirectIO:
			c.action = actDirectIO
		case c.hasSector:
			c.action = actSectorSize
		default:
			c.action = actShowOne
		}
	}
	switch c.action {
	case actNone, actDetach, actCapacity, actRemove:
		if len(operands) == 0 {
			return "", "", c.fail("no loop device specified")
		}
	}
	if len(operands) > 0 && c.action != actShow && c.action != actDetachAll {
		device = operands[0]
	}
	if c.action != actCreate {
		if c.hasOffset && !c.hasAssociated {
			return "", "", c.fail("the option --offset is not allowed in this context")
		}
		if c.hasLimit || c.partScan || c.readOnly || c.showName || c.hasDirectIO && c.action != actDirectIO {
			return "", "", c.fail("the options --{sizelimit,partscan,read-only,show} are allowed during loop device setup only")
		}
	}
	return device, file, 0
}

func (c *caller) run(operands []string) int {
	device, file, st := c.plan(operands)
	if st != 0 {
		return st
	}
	// A wrong use has the same message on every system, so this comes after it.
	if s := c.inv.Host.System; s != nil {
		if u, err := s.Uname(); err == nil && u.Sysname != "Linux" {
			return c.fail("%s has no loop devices of Linux%s", u.Sysname, others[u.Sysname])
		}
	}
	switch c.action {
	case actShow:
		return c.showAll()
	case actShowOne:
		return c.showOne(device)
	}
	host := c.inv.Host.Loops
	if host == nil {
		return c.fail("cannot set up loop devices: %s", applet.ErrorText(errors.ErrUnsupported))
	}
	switch c.action {
	case actFind:
		p, err := host.Free()
		if err != nil {
			return c.fail("cannot find an unused loop device: %s", text(err))
		}
		fmt.Fprintln(c.out, p)
		return 0
	case actCreate:
		return c.create(host, device, file)
	case actCapacity:
		return c.change(device, "set capacity", host.SetCapacity)
	case actDirectIO:
		return c.change(device, "set direct io", func(p string) error { return host.SetDirectIO(p, c.directIO) })
	case actSectorSize:
		return c.change(device, "set logical block size", func(p string) error { return host.SetSectorSize(p, c.sector) })
	case actDetachAll:
		list, err := loops.List(c.inv)
		if err != nil {
			return c.fail("cannot list the loop devices: %s", text(err))
		}
		operands = nil
		for _, d := range list {
			operands = append(operands, d.Path())
		}
	}
	what, call := "detach", host.Detach
	if c.action == actRemove {
		what, call = "remove", host.Remove
	}
	for _, p := range operands {
		if c.ctx.Err() != nil {
			return 1
		}
		st = max(st, c.change(p, what, call))
	}
	return st
}

// text returns the text of the error of a call.
func text(err error) string {
	return applet.ErrorText(applet.Unwrap(err))
}

// change calls f with the path of the device. what names the change in a
// message.
func (c *caller) change(device, what string, f func(string) error) int {
	name := deviceName(device)
	if err := f(c.canonical(name)); err != nil {
		c.inv.Errorf("%s: %s failed: %s", c.show(name), what, text(err))
		return c.warnLost(name)
	}
	return 0
}

// deviceName returns the path of the device that an operand names. A name
// without a slash is one in /dev.
func deviceName(s string) string {
	if strings.Contains(s, "/") {
		return s
	}
	return "/dev/" + s
}

// canonical returns the path p without a symbolic link, or p when it names
// nothing.
func (c *caller) canonical(p string) string {
	if full, err := mounts.Canonical(c.inv, p); err == nil {
		return full
	}
	return c.inv.Abs(p)
}

// lost reports whether the kernel has the device d and /dev has not.
func (c *caller) lost(d *loops.Device) bool {
	if d.Number == "" {
		return false
	}
	_, err := c.inv.Stat(d.Path())
	return errors.Is(err, fs.ErrNotExist)
}

// warnLost says how to make the node of a device again when /dev lost it. It
// returns the status 1.
func (c *caller) warnLost(p string) int {
	if dir, name := path.Split(p); dir == "/dev/" && strings.HasPrefix(name, "loop") {
		if d := loops.Get(c.inv, name); c.lost(&d) {
			c.inv.Errorf("device node %s (%s) is lost. You may use mknod(1) to recover it.", c.show(p), d.Number)
		}
	}
	return 1
}

// create connects the file to the device, or to a free one.
func (c *caller) create(host applet.Loops, device, file string) int {
	name := file
	r := applet.LoopRequest{
		Offset: c.offset, SizeLimit: c.sizeLimit, ReadOnly: c.readOnly, Keep: true,
		PartScan: c.partScan, DirectIO: c.directIO, Ref: c.ref,
	}
	if device != "" {
		name = deviceName(device)
		r.Device = c.canonical(name)
	}
	failed := func(err error) int {
		c.inv.Errorf("%s: failed to set up loop device: %s", c.show(name), text(err))
		if device != "" {
			return c.warnLost(name)
		}
		return 1
	}
	if c.hasSector {
		if c.sector == 0 || c.sector > 1<<30 {
			return failed(syscall.EINVAL)
		}
		r.SectorSize = uint32(c.sector)
	}
	var err error
	if r.File, err = mounts.Canonical(c.inv, file); err != nil {
		return failed(err)
	}
	info, err := c.inv.Stat(r.File)
	switch {
	case err != nil:
		return failed(err)
	case info.IsDir():
		return failed(syscall.EISDIR)
	case !info.Mode().IsRegular() && (info.Mode().Type() != fs.ModeDevice):
		// The open of a pipe can wait without end.
		return failed(syscall.EINVAL)
	}
	if c.noOverlap && device == "" {
		used, err := loops.Find(c.inv, r.File, r.Offset, r.SizeLimit)
		switch {
		case errors.Is(err, loops.ErrOverlap):
			return c.fail("%s: overlapping loop device exists", c.show(file))
		case err != nil:
			return failed(err)
		case used.Path != "":
			defer used.Close()
			if used.ReadOnly && !r.ReadOnly {
				return c.fail("%s: overlapping read-only loop device exists", c.show(file))
			}
			if err := host.Keep(used.Path); err != nil {
				return failed(err)
			}
			return c.created(used.Path)
		}
	}
	loop, err := host.Attach(r)
	if err != nil {
		if device == "" && errors.Is(err, fs.ErrPermission) {
			if _, free := host.Free(); free != nil {
				return c.fail("cannot find an unused loop device: %s", text(free))
			}
		}
		return failed(err)
	}
	defer loop.Close()
	if info.Mode().IsRegular() {
		switch size := info.Size(); {
		case size < 512:
			c.inv.Errorf("%s: Warning: the file has fewer than 512 bytes, so the loop device has no sector", c.show(file))
		case size%512 != 0:
			c.inv.Errorf("%s: Warning: the file does not end at a sector of 512 bytes, so the loop device leaves out its last bytes", c.show(file))
		}
	}
	return c.created(loop.Path)
}

// created writes the path of the new device for --show.
func (c *caller) created(p string) int {
	if c.showName {
		fmt.Fprintln(c.out, p)
	}
	return 0
}
