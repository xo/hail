// Package tset holds the applets tset and reset, which follow the program of
// ncurses 6.6 that has both names (D47, D51, W325). tset starts the terminal,
// and reset puts it back into a sane state. Both find the type of the terminal,
// change its modes through the part Terms of the host, and write the strings of
// its terminfo entry to the standard error. The package follows progs/tset.c of
// ncurses, whose license is in LICENSE.ncurses. Parts of that file come from
// tset of 4.4BSD, whose license is in LICENSE.bsd.
package tset

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/tinfo"
	"github.com/xo/hail/applets/internal/ttyset"
	"github.com/xo/ox"
	"github.com/xo/terminfo"
)

// The applets of the package.
var (
	Tset = &applet.Command{Name: "tset", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
		return run(ctx, inv, false)
	}}
	Reset = &applet.Command{Name: "reset", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
		return run(ctx, inv, true)
	}}
)

// maxAnswers is the most answers that the question for the type of the terminal
// takes, so that an input without an end stops.
const maxAnswers = 100

// maxAnswer is the longest answer, as in ncurses.
const maxAnswer = 255

// options holds what the flags ask for.
type options struct {
	chars, window            bool
	noInit, quiet, noSet     bool
	report, commands, unable bool
	keys                     ttyset.Chars
	maps                     []mapping
}

// setter is one run of tset or reset.
type setter struct {
	options
	inv *applet.Invocation
	// reset is true for reset.
	reset bool
	term  *ttyset.Terminal
	in    *bufio.Reader
	// answers counts the answers that the user gave.
	answers int
}

// errEnd ends a run whose message is written.
var errEnd = errors.New("the run ends")

// run runs tset, or reset when reset is true.
func run(ctx context.Context, inv *applet.Invocation, reset bool) applet.Result {
	s := &setter{inv: inv, reset: reset, options: options{keys: ttyset.NoChars}}
	if len(inv.Args) > 1 {
		inv.Args = append(inv.Args[:1:1], obsolete(inv.Args[1:])...)
	}
	usage := "start the terminal: set its modes, and write the strings that start it"
	if reset {
		usage = "reset the terminal: set its modes, and write the strings that reset it"
	}
	operands, res, ok := inv.Parse(applet.Spec{Usage: usage, Operands: "[TERMINAL]", VersionShort: "V", Flags: s.flags()})
	if !ok {
		return res
	}
	if len(operands) > 1 {
		return inv.Usage(1, "")
	}
	if !s.chars && !s.window {
		s.chars, s.window = true, true
	}
	term, closer, err := ttyset.Open(inv, true)
	if err != nil {
		inv.Errorf("terminal attributes: %s", applet.ErrorText(err))
		_, _ = io.WriteString(inv.Stderr, "\n")
		return applet.Exit(ttyset.Status(err))
	}
	defer closer()
	s.term, s.in = term, bufio.NewReader(inv.Stdin)
	return s.set(ctx, operands)
}

