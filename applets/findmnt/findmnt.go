// Package findmnt is the applet findmnt, which follows findmnt of util-linux
// 2.42.4 (D51). It lists the mounts of the process, of another process or of
// a file, and the entries of an fstab. The package
// applets/internal/mounts reads the tables, and applets/internal/smartcols
// writes the list, the tree, the pairs and JSON.
//
// macOS, the BSD systems and Windows give the mounts by a call, which knows
// no number of a mount. There findmnt makes the tree from the paths.
//
// findmnt does not follow the changes of the mounts (--poll). It takes the tags of a device, such as its
// UUID, from the links and the database of udev, and reads no device.
package findmnt

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/oldopt"
	"github.com/xo/hail/applets/internal/smartcols"
	"github.com/xo/hail/internal/numeric"
	"github.com/xo/ox"
)

// Findmnt is the applet findmnt.
var Findmnt = &applet.Command{Name: "findmnt", Run: run}

// exitFailure is the status for an error, and for a search that finds
// nothing.
const exitFailure = 1

// argFlags is how findmnt walks its arguments, for [oldopt.Alone].
var argFlags = oldopt.Flags{
	Short:    "AabCcDdeFfHIiJklMmNnOoPpQRrSsTtUuvwxyhV",
	ShortArg: "dFMNOoQSTtw",
	LongArg: []string{"direction", "tab-file", "id", "uniq-id", "mountpoint", "task", "options",
		"output", "filter", "source", "target", "types", "timeout"},
}

// options holds the flags of findmnt.
type options struct {
	all, ascii, bytes, first, invert                bool
	showCanonical, noCanonical, evaluate            bool
	df, dfInodes, noHeadings, noTruncate, noRoot    bool
	json, raw, pairs, list, tree, shell             bool
	fstab, mtab, kernel, verify, verbose            bool
	submounts, uniq, real, pseudo, shadowed, vfsAll bool
	outputAll, listColumns                          bool
	backward                                        bool
	output                                          string
	hasOutput                                       bool
	files                                           []string
	tasks                                           []int
	id                                              int
	hasID                                           bool
	types, fsOptions                                string
	hasTypes, hasFSOptions                          bool
	// source, mountpoint and target hold the values of -S, -M and -T, and
	// the operands.
	source, mountpoint, target          string
	hasSource, hasMountpoint, hasTarget bool
	// operand is true when source holds the only operand, which can name a
	// mount point too.
	operand bool
	// filter is the filter of --filter, or nil.
	filter      *smartcols.Filter
	unsupported string
	// seen holds the first flag of each group of excl.
	seen [len(excl)]string
}

