// Package pwdx is the applet pwdx, which follows pwdx of procps-ng (D47,
// D51). It writes the working folder of each process, from the part Procs
// of the host.
package pwdx

import (
	"bufio"
	"context"
	"errors"
	"io/fs"
	"strconv"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/ox"
)

// Pwdx is the applet pwdx.
var Pwdx = &applet.Command{Name: "pwdx", Run: run}

// run runs pwdx.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	operands, res, ok := inv.Parse(applet.Spec{
		Usage:        "write the working folder of each process",
		Operands:     "PID...",
		HelpShort:    "h",
		VersionShort: "V",
		Flags:        ox.Flags(),
	})
	if !ok {
		return res
	}
	if len(operands) == 0 {
		return inv.Usage(1, "")
	}
	out := bufio.NewWriter(inv.Stdout)
	status := 0
	for _, arg := range operands {
		if err := ctx.Err(); err != nil {
			return applet.Canceled(ctx)
		}
		pid, ok := parsePID(arg)
		if !ok {
			// pwdx stops at a bad ID, after the output so far.
			inv.Errorf("invalid process id: %s", arg)
			if err := out.Flush(); err != nil {
				return inv.WriteError(err)
			}
			return applet.Exit(1)
		}
		dir, err := cwd(inv, pid)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				err = syscall.ESRCH
			}
			inv.Stderr.Write([]byte(arg + ": " + applet.ErrorText(err) + "\n"))
			status = 1
			continue
		}
		out.WriteString(arg + ": " + dir + "\n")
	}
	if err := out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(status)
}

// cwd returns the working folder of the process pid. A pid that does not
// fit an int names no process.
func cwd(inv *applet.Invocation, pid int64) (string, error) {
	if inv.Host.Procs == nil {
		return "", errors.ErrUnsupported
	}
	if pid > int64(^uint32(0)>>1) {
		return "", syscall.ESRCH
	}
	return inv.Host.Procs.ReadLink(int(pid), "cwd")
}

// parsePID reads a process ID as pwdx reads it: after an optional
// "/proc/", a number that strtol takes whole, above 0. Leading white space
// and a sign are allowed.
func parsePID(s string) (int64, bool) {
	s = strings.TrimPrefix(s, "/proc/")
	t := strings.TrimLeft(s, " \t\n\v\f\r")
	t = strings.TrimPrefix(t, "+")
	if t == "" || strings.TrimLeft(t, "0123456789") != "" {
		return 0, false
	}
	n, err := strconv.ParseInt(t, 10, 64)
	if err != nil {
		return 0, false
	}
	return n, n > 0
}
