// Package mount holds the applets mount and umount, which follow the programs
// of util-linux 2.42 (D47, D51). mount lists the mounts, and mounts and
// changes file systems. umount takes them away.
//
// The part Mounter of the host makes the calls. It opens a path one time,
// after the applet took the symbolic links out of it, and refuses a link that
// appears later (D56). The programs /sbin/mount.TYPE and /sbin/umount.TYPE run
// for the types that have one. The applet looks for them only in folders of
// the system, never on PATH.
//
// hail is never installed with the set-user-ID bit. So the applets have no
// rules for a user that is not root: the kernel decides what such a user can
// do. The option user of an fstab means only noexec, nosuid and nodev here.
//
// No message shows the value of an option, because it can be a password.
package mount

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/disks"
	"github.com/xo/hail/applets/internal/mounts"
	"github.com/xo/ox"
)

// Mount is the applet mount.
var Mount = &applet.Command{Name: "mount", Run: runMount}

// The statuses of mount and umount.
const (
	statusUsage = 1
	statusFail  = 32
	statusSome  = 64
)

// caller holds what mount and umount share in one run.
type caller struct {
	ctx context.Context
	inv *applet.Invocation
	// disks reads the devices for a tag and for the type auto.
	disks *disks.Reader
	// system is the name of the system, as uname gives it.
	system string
	// table holds the mounts, once read.
	table     []mounts.Entry
	tableErr  error
	tableRead bool
	utab      []map[string]string
	utabRead  bool
	// labels holds the labels of the devices, once read.
	labels map[string]string
	// fstab is the path of the fstab.
	fstab string
	// outTTY and errTTY are true when the output goes to a terminal, which
	// gets no control character of a name (D82).
	outTTY, errTTY bool

	// skipped is true after a mount that nofail made silent.
	skipped bool

	verbose, fake, internal, asGiven, noMtab bool
}

func newCaller(ctx context.Context, inv *applet.Invocation) *caller {
	c := &caller{ctx: ctx, inv: inv, disks: disks.New(inv), outTTY: inv.IsTerminal(1), errTTY: inv.IsTerminal(2)}
	if s := inv.Host.System; s != nil {
		if u, err := s.Uname(); err == nil {
			c.system = u.Sysname
		}
	}
	return c
}

// linux reports whether the system mounts as Linux does.
func (c *caller) linux() bool {
	return c.system == "Linux"
}

// mounts returns the table of the mounts.
func (c *caller) mounts() ([]mounts.Entry, error) {
	if !c.tableRead {
		c.table, c.tableErr = mounts.Read(c.inv)
		c.tableRead = true
	}
	return c.table, c.tableErr
}

// forget drops the table after a change.
func (c *caller) forget() {
	c.tableRead = false
}

// show returns s for a message on the standard error.
func (c *caller) show(s string) string {
	if c.errTTY {
		return clean(s)
	}
	return s
}

// showOut returns s for the standard output.
func (c *caller) showOut(s string) string {
	if c.outTTY {
		return clean(s)
	}
	return s
}

// clean returns s with ? for each character that a terminal does not print.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) && r != utf8.RuneError {
			return r
		}
		return '?'
	}, s)
}

// cleanControls returns s with ? for each control character.
func cleanControls(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c < ' ' || c == 0x7f {
			b[i] = '?'
		}
	}
	return string(b)
}

// say writes a line of -v to the standard output.
func (c *caller) say(format string, args ...any) {
	fmt.Fprintf(c.inv.Stdout, format+"\n", args...)
}

// options holds the flags of mount.
type options struct {
	all, sloppy, labels, onlyOnce, beneath, exclusive bool
	// list holds -o, -r, -w, --bind and the like, in their order.
	list []string
	// operation is true for --bind, --move, --make-shared and the like.
	operation bool
	// needsSource is true for one that takes a source, such as --bind.
	needsSource               bool
	types, testOpts           string
	fstab                     string
	source, target, tag       string
	hasSource, hasTarget      bool
	targetPrefix              string
	optionsMode               string
	optionsSource             []string
	optionsForce, unsupported bool
	unsupportedName           string
}

