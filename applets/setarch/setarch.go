// Package setarch is the applets setarch, linux32 and linux64, which follow
// setarch of util-linux (D47, D51). Each runs a program with an execution
// domain and the flags of personality(2). In a whole process, the program
// replaces the process, as D57 says.
//
// Only Linux has personality(2). Elsewhere setarch runs a program for the
// architecture of the machine, which needs no setting. FreeBSD can also turn
// off the random layout of the address space for -R, and macOS can run the
// part for x86_64 of a program on a machine with arm64, through arch(1). Any
// other setting fails.
package setarch

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/wrap"
	"github.com/xo/ox"
)

// Setarch is the applet setarch.
var Setarch = &applet.Command{Name: "setarch", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
	return run(ctx, inv, "")
}}

// Linux32 is the applet linux32, which is setarch linux32.
var Linux32 = &applet.Command{Name: "linux32", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
	return run(ctx, inv, "linux32")
}}

// Linux64 is the applet linux64, which is setarch linux64.
var Linux64 = &applet.Command{Name: "linux64", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
	return run(ctx, inv, "linux64")
}}

// The execution domains.
const (
	perLinux   = 0x00
	perLinux32 = 0x08
	perMask    = 0xff
)

// flag is a flag of personality(2).
type flag struct {
	bit   uint32
	name  string
	short string
	long  string
	usage string
}

// flags holds the flags in the order of their bits, which is the order
// of --show.
var flags = []flag{
	{0x0020000, "UNAME26", "", "uname-2.6", "make uname give a release of 2.6"},
	{0x0040000, "ADDR_NO_RANDOMIZE", "R", "addr-no-randomize", "turn off the random layout of the address space"},
	{0x0080000, "FDPIC_FUNCPTRS", "F", "fdpic-funcptrs", "make function pointers point to descriptors"},
	{0x0100000, "MMAP_PAGE_ZERO", "Z", "mmap-page-zero", "map page 0 into the program"},
	{0x0200000, "ADDR_COMPAT_LAYOUT", "L", "addr-compat-layout", "use the old layout of the address space"},
	{0x0400000, "READ_IMPLIES_EXEC", "X", "read-implies-exec", "make memory that can be read also executable"},
	{0x0800000, "ADDR_LIMIT_32BIT", "B", "32bit", "keep the address space under 4 GB"},
	{0x1000000, "SHORT_INODE", "I", "short-inode", "turn on SHORT_INODE"},
	{0x2000000, "WHOLE_SECONDS", "S", "whole-seconds", "turn on WHOLE_SECONDS"},
	{0x4000000, "STICKY_TIMEOUTS", "T", "sticky-timeouts", "turn on STICKY_TIMEOUTS"},
	{0x8000000, "ADDR_LIMIT_3GB", "3", "3gb", "keep the address space under 3 GB"},
}

// helpOrder holds the long names of the flags in the order of the help of
// util-linux.
var helpOrder = []string{
	"32bit", "fdpic-funcptrs", "short-inode", "addr-compat-layout", "addr-no-randomize",
	"whole-seconds", "sticky-timeouts", "read-implies-exec", "mmap-page-zero", "3gb",
}

// domains names the execution domains that --show names.
var domains = map[uint32]string{perLinux: "PER_LINUX", perLinux32: "PER_LINUX32"}

// arch is an architecture that setarch takes.
type arch struct {
	name    string
	persona uint32
}

// rosettaArch is the architecture that a machine with arm64 and macOS also
// runs, and rosettaProgram the program of macOS that asks for it.
const (
	rosettaArch    = "x86_64"
	rosettaProgram = "/usr/bin/arch"
)

