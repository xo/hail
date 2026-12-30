// Package zwrap holds the applets that run another program on the
// uncompressed contents of files: zgrep, zegrep, zfgrep, zcmp, zdiff, zless,
// zmore, zforce and znew of GNU gzip, bzgrep, bzcmp, bzdiff, bzless and
// bzmore of bzip2, and xzgrep, xzegrep, xzfgrep, xzcmp, xzdiff, xzless and
// xzmore of XZ Utils. The references are shell scripts. These applets do
// what the scripts do, and run the applets for the decompressor, grep, cmp,
// diff, less and more in their own process.
//
// A decompressor writes to a pipe that the other applet reads, so that a
// large file never is in memory as a whole. The variables GREP, CMP, DIFF
// and PAGER name another program, as in the scripts, and then the shell of
// the system runs it.
package zwrap

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/rand/v2"
	"path"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/bzip2"
	"github.com/xo/hail/applets/gzip"
	"github.com/xo/hail/applets/xz"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// The applets of gzip.
var (
	// Zgrep is the applet zgrep.
	Zgrep = &applet.Command{Name: "zgrep", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
		return zgrep(ctx, inv, "")
	}}
	// Zegrep is the applet zegrep, which is zgrep -E.
	Zegrep = &applet.Command{Name: "zegrep", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
		return zgrep(ctx, inv, "-E")
	}}
	// Zfgrep is the applet zfgrep, which is zgrep -F.
	Zfgrep = &applet.Command{Name: "zfgrep", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
		return zgrep(ctx, inv, "-F")
	}}
	// Zcmp is the applet zcmp.
	Zcmp = &applet.Command{Name: "zcmp", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
		return zdiff(ctx, inv, true)
	}}
	// Zdiff is the applet zdiff.
	Zdiff = &applet.Command{Name: "zdiff", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
		return zdiff(ctx, inv, false)
	}}
	// Zless is the applet zless.
	Zless = &applet.Command{Name: "zless", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
		return lessThrough(ctx, inv, gzipPass)
	}}
	// Zmore is the applet zmore.
	Zmore = &applet.Command{Name: "zmore", Run: zmore}
	// Zforce is the applet zforce.
	Zforce = &applet.Command{Name: "zforce", Run: zforce}
	// Znew is the applet znew.
	Znew = &applet.Command{Name: "znew", Run: znew}
)

// The applets of bzip2.
var (
	// Bzgrep is the applet bzgrep.
	Bzgrep = &applet.Command{Name: "bzgrep", Run: bzgrep}
	// Bzcmp is the applet bzcmp.
	Bzcmp = &applet.Command{Name: "bzcmp", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
		return bzdiff(ctx, inv, true)
	}}
	// Bzdiff is the applet bzdiff.
	Bzdiff = &applet.Command{Name: "bzdiff", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
		return bzdiff(ctx, inv, false)
	}}
	// Bzless is the applet bzless.
	Bzless = &applet.Command{Name: "bzless", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
		return bzmore(ctx, inv, true)
	}}
	// Bzmore is the applet bzmore.
	Bzmore = &applet.Command{Name: "bzmore", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
		return bzmore(ctx, inv, false)
	}}
)

// The applets of XZ Utils.
var (
	// Xzgrep is the applet xzgrep.
	Xzgrep = &applet.Command{Name: "xzgrep", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
		return xzgrep(ctx, inv, "")
	}}
	// Xzegrep is the applet xzegrep, which is xzgrep -E.
	Xzegrep = &applet.Command{Name: "xzegrep", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
		return xzgrep(ctx, inv, "-E")
	}}
	// Xzfgrep is the applet xzfgrep, which is xzgrep -F.
	Xzfgrep = &applet.Command{Name: "xzfgrep", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
		return xzgrep(ctx, inv, "-F")
	}}
	// Xzcmp is the applet xzcmp.
	Xzcmp = &applet.Command{Name: "xzcmp", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
		return xzdiff(ctx, inv, true)
	}}
	// Xzdiff is the applet xzdiff.
	Xzdiff = &applet.Command{Name: "xzdiff", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
		return xzdiff(ctx, inv, false)
	}}
	// Xzless is the applet xzless.
	Xzless = &applet.Command{Name: "xzless", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
		return lessThrough(ctx, inv, xzPass)
	}}
	// Xzmore is the applet xzmore.
	Xzmore = &applet.Command{Name: "xzmore", Run: xzmore}
)