// exclusiveMount holds the groups of flags of which mount takes one at most.
var exclusiveMount = [][]string{{"bind", "move", "rbind"}, {"label", "uuid", "source"}}

// marker returns a function that records a flag, and stops when a flag seen
// before cannot go with it.
func marker(inv *applet.Invocation, groups [][]string) func(string) error {
	seen := make(map[string]bool)
	var order []string
	return func(long string) error {
		for _, g := range groups {
			in := false
			for _, n := range g {
				in = in || n == long
			}
			if !in {
				continue
			}
			for _, s := range order {
				for _, n := range g {
					if s == n && s != long {
						inv.Errorf("options --%s and --%s cannot be combined", s, long)
						return &applet.Stop{Status: statusUsage}
					}
				}
			}
		}
		if !seen[long] {
			seen[long] = true
			order = append(order, long)
		}
		return nil
	}
}

func badUsage(inv *applet.Invocation) applet.Result {
	inv.Errorf("bad usage")
	return inv.Usage(statusUsage, "")
}

func (o *options) flagSet(c *caller) *ox.FlagSet {
	inv := c.inv
	mark := marker(inv, exclusiveMount)
	add := func(option string) func(*ox.Context) error {
		return func(*ox.Context) error {
			o.list = append(o.list, option)
			return nil
		}
	}
	operation := func(long, option string, source bool) func(*ox.Context) error {
		return func(*ox.Context) error {
			if err := mark(long); err != nil {
				return err
			}
			o.operation = true
			o.needsSource = o.needsSource || source
			o.list = append(o.list, option)
			return nil
		}
	}
	source := func(long, tag string) func(*ox.Context, string) error {
		return func(_ *ox.Context, v string) error {
			if err := mark(long); err != nil {
				return err
			}
			if tag != "" {
				v = tag + `="` + v + `"`
			}
			o.source, o.hasSource = v, true
			return nil
		}
	}
	unsupported := func(long string) func(*ox.Context, string) error {
		return func(*ox.Context, string) error {
			o.unsupported, o.unsupportedName = true, long
			return nil
		}
	}
	mkdir := func(_ *ox.Context, v string) error {
		option := "X-mount.mkdir"
		// The reference takes -m=0700 too.
		if v = strings.TrimPrefix(v, "="); v != "" {
			option += "=" + v
		}
		o.list = append(o.list, option)
		return nil
	}
	optionsMode := func(_ *ox.Context, v string) error {
		switch v {
		case "ignore", "append", "prepend", "replace":
			o.optionsMode = v
			return nil
		}
		return c.usageStop()
	}
	optionsSource := func(_ *ox.Context, v string) error {
		o.optionsSource = nil
		for s := range strings.SplitSeq(v, ",") {
			switch s {
			case "fstab", "mtab":
				o.optionsSource = append(o.optionsSource, s)
			case "disable":
				o.optionsSource = append(o.optionsSource, "")
			default:
				return c.usageStop()
			}
		}
		return nil
	}
	list := func(_ *ox.Context, v string) error {
		o.list = append(o.list, v)
		return nil
	}
	target := func(_ *ox.Context, v string) error {
		o.target, o.hasTarget = v, true
		return nil
	}
	return ox.Flags().
		Bool("all", "mount all the file systems of the fstab", ox.Short("a"), ox.Bind(&o.all)).
		Bool("no-canonicalize", "use the paths as they are", ox.Short("c"), ox.Bind(&c.asGiven)).
		Bool("beneath", "mount below the mount that is on top", ox.Bind(&o.beneath)).
		Bool("exclusive", "fail when the kernel shares the file system with a mount", ox.Bind(&o.exclusive)).
		Bool("fake", "do everything but the call of the system", ox.Short("f"), ox.Bind(&c.fake)).
		Bool("fork", "accepted, and has no effect", ox.Short("F")).
		String("fstab", "read the file systems from the file or the folder PATH", ox.Short("T"), ox.Spec("PATH"), ox.Bind(&o.fstab)).
		Bool("internal-only", "do not run a program for the type", ox.Short("i"), ox.Bind(&c.internal)).
		Bool("show-labels", "show the labels in the list", ox.Short("l"), ox.Bind(&o.labels)).
		Var("map-groups", "not supported", ox.HookT, ox.Default(unsupported("map-groups")), ox.Spec("MAP")).
		Var("map-users", "not supported", ox.HookT, ox.Default(unsupported("map-users")), ox.Spec("MAP")).
		Var("mkdir", "make the target folder when it is missing", ox.HookT, ox.Default(mkdir), ox.Short("m"), ox.OptionalValue("MODE")).
		Bool("no-mtab", "accepted, and given to the program for the type", ox.Short("n"), ox.Bind(&c.noMtab)).
		Var("options-mode", "say what to do with the options of the table: ignore, append, prepend or replace", ox.HookT, ox.Default(optionsMode), ox.Spec("MODE")).
		Var("options-source", "say which table gives options: fstab, mtab or disable", ox.HookT, ox.Default(optionsSource), ox.Spec("SOURCE")).
		Bool("options-source-force", "use the options of the table for two operands too", ox.Bind(&o.optionsForce)).
		Bool("onlyonce", "fail when the file system is mounted there already", ox.Bind(&o.onlyOnce)).
		Var("options", "use the mount options LIST, with a comma between them", ox.HookT, ox.Default(list), ox.Short("o"), ox.Spec("LIST")).
		String("test-opts", "with -a, take only the file systems with the options LIST", ox.Short("O"), ox.Spec("LIST"), ox.Bind(&o.testOpts)).
		Hook("read-only", "mount read-only", add("ro"), ox.Short("r"), ox.Aliases("ro")).
		String("types", "use the types LIST of file systems", ox.Short("t"), ox.Spec("LIST"), ox.Bind(&o.types)).
		Var("source", "name the source of the mount", ox.HookT, ox.Default(source("source", "")), ox.Spec("SOURCE")).
		Var("target", "name the target of the mount", ox.HookT, ox.Default(target), ox.Spec("TARGET")).
		String("target-prefix", "put FOLDER before each target", ox.Spec("FOLDER"), ox.Bind(&o.targetPrefix)).
		Bool("verbose", "say what mount does", ox.Short("v"), ox.Bind(&c.verbose)).
		Hook("read-write", "mount to read and to write", add("rw"), ox.Short("w"), ox.Aliases("rw")).
		Bool("sloppy", "give -s to the program for the type", ox.Short("s"), ox.ShortOnly(), ox.Bind(&o.sloppy)).
		Var("namespace", "not supported", ox.HookT, ox.Default(unsupported("namespace")), ox.Short("N"), ox.Spec("NAMESPACE")).
		Var("label", "mount the device with the label LABEL", ox.HookT, ox.Default(source("label", "LABEL")), ox.Short("L"), ox.Spec("LABEL")).
		Var("uuid", "mount the device with the UUID UUID", ox.HookT, ox.Default(source("uuid", "UUID")), ox.Short("U"), ox.Spec("UUID")).
		Hook("bind", "show a folder at a second place", operation("bind", "bind", true), ox.Short("B")).
		Hook("move", "move a mount to another place", operation("move", "move", true), ox.Short("M")).
		Hook("rbind", "show a folder and the mounts below it at a second place", operation("rbind", "rbind", true), ox.Short("R")).
		Hook("make-shared", "share the mounts below with the copies of the mount", operation("make-shared", "shared", false)).
		Hook("make-slave", "take the mounts of the copies, and give them none", operation("make-slave", "slave", false)).
		Hook("make-private", "share nothing", operation("make-private", "private", false)).
		Hook("make-unbindable", "share nothing, and refuse a bind mount", operation("make-unbindable", "unbindable", false)).
		Hook("make-rshared", "as --make-shared, for the mounts below too", operation("make-rshared", "rshared", false)).
		Hook("make-rslave", "as --make-slave, for the mounts below too", operation("make-rslave", "rslave", false)).
		Hook("make-rprivate", "as --make-private, for the mounts below too", operation("make-rprivate", "rprivate", false)).
		Hook("make-runbindable", "as --make-unbindable, for the mounts below too", operation("make-runbindable", "runbindable", false))
}

