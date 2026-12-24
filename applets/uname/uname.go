// Package uname holds the applets uname and arch, which follow uname and
// arch of GNU coreutils (D47, D51). Both read the fields of uname(2) from
// the part System of the host. Windows has no uname(2), and there the part
// makes the fields from the version of Windows.
package uname

import (
	"bufio"
	"context"
	"errors"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/ox"
)

// Uname is the applet uname.
var Uname = &applet.Command{Name: "uname", Run: runUname}

// Arch is the applet arch, which prints the name of the machine.
var Arch = &applet.Command{Name: "arch", Run: runArch}

// The fields of uname, in the order of its output.
const (
	fKernel = 1 << iota
	fNode
	fRelease
	fVersion
	fMachine
	fProcessor
	fPlatform
	fOS
)

// unknown is what GNU uname prints for -p and -i on Linux, and for a field
// that the system does not give.
const unknown = "unknown"

// runUname runs uname.
func runUname(_ context.Context, inv *applet.Invocation) applet.Result {
	fields, all, labeled := 0, false, false
	set := func(f int) func(*ox.Context) {
		return func(*ox.Context) { fields |= f }
	}
	operands, res, ok := inv.Parse(applet.Spec{
		Usage: "print information about the system, the kernel name by default",
		Flags: ox.Flags().
			Hook("all", "print every field, without -p and -i when they are unknown", func(*ox.Context) {
				fields, all = fields|fKernel|fNode|fRelease|fVersion|fMachine|fProcessor|fPlatform|fOS, true
			}, ox.Short("a")).
			Hook("all-labeled", "print every field on a line of its own, with a label", func(*ox.Context) { labeled = true }, ox.Short("A")).
			Hook("kernel-name", "print the name of the kernel", set(fKernel), ox.Short("s")).
			Hook("nodename", "print the name of the host on the network", set(fNode), ox.Short("n")).
			Hook("kernel-release", "print the release of the kernel", set(fRelease), ox.Short("r")).
			Hook("kernel-version", "print the version of the kernel", set(fVersion), ox.Short("v")).
			Hook("machine", "print the name of the machine", set(fMachine), ox.Short("m")).
			Hook("processor", "print the type of the processor", set(fProcessor), ox.Short("p")).
			Hook("hardware-platform", "print the hardware platform", set(fPlatform), ox.Short("i")).
			Hook("operating-system", "print the operating system", set(fOS), ox.Short("o")),
	})
	if !ok {
		return res
	}
	if len(operands) > 0 {
		return inv.Usage(1, "extra operand %s", inv.Quote(operands[0]))
	}
	u, err := uname(inv)
	if err != nil {
		inv.Errorf("cannot get system name: %s", applet.ErrorText(err))
		return applet.Exit(1)
	}
	processor := u.Processor
	if processor == "" {
		processor = unknown
	}
	values := []string{u.Sysname, u.Nodename, u.Release, u.Version, u.Machine, processor, unknown, applet.UnameOS(u.Sysname)}
	var b strings.Builder
	if labeled {
		labels := []string{"Kernel name", "Node name", "Kernel release", "Kernel version", "Machine", "Processor", "Hardware platform", "Operating system"}
		for i, v := range values {
			if v == unknown {
				continue
			}
			b.WriteString(labels[i] + ": " + v + "\n")
		}
		return write(inv, b.String())
	}
	if fields == 0 {
		fields = fKernel
	}
	for i, v := range values {
		// After -a, -p and -i print only when they are known.
		if fields&(1<<i) == 0 || all && v == unknown {
			continue
		}
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(v)
	}
	b.WriteByte('\n')
	return write(inv, b.String())
}

// runArch runs arch.
func runArch(_ context.Context, inv *applet.Invocation) applet.Result {
	operands, res, ok := inv.Parse(applet.Spec{
		Usage: "print the name of the machine",
	})
	if !ok {
		return res
	}
	if len(operands) > 0 {
		return inv.Usage(1, "extra operand %s", inv.Quote(operands[0]))
	}
	u, err := uname(inv)
	if err != nil {
		inv.Errorf("cannot get system name: %s", applet.ErrorText(err))
		return applet.Exit(1)
	}
	return write(inv, u.Machine+"\n")
}

// uname returns the fields of uname(2) from the host of inv.
func uname(inv *applet.Invocation) (applet.Uname, error) {
	if inv.Host.System == nil {
		return applet.Uname{}, errors.ErrUnsupported
	}
	return inv.Host.System.Uname()
}

// write writes s to the standard output of inv.
func write(inv *applet.Invocation, s string) applet.Result {
	out := bufio.NewWriter(inv.Stdout)
	out.WriteString(s)
	if err := out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(0)
}