// archs returns the architectures that setarch takes on the machine
// machine, in the order of --list.
func archs(machine string) []arch {
	list := []arch{{"uname26", perLinux | 0x0020000}, {"linux32", perLinux32}, {"linux64", perLinux}}
	switch machine {
	case "x86_64", "i386", "i486", "i586", "i686":
		for _, n := range []string{"i386", "i486", "i586", "i686", "athlon"} {
			list = append(list, arch{n, perLinux32})
		}
		list = append(list, arch{"x86_64", perLinux})
	case "amd64":
		// The BSD systems name the machine amd64.
		list = append(list, arch{"x86_64", perLinux}, arch{"amd64", perLinux})
	case "arm64":
		// macOS, FreeBSD and OpenBSD name the machine arm64.
		list = append(list, arch{"aarch64", perLinux}, arch{"arm64", perLinux})
	case "aarch64", "armv8l":
		list = append(list, arch{"armv7l", perLinux32}, arch{"armv8l", perLinux32}, arch{"aarch64", perLinux})
	default:
		if machine != "" {
			list = append(list, arch{machine, perLinux})
		}
	}
	return list
}

// run runs setarch. implied is the architecture of linux32 and linux64, or
// "" for setarch.
func run(ctx context.Context, inv *applet.Invocation, implied string) applet.Result {
	args := inv.Args
	archName := implied
	if implied == "" && len(args) > 1 && !strings.HasPrefix(args[1], "-") {
		archName = args[1]
		args = append([]string{args[0]}, args[2:]...)
	}
	inv.Args = args
	var (
		set             uint32
		verbose, list   bool
		show, showGiven bool
		showText, pid   string
	)
	out := bufio.NewWriter(inv.Stdout)
	fs := ox.Flags()
	byLong := map[string]flag{}
	for _, f := range flags {
		byLong[f.long] = f
	}
	for _, long := range append(helpOrder, "uname-2.6") {
		f := byLong[long]
		opts := []ox.Option{}
		if f.short != "" {
			opts = append(opts, ox.Short(f.short))
		}
		fs = fs.Hook(f.long, f.usage, func(*ox.Context) {
			set |= f.bit
			if verbose {
				fmt.Fprintf(out, "Switching on %s.\n", f.name)
			}
		}, opts...)
		if long == "3gb" {
			fs = fs.Hook("4gb", "taken and left out, as util-linux takes it", func(*ox.Context) {})
		}
	}
	fs = fs.Bool("verbose", "say which flags are turned on", ox.Short("v"), ox.Bind(&verbose))
	if implied == "" {
		fs = fs.Bool("list", "list the architectures that setarch takes", ox.Bind(&list)).
			Hook("show", "show the personality of the process, or of PERSONALITY", func(_ *ox.Context, v string) {
				show, showText, showGiven = true, v, v != ""
			}, ox.OptionalValue("PERSONALITY")).
			String("pid", "show the personality of the process PID, with --show", ox.Short("p"), ox.Spec("PID"), ox.Bind(&pid))
	}
	operands, res, ok := inv.Parse(applet.Spec{
		Usage:         "run a program with another architecture and flags of personality",
		Operands:      "[ARCH] [PROGRAM [ARGUMENT]...]",
		StopAtOperand: true,
		HelpShort:     "h",
		VersionShort:  "V",
		Flags:         fs,
	})
	if !ok {
		return res
	}
	var u applet.Uname
	if inv.Host.System != nil {
		u, _ = inv.Host.System.Uname()
	}
	machine := u.Machine
	// A part System that gives no name of the kernel is one of a test.
	linux := u.Sysname == "Linux" || u.Sysname == ""
	rosetta := u.Sysname == "Darwin" && machine == "arm64"
	switch {
	case list:
		for _, a := range archs(machine) {
			if linux || a.persona == perLinux {
				out.WriteString(a.name + "\n")
			}
		}
		if rosetta {
			out.WriteString(rosettaArch + "\n")
		}
		return flush(inv, out, 0)
	case show:
		return showPersona(inv, out, showText, showGiven, pid)
	}
	persona := uint32(perLinux)
	rosetta = rosetta && archName == rosettaArch
	if archName != "" {
		found := rosetta
		for _, a := range archs(machine) {
			if a.name == archName {
				persona, found = a.persona, true
			}
		}
		if !found {
			_ = out.Flush()
			inv.Errorf("%s: Unrecognized architecture", archName)
			return applet.Exit(1)
		}
	} else if set == 0 {
		_ = out.Flush()
		inv.Errorf("no architecture argument or personality flags specified")
		return applet.Exit(1)
	}
	if len(operands) == 0 {
		operands = []string{"/bin/sh"}
	}
	if verbose {
		fmt.Fprintf(out, "Execute command `%s'.\n", operands[0])
	}
	if err := out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	attr := applet.ProcAttr{Replace: true}
	if linux || persona|set != perLinux {
		// PER_LINUX with no flag asks nothing of another system.
		attr.Settings.SetPersonality, attr.Settings.Personality = true, persona|set
	}
	argv := operands
	if rosetta {
		argv = append([]string{rosettaProgram, "-" + rosettaArch}, operands...)
	}
	res, err := wrap.Run(ctx, inv, argv, attr)
	if err == nil {
		return res
	}
	if ae, ok := wrap.Setting(err); ok {
		name := archName
		if name == "" {
			name = "0x" + strconv.FormatUint(uint64(persona|set), 16)
		}
		inv.Errorf("failed to set personality to %s: %s", name, applet.ErrorText(ae.Err))
		return applet.Exit(1)
	}
	inv.Errorf("failed to execute %s: %s", operands[0], applet.ErrorText(err))
	if errors.Is(err, wrap.ErrNoRunner) {
		return applet.Exit(wrap.StatusCannot)
	}
	return applet.Exit(wrap.Status(err))
}