// excl holds the groups of flags that cannot be combined, by their names in
// the message.
var excl = [...][]string{
	{"--nocanonicalize", "--canonicalize"},
	{"--nocanonicalize", "--evaluate"},
	{"--json", "--pairs", "--raw", "--verify"},
	{"--list", "--pairs", "--raw", "--verify"},
	{"--mountpoint", "--target"},
	{"-k", "--mtab", "--fstab", "--task"},
	{"--pseudo", "--real"},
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

// stop writes a message, and returns the error that ends the parse.
func stop(inv *applet.Invocation, format string, args ...any) error {
	inv.Errorf(format, args...)
	return &applet.Stop{Status: exitFailure}
}

// flags returns the flags of findmnt, which fill o.
func (o *options) flags(inv *applet.Invocation) *ox.FlagSet {
	flag := func(name string, b *bool) func(*ox.Context) error {
		return func(*ox.Context) error {
			*b = true
			return o.check(inv, name)
		}
	}
	value := func(name string, f func(string) error) ox.Option {
		return ox.Default(func(_ *ox.Context, s string) error {
			if err := f(strings.TrimPrefix(s, "=")); err != nil {
				return err
			}
			return o.check(inv, name)
		})
	}
	text := func(name string, to *string, has *bool) ox.Option {
		return value(name, func(s string) error {
			*to, *has = s, true
			return nil
		})
	}
	refuse := func(name string) ox.Option {
		return value(name, func(string) error {
			if o.unsupported == "" {
				o.unsupported = name
			}
			return nil
		})
	}
	return ox.Flags().
		Bool("all", "show every file system, also the pseudo file systems of -D", ox.Short("A"), ox.Bind(&o.all)).
		Bool("ascii", "draw the tree with ASCII characters", ox.Short("a"), ox.Bind(&o.ascii)).
		Bool("bytes", "show the sizes in bytes", ox.Short("b"), ox.Bind(&o.bytes)).
		Hook("nocanonicalize", "compare the paths as they are", flag("--nocanonicalize", &o.noCanonical), ox.Short("C")).
		Hook("canonicalize", "show each source without a symbolic link", flag("--canonicalize", &o.showCanonical), ox.Short("c")).
		Bool("df", "show the sizes, as df does", ox.Short("D"), ox.Bind(&o.df)).
		Var("direction", "search forward or backward", ox.HookT, ox.Short("d"), ox.Spec("WORD"), value("--direction", func(s string) error {
			if s != "forward" && s != "backward" {
				return stop(inv, "unknown direction '%s'", s)
			}
			o.backward = s == "backward"
			return nil
		})).
		Hook("evaluate", "show the device in place of a tag such as UUID=", flag("--evaluate", &o.evaluate), ox.Short("e")).
		Var("tab-file", "read the table from FILE", ox.HookT, ox.Short("F"), ox.Spec("FILE"), value("--tab-file", func(s string) error {
			o.files = append(o.files, s)
			return nil
		})).
		Bool("first-only", "show only the first file system found", ox.Short("f"), ox.Bind(&o.first)).
		Bool("list-columns", "list the columns", ox.Short("H"), ox.Bind(&o.listColumns)).
		Var("hyperlink", "write the paths as links, which hail does not do", ox.HookT, ox.NoArg(true, ""), ox.OptionalValue("WHEN"), refuse("--hyperlink")).
		Bool("dfi", "show the numbers of inodes, as df -i does", ox.Short("I"), ox.Bind(&o.dfInodes)).
		Bool("invert", "show the file systems that do not match", ox.Short("i"), ox.Bind(&o.invert)).
		Var("id", "show the mount with the number NUM", ox.HookT, ox.Spec("NUM"), value("--id", func(s string) error {
			n, err := strconv.ParseUint(s, 10, 31)
			if err != nil {
				return stop(inv, "invalid id argument: '%s'", s)
			}
			o.id, o.hasID = int(n), true
			return nil
		})).
		Var("uniq-id", "show the mount with the 64-bit number NUM, which hail does not do", ox.HookT, ox.Spec("NUM"), refuse("--uniq-id")).
		Hook("json", "write JSON", flag("--json", &o.json), ox.Short("J")).
		Var("kernel", "read the mounts of the kernel, which is the default", ox.HookT, ox.Short("k"), ox.NoArg(true, ""), ox.OptionalValue("METHOD"), value("-k", func(s string) error {
			switch s {
			case "", "mountinfo":
			case "listmount":
				o.unsupported = "--kernel=listmount"
			default:
				return stop(inv, "invalid --kernel argument")
			}
			o.kernel = true
			return nil
		})).
		Hook("list", "write a list and no tree", flag("--list", &o.list), ox.Short("l")).
		Var("mountpoint", "show the file system that is mounted on PATH", ox.HookT, ox.Short("M"), ox.Spec("PATH"), text("--mountpoint", &o.mountpoint, &o.hasMountpoint)).
		Hook("mtab", "read the mounts as /etc/mtab gives them, in a list", flag("--mtab", &o.mtab), ox.Short("m")).
		Var("task", "read the mounts of the process TID", ox.HookT, ox.Short("N"), ox.Spec("TID"), value("--task", func(s string) error {
			n, err := strconv.ParseInt(s, 10, 32)
			if err != nil {
				return stop(inv, "invalid TID argument: '%s'", s)
			}
			o.tasks = append(o.tasks, int(n))
			return nil
		})).
		Bool("noheadings", "write no line of headings", ox.Short("n"), ox.Bind(&o.noHeadings)).
		Var("options", "show only the file systems with the options in LIST", ox.HookT, ox.Short("O"), ox.Spec("LIST"), text("--options", &o.fsOptions, &o.hasFSOptions)).
		Var("output", "show the columns in LIST", ox.HookT, ox.Short("o"), ox.Spec("LIST"), text("--output", &o.output, &o.hasOutput)).
		Bool("output-all", "show every column", ox.Bind(&o.outputAll)).
		Hook("pairs", "write NAME=\"VALUE\" pairs", flag("--pairs", &o.pairs), ox.Short("P")).
		Var("poll", "follow the changes of the mounts, which hail does not do", ox.HookT, ox.Short("p"), ox.NoArg(true, ""), ox.OptionalValue("LIST"), refuse("--poll")).
		Hook("pseudo", "show only the pseudo file systems", flag("--pseudo", &o.pseudo)).
		Var("filter", "show only the lines for which EXPR is true", ox.HookT, ox.Short("Q"), ox.Spec("EXPR"), value("--filter", func(s string) error {
			f, err := smartcols.ParseFilter(s, inv.LocaleUTF8(applet.LCCtype))
			if err != nil {
				return stop(inv, "%s", err)
			}
			o.filter = f
			return nil
		})).
		Bool("submounts", "show the mounts below each file system found too", ox.Short("R"), ox.Bind(&o.submounts)).
		Hook("raw", "write raw lines", flag("--raw", &o.raw), ox.Short("r")).
		Hook("real", "show only the real file systems", flag("--real", &o.real)).
		Var("source", "show the file systems of the device, of the tag or of the number SPEC", ox.HookT, ox.Short("S"), ox.Spec("SPEC"), text("--source", &o.source, &o.hasSource)).
		Hook("fstab", "read /etc/fstab", flag("--fstab", &o.fstab), ox.Short("s")).
		Bool("shadowed", "show only the file systems that another one hides", ox.Bind(&o.shadowed)).
		Var("target", "show the file system that holds PATH", ox.HookT, ox.Short("T"), ox.Spec("PATH"), text("--target", &o.target, &o.hasTarget)).
		Var("types", "show only the file systems of the types in LIST", ox.HookT, ox.Short("t"), ox.Spec("LIST"), text("--types", &o.types, &o.hasTypes)).
		Bool("tree", "write a tree where the table has one", ox.Bind(&o.tree)).
		Bool("uniq", "skip a mount that another one on the same place hides", ox.Short("U"), ox.Bind(&o.uniq)).
		Bool("notruncate", "do not cut the text in the columns", ox.Short("u"), ox.Bind(&o.noTruncate)).
		Bool("nofsroot", "do not show the folder of the file system after the source", ox.Short("v"), ox.Bind(&o.noRoot)).
		Bool("verbose", "show every check of --verify", ox.Bind(&o.verbose)).
		Bool("vfs-all", "show the default options in VFS-OPTIONS too", ox.Bind(&o.vfsAll)).
		Var("timeout", "the longest wait of --poll in milliseconds", ox.HookT, ox.Short("w"), ox.Spec("NUM"), value("--timeout", func(s string) error {
			if _, err := strconv.ParseInt(s, 10, 32); err != nil {
				return stop(inv, "invalid timeout: '%s'", s)
			}
			return nil
		})).
		Hook("verify", "check the entries of the table", flag("--verify", &o.verify), ox.Short("x")).
		Bool("shell", "name the columns as variables of the shell", ox.Short("y"), ox.Bind(&o.shell))
}

// finder is one run of findmnt.
type finder struct {
	*options
	inv *applet.Invocation
	// entries holds the entries of the tables, and bad counts the lines
	// that hold none.
	entries []*entry
	bad     int
	form    form
	// filterErr is the first error of the filter.
	filterErr error
	// numbers gives the decimal sign of the sizes. It is a point in JSON.
	numbers numeric.Locale
	// canon holds the paths without symbolic links, once found.
	canon map[string]string
	out   *bufio.Writer
}

// errReported is the error of a run that wrote its message already, or that
// has none.
var errReported = errors.New("reported")

// pollError says that a column needs --poll. util-linux ends with status 0
// after it, and so does the applet.
type pollError struct{ column string }

// Error returns the message.
func (err *pollError) Error() string {
	return err.column + " column is requested, but --poll is not enabled"
}

// run runs findmnt.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	var o options
	// The short form of --kernel and of --poll takes no value.
	sub := *inv
	sub.Args = append(inv.Args[:1:1], oldopt.Alone(inv.Args[1:], argFlags, "kp")...)
	inv = &sub
	operands, res, ok := inv.Parse(applet.Spec{
		Usage:        "find a mounted file system",
		Operands:     "[DEVICE] [MOUNTPOINT]",
		HelpShort:    "h",
		VersionShort: "V",
		Flags:        o.flags(inv),
	})
	if !ok {
		return res
	}
	f := &finder{options: &o, inv: inv, canon: make(map[string]string), out: bufio.NewWriter(inv.Stdout)}
	if !o.json {
		f.numbers = inv.Numbers()
	}
	err := f.run(ctx, operands)
	switch {
	case ctx.Err() != nil:
		return applet.Canceled(ctx)
	case err != nil && err != errReported:
		inv.Errorf("%s", err)
	}
	if err := f.out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	if _, ok := errors.AsType[*pollError](err); ok {
		return applet.Result{}
	}
	if err != nil {
		return applet.Exit(exitFailure)
	}
	return applet.Exit(0)
}