// usageStop writes "bad usage" and stops the reading of the flags.
func (c *caller) usageStop() error {
	c.inv.Errorf("bad usage")
	return &applet.Stop{Status: statusUsage, Usage: true}
}

// longMount and longUmount hold the long options in the order of the
// reference, in which the message of a short form lists them.
var (
	longMount = []string{
		"all", "beneath", "exclusive", "fake", "fstab", "fork", "help", "internal-only",
		"no-mtab", "read-only", "read-write", "rw", "options", "onlyonce", "test-opts",
		"types", "uuid", "label", "bind", "move", "rbind", "make-shared", "make-slave",
		"make-private", "make-unbindable", "make-rshared", "make-rslave", "make-rprivate",
		"make-runbindable", "map-groups", "map-users", "mkdir", "no-canonicalize",
		"show-labels", "target", "target-prefix", "source", "options-mode", "options-source",
		"options-source-force", "verbose", "version", "namespace", "ro",
	}
	longUmount = []string{
		"all", "all-targets", "detach-loop", "fake", "force", "help", "internal-only", "lazy",
		"no-canonicalize", "no-mtab", "read-only", "recursive", "test-opts", "types", "quiet",
		"verbose", "version", "namespace",
	}
)

// runMount runs mount.
func runMount(ctx context.Context, inv *applet.Invocation) applet.Result {
	c := newCaller(ctx, inv)
	var o options
	ops, res, ok := inv.Parse(applet.Spec{
		Usage:        "show, make and change mounts",
		Operands:     "[SOURCE] [TARGET]",
		Status:       statusUsage,
		HelpShort:    "h",
		VersionShort: "V",
		LongOptions:  longMount,
		Flags:        o.flagSet(c),
	})
	if !ok {
		return res
	}
	if o.unsupported {
		inv.Errorf("--%s is not supported by this mount", o.unsupportedName)
		return applet.Exit(statusUsage)
	}
	switch {
	case o.all:
		if o.operation {
			return badUsage(inv)
		}
		return c.mountAll(&o)
	case len(ops) == 0 && !o.hasSource && !o.hasTarget:
		if len(o.list) > 0 {
			return badUsage(inv)
		}
		return c.list(&o)
	}
	return c.mountOne(&o, ops)
}