// tool is a program that a wrapper runs, with its first arguments.
type tool struct {
	// cmd is the applet, or nil for a program that hail does not have.
	cmd  *applet.Command
	argv []string
	// shell is a command of the shell, from a variable such as GREP, or
	// "". It wins over the others.
	shell string
}

// use returns the tool of the applet cmd with the first arguments args.
func use(cmd *applet.Command, args ...string) tool {
	return tool{cmd: cmd, argv: append([]string{cmd.Name}, args...)}
}

// with returns t with the arguments args after its own.
func (t tool) with(args ...string) tool {
	t.argv = append(append([]string(nil), t.argv...), args...)
	return t
}

// from returns t, or the command of the variable name when it is set. With
// empty true, an empty variable counts too, as in ${GREP-grep} of the shell.
func (t tool) from(inv *applet.Invocation, name string, empty bool) tool {
	v, ok := inv.Env.Lookup(name)
	if !ok || v == "" && !empty {
		return t
	}
	// The first word is the name of the program that the variable
	// replaces.
	return tool{shell: v + ` "$@"`, argv: append([]string{"sh"}, t.argv[1:]...)}
}

// run runs t with the files, the directory and the environment of inv, and
// returns its status, as the shell gives it.
func (t tool) run(ctx context.Context, inv *applet.Invocation) int {
	child := *inv
	child.Descriptors = nil
	if t.cmd != nil {
		child.Args, child.Applet, child.Direct, child.Whole = t.argv, t.cmd.Name, false, false
		return t.cmd.Run(ctx, &child).Status
	}
	argv := t.argv
	if t.shell != "" {
		// The word after the command is the name for the messages of the
		// shell.
		argv = append([]string{"sh", "-c", t.shell, inv.Args[0]}, argv[1:]...)
	}
	if child.Runner == nil {
		complain(inv, "%s: %s", argv[0], applet.ErrorText(syscall.ENOSYS))
		return 126
	}
	res, err := child.Runner.Run(ctx, &child, argv)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		complain(inv, "%s: command not found", argv[0])
		return 127
	case err != nil:
		complain(inv, "%s: %s", argv[0], applet.ErrorText(err))
		return 126
	}
	return res.Status
}

// The decompressors. Each writes to the standard output. The ones with
// "Pass" pass data through that is not compressed.
var (
	gzipPass  = use(gzip.Gzip, "-cdfq", "--")
	bzip2Pass = use(bzip2.Bzip2, "-cdfq")
	xzPass    = use(xz.Xz, "--format=auto", "-cdfqQ", "--")
	gzipOut   = use(gzip.Gzip, "-cd", "--")
	bzip2Out  = use(bzip2.Bzip2, "-cd")
	gzipFiles = use(gzip.Gzip)
)

// result returns the result of a wrapper with the status status. A status
// of 128 and more is the end by a signal, as for a script that sends
// itself the signal.
func result(ctx context.Context, status int) applet.Result {
	if ctx.Err() != nil {
		return applet.Canceled(ctx)
	}
	if status > 128 && status <= 128+64 {
		return applet.Killed(syscall.Signal(status - 128))
	}
	return applet.Exit(status)
}

// complain writes a message to the standard error, after the name of the
// wrapper as the user gave it, as $0 of a script.
func complain(inv *applet.Invocation, format string, args ...any) {
	fmt.Fprintf(inv.Stderr, "%s: "+format+"\n", append([]any{inv.Args[0]}, args...)...)
}