// flags returns the flags of tset.
func (s *setter) flags() *ox.FlagSet {
	char := func(p *int) ox.Option {
		return ox.Default(func(_ *ox.Context, arg string) error {
			*p = controlChar(arg)
			return nil
		})
	}
	mapTo := func(port string) ox.Option {
		return ox.Default(func(_ *ox.Context, arg string) error {
			m, err := parseMapping(port, arg)
			if err != nil {
				s.inv.Errorf("%s", err)
				return &applet.Stop{Status: 1}
			}
			s.maps = append(s.maps, m)
			return nil
		})
	}
	return ox.Flags().
		Bool("chars", "set the control characters and the modes", ox.Short("c"), ox.ShortOnly(), ox.Bind(&s.chars)).
		Var("erase", "set the erase character to CHAR", ox.HookT, ox.Short("e"), ox.ShortOnly(), ox.Spec("CHAR"), char(&s.keys.Erase)).
		Bool("no-init", "write no strings to the terminal", ox.Short("I"), ox.ShortOnly(), ox.Bind(&s.noInit)).
		Var("intr", "set the interrupt character to CHAR", ox.HookT, ox.Short("i"), ox.ShortOnly(), ox.Spec("CHAR"), char(&s.keys.Intr)).
		Var("kill", "set the line kill character to CHAR", ox.HookT, ox.Short("k"), ox.ShortOnly(), ox.Spec("CHAR"), char(&s.keys.Kill)).
		Var("map", "take a type for a port and a speed, as in dialup>9600:vt100", ox.HookT, ox.Short("m"), ox.ShortOnly(), ox.Spec("[PORT][TEST SPEED:]TYPE"), mapTo("")).
		Bool("quiet", "write no messages about the control characters", ox.Short("Q"), ox.ShortOnly(), ox.Bind(&s.quiet)).
		Bool("query", "print the type of the terminal, and change nothing", ox.Short("q"), ox.ShortOnly(), ox.Bind(&s.noSet)).
		Bool("report", "write the type of the terminal to the standard error", ox.Short("r"), ox.ShortOnly(), ox.Bind(&s.report)).
		Bool("shell", "print the command of the shell that sets TERM", ox.Short("s"), ox.ShortOnly(), ox.Bind(&s.commands)).
		Bool("window", "give a terminal without a size the size of its type", ox.Short("w"), ox.ShortOnly(), ox.Bind(&s.window)).
		Bool("termcap", "print TERM and TERMCAP, which no terminfo database can do", ox.Short("S"), ox.ShortOnly(), ox.Bind(&s.unable)).
		Var("arpanet", "the old form of -m arpanet:TYPE", ox.HookT, ox.Short("a"), ox.ShortOnly(), ox.Spec("TYPE"), mapTo("arpanet")).
		Var("dialup", "the old form of -m dialup:TYPE", ox.HookT, ox.Short("d"), ox.ShortOnly(), ox.Spec("TYPE"), mapTo("dialup")).
		Var("plugboard", "the old form of -m plugboard:TYPE", ox.HookT, ox.Short("p"), ox.ShortOnly(), ox.Spec("TYPE"), mapTo("plugboard"))
}

// set finds the type of the terminal and sets the terminal.
func (s *setter) set(ctx context.Context, operands []string) applet.Result {
	inv, first := s.inv, s.term.Mode
	old, mode := first, first
	if s.reset {
		mode = s.term.Sane(mode)
		if !s.noSet {
			_ = s.term.Set(mode)
		}
	}
	name, ti, err := s.entry(ctx, operands)
	if err != nil {
		_ = s.term.Set(first)
		return applet.Exit(1)
	}
	if s.noSet {
		if _, err := fmt.Fprintf(inv.Stdout, "%s\n", name); err != nil {
			return inv.WriteError(err)
		}
	} else {
		if s.window {
			s.term.SetSize(ti)
		}
		if s.chars {
			mode = ttyset.Convert(ttyset.SetChars(mode, ti, s.keys), ti)
			if !s.noInit {
				var sent bool
				out := bufio.NewWriter(inv.Stderr)
				old, sent, err = s.term.Start(ctx, &ttyset.Starter{Info: ti, Out: out, Reset: s.reset}, old)
				if err != nil {
					_ = out.Flush()
					return s.failed(err, first)
				}
				if sent {
					_, _ = io.WriteString(inv.Stderr, "\r")
					s.term.Settle(ctx)
				}
			}
			if mode != old {
				_ = s.term.Set(mode)
			}
		}
		if s.report {
			fmt.Fprintf(inv.Stderr, "Terminal type is %s.\n", name)
		}
		if !s.quiet && s.term.HasMode {
			_, _ = io.WriteString(inv.Stderr, ttyset.Describe(old, mode, ti))
		}
	}
	if s.unable {
		inv.Errorf("The -S option is not supported under terminfo.")
		_ = s.term.Set(first)
		return applet.Exit(1)
	}
	if s.commands {
		if _, err := io.WriteString(inv.Stdout, shellCommand(inv.Env.Get("SHELL"), name)); err != nil {
			return inv.WriteError(err)
		}
	}
	return applet.Exit(0)
}

// failed reports the error err of the strings of the terminal, and gives it its
// first modes.
func (s *setter) failed(err error, first applet.Termios) applet.Result {
	_ = s.term.Set(first)
	var file *ttyset.FileError
	if !errors.As(err, &file) {
		return applet.Exit(1)
	}
	s.inv.Errorf("%s", file)
	_, _ = io.WriteString(s.inv.Stderr, "\n")
	return applet.Exit(ttyset.Status(file.Err))
}

