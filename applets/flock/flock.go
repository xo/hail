// Package flock is the applet flock, which follows flock of util-linux (D47,
// D51). It takes an advisory lock on a file, a folder or an open descriptor
// through the part Locks of the host, and runs a command while it holds the
// lock. The command runs through the runner of the invocation, and the lock
// goes when the command ends.
package flock

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/cfloat"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// Flock is the applet flock.
var Flock = &applet.Command{Name: "flock", Run: run}

// The statuses of flock, from sysexits.h.
const (
	exUsage       = 64
	exDataErr     = 65
	exNoInput     = 66
	exUnavailable = 69
	exOSErr       = 71
	exCantCreat   = 73
)

// options holds what the flags of flock ask for.
type options struct {
	lock     applet.Lock
	nonblock bool
	timeout  string
	timed    bool
	conflict int
	verbose  bool
	close    bool
	noFork   bool
}

// run runs flock.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	o := options{conflict: 1}
	kind := func(k applet.LockKind) func(*ox.Context) {
		return func(*ox.Context) { o.lock.Kind = k }
	}
	exitCode := func(_ *ox.Context, s string) error {
		n, ok := parseInt(s)
		switch {
		case !ok:
			inv.Errorf("invalid exit code: '%s'", s)
			return &applet.Stop{Status: exUsage}
		case n < 0 || n > 255:
			inv.Errorf("exit code out of range (expected 0 to 255)")
			return &applet.Stop{Status: exUsage}
		}
		o.conflict = int(n)
		return nil
	}
	offset := func(what string, dst *int64, min int64) func(*ox.Context, string) error {
		return func(_ *ox.Context, s string) error {
			n, err := strconv.ParseInt(strings.TrimLeft(s, " \t\n\v\f\r"), 0, 64)
			switch {
			case err != nil && errors.Is(err, strconv.ErrRange):
				inv.Errorf("invalid as %s: '%s': Numerical result out of range", what, s)
				return &applet.Stop{Status: exUsage}
			case err != nil || n < min:
				inv.Errorf("invalid as %s: '%s': Invalid argument", what, s)
				return &applet.Stop{Status: exUsage}
			}
			*dst = n
			o.lock.Range = true
			return nil
		}
	}
	timeout := func(_ *ox.Context, s string) error {
		o.timeout, o.timed = s, true
		return nil
	}
	operands, res, ok := inv.Parse(applet.Spec{
		Usage:         "hold a lock on a file while a command runs",
		Operands:      "FILE|FOLDER COMMAND [ARGUMENT]...\n  or:  flock [OPTION]... FILE|FOLDER -c COMMAND\n  or:  flock [OPTION]... DESCRIPTOR",
		Status:        exUsage,
		StopAtOperand: true,
		HelpShort:     "h",
		VersionShort:  "V",
		Flags: ox.Flags().
			Hook("shared", "take a shared lock", kind(applet.LockShared), ox.Short("s")).
			Hook("exclusive", "take an exclusive lock, the default", kind(applet.LockExclusive), ox.Short("x")).
			Hook("e", "same as -x", kind(applet.LockExclusive), ox.Short("e"), ox.ShortOnly()).
			Hook("unlock", "drop a lock", kind(applet.LockUnlock), ox.Short("u")).
			Bool("nonblocking", "fail at once when the lock is held", ox.Short("n"), ox.Bind(&o.nonblock)).
			Bool("nb", "same as --nonblocking", ox.Bind(&o.nonblock)).
			Var("timeout", "wait at most SECS seconds for the lock", ox.HookT, ox.Default(timeout), ox.Short("w"), ox.Spec("SECS")).
			Var("conflict-exit-code", "exit with NUMBER when the lock is held or the wait ends", ox.HookT, ox.Default(exitCode), ox.Short("E"), ox.Spec("NUMBER")).
			Bool("close", "close the descriptor of the lock before the command runs", ox.Short("o"), ox.Bind(&o.close)).
			Bool("no-fork", "run the command in the place of flock", ox.Short("F"), ox.Bind(&o.noFork)).
			Var("wait", "same as --timeout", ox.HookT, ox.Default(timeout), ox.Spec("SECS")).
			Bool("fcntl", "take a lock of fcntl on the open file, in place of flock", ox.Bind(&o.lock.Range)).
			Var("start", "the first byte of the lock, with --fcntl", ox.HookT, ox.Default(offset("start offset", &o.lock.Start, 0)), ox.Spec("OFFSET")).
			Var("length", "the number of bytes of the lock, with --fcntl", ox.HookT, ox.Default(offset("length of lock range", &o.lock.Len, 0)), ox.Spec("NUMBER")).
			Bool("verbose", "say how long the lock took, and what runs", ox.Bind(&o.verbose)),
	})
	if !ok {
		return res
	}
	if len(inv.Args) < 2 {
		return inv.Usage(exUsage, "not enough arguments")
	}
	if len(operands) == 0 {
		inv.Errorf("requires file descriptor, file or directory")
		return applet.Exit(exUsage)
	}
	var secs float64
	if o.timed {
		var ok bool
		if secs, ok = cfloat.Parse(inv.Numbers().Swap(o.timeout)); !ok {
			inv.Errorf("invalid timeout: '%s'", o.timeout)
			return applet.Exit(exUsage)
		}
	}
	if o.noFork && o.close {
		inv.Errorf("the --no-fork and --close options are incompatible")
		return applet.Exit(exUsage)
	}
	var target any
	var argv []string
	name := operands[0]
	if len(operands) > 1 {
		argv = operands[1:]
		if argv[0] == "-c" || argv[0] == "--command" {
			if len(argv) != 2 {
				inv.Errorf("%s requires exactly one command argument", argv[0])
				return applet.Exit(exUsage)
			}
			sh := inv.Env.Get("SHELL")
			if sh == "" {
				sh = "/bin/sh"
			}
			argv = []string{sh, "-c", argv[1]}
		}
		f, err := openLock(inv, name, o.lock.Range)
		if err != nil {
			inv.Errorf("cannot open lock file %s: %s", name, applet.ErrorText(err))
			if errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EROFS) {
				return applet.Exit(exCantCreat)
			}
			return applet.Exit(exNoInput)
		}
		defer f.Close()
		target = f
	} else {
		fd, err := strconv.ParseInt(name, 10, 32)
		if err != nil {
			if errors.Is(err, strconv.ErrRange) && strings.TrimLeft(name, "+-0123456789") == "" {
				inv.Errorf("bad file descriptor: '%s': Numerical result out of range", name)
			} else {
				inv.Errorf("bad file descriptor: '%s'", name)
			}
			return applet.Exit(exUsage)
		}
		d, open := inv.Descriptor(int(fd))
		if !open {
			inv.Errorf("%s: %s", name, applet.ErrorText(syscall.EBADF))
			return applet.Exit(exDataErr)
		}
		target = d
	}
	var wait time.Duration
	if o.timed {
		if secs < 0 || math.IsNaN(secs) || math.IsInf(secs, 0) || secs > float64(math.MaxInt64/int64(time.Second)) {
			inv.Errorf("cannot set up timer: %s", applet.ErrorText(syscall.EINVAL))
			return applet.Exit(exOSErr)
		}
		wait = time.Duration(secs * float64(time.Second))
		if wait == 0 {
			o.nonblock = true
		}
	}
	limited := o.timed
	start := inv.Now()
	got, err := take(ctx, inv, target, o, wait, limited)
	switch {
	case err != nil && ctx.Err() != nil:
		return applet.Canceled(ctx)
	case err != nil:
		inv.Errorf("%s: %s", name, applet.ErrorText(err))
		return applet.Exit(exDataErr)
	case !got:
		if o.verbose {
			if limited && wait > 0 {
				inv.Errorf("timeout while waiting to get lock")
			} else {
				inv.Errorf("failed to get lock")
			}
		}
		return applet.Exit(o.conflict)
	}
	if o.verbose {
		inv.Errorf("getting lock took %.6f seconds", inv.Now().Sub(start).Seconds())
	}
	if argv == nil {
		return applet.Exit(0)
	}
	if o.verbose {
		inv.Errorf("executing %s", argv[0])
	}
	if inv.Runner == nil {
		inv.Errorf("failed to execute %s: %s", argv[0], applet.ErrorText(errors.ErrUnsupported))
		return applet.Exit(exUnavailable)
	}
	res, err = inv.Runner.Run(ctx, inv, argv)
	if err != nil {
		if ctx.Err() != nil {
			return applet.Canceled(ctx)
		}
		inv.Errorf("failed to execute %s: %s", argv[0], applet.ErrorText(err))
		return applet.Exit(exUnavailable)
	}
	// flock waits for its child and exits with its status, or with 128
	// plus the signal that ended it.
	return applet.Exit(res.Status)
}