// list writes the mounts.
func (c *caller) list(o *options) applet.Result {
	table, err := c.mounts()
	if err != nil {
		c.inv.Errorf("cannot read the table of mounts: %s", applet.ErrorText(applet.Unwrap(err)))
		return applet.Exit(statusUsage)
	}
	out := bufio.NewWriter(c.inv.Stdout)
	for i := range table {
		e := &table[i]
		if !matchType(e.Type, o.types) {
			continue
		}
		source, options := e.Source, joinOptions(e.Options(), c.userOptions(e))
		if source == "" {
			source = "none"
		}
		fmt.Fprintf(out, "%s on %s type %s (%s)", c.showOut(source), c.showOut(cleanControls(e.Target)), c.showOut(e.Type), c.showOut(options))
		if label := ""; o.labels {
			if label = c.labelOf(e); label != "" {
				fmt.Fprintf(out, " [%s]", c.showOut(label))
			}
		}
		_ = out.WriteByte('\n')
	}
	if err := out.Flush(); err != nil {
		return c.inv.WriteError(err)
	}
	return applet.Exit(0)
}

// spec is a mount to make, as an operand or a line of an fstab gives it.
type spec struct {
	source, target, fstype, options string
}

// mountOne mounts what the operands name.
func (c *caller) mountOne(o *options, ops []string) applet.Result {
	inv := c.inv
	s := spec{source: o.source, target: o.target, fstype: o.types, options: joinOptions(o.list...)}
	hasSource, hasTarget := o.hasSource, o.hasTarget
	either := ""
	switch {
	case len(ops) == 0:
	case len(ops) == 1 && hasSource != hasTarget:
		if hasSource {
			s.target = ops[0]
		} else {
			s.source = ops[0]
		}
		hasSource, hasTarget = true, true
	case len(ops) == 1 && !hasSource:
		either = ops[0]
	case len(ops) == 2 && !hasSource && !hasTarget:
		s.source, s.target, hasSource, hasTarget = ops[0], ops[1], true, true
	default:
		return badUsage(inv)
	}
	list, err := splitOptions(s.options)
	if err != nil {
		inv.Errorf("%s: %s", c.show(either+s.target), optionText(err))
		return applet.Exit(statusUsage)
	}
	remount := hasOption(list, "remount")
	switch {
	case hasSource && hasTarget && !o.optionsForce:
	case o.operation && !remount:
		if o.needsSource || hasSource {
			inv.Errorf("%s: mount failed: %s.", c.show(c.devicePath(either+s.source+s.target)), applet.ErrorText(errInvalid))
			return applet.Exit(statusUsage)
		}
		s.source, s.target = "none", either+s.target
	default:
		if st := c.fromTables(o, &s, either, hasSource, hasTarget, remount); st != 0 {
			return applet.Exit(st)
		}
	}
	if s.target != "" && o.targetPrefix != "" {
		s.target = o.targetPrefix + "/" + strings.TrimLeft(s.target, "/")
	}
	st, line := c.mount(o, s)
	if line != "" && c.verbose {
		c.say("%s: %s", inv.Name(), line)
	}
	return applet.Exit(st)
}

