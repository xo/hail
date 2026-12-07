// Package lsmod is the applet lsmod, which follows lsmod of kmod (D47, D51).
// It writes the modules of the kernel from /proc/modules, through the part
// Procs of the host.
package lsmod

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/ox"
)

// Lsmod is the applet lsmod.
var Lsmod = &applet.Command{Name: "lsmod", Run: run}

// run runs lsmod.
func run(_ context.Context, inv *applet.Invocation) applet.Result {
	// lsmod writes the line of getopt for a bad option, and no line that
	// points to the help, so the parse writes its errors to a buffer.
	var errs bytes.Buffer
	stderr := inv.Stderr
	inv.Stderr = &errs
	operands, res, ok := inv.Parse(applet.Spec{
		Usage:        "write the modules of the kernel",
		HelpShort:    "h",
		VersionShort: "V",
		Flags: ox.Flags().
			Bool("syslog", "write the errors to syslog, which hail does not do", ox.Short("s")).
			Bool("verbose", "write more messages", ox.Short("v")),
	})
	inv.Stderr = stderr
	if !ok {
		msg := errs.String()
		if res.Status != 0 {
			msg, _, _ = strings.Cut(msg, "\n")
			msg += "\n"
		}
		_, _ = stderr.Write([]byte(msg))
		return res
	}
	if len(operands) > 0 {
		inv.Errorf("ERROR: too many arguments provided.")
		return applet.Exit(1)
	}
	err := errors.ErrUnsupported
	var buf []byte
	if inv.Host.Procs != nil {
		buf, err = inv.Host.Procs.ReadFile(0, "modules")
	}
	if err != nil {
		inv.Errorf("ERROR: could not get list of modules: %s", applet.ErrorText(err))
		return applet.Exit(1)
	}
	out := bufio.NewWriter(inv.Stdout)
	fmt.Fprintf(out, "%-19s %8s  Used by\n", "Module", "Size")
	for _, line := range strings.Split(string(buf), "\n") {
		// A line holds the name, the size, the count of users, the
		// modules that use it, the state and the address.
		f := strings.Fields(line)
		if len(f) < 3 {
			continue
		}
		fmt.Fprintf(out, "%-19s %8s  %s", f[0], f[1], f[2])
		if len(f) > 3 && f[3] != "-" {
			fmt.Fprintf(out, " %s", strings.TrimSuffix(f[3], ","))
		}
		out.WriteString("\n")
	}
	if err := out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(0)
}
