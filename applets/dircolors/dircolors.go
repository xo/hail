// Package dircolors is the applet dircolors, which follows dircolors of GNU
// coreutils (D47, D51). It writes the shell code that sets LS_COLORS, from
// a file of rules or from the database in [colordb.Database].
package dircolors

import (
	"bufio"
	"context"
	"io"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/colordb"
	"github.com/xo/hail/pattern"
	"github.com/xo/ox"
)

// Dircolors is the applet dircolors.
var Dircolors = &applet.Command{Name: "dircolors", Run: run}

// shell is a syntax of the output.
type shell int

// The syntaxes of the output.
const (
	shellNone shell = iota
	shellBourne
	shellC
)

// options holds what the flags of dircolors ask for.
type options struct {
	shell    shell
	database bool
	lsColors bool
}

// keywords maps the keywords of the rules for kinds of files to the keys
// of LS_COLORS.
var keywords = map[string]string{
	"NORMAL": "no", "NORM": "no", "FILE": "fi", "RESET": "rs", "DIR": "di",
	"LNK": "ln", "LINK": "ln", "SYMLINK": "ln", "ORPHAN": "or",
	"MISSING": "mi", "FIFO": "pi", "PIPE": "pi", "SOCK": "so", "BLK": "bd",
	"BLOCK": "bd", "CHR": "cd", "CHAR": "cd", "DOOR": "do", "EXEC": "ex",
	"LEFT": "lc", "LEFTCODE": "lc", "RIGHT": "rc", "RIGHTCODE": "rc",
	"END": "ec", "ENDCODE": "ec", "SUID": "su", "SETUID": "su", "SGID": "sg",
	"SETGID": "sg", "STICKY": "st", "OTHER_WRITABLE": "ow", "OWR": "ow",
	"STICKY_OTHER_WRITABLE": "tw", "OWT": "tw", "CAPABILITY": "ca",
	"MULTIHARDLINK": "mh", "CLRTOEOL": "cl",
}

// ignored are the keywords of the dircolors of Slackware, which dircolors
// reads and ignores.
var ignored = map[string]bool{"COLOR": true, "OPTIONS": true, "EIGHTBIT": true}

// run runs dircolors.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	var o options
	set := func(s shell) func(*ox.Context) {
		return func(*ox.Context) { o.shell = s }
	}
	files, res, ok := inv.Parse(applet.Spec{
		Usage:    "write the shell code that sets LS_COLORS",
		Operands: "[FILE]",
		LongOptions: []string{"bourne-shell", "sh", "csh", "c-shell", "print-database",
			"print-ls-colors", "help", "version"},
		Flags: ox.Flags().
			Hook("bourne-shell", "write the code for a Bourne shell", set(shellBourne), ox.Short("b"), ox.Aliases("sh")).
			Hook("csh", "write the code for a C shell", set(shellC), ox.Short("c"), ox.Aliases("c-shell")).
			Bool("print-database", "write the database of colors that dircolors holds", ox.Short("p"), ox.Bind(&o.database)).
			Bool("print-ls-colors", "write each color of LS_COLORS in its own color", ox.Bind(&o.lsColors)),
	})
	if !ok {
		return res
	}
	switch {
	case o.database && o.lsColors:
		return inv.Usage(1, "options --print-database and --print-ls-colors are mutually exclusive")
	case (o.database || o.lsColors) && o.shell != shellNone:
		return inv.Usage(1, "the options to output non shell syntax,\nand to select a shell syntax are mutually exclusive")
	case o.database && len(files) > 0:
		inv.Errorf("extra operand %s", inv.Quote(files[0]))
		_, _ = io.WriteString(inv.Stderr, "file operands cannot be combined with --print-database (-p)\n")
		return inv.Usage(1, "")
	case len(files) > 1:
		return inv.Usage(1, "extra operand %s", inv.Quote(files[1]))
	}
	out := bufio.NewWriter(inv.Stdout)
	if o.database {
		_, _ = out.WriteString(colordb.Database)
		if err := out.Flush(); err != nil {
			return inv.WriteError(err)
		}
		return applet.Exit(0)
	}
	if !o.lsColors && o.shell == shellNone {
		o.shell = guessShell(inv.Env.Get("SHELL"))
		if o.shell == shellNone {
			inv.Errorf("no SHELL environment variable, and no shell type option given")
			return applet.Exit(1)
		}
	}
	text, name := colordb.Database, ""
	if len(files) == 1 {
		name = files[0]
		var err error
		if text, err = read(inv, name); err != nil {
			return applet.Exit(1)
		}
	}
	term := inv.Env.Get("TERM")
	if term == "" {
		term = "none"
	}
	p := &parser{inv: inv, name: name, term: term, colorterm: inv.Env.Get("COLORTERM")}
	entries, ok := p.parse(ctx, text)
	if ctx.Err() != nil {
		return applet.Canceled(ctx)
	}
	if !ok {
		return applet.Exit(1)
	}
	switch {
	case o.lsColors:
		for _, e := range entries {
			_, _ = out.WriteString("\x1b[" + e.value + "m" + e.key + "\t" + e.value + "\x1b[0m\n")
		}
	case o.shell == shellC:
		_, _ = out.WriteString("setenv LS_COLORS '" + join(entries, true) + "'\n")
	default:
		_, _ = out.WriteString("LS_COLORS='" + join(entries, false) + "';\nexport LS_COLORS\n")
	}
	if err := out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(0)
}

