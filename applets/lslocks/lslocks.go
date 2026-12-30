// Package lslocks is the applet lslocks, which follows lslocks of util-linux
// 2.42.4 (D51). It reads the locks from /proc/locks, and finds the files and
// the processes of a lock through the folders fd and fdinfo of each process.
// On FreeBSD the host gives the locks. The other systems have no list of the
// locks, so lslocks says there that it is not supported.
package lslocks

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"strconv"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/smartcols"
	"github.com/xo/hail/applets/internal/ulopt"
	"github.com/xo/hail/internal/numeric"
	"github.com/xo/ox"
)

// Lslocks is the applet lslocks.
var Lslocks = &applet.Command{Name: "lslocks", Run: run}

// options holds the flags of lslocks.
type options struct {
	bytes, json, raw, noHeadings bool
	noTruncate, noInaccessible   bool
	outputAll, listColumns       bool
	output                       string
	hasOutput                    bool
	pid                          int
	filter                       *smartcols.Filter
}

// flags returns the flags of lslocks, which fill o.
func (o *options) flags(inv *applet.Invocation) *ox.FlagSet {
	stop := func(format string, args ...any) error {
		inv.Errorf(format, args...)
		return &applet.Stop{Status: 1}
	}
	form := func(b, other *bool, names string) func(*ox.Context) error {
		return func(*ox.Context) error {
			if *b = true; *other {
				return stop("options %s cannot be combined", names)
			}
			return nil
		}
	}
	return ox.Flags().
		Bool("bytes", "show the sizes in bytes", ox.Short("b"), ox.Bind(&o.bytes)).
		Hook("json", "write JSON", form(&o.json, &o.raw, "--raw and --json"), ox.Short("J")).
		Bool("noinaccessible", "leave out the locks whose file is not known", ox.Short("i"), ox.Bind(&o.noInaccessible)).
		Bool("noheadings", "write no line of headings", ox.Short("n"), ox.Bind(&o.noHeadings)).
		String("output", "show the columns in LIST", ox.Short("o"), ox.Spec("LIST"), ox.BindSet(&o.output, &o.hasOutput)).
		Bool("output-all", "show every column", ox.Bind(&o.outputAll)).
		Var("pid", "show only the locks of the process PID", ox.HookT, ox.Short("p"), ox.Spec("PID"), ox.Default(func(_ *ox.Context, s string) error {
			n, err := ulopt.Uint(s, 1<<31-1)
			if err == nil && n == 0 {
				err = syscall.ERANGE
			}
			switch {
			case errors.Is(err, syscall.ERANGE):
				return stop("invalid PID argument: '%s': %s", s, applet.ErrorText(err))
			case err != nil:
				return stop("invalid PID argument: '%s'", s)
			}
			o.pid = int(n)
			return nil
		})).
		Var("filter", "show only the lines for which EXPR is true", ox.HookT, ox.Short("Q"), ox.Spec("EXPR"), ox.Default(func(_ *ox.Context, s string) error {
			f, err := smartcols.ParseFilter(s, inv.LocaleUTF8(applet.LCCtype))
			if err != nil {
				return stop("%s", err)
			}
			o.filter = f
			return nil
		})).
		Hook("raw", "write raw lines", form(&o.raw, &o.json, "--json and --raw"), ox.Short("r")).
		Bool("notruncate", "do not cut the text in the columns", ox.Short("u"), ox.Bind(&o.noTruncate)).
		Bool("list-columns", "list the columns", ox.Short("H"), ox.Bind(&o.listColumns))
}

// run runs lslocks.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	var o options
	_, res, ok := inv.Parse(applet.Spec{
		Usage:        "list the locks on files of the system",
		HelpShort:    "h",
		VersionShort: "V",
		LongOptions: []string{
			"bytes", "json", "help", "output", "output-all", "notruncate", "version", "noheadings", "raw",
			"noinaccessible", "pid", "list-columns", "filter",
		},
		Flags: o.flags(inv),
	})
	if !ok {
		return res
	}
	w := bufio.NewWriter(inv.Stdout)
	err := o.write(ctx, inv, w)
	switch {
	case ctx.Err() != nil:
		return applet.Canceled(ctx)
	case err == errReported:
		return applet.Exit(1)
	case err != nil:
		inv.Errorf("%s", err)
		return applet.Exit(1)
	}
	if err := w.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(0)
}

