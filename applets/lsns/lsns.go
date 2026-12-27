// Package lsns is the applet lsns, which follows lsns of util-linux 2.42.4
// (D51). It reads the processes and their namespaces from /proc, and the
// namespaces that a mount keeps from /proc/self/mountinfo. The part Namespaces
// of the host gives the owner and the parent of a namespace, and the
// namespaces of the network that only a socket keeps.
//
// Only Linux has these namespaces, so lsns says on the other systems that it
// is not supported.
package lsns

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"runtime"
	"strconv"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/smartcols"
	"github.com/xo/ox"
)

// Lsns is the applet lsns.
var Lsns = &applet.Command{Name: "lsns", Run: run}

// The exit statuses of lsns: an error, and a kernel that lacks a call.
const (
	exitFailure = 1
	exitNoIoctl = 2
)

// tree is a kind of tree.
type tree int

// The kinds of trees. The processes make a tree only below a namespace.
const (
	noTree tree = iota
	processTree
	parentTree
	ownerTree
)

// trees gives the kinds of trees by the values of --tree.
var trees = map[string]tree{"owner": ownerTree, "parent": parentTree, "process": processTree}

// options holds the flags of lsns.
type options struct {
	json, raw, noHeadings   bool
	persistent, listColumns bool
	noTruncate, noWrap      bool
	outputAll, list         bool
	output                  string
	hasOutput               bool
	tree                    tree
	pid                     int
	filter                  *smartcols.Filter
	// kinds holds the kinds of -t, or every kind.
	kinds    [len(kinds)]bool
	hasKinds bool
	// id is the namespace of the operand, when hasID is true.
	id    uint64
	hasID bool
	// first holds the first flag of each group of excl.
	first [len(excl)]string
	// filterErr is the first error of the filter.
	filterErr error
}

// excl holds the groups of flags that cannot be combined.
var excl = [...][]string{{"json", "raw"}, {"persistent", "task"}}

// check stops the parse with a message when the flag name cannot be combined
// with one before it.
func (o *options) check(inv *applet.Invocation, name string) error {
	for i, g := range excl {
		for _, other := range g {
			switch {
			case other != name:
			case o.first[i] == "":
				o.first[i] = name
			case o.first[i] != name:
				inv.Errorf("options --%s and --%s cannot be combined", o.first[i], name)
				return &applet.Stop{Status: exitFailure}
			}
		}
	}
	return nil
}

// flags returns the flags of lsns, which fill o.
func (o *options) flags(inv *applet.Invocation) *ox.FlagSet {
	flag := func(name string, b *bool) func(*ox.Context) error {
		return func(*ox.Context) error {
			*b = true
			return o.check(inv, name)
		}
	}
	stop := func(format string, args ...any) error {
		inv.Errorf(format, args...)
		return &applet.Stop{Status: exitFailure}
	}
	return ox.Flags().
		Hook("json", "write JSON", flag("json", &o.json), ox.Short("J")).
		Bool("list", "write a list where a flag does not ask for a tree", ox.Short("l"), ox.Bind(&o.list)).
		Bool("notruncate", "do not cut the text in the columns", ox.Short("u"), ox.Bind(&o.noTruncate)).
		Bool("noheadings", "write no line of headings", ox.Short("n"), ox.Bind(&o.noHeadings)).
		String("output", "show the columns in LIST", ox.Short("o"), ox.Spec("LIST"), ox.BindSet(&o.output, &o.hasOutput)).
		Bool("output-all", "show every column", ox.Bind(&o.outputAll)).
		Hook("persistent", "show only the namespaces without a process", flag("persistent", &o.persistent), ox.Short("P")).
		Var("task", "show only the namespaces of the process PID", ox.HookT, ox.Short("p"), ox.Spec("PID"), ox.Default(func(_ *ox.Context, s string) error {
			n, ok := number(s)
			switch {
			case !ok:
				return stop("invalid PID argument: '%s'", s)
			case n < 1 || n > 1<<31-1:
				return stop("invalid PID argument: '%s': %s", s, applet.ErrorText(syscall.ERANGE))
			}
			o.pid = int(n)
			return o.check(inv, "task")
		})).
		Var("filter", "show only the lines for which EXPR is true", ox.HookT, ox.Short("Q"), ox.Spec("EXPR"), ox.Default(func(_ *ox.Context, s string) error {
			f, err := smartcols.ParseFilter(s, inv.LocaleUTF8(applet.LCCtype))
			if err != nil {
				return stop("%s", err)
			}
			o.filter = f
			return nil
		})).
		Hook("raw", "write raw lines", flag("raw", &o.raw), ox.Short("r")).
		Bool("nowrap", "write each namespace on one line", ox.Short("W"), ox.Bind(&o.noWrap)).
		Var("type", "show the namespaces of the kind NAME: "+strings.Join(kinds[:], ", "), ox.HookT, ox.Short("t"), ox.Spec("NAME"), ox.Default(func(_ *ox.Context, s string) error {
			for k, name := range kinds {
				if name == s {
					o.kinds[k], o.hasKinds = true, true
					return nil
				}
			}
			return stop("unknown namespace type: %s", s)
		})).
		Var("tree", "write a tree by owner, by parent or by process", ox.HookT, ox.Short("T"), ox.NoArg(true, "owner"), ox.OptionalValue("KIND"), ox.Default(func(_ *ox.Context, s string) error {
			s = strings.TrimPrefix(s, "=")
			if o.tree = trees[s]; o.tree == noTree {
				return stop("unknown tree type: %s", s)
			}
			return nil
		})).
		Bool("list-columns", "list the columns", ox.Short("H"), ox.Bind(&o.listColumns))
}

