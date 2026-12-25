package quotestyle

import (
	"fmt"
	"slices"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/argmatch"
	"github.com/xo/ox"
)

// FromEnv returns a quoter in the style of the variable QUOTING_STYLE, or
// in shell-escape. It warns when the value of the variable is not valid,
// even empty.
func FromEnv(inv *applet.Invocation) *Quoter {
	q := &Quoter{Style: ShellEscape, UTF8: inv.UTF8()}
	if v, ok := inv.Env.Lookup("QUOTING_STYLE"); ok {
		if i := argmatch.Match(v, Words, nil); i >= 0 {
			q.Style = Style(i)
		} else {
			inv.Errorf("ignoring invalid value of environment variable QUOTING_STYLE: %s", inv.Quote(v))
		}
	}
	return q
}

// Output returns the quoter of the names that a program such as wc or
// realpath writes to its standard output. On a terminal it is that of
// [FromEnv], so that a name cannot send a sequence to the terminal. For
// another output, and when nul is true because each line ends with NUL, the
// style is literal.
func Output(inv *applet.Invocation, nul bool) *Quoter {
	if nul || !inv.IsTerminal(1) {
		return &Quoter{Style: Literal, UTF8: inv.UTF8()}
	}
	return FromEnv(inv)
}

// Name returns the name s in the style of q.
func (q *Quoter) Name(s string) string {
	if q.Style == Literal && !q.QMark && !q.Newline {
		return s
	}
	t, _ := q.Quote(s)
	return t
}

// Flag returns the hook of the flag --quoting-style of env and printenv,
// which sets *q to a quoter in the style of its value. A value that is not
// valid ends the program with the status 1.
func Flag(inv *applet.Invocation, q **Quoter) func(*ox.Context, string) error {
	return func(_ *ox.Context, v string) error {
		i := argmatch.Match(v, Words, nil)
		if i < 0 {
			return argmatch.Fail(inv, 1, "--quoting-style", v, i, Words, nil)
		}
		*q = &Quoter{Style: Style(i), UTF8: inv.UTF8()}
		return nil
	}
}

// Variable returns the variable kv, "NAME=VALUE", with its name and its
// value each in the style of q.
func (q *Quoter) Variable(kv string) string {
	name, value, ok := strings.Cut(kv, "=")
	if !ok {
		return q.Name(kv)
	}
	return q.Name(name) + "=" + q.Name(value)
}

// Terminal returns the name s for the descriptor fd. On a terminal, a name
// that holds a byte that does not print comes back in the style escape, so
// that it cannot send a sequence to the terminal or look like two names. Any
// other name, and any other descriptor, gets s as it is.
func Terminal(inv *applet.Invocation, fd int, s string) string {
	t := inv.QuoteEscape(s)
	if t == strings.ReplaceAll(s, `\`, `\\`) || !inv.IsTerminal(fd) {
		return s
	}
	return t
}

// Errorf writes a message as [applet.Invocation.Errorf] does, with each
// string of args as [Terminal] returns it for the standard error.
func Errorf(inv *applet.Invocation, format string, args ...any) {
	inv.Errorf(format, terminalArgs(inv, args)...)
}

// Message returns the message that format and args give, with each string of
// args as [Terminal] returns it for the standard error.
func Message(inv *applet.Invocation, format string, args ...any) string {
	return fmt.Sprintf(format, terminalArgs(inv, args)...)
}

// terminalArgs returns a copy of args with each string as [Terminal] returns
// it for the standard error.
func terminalArgs(inv *applet.Invocation, args []any) []any {
	out := slices.Clone(args)
	for i, a := range out {
		if s, ok := a.(string); ok {
			out[i] = Terminal(inv, 2, s)
		}
	}
	return out
}