// guessShell returns the syntax of the shell at the path sh: the C shell
// for csh and tcsh, and the Bourne shell for any other name. It returns
// shellNone when sh is empty.
func guessShell(sh string) shell {
	if sh == "" {
		return shellNone
	}
	if i := strings.LastIndexByte(sh, '/'); i >= 0 {
		sh = sh[i+1:]
	}
	if sh == "csh" || sh == "tcsh" {
		return shellC
	}
	return shellBourne
}

// read returns the text of the file name, or of the standard input for -.
// It writes the error of a file that it cannot read.
func read(inv *applet.Invocation, name string) (string, error) {
	var r io.Reader = inv.Stdin
	if name != "-" {
		f, err := inv.Open(name)
		if err != nil {
			inv.Errorf("%s: %s", inv.QuoteFile(name), applet.ErrorText(err))
			return "", err
		}
		defer f.Close()
		r = f
	}
	if r == nil {
		r = strings.NewReader("")
	}
	b, err := io.ReadAll(r)
	if err != nil {
		inv.Errorf("%s: read error: %s", inv.QuoteFile(name), applet.ErrorText(err))
		return "", err
	}
	return string(b), nil
}

// entry is one key of LS_COLORS and its value.
type entry struct {
	key, value string
}

// state says whether the rules after the last lines of TERM and COLORTERM
// apply.
type state int

// The states of a parse.
const (
	// stateGlobal is the state before the first TERM line. The rules
	// apply, and a keyword that dircolors does not know is ignored.
	stateGlobal state = iota
	// stateNo follows TERM lines that do not match. The rules do not
	// apply.
	stateNo
	// stateYes follows TERM lines of which one matches. The rules apply,
	// and a keyword that dircolors does not know is an error.
	stateYes
)

// parser reads the rules of dircolors.
type parser struct {
	inv *applet.Invocation
	// name is the name of the file, for the messages.
	name string
	// term and colorterm are the values of TERM and COLORTERM that the
	// TERM and COLORTERM lines match.
	term, colorterm string
}

// parse reads the rules in text. It returns false after it wrote an error.
func (p *parser) parse(ctx context.Context, text string) ([]entry, bool) {
	var entries []entry
	ok, st, inTerm, n := true, stateGlobal, false, 0
	for line := range strings.Lines(text) {
		n++
		if n%1024 == 0 && ctx.Err() != nil {
			return nil, false
		}
		keyword, value, empty := split(line)
		switch {
		case empty:
			continue
		case value == "":
			p.inv.Errorf("%s:%d: invalid line;  missing second token", p.inv.QuoteFile(p.name), n)
			ok = false
			continue
		}
		upper := strings.ToUpper(keyword)
		if upper == "TERM" || upper == "COLORTERM" {
			if !inTerm {
				st, inTerm = stateNo, true
			}
			s := p.term
			if upper == "COLORTERM" {
				s = p.colorterm
			}
			if pattern.Match(value, s, 0) {
				st = stateYes
			}
			continue
		}
		inTerm = false
		if st == stateNo {
			continue
		}
		switch {
		case keyword[0] == '.':
			entries = append(entries, entry{"*" + keyword, value})
		case keyword[0] == '*':
			entries = append(entries, entry{keyword, value})
		case ignored[upper]:
		case keywords[upper] != "":
			entries = append(entries, entry{keywords[upper], value})
		case st == stateYes:
			p.inv.Errorf("%s:%d: unrecognized keyword %s", p.inv.QuoteFile(p.name), n, p.inv.QuoteAlways(keyword))
			ok = false
		}
	}
	return entries, ok
}

// isSpace reports whether c is a space of the C locale.
func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\v' || c == '\f' || c == '\r'
}

// split returns the keyword of the line and its value. The value ends at a
// #, and a line that starts with # is a comment. empty is true for a line
// with no keyword.
func split(line string) (keyword, value string, empty bool) {
	i := 0
	for i < len(line) && isSpace(line[i]) {
		i++
	}
	if i == len(line) || line[i] == '#' {
		return "", "", true
	}
	j := i
	for j < len(line) && !isSpace(line[j]) {
		j++
	}
	keyword = line[i:j]
	for j < len(line) && isSpace(line[j]) {
		j++
	}
	value = line[j:]
	if k := strings.IndexByte(value, '#'); k >= 0 {
		value = value[:k]
	}
	k := len(value)
	for k > 0 && isSpace(value[k-1]) {
		k--
	}
	return keyword, value[:k], false
}

// join returns the entries as the value of LS_COLORS, in single quotes of
// the shell. A colon and an equals sign in a key or a value take a
// backslash. So do a backslash at the end, and a ^ that does not start a
// control character, because ls refuses them or reads the next entry as a
// part of this one. For the C shell, csh is true, and a ! leaves the quotes
// and takes a backslash, because that shell looks for its history inside
// quotes too.
func join(entries []entry, csh bool) string {
	var b strings.Builder
	quoted := func(c byte) {
		switch {
		case c == '\'':
			b.WriteString(`'\''`)
		case c == '!' && csh:
			b.WriteString(`'\!'`)
		default:
			b.WriteByte(c)
		}
	}
	esc := func(s string) {
		for i := 0; i < len(s); i++ {
			c, last := s[i], i+1 == len(s)
			switch {
			case c == '\\' && !last, c == '^' && !last && (s[i+1] == '?' || s[i+1] >= '@' && s[i+1] <= '~'):
				// An escape of two characters stays as it is.
				b.WriteByte(c)
				i++
				quoted(s[i])
			case c == '\\', c == '^', c == ':', c == '=':
				b.WriteByte('\\')
				b.WriteByte(c)
			default:
				quoted(c)
			}
		}
	}
	for _, e := range entries {
		esc(e.key)
		b.WriteByte('=')
		esc(e.value)
		b.WriteByte(':')
	}
	return b.String()
}