// number reads s as strtoimax does, with nothing after the number. A number
// past the range is the one at its end.
func number(s string) (int64, bool) {
	s = strings.TrimLeft(s, " \t\n\v\f\r")
	n, err := strconv.ParseInt(s, 10, 64)
	return n, err == nil || errors.Is(err, strconv.ErrRange)
}

// parseID reads the operand s.
func (o *options) parseID(s string) error {
	t := strings.TrimPrefix(strings.TrimLeft(s, " \t\n\v\f\r"), "+")
	n, err := strconv.ParseUint(t, 10, 64)
	switch {
	case errors.Is(err, strconv.ErrRange):
		return fmt.Errorf("invalid namespace argument: '%s': %s", s, applet.ErrorText(syscall.ERANGE))
	case err != nil:
		return fmt.Errorf("invalid namespace argument: '%s'", s)
	}
	o.id, o.hasID = n, true
	return nil
}

// run runs lsns.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	var o options
	operands, res, ok := inv.Parse(applet.Spec{
		Usage:        "list the namespaces of the system",
		Operands:     "[NAMESPACE]",
		HelpShort:    "h",
		VersionShort: "V",
		Flags:        o.flags(inv),
	})
	if !ok {
		return res
	}
	w := bufio.NewWriter(inv.Stdout)
	err := o.write(ctx, inv, w, operands)
	var call *applet.NamespaceCallError
	switch {
	case ctx.Err() != nil:
		return applet.Canceled(ctx)
	case err == errReported:
		return applet.Exit(exitFailure)
	case errors.As(err, &call):
		inv.Errorf("Unsupported ioctl %s", call.Name)
		return applet.Exit(exitNoIoctl)
	case err != nil:
		inv.Errorf("%s", err)
		return applet.Exit(exitFailure)
	}
	if err := w.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(0)
}

// write writes what the flags and the operands ask for.
func (o *options) write(ctx context.Context, inv *applet.Invocation, w *bufio.Writer, operands []string) error {
	if o.listColumns {
		o.writeColumns(inv, w)
		return nil
	}
	if len(operands) > 0 {
		if o.pid != 0 {
			return errors.New("--task is mutually exclusive with <namespace>")
		}
		if err := o.parseID(operands[0]); err != nil {
			return err
		}
	}
	if o.tree == noTree && !o.list && (o.hasID || !o.outputAll) {
		o.tree = processTree
	}
	cols, err := o.columns()
	if err != nil {
		return err
	}
	if inv.Host.Namespaces == nil || inv.Host.Procs == nil {
		return fmt.Errorf("cannot list the namespaces: %w on %s", errors.ErrUnsupported, runtime.GOOS)
	}
	s, err := readSystem(ctx, inv, o)
	if err != nil {
		return err
	}
	var n *namespace
	if o.hasID {
		if n = s.byID[o.id]; n == nil || !o.chosen(n.kind) {
			return fmt.Errorf("not found namespace: %d", o.id)
		}
	}
	if o.filter != nil && !o.filter.Bind(findColumn, inv.Errorf) {
		return errReported
	}
	t := &smartcols.Table{Name: "namespaces"}
	for _, id := range cols {
		c := columns[id].Column
		c.Cut = c.Cut && !o.noTruncate
		c.Split = c.Split && !o.oneLine()
		t.Columns = append(t.Columns, c)
	}
	if n != nil {
		t.Rows = o.processRows(s, n, t.Columns, cols)
	} else {
		t.Rows = o.namespaceRows(s, t.Columns, cols)
	}
	if o.filterErr != nil {
		return fmt.Errorf("failed to apply filter: %s", applet.ErrorText(o.filterErr))
	}
	o.writeTable(inv, w, t)
	return nil
}

// oneLine reports whether the mounts of a namespace are on one line. The
// reference loses all but the first of them in JSON.
func (o *options) oneLine() bool {
	return o.noWrap || o.raw || o.json
}

// writeTable writes t in the form of the flags.
func (o *options) writeTable(inv *applet.Invocation, w *bufio.Writer, t *smartcols.Table) {
	t.NoHeadings = t.NoHeadings || o.noHeadings
	t.UTF8 = inv.LocaleUTF8(applet.LCCtype)
	t.Tree = smartcols.ASCIITree
	if t.UTF8 {
		t.Tree = smartcols.UTF8Tree
	}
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
		Name: "lsns-columns", NoHeadings: true,
		Columns: []smartcols.Column{{Name: "holder", Right: true}, {Name: "type"}, {Name: "description"}},
	}
	for i := range columns {
		c := &columns[i]
		typ := "<string>"
		if c.Kind == smartcols.Number {
			typ = "<integer>"
		}
		t.Rows = append(t.Rows, &smartcols.Row{Cells: []string{c.Name, typ, c.help}})
	}
	o.writeTable(inv, w, t)
}