// showPersona writes a personality: text when given is true, or the
// personality of the process pid, or of the process itself.
func showPersona(inv *applet.Invocation, out *bufio.Writer, text string, given bool, pidText string) applet.Result {
	var v uint64
	if given {
		n, err := strconv.ParseUint(text, 0, 32)
		if err != nil {
			if errors.Is(err, strconv.ErrRange) {
				inv.Errorf("could not parse personality: '%s': Numerical result out of range", text)
			} else {
				inv.Errorf("could not parse personality: '%s'", text)
			}
			return applet.Exit(1)
		}
		v = n
	} else {
		pid := 0
		if pidText != "" {
			n, err := strconv.Atoi(pidText)
			if err != nil || n < 0 {
				inv.Errorf("invalid PID argument: '%s'", pidText)
				return applet.Exit(1)
			}
			pid = n
		}
		name := "self/personality"
		if pid != 0 {
			name = strconv.Itoa(pid) + "/personality"
		}
		err := errors.ErrUnsupported
		var b []byte
		if inv.Host.Procs != nil {
			b, err = inv.Host.Procs.ReadFile(0, name)
		}
		if err == nil {
			v, err = strconv.ParseUint(strings.TrimSpace(string(b)), 16, 32)
		}
		if err != nil {
			if pid == 0 {
				inv.Errorf("Can not get the personality: %s", applet.ErrorText(err))
			} else {
				inv.Errorf("Can not get the personality for process(%d): %s", pid, applet.ErrorText(err))
			}
			return applet.Exit(1)
		}
	}
	out.WriteString(Format(uint32(v)) + "\n")
	return flush(inv, out, 0)
}

// Format writes the personality v as setarch --show writes it: the
// domain, and the flags in parentheses.
func Format(v uint32) string {
	domain, ok := domains[v&perMask]
	if !ok {
		domain = fmt.Sprintf("0x%02x", v&perMask)
	}
	rest := v &^ perMask
	var names []string
	for _, f := range flags {
		if rest&f.bit != 0 {
			names = append(names, f.name)
			rest &^= f.bit
		}
	}
	if rest != 0 {
		names = append(names, fmt.Sprintf("0x%08x", rest))
	}
	if len(names) == 0 {
		return domain
	}
	return domain + " (" + strings.Join(names, " ") + ")"
}

// flush flushes out and returns the status status, or the result of a
// failed write.
func flush(inv *applet.Invocation, out *bufio.Writer, status int) applet.Result {
	if err := out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(status)
}
