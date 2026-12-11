// Package sdiff is the applet sdiff, which follows sdiff of GNU diffutils
// 3.12 (D47, D51, W132). It shows two files side by side. With -o it
// merges them into a file, and asks the user what to keep at each change.
//
// GNU sdiff starts diff as a child: diff -y without -o, and diff
// --sdiff-merge-assist with -o, which it then reads. The applet runs the
// applet diff in the same way, in its own process, so that both share one
// engine. --diff-program names another program, which the applet starts
// through inv.Runner.
//
// GNU sdiff ignores SIGINT while the editor of the command e runs. An
// applet cannot change how its process takes a signal (D49), so the end of
// the context ends the merge there too. The applet also runs diff to its
// end before the first question, where GNU sdiff reads diff while it runs.
package sdiff

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/diff"
	"github.com/xo/ox"
)

// Sdiff is the applet sdiff.
var Sdiff = &applet.Command{Name: "sdiff", Run: run}

// diffName is the name of the program that compares the files, when
// --diff-program does not name another.
const diffName = "diff"

// editorName is the editor of the commands e, eb, ed, el and er when
// EDITOR is not set.
const editorName = "ed"

// longOptions is the table of long options of GNU sdiff, in its order,
// for the list of an ambiguous abbreviation.
var longOptions = []string{
	"diff-program", "expand-tabs", "help", "ignore-all-space", "ignore-blank-lines",
	"ignore-case", "ignore-matching-lines", "ignore-space-change", "ignore-tab-expansion",
	"ignore-trailing-space", "left-column", "minimal", "output", "speed-large-files",
	"strip-trailing-cr", "suppress-common-lines", "tabsize", "text", "version", "width",
}

// options holds what the flags of sdiff ask for.
type options struct {
	// diffArgs holds the flags for diff, in the order of the command line.
	diffArgs []string
	// program is the program of --diff-program, and programSet is true
	// when that flag is given. Without it, the applet diff compares the
	// files.
	program    string
	programSet bool
	// output is the file of -o, and merge is true with -o.
	output string
	merge  bool
	// suppress is true with -s.
	suppress bool
}

// tryWriter writes the line that points to --help as diffutils writes it,
// after the name of the program.
type tryWriter struct {
	w      io.Writer
	prefix string
}

func (t *tryWriter) Write(p []byte) (int, error) {
	if bytes.HasPrefix(p, []byte("Try '")) {
		if _, err := io.WriteString(t.w, t.prefix); err != nil {
			return 0, err
		}
	}
	return t.w.Write(p)
}