// openLock opens the file name to lock it, as flock does: to read, and
// made when it does not exist, or a folder to read. A lock of fcntl
// opens the file to read and to write.
func openLock(inv *applet.Invocation, name string, write bool) (vfs.File, error) {
	flag := vfs.O_RDONLY
	if write {
		// A lock of fcntl needs a file open to write.
		flag = vfs.O_RDWR
	}
	f, err := inv.OpenFile(name, flag|vfs.O_CREATE, 0o666)
	if err == nil {
		return f, nil
	}
	if errors.Is(err, syscall.EISDIR) {
		return inv.Open(name)
	}
	if fi, serr := inv.Stat(name); serr == nil && fi.IsDir() {
		return inv.Open(name)
	}
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return nil, pe.Err
	}
	return nil, err
}

// The waits between two tries of a lock that another holder has.
const (
	firstWait = 5 * time.Millisecond
	longWait  = 100 * time.Millisecond
)

// take takes the lock of o on f. It tries again until it gets the lock,
// the wait wait ends when limited is true, or ctx ends. It reports false
// when another holder kept the lock.
func take(ctx context.Context, inv *applet.Invocation, f any, o options, wait time.Duration, limited bool) (bool, error) {
	locks := inv.Host.Locks
	if locks == nil {
		return false, fmt.Errorf("flock: %w", errors.ErrUnsupported)
	}
	deadline := inv.Now().Add(wait)
	pause := firstWait
	for {
		got, err := locks.TryLock(f, o.lock)
		if err != nil || got || o.nonblock {
			return got, err
		}
		left := deadline.Sub(inv.Now())
		if limited && left <= 0 {
			return false, nil
		}
		d := pause
		if limited && d > left {
			d = left
		}
		if err := inv.Sleep(ctx, d); err != nil {
			return false, err
		}
		pause = min(pause*2, longWait)
	}
}

// parseInt reads a whole number as strtol in base 10 reads it, with
// leading white space and a sign.
func parseInt(s string) (int64, bool) {
	t := strings.TrimLeft(s, " \t\n\v\f\r")
	n, err := strconv.ParseInt(t, 10, 64)
	if err != nil && !errors.Is(err, strconv.ErrRange) {
		return 0, false
	}
	return n, true
}
