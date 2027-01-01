package applet

import (
	"context"
	"os"
	"runtime/debug"
	"slices"
	"syscall"

	"github.com/xo/hail/internal/ownexe"
	"github.com/xo/hail/internal/sigdie"
	"github.com/xo/hail/vfs"
)

// Main runs the applet cmd as a whole process and ends the process. It
// gives the applet the real arguments, descriptors, directory and
// environment, and none of the start-up of the shell. If the applet ends by
// a signal, such as SIGPIPE, the process ends by that signal, so that its
// parent sees what it sees from the GNU program. The standalone binaries
// under cmd call it (D54).
func Main(cmd *Command) {
	runMain(cmd, os.Args, base(os.Args[0]) == cmd.Name, nil)
}

// MainArgs runs the applet cmd as Main does, with the arguments args in
// place of the arguments of the process. direct is [Invocation.Direct]. hail
// calls it for hail --applet=cp, with the arguments after that option and
// direct false (D48, D53).
func MainArgs(cmd *Command, args []string, direct bool) {
	runMain(cmd, args, direct, []string{"--applet=" + cmd.Name})
}

// runMain runs the applet cmd as a whole process. self holds the arguments
// that make the program of the process run the applet.
func runMain(cmd *Command, args []string, direct bool, self []string) {
	vfs.HoldDir()
	inv := Process(cmd)
	inv.Args = args
	inv.Direct = direct
	if exe, err := ownexe.Target(); err == nil {
		inv.Self = append([]string{exe}, self...)
	}
	ctx, cancel := context.WithCancelCause(context.Background())
	inv.cancel = cancel
	res := runRecover(ctx, cmd, inv)
	inv.unfinished.settle()
	cancel(nil)
	if res.Signal != 0 {
		sigdie.Die(int(res.Signal))
	}
	os.Exit(res.Status)
}

// runRecover runs the applet cmd. A panic in it writes one line to the
// standard error and gives the status 134, as for a program that SIGABRT
// ended (D49).
func runRecover(ctx context.Context, cmd *Command, inv *Invocation) (res Result) {
	defer func() {
		if v := recover(); v != nil {
			res = Panicked(inv.Stderr, inv.Name(), v)
		}
	}()
	return cmd.Run(ctx, inv)
}

// Process returns the invocation of the applet cmd as a whole process.
func Process(cmd *Command) *Invocation {
	dir, err := os.Getwd()
	if err != nil {
		// The GNU programs work without a working directory until they
		// need one. A relative path then fails as it fails in the kernel.
		dir = ""
	}
	umask := processUmask()
	dir, env := shellForm(dir, Environ(os.Environ()))
	return &Invocation{
		Args:        os.Args,
		Stdin:       os.Stdin,
		Stdout:      os.Stdout,
		Stderr:      os.Stderr,
		Descriptors: processDescriptors{},
		FS:          vfs.OS(),
		Dir:         dir,
		Env:         env,
		Umask:       umask,
		Runner:      &ProcessRunner{Umask: umask, Replace: true},
		Host:        SystemHost(),
		PipeIgnored: pipeIgnored(),
		Applet:      cmd.Name,
		Direct:      base(os.Args[0]) == cmd.Name,
		Whole:       true,
		unfinished:  newUnfinished(),
	}
}

// modulePath is the path of the module of hail.
const modulePath = "github.com/xo/hail"

// Version returns the version of hail, from the information of the build.
func Version() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "(devel)"
	}
	return moduleVersion(info)
}

// moduleVersion returns the version of the module of hail in info. hail is
// the main module of its own program. A program that embeds hail, such as
// usql, is the main module of its build, and hail is one of its
// dependencies. A replaced module gives the version of its replacement.
func moduleVersion(info *debug.BuildInfo) string {
	m := &info.Main
	if m.Path != modulePath {
		i := slices.IndexFunc(info.Deps, func(d *debug.Module) bool {
			return d.Path == modulePath
		})
		if i < 0 {
			return "(devel)"
		}
		m = info.Deps[i]
	}
	if m.Replace != nil {
		m = m.Replace
	}
	if m.Version == "" {
		return "(devel)"
	}
	return m.Version
}

// SIGPIPE is the signal 13, which ends a program that writes to a pipe with
// no reader on Linux, macOS and the BSD systems. The js port of Go names no
// such signal, so the package names it by its number.
const SIGPIPE = syscall.Signal(13)

// SIGHUP is the signal 1, which ends a program whose terminal hung up, on
// every system that has signals.
const SIGHUP = syscall.Signal(1)
