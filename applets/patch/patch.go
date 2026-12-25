// Package patch is the applet patch, which follows GNU patch 2.8.1 (D51,
// W106). It applies unified diffs, context diffs and normal diffs, with the
// messages, the files and the statuses of GNU patch.
//
// The applet never runs an ed script, because ed can run any command. An ed
// script, or an extended header of git for a rename, a copy, a mode or a
// binary file, ends the run with status 2. GNU patch asks its questions on
// the terminal. The applet asks none, and answers each question as GNU patch
// answers it without a terminal.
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
	"github.com/xo/hail/applets/internal/backup"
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
	// format is the format that -c, -n or -u asks for, or anyFormat.
	format format

	// backup is true under -b, which keeps a backup of each file.
	// backupMismatch is true when a hunk that needs an offset or fuzz, or
	// fails, also leaves a backup.
	backup, backupMismatch bool
	// control is the method of -V. prefix, basePrefix and suffix are the
	// values of -B, -Y and -z, or "".
	control                    backup.Mode
	prefix, basePrefix, suffix string

	// output is the value of -o and reject the value of -r, when
	// outputSet and rejectSet are true.
	output, reject       string
	outputSet, rejectSet bool
	// rejectFormat is the format of --reject-format, or anyFormat for the
	// format of the patch.
	rejectFormat format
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
	o := &options{strip: -1, fuzz: 2, backupMismatch: true, control: backup.Existing}
	sub := *inv
	sub.Stderr = &tryWriter{w: inv.Stderr, prefix: inv.ShortName() + ": "}
	var fatal string
	count := func(dst *int, what string) func(*ox.Context, string) error {
		return func(_ *ox.Context, s string) error {
			n, err := strconv.Atoi(s)
			switch {
			case err != nil && !isNumber(s):
				fatal = what + " " + inv.QuoteFile(s) + " is not a number"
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
	// text sets dst to a value that must not be empty.
	text := func(dst *string, what string) func(*ox.Context, string) error {
		return func(_ *ox.Context, s string) error {
			if s == "" {
				fatal = what + " is empty"
				return &applet.Stop{Status: 2}
			}
			*dst = s
			return nil
		}
	}
	given := func(dst *string, isSet *bool) func(*ox.Context, string) error {
		return func(_ *ox.Context, s string) error {
			*dst, *isSet = s, true
			return nil
		}
	}
	read := func(f format) func(*ox.Context) error {
		return func(*ox.Context) error {
			o.format = f
			return nil
		}
	}
	controlled := false
	var badControl *backup.Error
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
		Hook("unified", "read the patch as a unified diff", read(unified), ox.Short("u")).
		Hook("context", "read the patch as a context diff", read(contextual), ox.Short("c")).
		Hook("normal", "read the patch as a normal diff", read(normal), ox.Short("n")).
		Bool("forward", "skip a patch that seems reversed or applied", ox.Short("N"), ox.Bind(&o.forward)).
		Bool("reverse", "apply the patch in reverse", ox.Short("R"), ox.Bind(&o.reverse)).
		Var("input", "read the patch from FILE, not from the standard input", ox.HookT, ox.Default(set(&o.input)), ox.Short("i"), ox.Spec("FILE")).
		Bool("remove-empty-files", "remove a file that the patch empties", ox.Short("E"), ox.Bind(&o.removeEmpty)).
		Var("output", "write the result to FILE, and change no other file", ox.HookT, ox.Default(given(&o.output, &o.outputSet)), ox.Short("o"), ox.Spec("FILE")).
		Var("reject-file", "write the hunks that fail to FILE, or to no file for -", ox.HookT, ox.Default(given(&o.reject, &o.rejectSet)), ox.Short("r"), ox.Spec("FILE")).
		Var("reject-format", "write the hunks that fail as FORMAT, which is context or unified", ox.HookT, ox.Default(func(_ *ox.Context, s string) error {
			switch s {
			case "context":
				o.rejectFormat = contextual
			case "unified":
				o.rejectFormat = unified
			default:
				return &applet.Stop{Status: 2, Usage: true}
			}
			return nil
		}), ox.Spec("FORMAT")).
		Bool("backup", "keep a backup of each file that changes", ox.Short("b"), ox.Bind(&o.backup)).
		Bool("backup-if-mismatch", "keep a backup when a hunk does not match exactly, the default", ox.Bind(&o.backupMismatch)).
		Hook("no-backup-if-mismatch", "keep a backup only with -b", func(*ox.Context) error {
			o.backupMismatch = false
			return nil
		}).
		Var("version-control", "name the backups by METHOD: simple, numbered or existing", ox.HookT, ox.Default(func(_ *ox.Context, s string) error {
			controlled = true
			if o.control, badControl = backup.Control(s, "--version-control or -V option"); badControl != nil {
				return &applet.Stop{Status: 2}
			}
			return nil
		}), ox.Short("V"), ox.Spec("METHOD")).
		Var("prefix", "put PREFIX before the name of a backup", ox.HookT, ox.Default(text(&o.prefix, "backup prefix")), ox.Short("B"), ox.Spec("PREFIX")).
		Var("basename-prefix", "put PREFIX before the last part of the name of a backup", ox.HookT, ox.Default(text(&o.basePrefix, "backup basename prefix")), ox.Short("Y"), ox.Spec("PREFIX")).
		Var("suffix", "put SUFFIX after the name of a backup", ox.HookT, ox.Default(text(&o.suffix, "backup suffix")), ox.Short("z"), ox.Spec("SUFFIX")).
		Var("get", "take NUM, and do nothing with it", ox.HookT, ox.Default(func(*ox.Context, string) error { return nil }), ox.Short("g"), ox.Spec("NUM")).
		Bool("force", "ask nothing, and take each patch as not reversed", ox.Short("f"), ox.Bind(&o.force)).
		Bool("silent", "write only the errors", ox.Short("s"), ox.Bind(&o.silent)).
		Bool("quiet", "the same as --silent", ox.Bind(&o.silent)).
		Bool("dry-run", "write what happens, and change no file", ox.Bind(&o.dryRun)).
		Var("directory", "work in the directory DIR", ox.HookT, ox.Default(set(&o.dir)), ox.Short("d"), ox.Spec("DIR"))
	for _, f := range []struct{ long, short string }{
		{"ifdef", "D"}, {"quoting-style", ""}, {"read-only", ""},
	} {
		opts := []ox.Option{ox.Default(unsupported(name(f.long, f.short))), ox.Hidden(true)}
		if f.short != "" {
			opts = append(opts, ox.Short(f.short))
		}
		flags = flags.Var(f.long, "", append([]ox.Option{ox.HookT}, opts...)...)
	}
	for _, f := range []struct{ long, short string }{
		{"batch", "t"}, {"set-time", "T"}, {"set-utc", "Z"},
		{"ed", "e"}, {"merge", ""}, {"posix", ""},
		{"verbose", ""}, {"binary", ""}, {"follow-symlinks", ""},
	} {
		u := unsupported(name(f.long, f.short))
		opts := []ox.Option{ox.Hidden(true)}
		if f.short != "" {
			opts = append(opts, ox.Short(f.short))
		}
		flags = flags.Hook(f.long, "", func(c *ox.Context) error { return u(c, "") }, opts...)
	}
	flags = flags.Var("debug", "", ox.HookT, ox.Default(func(_ *ox.Context, s string) error {
		// GNU patch prints more messages. The applet has none to print.
		if !isNumber(s) {
			fatal = "debugging option " + inv.QuoteFile(s) + " is not a number"
			return &applet.Stop{Status: 2}
		}
		return nil
	}), ox.Short("x"), ox.Hidden(true))
	operands, res, ok := sub.Parse(applet.Spec{
		Usage:        "apply a diff to files",
		Operands:     "[ORIGFILE [PATCHFILE]]",
		Status:       2,
		LongOptions:  longOptions,
		VersionShort: "v",
		Flags:        flags,
	})
	if fatal != "" {
		return die(inv, fatal)
	}
	if ok && !controlled {
		for _, name := range []string{"PATCH_VERSION_CONTROL", "VERSION_CONTROL"} {
			if s, set := inv.Env.Lookup(name); set {
				o.control, badControl = backup.Control(s, "$"+name)
				break
			}
		}
	}
	if badControl != nil {
		badControl.Write(inv)
		return applet.Exit(2)
	}
	if !ok {
		return res
	}
	if len(operands) > 2 {
		inv.Errorf("%s: extra operand", operands[2])
		return sub.Usage(2, "")
	}
	messages := inv.Stdout
	if o.output == "-" {
		messages = inv.Stderr
	}
	p := &patcher{ctx: ctx, inv: inv, o: o, w: bufio.NewWriter(messages), backedUp: map[string]bool{}, rejected: map[string]bool{}, removed: map[string]*removal{}}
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
		p.orig, p.named = operands[0], true
	}
	if len(operands) > 1 {
		o.input = operands[1]
	}
	if o.outputSet {
		if err := p.openOutput(); err != nil {
			return p.die(p.cannotCreate(o.output, err))
		}
	}
	res = p.start()
	if err := p.close(); err != nil && res.Status < 2 {
		return p.die("write error : " + errText(err))
	}
	return res
}

// start reads the patch and applies it.
func (p *patcher) start() applet.Result {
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
