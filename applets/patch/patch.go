// Package patch is the applet patch, which follows GNU patch 2.8.1 (D51,
// W106). It applies unified diffs, as diff -u and git diff write them, with
// the messages, the files and the statuses of GNU patch.
//
// The applet reads only unified diffs, as the patch of toybox and of
// BusyBox does. A context diff, a normal diff, an ed script or an extended
// header of git for a rename, a copy, a mode or a binary file ends the run
// with status 2. GNU patch asks its questions on the terminal. The applet
// asks none, and answers each question as GNU patch answers it without a
// terminal.
package patch

import (
	"bufio"
	"context"
	"errors"
	"io"
	"strconv"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/ox"
)

// Patch is the applet patch.
var Patch = &applet.Command{Name: "patch", Run: run}

// options holds what the flags of patch ask for.
type options struct {
	// strip is the number of -p, or -1 to keep only the base name.
	strip       int
	fuzz        int
	input       string
	dir         string
	reverse     bool
	forward     bool
	force       bool
	silent      bool
	dryRun      bool
	removeEmpty bool
	ignoreSpace bool
	// backup is true when a hunk that needs an offset or fuzz, or fails,
	// leaves a copy FILE.orig of the old file.
	backup bool
}

// longOptions holds the long flags of GNU patch, in the order of its table,
// for the message of an ambiguous abbreviation.
var longOptions = []string{
	"backup", "prefix", "suffix", "force", "batch", "reverse", "ignore-whitespace",
	"context", "debug", "directory", "ed", "remove-empty-files", "ifdef", "input",
	"normal", "forward", "output", "get", "strip", "reject-file", "silent", "quiet",
	"set-time", "unified", "version", "version-control", "basename-prefix",
	"set-utc", "fuzz", "help", "verbose", "dry-run", "posix", "binary",
	"backup-if-mismatch", "no-backup-if-mismatch", "quoting-style", "reject-format",
	"read-only", "follow-symlinks", "merge",
}

// tryWriter writes the line that points to --help as GNU patch writes it,
// after the name of the program.
type tryWriter struct {
	w      io.Writer
	prefix string
}

func (t *tryWriter) Write(p []byte) (int, error) {
	if strings.HasPrefix(string(p), "Try '") {
		if _, err := io.WriteString(t.w, t.prefix); err != nil {
			return 0, err
		}
	}
	return t.w.Write(p)
}

// fatalError is an error that GNU patch writes after "****".
type fatalError struct{ msg string }

func (e *fatalError) Error() string { return e.msg }

