package applet

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/xo/ox"
)

// Spec describes the command line of an applet. An applet builds it when it
// runs, and not at start-up, so that a build with many applets builds no
// tree that it does not use (D50).
//
// The flags have the names and the kinds of the flags of the reference
// (D47). A flag that takes a number, a size or a time takes a string, and
// the applet reads it, so that it gives the message and the status of the
// reference for a bad value, such as "head: invalid number of lines: 'x'".
// A flag whose order matters beside other flags, such as -1 and -l of ls,
// is a hook, which ox runs in the order of the command line.
//
// A flag that has a short name only, such as -1 of ls or -d of cut, takes
// ox.ShortOnly() beside ox.Short. Its name is then only the key of the
// flag, and ox refuses --name.
type Spec struct {
	// Usage says what the applet does in one line, in the words of hail,
	// such as "concatenate files to the standard output" (D53).
	Usage string
	// Operands names the operands in the help, such as "[FILE]...".
	Operands string
	// Flags holds the flags, built with ox.Flags(). --help and --version
	// are added to them.
	Flags *ox.FlagSet
	// Status is the status of a usage error. Zero means 1. ls, sort and
	// grep use 2, and env, nice and timeout use 125.
	Status int
	// StopAtOperand ends the flags at the first operand, as for env, nice
	// and timeout. POSIXLY_CORRECT in the environment ends them there for
	// every applet, as for getopt_long of glibc.
	StopAtOperand bool
	// NoHelp leaves out --help and --version, for an applet that takes them
	// only as its sole argument, such as true, or never.
	NoHelp bool
	// LongOptions holds the long names in the order of the table of long
	// options of the reference, where it differs from the order of Flags.
	// getopt_long lists the names of an ambiguous abbreviation in that
	// order: "option '--show' is ambiguous; possibilities:
	// '--show-nonprinting' '--show-ends' '--show-tabs' '--show-all'".
	// The order of Flags is the order of the help of the reference.
	LongOptions []string
	// HelpShort and VersionShort give --help and --version a short name,
	// such as "h" and "V" for a program of util-linux.
	HelpShort, VersionShort string
	// Argp reads the arguments as argp of glibc does, for the programs
	// of GNU inetutils: -? is --help, -V is --version, --usage prints
	// the line of usage, and a usage error has the status 64 and points
	// to --help and --usage. --version has no -V when Flags has a flag -V
	// of its own, as for cpio.
	Argp bool
	// Synopsis is a line that a usage error writes before the line that
	// points to --help, as GNU grep writes "Usage: grep [OPTION]...
	// PATTERNS [FILE]...". It has no newline at its end.
	Synopsis string
	// Hint is the line that a usage error writes in place of the line
	// that points to --help, such as "Try `wget --help' for more
	// options." of GNU Wget. It has no newline at its end.
	Hint string
}

// stopError stops a parse after --help or --version, which the GNU
// programs act on as soon as getopt returns them.
type stopError struct {
	help bool
}

func (e *stopError) Error() string {
	if e.help {
		return "help"
	}
	return "version"
}

// Parse reads the arguments of inv with ox, as the reference reads them
// with getopt_long. It returns the operands. ok is false when the applet
// must return res at once: after --help and --version, which write to the
// standard output and give the status 0, and after a usage error, which it
// writes as the reference writes it.
func (inv *Invocation) Parse(s Spec) (operands []string, res Result, ok bool) {
	flags := s.Flags
	if flags == nil {
		flags = ox.Flags()
	}
	inv.synopsis = s.Synopsis
	inv.hint = s.Hint
	if s.Argp {
		inv.argp = true
		if s.Status == 0 {
			s.Status = 64
		}
		s.HelpShort, s.VersionShort = "?", "V"
		if slices.ContainsFunc(flags.Flags, func(f *ox.Flag) bool { return f.Short == "V" }) {
			s.VersionShort = ""
		}
		flags = flags.Hook("usage", "show a short line of usage and exit", func(*ox.Context) error {
			_, _ = fmt.Fprintf(inv.Stdout, "Usage: %s [OPTION...] %s\n", base(inv.Name()), s.Operands)
			return &Stop{Status: 0}
		})
	}
	if !s.NoHelp {
		var helpOpts, versionOpts []ox.Option
		if s.HelpShort != "" {
			helpOpts = append(helpOpts, ox.Short(s.HelpShort))
		}
		if s.VersionShort != "" {
			versionOpts = append(versionOpts, ox.Short(s.VersionShort))
		}
		flags = flags.
			Hook("help", "show this help and exit", func(*ox.Context) error {
				return &stopError{help: true}
			}, helpOpts...).
			Hook("version", "show the version and exit", func(*ox.Context) error {
				return &stopError{}
			}, versionOpts...)
	}
	opts := []ox.Option{
		ox.Usage(base(inv.Name()), s.Usage),
		ox.Getopt(),
		ox.Abbrev(),
		ox.Args(inv.Args[1:]...),
		ox.Pipe(inv.Stdin, inv.Stdout, inv.Stderr),
		ox.Exec(func(_ context.Context, args []string) error {
			operands = args
			return nil
		}),
		flags,
	}
	if s.Operands != "" {
		opts = append(opts, ox.Spec("[OPTION]... "+s.Operands))
	}
	if _, set := inv.Env.Lookup("POSIXLY_CORRECT"); set || s.StopAtOperand {
		opts = append(opts, ox.StopAtArg())
	}
	err := ox.RunError(context.Background(), opts...)
	var stop *stopError
	switch {
	case err == nil:
		return operands, Result{}, true
	case errors.As(err, &stop) && stop.help:
		inv.writeHelp(opts)
		return nil, Exit(0), false
	case errors.As(err, &stop):
		inv.WriteVersion()
		return nil, Exit(0), false
	}
	var halt *Stop
	if errors.As(err, &halt) {
		if halt.Usage {
			return nil, inv.usage(halt.Status), false
		}
		return nil, Exit(halt.Status), false
	}
	status := s.Status
	if status == 0 {
		status = 1
	}
	// getopt_long names the program as argv[0] gives it.
	_, _ = fmt.Fprintf(inv.Stderr, "%s: %s\n", inv.Name(), inv.getoptText(err, s.LongOptions))
	return nil, inv.usage(status), false
}

