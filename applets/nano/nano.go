// Package nano is hail nano, the applet nano: a small full-screen editor
// with the keys and the layout of GNU nano (D58, W129). It is a simple
// editor, and not a full replacement of GNU nano. It holds no code and no text of GNU nano. It has no reference
// program: docs/EDITOR.md is its specification, and its tests check it.
//
// It opens one file, or an empty buffer, and saves it in place: it opens
// the file without truncating it, writes, truncates to the new length,
// syncs and closes. When the terminal hangs up, or a signal ends it, with
// changes that are not saved, it writes them to NAME.save next to the
// file, and never over a file that exists. It never runs a program (D56):
// it has no ^T, no spell check and no linter.
//
// It reads no nanorc file. It takes its options from the section nano of
// config.yaml of hail, when that file is there, and then from the command
// line. It finds config.yaml as the shell finds it, from the environment
// of the invocation. That file and NAME.save are the only files that it
// opens without a name from the user (D58). In the process of the shell,
// it refuses a file larger than 128 MB.
package nano

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/ox"
)

// Nano is the applet nano.
var Nano = &applet.Command{Name: "nano", Run: run}

// The limits of the editor in the process of the shell (D58): the most
// bytes of text, and the most bytes that the undo keeps.
const (
	shellLimit  = 128 << 20
	shellBudget = 32 << 20
)

// options holds the options of one run.
type options struct {
	// tab is the width of a tab, and tabSpaces types spaces in place of
	// a tab.
	tab       int
	tabSpaces bool
	// finalNL adds a newline to the end of a file that has none, when the
	// editor saves it. noNL is -L, which is the default.
	finalNL, noNL bool
	// noHelp hides the two lines of help keys, and constShow shows the
	// position of the cursor at all times.
	noHelp, constShow bool
	// view opens the file to read only, and restricted is the
	// restricted mode.
	view, restricted bool

	// file is the file to edit, or "" for an empty buffer.
	file string
	// line and col are the place of +LINE,COLUMN, from 1, or 0 when they
	// are not given. A negative number counts from the end.
	line, col int

	// limit is the most bytes of text, and budget the most bytes that
	// the undo keeps, or 0 for no limit.
	limit, budget int
}

// run runs nano.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	o, res, ok := parseAll(inv)
	if !ok {
		return res
	}
	if !inv.Whole {
		o.limit, o.budget = shellLimit, shellBudget
	}
	return edit(ctx, inv, o)
}

// parseAll reads the options of nano: the section nano of config.yaml,
// and then the command line of inv. ok is false when nano must end at once
// with res.
func parseAll(inv *applet.Invocation) (o *options, res applet.Result, ok bool) {
	o, res, ok = parseArgs(inv, nil)
	if !ok || o.restricted {
		// The restricted mode reads no file but the one that the user
		// names. The command line comes first, so that it can turn that
		// mode on, and so that --help and --version read no file.
		return o, res, ok
	}
	if pre := configArgs(inv); len(pre) > 0 {
		return parseArgs(inv, pre)
	}
	return o, res, true
}

