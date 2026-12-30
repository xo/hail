// Package getconf is the applet getconf, which follows getconf of the GNU C
// library 2.44 (D47, D51, W327). It writes the value of a variable of the
// configuration of the system, such as _NPROCESSORS_ONLN or NAME_MAX.
//
// hail has no C library, so the applet answers in three ways:
//
//   - What the system decides comes from the system, such as the processors,
//     the memory, the limits of the process and the name of a file.
//   - What a standard or the headers of the system fix is in table.go.
//   - GNU_LIBC_VERSION names the release of the GNU C library that the system
//     has, from the file of the library. Without one it is an error, because
//     scripts read the variable to find out if they can use a program that is
//     built for that library.
//
// The names, the form of the output and the statuses are those of glibc on
// every system. A variable whose value hail does not know on a system is an
// error with a message that says so.
package getconf

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"runtime"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/quotestyle"
	"github.com/xo/ox"
)

// Getconf is the applet getconf.
var Getconf = &applet.Command{Name: "getconf", Run: run}

// The exit statuses of getconf.
const (
	statusUsage = 2
	statusPath  = 3
)

// nameWidth is the width of the names of getconf -a.
const nameWidth = 35

// run runs getconf. Its command line is not that of getopt: an option counts
// only as the first argument.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	args := inv.Args[1:]
	if len(args) > 0 && (args[0] == "--help" || args[0] == "--version") {
		inv.Args = inv.Args[:2]
		_, res, _ := inv.Parse(applet.Spec{
			Usage:    "write the value of a variable of the configuration of the system",
			Operands: "NAME [PATH]",
			Flags: ox.Flags().
				Bool("a", "write every variable, with the variables of PATH, which is / by default", ox.Short("a"), ox.ShortOnly()).
				String("v", "do nothing: the values are those of the only environment that hail knows", ox.Short("v"), ox.ShortOnly(), ox.Spec("SPEC")),
		})
		return res
	}
	if len(args) > 0 && len(args[0]) >= 2 && args[0][:2] == "-v" {
		if args[0] != "-v" {
			args = args[1:]
		} else if len(args) == 1 {
			return usage(inv)
		} else {
			args = args[2:]
		}
	}
	all := len(args) > 0 && args[0] == "-a"
	if all || len(args) > 0 && args[0] == "--" {
		args = args[1:]
	}
	g := &getter{ctx: ctx, inv: inv, goos: runtime.GOOS, goarch: runtime.GOARCH}
	switch {
	case all && len(args) == 0:
		return g.all("/")
	case all && len(args) == 1:
		return g.all(args[0])
	case !all && (len(args) == 1 || len(args) == 2):
		return g.one(args)
	}
	return usage(inv)
}

// usage writes the two forms of the command line.
func usage(inv *applet.Invocation) applet.Result {
	_, _ = fmt.Fprintf(inv.Stderr, "Usage: %s [-v specification] variable_name [pathname]\n"+
		"       %[1]s -a [pathname]\n", inv.Name())
	return applet.Exit(statusUsage)
}

// one writes the variable args[0], with the path args[1] when it is given.
func (g *getter) one(args []string) applet.Result {
	name := args[0]
	for _, v := range table(g.goos) {
		if v.name != name {
			continue
		}
		if v.path != (len(args) == 2) {
			return usage(g.inv)
		}
		if v.path {
			g.path = args[1]
		}
		value, err := g.value(v)
		var pe *pathError
		switch {
		case g.ctx.Err() != nil:
			return applet.Canceled(g.ctx)
		case errors.Is(err, errUndefined):
			value = "undefined"
		case errors.As(err, &pe):
			g.errorf("pathconf: %s: %s", g.path, applet.ErrorText(pe.err))
			return applet.Exit(statusPath)
		case errors.Is(err, errNoLibrary):
			g.errorf("%s: this system has no GNU C library", name)
			return applet.Exit(statusUsage)
		case err != nil:
			g.errorf("%s: hail does not know the value on this system", name)
			return applet.Exit(statusUsage)
		}
		if _, err := io.WriteString(g.inv.Stdout, value+"\n"); err != nil {
			return g.inv.WriteError(err)
		}
		return applet.Exit(0)
	}
	g.errorf("Unrecognized variable `%s'", name)
	return applet.Exit(statusUsage)
}

// errorf writes a message after the name as it is, as error(3) of glibc does.
func (g *getter) errorf(format string, args ...any) {
	_, _ = fmt.Fprintf(g.inv.Stderr, "%s: %s\n", g.inv.Name(), quotestyle.Message(g.inv, format, args...))
}

// all writes every variable that hail knows on the system, with the path path.
// The value of a variable that is undefined is empty, as in glibc.
func (g *getter) all(path string) applet.Result {
	g.path = path
	out := bufio.NewWriter(g.inv.Stdout)
	for _, v := range table(g.goos) {
		value, err := g.value(v)
		if g.ctx.Err() != nil {
			return applet.Canceled(g.ctx)
		}
		var pe *pathError
		if err != nil && !errors.Is(err, errUndefined) && !errors.As(err, &pe) {
			continue
		}
		_, _ = fmt.Fprintf(out, "%-*s %s\n", nameWidth, v.name, value)
	}
	if err := out.Flush(); err != nil {
		return g.inv.WriteError(err)
	}
	return applet.Exit(0)
}