// entry finds the type of the terminal and its entry. It asks the user when the
// type has no entry.
func (s *setter) entry(ctx context.Context, operands []string) (string, *terminfo.Terminfo, error) {
	var name string
	if len(operands) == 1 {
		name = operands[0]
	} else {
		name = tinfo.Term(s.inv)
		if _, ok := s.inv.Env.Lookup("TERM"); !ok && name == "" {
			name = "unknown"
		}
		name = mapped(s.maps, name, s.term.Baud())
	}
	if def, ok := strings.CutPrefix(name, "?"); ok {
		var err error
		if name, err = s.ask(ctx, def); err != nil {
			return "", nil, err
		}
	}
	for {
		ti, err := tinfo.Setup(s.inv, name, s.term.Size())
		switch {
		case err == nil:
			return name, ti, nil
		case errors.Is(err, tinfo.ErrUnknown) || errors.Is(err, tinfo.ErrGeneric):
			s.inv.Errorf("unknown terminal type %s", tinfo.Printable(name))
		case errors.Is(err, tinfo.ErrName):
			s.inv.Errorf("can't initialize terminal type %s (error -1)", tinfo.Printable(name))
		default:
			s.inv.Errorf("can't initialize terminal type %s (error 1)", tinfo.Printable(name))
		}
		if name, err = s.ask(ctx, ""); err != nil {
			return "", nil, err
		}
	}
}

// ask asks the user for the type of the terminal, with the default def when it
// is not "".
func (s *setter) ask(ctx context.Context, def string) (string, error) {
	for {
		prompt := "Terminal type? "
		if def != "" {
			prompt = fmt.Sprintf("Terminal type? [%s] ", def)
		}
		_, _ = io.WriteString(s.inv.Stderr, prompt)
		answer, err := s.line()
		if s.answers++; err != nil || ctx.Err() != nil || s.answers > maxAnswers {
			if def != "" && ctx.Err() == nil && s.answers <= maxAnswers {
				return def, nil
			}
			_, _ = io.WriteString(s.inv.Stderr, "\n")
			return "", errEnd
		}
		if answer != "" {
			return answer, nil
		}
		if def != "" {
			return def, nil
		}
	}
}

// line reads one line of the standard input, and cuts a line that is too long.
// It fails at the end of the input.
func (s *setter) line() (string, error) {
	var line []byte
	for len(line) < maxAnswer {
		c, err := s.in.ReadByte()
		switch {
		case err != nil && len(line) == 0:
			return "", err //nolint:wrapcheck // only the end counts
		case err != nil || c == '\n':
			return string(line), nil
		}
		line = append(line, c)
	}
	return string(line), nil
}

// shellCommand returns the command that sets TERM to name in the shell shell.
func shellCommand(shell, name string) string {
	if strings.HasSuffix(path.Base(shell), "csh") {
		return "set noglob;\nsetenv TERM " + name + ";\nunset noglob;\n"
	}
	return "TERM=" + name + ";\n"
}

// obsolete returns the arguments args with the forms of old versions changed to
// those of today: "-" is -q, and -e, -i and -k without a character take ^H, ^C
// and ^U.
func obsolete(args []string) []string {
	out := append([]string(nil), args...)
	for i, arg := range args {
		last := i+1 == len(args) || strings.HasPrefix(args[i+1], "-")
		switch {
		case arg == "-":
			out[i] = "-q"
		case arg == "-e" && last:
			out[i] = "-e^H"
		case arg == "-i" && last:
			out[i] = "-i^C"
		case arg == "-k" && last:
			out[i] = "-k^U"
		}
	}
	return out
}

// controlChar reads a character of -e, -i or -k: ^X for a control character, ^?
// for DEL, or one character. An empty argument is the character 0, which turns
// the function off.
func controlChar(s string) int {
	switch {
	case s == "":
		return 0
	case len(s) > 1 && s[:2] == "^?":
		return 0x7f
	case len(s) > 1 && s[0] == '^':
		return int(s[1] & 0x1f)
	}
	return int(s[0])
}