// fromTables fills s from the fstab, and for a remount from the mounts too.
// It returns the status of a failure.
func (c *caller) fromTables(o *options, s *spec, either string, hasSource, hasTarget, remount bool) int {
	inv := c.inv
	sources := o.optionsSource
	if sources == nil {
		sources = []string{"fstab"}
		if remount {
			sources = append(sources, "mtab")
		}
	}
	var found *spec
	for _, from := range sources {
		if found != nil {
			break
		}
		switch from {
		case "fstab":
			list, err := c.readFstab(o.fstab)
			if err != nil {
				inv.Errorf("%s: %s", c.show(c.fstab), err)
				return statusUsage
			}
			if e := c.findFstab(list, either, s.source, s.target); e != nil {
				found = &spec{source: e.source, target: e.target, fstype: e.fstype, options: e.options}
				if remount {
					// These say how the mount began.
					found.options = dropOptions(e.options, "bind", "rbind", "move")
				}
			}
		case "mtab":
			table, _ := c.mounts()
			if e := c.findMount(table, either+s.source+s.target); e != nil {
				found = &spec{source: e.Source, target: e.Target, fstype: e.Type, options: e.Options()}
			}
		}
	}
	if found == nil {
		if remount {
			// The kernel says that the target is no mount.
			s.target = either + s.target
			return 0
		}
		if hasSource && hasTarget {
			return 0
		}
		switch fstab := c.show(c.fstab); {
		case fstab == "":
			inv.Errorf("%s: can't find in the tables", c.show(either+s.source+s.target))
		case hasSource && s.source != "":
			inv.Errorf("%s: can't find mount source %s in %s.", c.show(s.source), c.show(s.source), fstab)
		case hasTarget:
			inv.Errorf("%s: can't find mount point in %s.", c.show(s.target), fstab)
		default:
			inv.Errorf("%s: can't find in %s.", c.show(either), fstab)
		}
		return statusUsage
	}
	if hasSource && hasTarget {
		found.source, found.target = s.source, s.target
	}
	if s.fstype != "" {
		found.fstype = s.fstype
	}
	switch o.optionsMode {
	case "ignore":
		found.options = s.options
	case "append":
		found.options = joinOptions(s.options, found.options)
	case "replace":
	default:
		found.options = joinOptions(found.options, s.options)
	}
	*s = *found
	return 0
}

// dropOptions returns the options of s without those of names.
func dropOptions(s string, names ...string) string {
	list, err := splitOptions(s)
	if err != nil {
		return s
	}
	var keep []string
	for _, o := range list {
		drop := false
		for _, n := range names {
			drop = drop || o.name == n
		}
		if !drop {
			keep = append(keep, o.String())
		}
	}
	return strings.Join(keep, ",")
}

// optionText returns the text of the error of an option.
func optionText(err error) string {
	var oe *optionError
	if errors.As(err, &oe) && errors.Is(oe.err, errNotSupported) {
		return "the option " + oe.Error()
	}
	return "failed to parse mount options: " + err.Error()
}