// parseArgs reads the command line of inv, after the flags pre of
// config.yaml. ok is false when nano must end at once with res.
func parseArgs(inv *applet.Invocation, pre []string) (o *options, res applet.Result, ok bool) {
	if len(pre) > 0 && len(inv.Args) > 0 {
		args := inv.Args
		inv.Args = append(append([]string{args[0]}, pre...), args[1:]...)
		defer func() { inv.Args = args }()
	}
	o = &options{}
	var tab string
	operands, res, ok := inv.Parse(applet.Spec{
		Usage:        "edit a text file, with the keys of GNU nano",
		Operands:     "[+LINE[,COLUMN]] [FILE]",
		HelpShort:    "h",
		VersionShort: "V",
		Flags: ox.Flags().
			String("tabsize", "show a tab at a width of NUMBER columns", ox.Short("T"), ox.Spec("NUMBER"), ox.Bind(&tab)).
			Bool("tabstospaces", "type spaces in place of a tab", ox.Short("E"), ox.Bind(&o.tabSpaces)).
			Bool("finalnewline", "add a newline to the end of a file that has none, when saving it", ox.Bind(&o.finalNL)).
			Bool("nonewlines", "keep a file without a newline at its end, which is the default", ox.Short("L"), ox.Bind(&o.noNL)).
			Bool("nohelp", "hide the two lines of help keys", ox.Short("x"), ox.Bind(&o.noHelp)).
			Bool("constantshow", "show the position of the cursor at all times", ox.Short("c"), ox.Bind(&o.constShow)).
			Bool("view", "open the file to read only", ox.Short("v"), ox.Bind(&o.view)).
			Bool("restricted", "read and write only the file on the command line", ox.Short("R"), ox.Bind(&o.restricted)),
	})
	if !ok {
		return nil, res, false
	}
	o.tab = 8
	if tab != "" {
		n, err := strconv.Atoi(tab)
		if err != nil || n < 1 || n > 256 {
			inv.Errorf("requested tab size %q is invalid", tab)
			return nil, applet.Exit(1), false
		}
		o.tab = n
	}
	if o.noNL {
		o.finalNL = false
	}
	for _, arg := range operands {
		if pos, isPos := strings.CutPrefix(arg, "+"); isPos && o.file == "" {
			line, col, err := parsePlace(pos)
			if err != nil {
				inv.Errorf("invalid line or column number: %q", arg)
				return nil, applet.Exit(1), false
			}
			o.line, o.col = line, col
			continue
		}
		switch {
		case o.file != "":
			inv.Errorf("hail nano edits one file at a time")
			return nil, applet.Exit(1), false
		case arg == "-":
			inv.Errorf("hail nano does not read the standard input")
			return nil, applet.Exit(1), false
		case arg == "":
			inv.Errorf("an empty file name is not valid")
			return nil, applet.Exit(1), false
		}
		o.file = arg
	}
	return o, applet.Result{}, true
}

// errPlace is the error of a line or a column that is not a number.
var errPlace = errors.New("invalid line or column number")

// parsePlace reads LINE,COLUMN, LINE or ,COLUMN. A part that is empty is
// 0. A number can be negative, to count from the end.
func parsePlace(s string) (line, col int, err error) {
	ls, cs, _ := strings.Cut(strings.TrimSpace(s), ",")
	if ls == "" && cs == "" && s != "" {
		return 0, 0, errPlace
	}
	num := func(p string) (int, error) {
		p = strings.TrimSpace(p)
		if p == "" {
			return 0, nil
		}
		n, err := strconv.Atoi(p)
		if err != nil || n > 1<<30 || n < -(1<<30) {
			return 0, errPlace
		}
		return n, nil
	}
	if line, err = num(ls); err != nil {
		return 0, 0, err
	}
	if col, err = num(cs); err != nil {
		return 0, 0, err
	}
	return line, col, nil
}

// edit runs the editor with the options o.
func edit(ctx context.Context, inv *applet.Invocation, o *options) applet.Result {
	e := &editor{ctx: ctx, inv: inv, o: o, mark: -1, saved: 0}
	if err := e.load(); err != nil {
		inv.Errorf("%s", err)
		return applet.Exit(1)
	}
	if err := e.open(); err != nil {
		inv.Errorf("%s", err)
		return applet.Exit(1)
	}
	defer e.close()
	e.loop()
	return e.finish()
}

// sizeText returns the size n in bytes as a person reads it, such as
// "128 MB".
func sizeText(n int) string {
	switch {
	case n >= 1<<20 && n%(1<<20) == 0:
		return fmt.Sprintf("%d MB", n>>20)
	case n >= 1<<10 && n%(1<<10) == 0:
		return fmt.Sprintf("%d KB", n>>10)
	}
	return fmt.Sprintf("%d bytes", n)
}
