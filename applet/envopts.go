package applet

import (
	"errors"
	"strings"
)

// Some references read options from a variable before their command line,
// such as BZIP2, GZIP, XZ_OPT and TAR_OPTIONS. Each splits the value in its
// own way. The helpers here split a value, and EnvArgs puts the words
// before the command line.

// ErrQuote is the error of a value with a quote that is not closed.
var ErrQuote = errors.New("missing closing quote")

// Fields splits the value v of a variable of options at each run of
// blanks, as bzip2 and xz split BZIP2, BZIP and XZ_OPT: a space, a tab, a
// newline, a vertical tab, a form feed or a carriage return. A quote is an
// ordinary character.
func Fields(v string) []string {
	return strings.FieldsFunc(v, func(r rune) bool {
		switch r {
		case ' ', '\t', '\n', '\v', '\f', '\r':
			return true
		}
		return false
	})
}

// ShellWords splits the value v of a variable of options as GNU tar splits
// TAR_OPTIONS: at blanks, where a backslash keeps the next character, text
// in single quotes is kept as it is, and text in double quotes is kept
// with a backslash that keeps a quote, a backslash or a newline. It
// expands no variable, and # starts no comment. It fails with ErrQuote
// when a quote is not closed.
func ShellWords(v string) ([]string, error) {
	var words []string
	var w strings.Builder
	in := false
	for i := 0; i < len(v); i++ {
		c := v[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n':
			if in {
				words = append(words, w.String())
				w.Reset()
				in = false
			}
			continue
		case c == '\\':
			if i+1 < len(v) {
				i++
				w.WriteByte(v[i])
			}
		case c == '\'':
			end := strings.IndexByte(v[i+1:], '\'')
			if end < 0 {
				return nil, ErrQuote
			}
			w.WriteString(v[i+1 : i+1+end])
			i += end + 1
		case c == '"':
			closed := false
			for i++; i < len(v); i++ {
				if v[i] == '"' {
					closed = true
					break
				}
				if v[i] == '\\' && i+1 < len(v) && strings.IndexByte("\"\\\n$`", v[i+1]) >= 0 {
					i++
				}
				w.WriteByte(v[i])
			}
			if !closed {
				return nil, ErrQuote
			}
		default:
			w.WriteByte(c)
		}
		in = true
	}
	if in {
		words = append(words, w.String())
	}
	return words, nil
}

// EnvArgs returns the arguments of inv with the words of the variables
// names before the command line, after Args[0], in the order of names.
// split splits the value of each variable that is set.
func (inv *Invocation) EnvArgs(split func(string) ([]string, error), names ...string) ([]string, error) {
	args := []string{inv.Name()}
	for _, name := range names {
		v, ok := inv.Env.Lookup(name)
		if !ok {
			continue
		}
		words, err := split(v)
		if err != nil {
			return nil, err
		}
		args = append(args, words...)
	}
	if len(inv.Args) > 1 {
		args = append(args, inv.Args[1:]...)
	}
	return args, nil
}