// write writes what the flags ask for.
func (o *options) write(ctx context.Context, inv *applet.Invocation, w *bufio.Writer) error {
	if o.listColumns {
		o.writeColumns(inv, w)
		return nil
	}
	env, set := inv.Env.Lookup("LSLOCKS_COLUMNS")
	cols, err := o.columns(env, set)
	if err != nil {
		return err
	}
	if o.filter != nil && !o.filter.Bind(findColumn, inv.Errorf) {
		return errReported
	}
	locks, err := readLocks(ctx, inv)
	if err != nil {
		return err
	}
	if len(locks) == 0 {
		// The reference writes nothing then, not even JSON.
		return nil
	}
	t := &smartcols.Table{Name: "locks"}
	var numbers numeric.Locale
	if !o.bytes && !o.json {
		// JSON keeps the point (D132).
		numbers = inv.Numbers()
	}
	for _, id := range cols {
		c := columns[id].Column
		c.Cut = c.Cut && !o.noTruncate
		c.Split = c.Split && !o.raw && !o.json
		if id == colSize && o.bytes {
			c.Kind = smartcols.Number
		}
		t.Columns = append(t.Columns, c)
	}
	for _, l := range locks {
		if o.pid != 0 && l.PID != o.pid || o.noInaccessible && !l.found {
			continue
		}
		if o.filter != nil {
			ok, err := o.filter.Match(func(id int) string {
				if id == colPID && l.PID < 0 {
					// A filter sees no number for a lock without a process.
					return ""
				}
				return l.value(id, true, numbers)
			})
			if err != nil {
				return fmt.Errorf("failed to apply filter: %s", applet.ErrorText(err))
			}
			if !ok {
				continue
			}
		}
		cells := make([]string, len(cols))
		for i, id := range cols {
			cells[i] = l.value(id, o.bytes, numbers)
			if id == colDevice && !o.raw && !o.json {
				// The colons of the lines are below each other.
				cells[i] = fmt.Sprintf("%3d:%-3d", l.Major, l.Minor)
			}
		}
		t.Rows = append(t.Rows, &smartcols.Row{Cells: cells})
	}
	o.writeTable(inv, w, t)
	return nil
}

// value returns the value of the column id for the lock l. A size is a number
// of bytes when bytes is true, and has the decimal sign of numbers otherwise.
func (l *lock) value(id int, bytes bool, numbers numeric.Locale) string {
	switch id {
	case colCommand:
		return l.command
	case colPID:
		return strconv.Itoa(l.PID)
	case colType:
		return l.Type
	case colSize:
		switch {
		case l.size == 0:
			return ""
		case bytes:
			return strconv.FormatUint(l.size, 10)
		}
		return numbers.Swap(smartcols.Size(l.size))
	case colInode:
		return strconv.FormatUint(l.Inode, 10)
	case colDevice:
		return fmt.Sprintf("%d:%d", l.Major, l.Minor)
	case colMode:
		if l.blocked {
			return l.Mode + "*"
		}
		return l.Mode
	case colMandatory:
		if l.mandatory {
			return "1"
		}
		return "0"
	case colStart:
		return strconv.FormatInt(l.Start, 10)
	case colEnd:
		return strconv.FormatInt(l.End, 10)
	case colPath:
		return l.Path
	case colBlocker:
		if l.blocker != 0 {
			return strconv.Itoa(l.blocker)
		}
	case colHolders:
		return l.holders
	}
	return ""
}

// writeTable writes t in the form of the flags.
func (o *options) writeTable(inv *applet.Invocation, w *bufio.Writer, t *smartcols.Table) {
	t.NoHeadings = t.NoHeadings || o.noHeadings
	t.UTF8 = inv.LocaleUTF8(applet.LCCtype)
	if ws, err := inv.TerminalSize(1); err == nil {
		t.Width = int(ws.Cols)
	}
	switch {
	case o.json:
		t.WriteJSON(w, smartcols.FormOf(inv.Env.Get("LIBSMARTCOLS_JSON")))
	case o.raw:
		t.WriteRaw(w)
	default:
		t.WriteTable(w)
	}
}

// writeColumns writes the columns, their types and what they hold, for -H.
func (o *options) writeColumns(inv *applet.Invocation, w *bufio.Writer) {
	t := &smartcols.Table{
		Name: "lslocks-columns", NoHeadings: true,
		Columns: []smartcols.Column{{Name: "holder", Right: true}, {Name: "type"}, {Name: "description"}},
	}
	for i := range columns {
		c := &columns[i]
		typ := "<string>"
		switch {
		case i == colSize:
			typ = "<string|number>"
		case c.Kind == smartcols.Number:
			typ = "<integer>"
		case c.Kind == smartcols.Bool:
			typ = "<boolean>"
		}
		t.Rows = append(t.Rows, &smartcols.Row{Cells: []string{c.Name, typ, c.help}})
	}
	o.writeTable(inv, w, t)
}

// errNoList is the error of a system without a list of the locks.
var errNoList = errors.New("this system has no list of the locks that lslocks can read")