// failf writes a message and returns the result of the status status.
func failf(inv *applet.Invocation, status int, format string, args ...any) applet.Result {
	complain(inv, format, args...)
	return applet.Exit(status)
}

// renamed returns inv with the last part of Args[0] as name, for a script
// that runs another script.
func renamed(inv *applet.Invocation, name string) *applet.Invocation {
	c := *inv
	dir, _ := path.Split(inv.Args[0])
	c.Args = append([]string{dir + name}, inv.Args[1:]...)
	return &c
}

// printf writes to the standard output. It returns false and the result of
// the applet when the write fails.
func printf(inv *applet.Invocation, format string, args ...any) (applet.Result, bool) {
	if _, err := fmt.Fprintf(inv.Stdout, format, args...); err != nil {
		return inv.WriteError(err), false
	}
	return applet.Result{}, true
}

// help writes the help of a wrapper: what it does in usage, its operands,
// and the program whose options it takes, or "".
func help(inv *applet.Invocation, usage, operands, options string) applet.Result {
	if options != "" {
		usage += ". The options are those of " + options
	}
	c := *inv
	c.Args = []string{inv.Args[0], "--help"}
	_, res, _ := c.Parse(applet.Spec{Usage: usage, Operands: operands, Flags: ox.Flags()})
	return res
}

// version writes the version of a wrapper.
func version(inv *applet.Invocation) applet.Result {
	inv.WriteVersion()
	return applet.Exit(0)
}

// hasAnySuffix reports whether s ends with one of the suffixes.
func hasAnySuffix(s string, suffixes ...string) bool {
	for _, x := range suffixes {
		if strings.HasSuffix(s, x) {
			return true
		}
	}
	return false
}

// readable reports whether the shell can open the file name to read. It
// writes the message of the shell when it cannot.
func readable(inv *applet.Invocation, name string) bool {
	f, err := inv.Open(name)
	if err != nil {
		complain(inv, "%s: %s", name, applet.ErrorText(err))
		return false
	}
	_ = f.Close()
	return true
}

// regular reports whether name is a regular file, or a link to one.
func regular(inv *applet.Invocation, name string) bool {
	fi, err := inv.Stat(name)
	return err == nil && fi.Mode().IsRegular()
}

// tempFile makes the empty file prefix and 9 random letters, for the user
// alone, and returns its name. done is that of
// [applet.Invocation.OpenUnfinished].
func tempFile(inv *applet.Invocation, prefix string) (name string, f vfs.File, done func(), err error) {
	const letters = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	for range 100 {
		b := make([]byte, 9)
		for i := range b {
			b[i] = letters[rand.IntN(len(letters))]
		}
		name = prefix + string(b)
		if f, done, err = inv.OpenUnfinished(name, vfs.O_RDWR|vfs.O_CREATE|vfs.O_EXCL, 0o600); err == nil {
			return name, f, done, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			break
		}
	}
	return "", nil, nil, fmt.Errorf("cannot make a temporary file: %w", err)
}

// tempDir returns the folder for temporary files, with a "/" at its end.
func tempDir(inv *applet.Invocation) string {
	d := inv.Env.Get("TMPDIR")
	if !strings.HasPrefix(d, "/") {
		return "/tmp/"
	}
	return strings.TrimRight(d, "/") + "/"
}

// remove removes the file name.
func remove(inv *applet.Invocation, name string) error {
	fsys, rel, err := inv.Resolve(name)
	if err != nil {
		return err
	}
	return vfs.Remove(fsys, rel)
}

// copyAll writes what r gives to a new temporary file, and returns the name.
// The caller calls done after it removed the file.
func copyAll(inv *applet.Invocation, prefix string, r io.Reader) (name string, done func(), err error) {
	name, f, done, err := tempFile(inv, prefix)
	if err != nil {
		return "", nil, err
	}
	_, err = io.Copy(f, r)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = remove(inv, name)
		done()
		return "", nil, fmt.Errorf("cannot write a temporary file: %w", err)
	}
	return name, done, nil
}