// run runs sdiff.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	o := &options{program: diffName}
	sub := *inv
	sub.Stderr = &tryWriter{w: inv.Stderr, prefix: inv.ShortName() + ": "}
	pass := func(flag string) func(*ox.Context) {
		return func(*ox.Context) { o.diffArgs = append(o.diffArgs, flag) }
	}
	passValue := func(flag string) func(*ox.Context, string) {
		return func(_ *ox.Context, s string) { o.diffArgs = append(o.diffArgs, flag, s) }
	}
	ops, res, ok := sub.Parse(applet.Spec{
		Usage:        "show two files side by side, or merge them with -o",
		Operands:     "FILE1 FILE2",
		Status:       2,
		LongOptions:  longOptions,
		VersionShort: "v",
		Flags: ox.Flags().
			Var("output", "merge the files into FILE, and ask at each change which lines to keep", ox.HookT,
				ox.Default(func(_ *ox.Context, s string) { o.output, o.merge = s, true }), ox.Short("o"), ox.Spec("FILE")).
			Hook("ignore-case", "ignore the case of letters", pass("-i"), ox.Short("i")).
			Hook("ignore-tab-expansion", "ignore changes of tabs into spaces", pass("-E"), ox.Short("E")).
			Hook("ignore-trailing-space", "ignore white space at the end of a line", pass("-Z"), ox.Short("Z")).
			Hook("ignore-space-change", "ignore changes in the amount of white space", pass("-b"), ox.Short("b")).
			Hook("ignore-all-space", "ignore all white space", pass("-w"), ox.Short("W")).
			Hook("ignore-blank-lines", "ignore changes of lines that are all blank", pass("-B"), ox.Short("B")).
			Var("ignore-matching-lines", "ignore changes of lines that all match RE", ox.HookT,
				ox.Default(passValue("-I")), ox.Short("I"), ox.Spec("RE")).
			Hook("strip-trailing-cr", "remove a carriage return at the end of each line", pass("--strip-trailing-cr")).
			Hook("text", "take every file as text", pass("-a"), ox.Short("a")).
			Var("width", "write at most NUM (130) columns", ox.HookT, ox.Default(passValue("-W")), ox.Short("w"), ox.Spec("NUM")).
			Hook("left-column", "write only the left column of the lines that are the same", pass("--left-column"), ox.Short("l")).
			Bool("suppress-common-lines", "leave out the lines that are the same", ox.Short("s"), ox.Bind(&o.suppress)).
			Hook("expand-tabs", "turn tabs into spaces in the output", pass("-t"), ox.Short("t")).
			Var("tabsize", "put tab stops every NUM (8) columns", ox.HookT, ox.Default(passValue("--tabsize")), ox.Spec("NUM")).
			Hook("minimal", "try hard to find the smallest set of changes", pass("-d"), ox.Short("d")).
			Hook("speed-large-files", "assume large files with many small changes", pass("-H"), ox.Short("H")).
			Var("diff-program", "compare the files with PROGRAM", ox.HookT, ox.Default(func(_ *ox.Context, s string) {
				o.program, o.programSet = s, true
			}), ox.Spec("PROGRAM")),
	})
	if !ok {
		return res
	}
	switch {
	case len(ops) < 2:
		usage(&sub, "missing operand after "+inv.Quote(inv.Args[len(inv.Args)-1]))
		return applet.Exit(2)
	case len(ops) > 2:
		usage(&sub, "extra operand "+inv.Quote(ops[2]))
		return applet.Exit(2)
	}
	if !o.merge {
		args := o.diffArgs
		if o.suppress {
			args = append(args, "--suppress-common-lines")
		}
		args = append(args, "-y", "--", ops[0], ops[1])
		return o.side(ctx, inv, args)
	}
	return merge(ctx, inv, o, ops[0], ops[1])
}

// usage writes a usage error of sdiff.
func usage(inv *applet.Invocation, msg string) {
	inv.Errorf("%s", msg)
	_, _ = fmt.Fprintf(inv.Stderr, "Try '%s --help' for more information.\n", inv.Name())
}

// side writes the two files side by side, as diff -y does with the flags
// args. GNU sdiff runs diff in its place, so the status and the messages
// are those of diff.
func (o *options) side(ctx context.Context, inv *applet.Invocation, args []string) applet.Result {
	if !o.programSet {
		sub := *inv
		sub.Args = append([]string{diffName}, args...)
		sub.Applet = diffName
		sub.Direct = true
		return diff.Diff.Run(ctx, &sub)
	}
	res, err := runProgram(ctx, inv, append([]string{o.program}, args...))
	if err != nil {
		inv.Errorf("%s: %s", inv.QuoteFile(o.program), applet.ErrorText(err))
		return applet.Exit(2)
	}
	return res
}

// errNoRunner says that the build cannot start a program, as in a
// browser.
var errNoRunner = errors.New("this build cannot run a program")

// runProgram runs the program argv[0] with the files, the directory and
// the environment of inv.
func runProgram(ctx context.Context, inv *applet.Invocation, argv []string) (applet.Result, error) {
	if inv.Runner == nil {
		return applet.Result{}, errNoRunner
	}
	return inv.Runner.Run(ctx, inv, argv)
}

// childStatus returns the status of a program that sdiff ran, as GNU sdiff
// takes it from the status of its child. A program that is not found
// gives 127, and one that cannot start gives 126. A program that a signal
// ended gives -1.
func childStatus(res applet.Result, err error) int {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return 127
	case err != nil:
		return 126
	case res.Signal != 0:
		return -1
	}
	return res.Status
}

// childFailed writes the message of GNU sdiff for a program name that ended
// with the status status, which is above the largest status that is
// right.
func childFailed(inv *applet.Invocation, name string, status int) {
	q := inv.Quote(name)
	switch status {
	case 126:
		inv.Errorf("subsidiary program %s could not be invoked", q)
	case 127:
		inv.Errorf("subsidiary program %s not found", q)
	case -1:
		inv.Errorf("subsidiary program %s failed", q)
	default:
		inv.Errorf("subsidiary program %s failed (exit status %d)", q, status)
	}
}