// run runs patch.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	o := &options{strip: -1, fuzz: 2, backup: true}
	sub := *inv
	sub.Stderr = &tryWriter{w: inv.Stderr, prefix: inv.ShortName() + ": "}
	var fatal string
	count := func(dst *int, what string) func(*ox.Context, string) error {
		return func(_ *ox.Context, s string) error {
			n, err := strconv.Atoi(s)
			switch {
			case err != nil && !isNumber(s):
				fatal = what + " " + s + " is not a number"
			case err != nil:
				n = int(^uint(0) >> 1)
			case n < 0:
				fatal = what + " " + s + " is negative"
			}
			if fatal != "" {
				return &applet.Stop{Status: 2}
			}
			*dst = n
			return nil
		}
	}
	set := func(dst *string) func(*ox.Context, string) error {
		return func(_ *ox.Context, s string) error {
			*dst = s
			return nil
		}
	}
	unsupported := func(name string) func(*ox.Context, string) error {
		return func(*ox.Context, string) error {
			fatal = name + " is not supported by this patch"
			return &applet.Stop{Status: 2}
		}
	}
	flags := ox.Flags().
		Var("strip", "remove NUM leading parts from each file name", ox.HookT, ox.Default(count(&o.strip, "strip count")), ox.Short("p"), ox.Spec("NUM")).
		Var("fuzz", "allow NUM (2) lines of context that do not match", ox.HookT, ox.Default(count(&o.fuzz, "fuzz factor")), ox.Short("F"), ox.Spec("NUM")).
		Bool("ignore-whitespace", "match the context with any amount of white space", ox.Short("l"), ox.Bind(&o.ignoreSpace)).
		Bool("unified", "read the patch as a unified diff, which it must be", ox.Short("u")).
		Bool("forward", "skip a patch that seems reversed or applied", ox.Short("N"), ox.Bind(&o.forward)).
		Bool("reverse", "apply the patch in reverse", ox.Short("R"), ox.Bind(&o.reverse)).
		Var("input", "read the patch from FILE, not from the standard input", ox.HookT, ox.Default(set(&o.input)), ox.Short("i"), ox.Spec("FILE")).
		Bool("remove-empty-files", "remove a file that the patch empties", ox.Short("E"), ox.Bind(&o.removeEmpty)).
		Bool("backup-if-mismatch", "keep FILE.orig when a hunk does not match exactly, the default", ox.Bind(&o.backup)).
		Hook("no-backup-if-mismatch", "keep no FILE.orig", func(*ox.Context) error {
			o.backup = false
			return nil
		}).
		Var("get", "take NUM, and do nothing with it", ox.HookT, ox.Default(func(*ox.Context, string) error { return nil }), ox.Short("g"), ox.Spec("NUM")).
		Bool("force", "ask nothing, and take each patch as not reversed", ox.Short("f"), ox.Bind(&o.force)).
		Bool("silent", "write only the errors", ox.Short("s"), ox.Bind(&o.silent)).
		Bool("quiet", "the same as --silent", ox.Bind(&o.silent)).
		Bool("dry-run", "write what happens, and change no file", ox.Bind(&o.dryRun)).
		Var("directory", "work in the directory DIR", ox.HookT, ox.Default(set(&o.dir)), ox.Short("d"), ox.Spec("DIR"))
	for _, f := range []struct{ long, short string }{
		{"output", "o"}, {"reject-file", "r"}, {"ifdef", "D"}, {"prefix", "B"},
		{"basename-prefix", "Y"}, {"suffix", "z"}, {"version-control", "V"},
		{"quoting-style", ""}, {"reject-format", ""}, {"read-only", ""}, {"debug", "x"},
	} {
		opts := []ox.Option{ox.Default(unsupported(name(f.long, f.short))), ox.Hidden(true)}
		if f.short != "" {
			opts = append(opts, ox.Short(f.short))
		}
		flags = flags.Var(f.long, "", append([]ox.Option{ox.HookT}, opts...)...)
	}
	for _, f := range []struct{ long, short string }{
		{"backup", "b"}, {"batch", "t"}, {"set-time", "T"}, {"set-utc", "Z"},
		{"ed", "e"}, {"normal", "n"}, {"context", "c"}, {"merge", ""}, {"posix", ""},
		{"verbose", ""}, {"binary", ""}, {"follow-symlinks", ""},
	} {
		u := unsupported(name(f.long, f.short))
		opts := []ox.Option{ox.Hidden(true)}
		if f.short != "" {
			opts = append(opts, ox.Short(f.short))
		}
		flags = flags.Hook(f.long, "", func(c *ox.Context) error { return u(c, "") }, opts...)
	}
	operands, res, ok := sub.Parse(applet.Spec{
		Usage:        "apply a unified diff to files",
		Operands:     "[ORIGFILE [PATCHFILE]]",
		Status:       2,
		LongOptions:  longOptions,
		VersionShort: "v",
		Flags:        flags,
	})
	if fatal != "" {
		return die(inv, fatal)
	}
	if !ok {
		return res
	}
	if len(operands) > 2 {
		inv.Errorf("%s: extra operand", operands[2])
		return sub.Usage(2, "")
	}
	p := &patcher{ctx: ctx, inv: inv, o: o, w: bufio.NewWriter(inv.Stdout), backedUp: map[string]bool{}, rejected: map[string]bool{}}
	defer p.w.Flush()
	if o.dir != "" {
		fi, err := inv.Stat(o.dir)
		if err == nil && !fi.IsDir() {
			err = syscall.ENOTDIR
		}
		if err != nil {
			return p.die("Can't change to directory " + inv.QuoteFile(o.dir) + " : " + errText(err))
		}
		d := *inv
		d.Dir = inv.Abs(o.dir)
		p.inv = &d
	}
	if len(operands) > 0 {
		p.orig = operands[0]
	}
	if len(operands) > 1 {
		o.input = operands[1]
	}
	data, err := p.readPatch()
	if err != nil {
		var fe *fatalError
		if errors.As(err, &fe) {
			return p.die(fe.msg)
		}
		return p.die(err.Error())
	}
	return p.run(data)
}

// name returns the name of a flag in a message: the short form when it has
// one, else the long one.
func name(long, short string) string {
	if short != "" {
		return "-" + short
	}
	return "--" + long
}

// isNumber reports whether s is a number in decimal, such as one too large
// for an int.
func isNumber(s string) bool {
	s = strings.TrimPrefix(strings.TrimPrefix(s, "+"), "-")
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// die writes the fatal error msg as GNU patch writes it, and returns the
// status 2.
func die(inv *applet.Invocation, msg string) applet.Result {
	_, _ = io.WriteString(inv.Stderr, inv.ShortName()+": **** "+msg+"\n")
	return applet.Exit(2)
}

// errText returns the text of the error err, as strerror gives it.
func errText(err error) string {
	return applet.ErrorText(err)
}