// run writes what the flags and the operands ask for.
func (f *finder) run(ctx context.Context, operands []string) error {
	if f.unsupported != "" {
		return fmt.Errorf("%s is not supported by this findmnt", f.unsupported)
	}
	if f.listColumns {
		f.writeColumns()
		return nil
	}
	cols, err := f.columnList()
	if err != nil {
		return err
	}
	if len(operands) > 0 {
		if f.hasSource || f.hasTarget || f.hasMountpoint {
			return errors.New("options --target and --source can't be used together with command line element that is not an option")
		}
		f.source, f.hasSource = operands[0], true
		f.operand = len(operands) == 1
		if !f.operand {
			f.mountpoint, f.hasMountpoint = operands[1], true
		}
	}
	if err := f.load(ctx); err != nil {
		return err
	}
	if f.verify {
		return f.verifyTable(ctx)
	}
	if len(f.entries) == 0 {
		return errReported
	}
	if f.filter != nil && !f.filter.Bind(f.findColumn, f.inv.Errorf) {
		return errReported
	}
	if f.uniq {
		f.dropHidden()
	}
	rows, err := f.find(ctx)
	if err != nil {
		return err
	}
	f.write(ctx, cols, rows)
	return nil
}

// load reads the tables that the flags name.
func (f *finder) load(ctx context.Context) error {
	for _, p := range f.files {
		if err := f.loadFile(p); err != nil {
			return fmt.Errorf("can't read %s: %s", smartcols.Raw(p), applet.ErrorText(applet.Unwrap(err)))
		}
	}
	for _, tid := range f.tasks {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		p := fmt.Sprintf("/proc/%d/mountinfo", tid)
		if f.inv.Host.Mounts != nil {
			return fmt.Errorf("cannot read the mounts of a process: %w on %s", errors.ErrUnsupported, runtime.GOOS)
		}
		n := len(f.entries)
		if err := f.loadFile(p); err != nil {
			return fmt.Errorf("can't read %s: %s", p, applet.ErrorText(applet.Unwrap(err)))
		}
		for _, e := range f.entries[n:] {
			e.tid = tid
		}
	}
	switch {
	case len(f.files)+len(f.tasks) > 0:
		return nil
	case f.fstab || f.verify && !f.kernel && !f.mtab:
		p, _ := f.inv.Env.Lookup("LIBMOUNT_FSTAB")
		if p == "" {
			p = "/etc/fstab"
		}
		f.fstab = true
		if err := f.loadFile(p); err != nil {
			return fmt.Errorf("can't read %s: %s", smartcols.Raw(p), applet.ErrorText(applet.Unwrap(err)))
		}
		return nil
	}
	if err := f.loadKernel(); err != nil {
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, errors.ErrUnsupported) {
			return fmt.Errorf("cannot list the mounts: %w on %s", errors.ErrUnsupported, runtime.GOOS)
		}
		return fmt.Errorf("can't read the mounts: %s", applet.ErrorText(applet.Unwrap(err)))
	}
	return nil
}