// writeHelp writes the help that ox makes from the options opts.
func (inv *Invocation) writeHelp(opts []ox.Option) {
	c, err := ox.NewContext(opts...)
	if err != nil {
		inv.Errorf("%v", err)
		return
	}
	_, _ = c.Root.HelpContext(c).WriteTo(inv.Stdout)
}

// getoptText returns the message of getopt_long of glibc for the error err
// of ox, such as "invalid option -- 'z'". order is the order of the long
// names for an ambiguous abbreviation (Spec.LongOptions).
func (inv *Invocation) getoptText(err error, order []string) string {
	var fe *ox.FlagError
	if !errors.As(err, &fe) {
		return err.Error()
	}
	long := strings.HasPrefix(fe.Arg, "--")
	// getopt_long names a long flag by its whole name, after an
	// abbreviation too, when it found the flag.
	name := fe.Arg
	if long && fe.Flag != nil {
		name = "--" + matchedName(fe.Flag, strings.TrimPrefix(fe.Arg, "--"), order)
	}
	letter := strings.TrimLeft(fe.Arg, "-+")
	switch {
	case errors.Is(fe.Kind, ox.ErrUnknownFlag) && long:
		return fmt.Sprintf("unrecognized option '%s'", inv.word(fe.Arg))
	case errors.Is(fe.Kind, ox.ErrUnknownFlag):
		return fmt.Sprintf("invalid option -- '%s'", letter)
	case errors.Is(fe.Kind, ox.ErrMissingArgument) && long:
		return fmt.Sprintf("option '%s' requires an argument", name)
	case errors.Is(fe.Kind, ox.ErrMissingArgument):
		return fmt.Sprintf("option requires an argument -- '%s'", letter)
	case errors.Is(fe.Kind, ox.ErrUnexpectedArgument):
		return fmt.Sprintf("option '%s' doesn't allow an argument", name)
	case errors.Is(fe.Kind, ox.ErrAmbiguousFlag):
		var b strings.Builder
		fmt.Fprintf(&b, "option '%s' is ambiguous; possibilities:", inv.word(fe.Arg))
		names := slices.Clone(fe.Matches)
		slices.SortStableFunc(names, func(a, b string) int {
			return cmp.Compare(rank(order, a), rank(order, b))
		})
		for _, n := range names {
			fmt.Fprintf(&b, " '%s'", n)
		}
		return b.String()
	}
	return err.Error()
}

// matchedName returns the long name of the flag f that getopt_long names
// for the argument arg, such as "sh" for --sh or --s when sh is an alias of
// bourne-shell. It is arg when arg is a whole name of f. For an
// abbreviation, it is the first name of f that starts with arg, in the
// order order (Spec.LongOptions), and then in the order of the name and the
// aliases of f.
func matchedName(f *ox.Flag, arg string, order []string) string {
	names := []string{f.Name}
	for _, a := range f.Aliases {
		if len(a) > 1 {
			names = append(names, a)
		}
	}
	if slices.Contains(names, arg) {
		return arg
	}
	names = slices.DeleteFunc(names, func(n string) bool {
		return !strings.HasPrefix(n, arg)
	})
	if len(names) == 0 {
		return f.Name
	}
	slices.SortStableFunc(names, func(a, b string) int {
		return cmp.Compare(rank(order, a), rank(order, b))
	})
	return names[0]
}

// rank returns the place of the long flag name, such as "--show-all", in
// the order order, or the length of order when it is not there.
func rank(order []string, name string) int {
	if i := slices.Index(order, strings.TrimPrefix(name, "--")); i >= 0 {
		return i
	}
	return len(order)
}

// word returns the argument that holds the long flag flag, as the user wrote
// it, such as "--foo=bar" for "--foo". getopt_long names the whole word.
func (inv *Invocation) word(flag string) string {
	for _, a := range inv.Args[1:] {
		if a == "--" {
			break
		}
		if a == flag || strings.HasPrefix(a, flag+"=") {
			return a
		}
	}
	return flag
}

// WriteVersion writes the version of the applet (D53). Under its own
// name, the first line is the line of the reference, such as "cat (GNU
// coreutils) 9.13", because some scripts look for "GNU" there, and the
// next line names hail. Run in another way, it names hail first, and then
// the reference.
func (inv *Invocation) WriteVersion() {
	info := Known(inv.Applet)
	var b strings.Builder
	if inv.Direct && info.Line != "" {
		fmt.Fprintf(&b, "%s\n", info.Line)
		fmt.Fprintf(&b, "This %s is an applet of hail %s, under the MIT license.\n", inv.Applet, Version())
	} else {
		fmt.Fprintf(&b, "hail %s, applet %s\n", Version(), inv.Applet)
		switch {
		case info.Commit != "":
			fmt.Fprintf(&b, "It follows %s %s at commit %s.\n", info.Program, info.Release, info.Commit)
		case info.Program != "":
			fmt.Fprintf(&b, "It follows %s %s.\n", info.Program, info.Release)
		}
	}
	_, _ = io.WriteString(inv.Stdout, b.String())
}
