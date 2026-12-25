package env

import (
	"strings"

	"github.com/xo/hail/applet"
)

// splitArgs replaces each -S STRING among the flags of args with the words
// of STRING, as GNU env does before it reads the rest, so that the words can
// hold flags. It stops at the first operand. With -v it writes the split
// to the standard error.
func splitArgs(inv *applet.Invocation, args []string) ([]string, applet.Result, bool) {
	out := []string{args[0]}
	debug := false
	for i := 1; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--" || a == "-" || !strings.HasPrefix(a, "-"):
			return append(out, args[i:]...), applet.Result{}, true
		case strings.HasPrefix(a, "--"):
			name, value, hasValue := strings.Cut(a[2:], "=")
			if name == "debug" {
				debug = true
			}
			if !isPrefix(name, "split-string", 1) {
				out = append(out, a)
				if !hasValue && (isPrefix(name, "unset", 1) || isPrefix(name, "chdir", 1) || isPrefix(name, "argv0", 1) || isPrefix(name, "env0-from", 1)) && i+1 < len(args) {
					i++
					out = append(out, args[i])
				}
				continue
			}
			if !hasValue {
				if i+1 == len(args) {
					out = append(out, a)
					continue
				}
				i++
				value = args[i]
			}
			words, res, ok := splitString(inv, value, debug)
			if !ok {
				return nil, res, false
			}
			out = append(out, words...)
		default:
			// A cluster of short flags. -u, -C and -a take the rest or the
			// next word, and so does -S.
			for j := 1; j < len(a); j++ {
				c := a[j]
				if c == 'v' {
					debug = true
				}
				if c != 'S' && c != 'u' && c != 'C' && c != 'a' {
					continue
				}
				value, next := a[j+1:], false
				if value == "" {
					if i+1 == len(args) {
						break
					}
					value, next = args[i+1], true
				}
				if c != 'S' {
					break
				}
				if j > 1 {
					out = append(out, a[:j])
				}
				words, res, ok := splitString(inv, value, debug)
				if !ok {
					return nil, res, false
				}
				out = append(out, words...)
				if next {
					i++
				}
				a = ""
				break
			}
			if a != "" {
				out = append(out, a)
				if c := a[len(a)-1]; (c == 'u' || c == 'C' || c == 'a') && strings.IndexAny(a[1:len(a)-1], "uCaS") < 0 && i+1 < len(args) {
					i++
					out = append(out, args[i])
				}
			}
		}
	}
	return out, applet.Result{}, true
}

// isPrefix reports whether name is an abbreviation of long of at least
// min letters.
func isPrefix(name, long string, min int) bool {
	return len(name) >= min && strings.HasPrefix(long, name)
}

// splitString splits the string s of -S into words, as GNU env does: white
// space splits, single and double quotes group, a backslash escapes, # at
// the start of a word starts a comment, \c ends the string, and ${NAME}
// gives the value of a variable.
func splitString(inv *applet.Invocation, s string, debug bool) ([]string, applet.Result, bool) {
	var words []string
	var cur strings.Builder
	inWord := false
	fail := func(format string, args ...any) ([]string, applet.Result, bool) {
		inv.Errorf(format, args...)
		return nil, applet.Exit(statusFail), false
	}
	flush := func() {
		if inWord {
			words = append(words, cur.String())
			cur.Reset()
			inWord = false
		}
	}
	quote := byte(0)
	i := 0
scan:
	for i < len(s) {
		c := s[i]
		switch {
		case quote == '\'':
			switch {
			case c == '\'':
				quote = 0
			case c == '\\' && i+1 < len(s) && (s[i+1] == '\\' || s[i+1] == '\''):
				i++
				cur.WriteByte(s[i])
			default:
				cur.WriteByte(c)
			}
			i++
			continue
		case quote == 0 && strings.IndexByte(" \t\n\v\f\r", c) >= 0:
			flush()
			i++
			continue
		case quote == 0 && c == '#' && !inWord:
			break scan
		case quote == 0 && c == '\'':
			quote, inWord = '\'', true
			i++
			continue
		case c == '"':
			if quote == '"' {
				quote = 0
			} else {
				quote = '"'
			}
			inWord = true
			i++
			continue
		case c == '$':
			if !strings.HasPrefix(s[i:], "${") {
				return fail("only ${VARNAME} expansion is supported, error at: %s", inv.Quote(s[i:]))
			}
			end := strings.IndexByte(s[i:], '}')
			name := ""
			if end > 0 {
				name = s[i+2 : i+end]
			}
			if end < 0 || !validName(name) {
				return fail("only ${VARNAME} expansion is supported, error at: %s", inv.Quote(s[i:]))
			}
			cur.WriteString(inv.Env.Get(name))
			inWord = true
			i += end + 1
			continue
		case c == '\\':
			if i+1 == len(s) {
				return fail("invalid backslash at end of string in -S")
			}
			e := s[i+1]
			switch e {
			case 'c':
				if quote == '"' {
					return fail("%s must not appear in double-quoted -S string", inv.Quote(`\c`))
				}
				break scan
			case '_':
				if quote == '"' {
					cur.WriteByte(' ')
				} else {
					flush()
				}
			case 'f':
				cur.WriteByte('\f')
			case 'n':
				cur.WriteByte('\n')
			case 'r':
				cur.WriteByte('\r')
			case 't':
				cur.WriteByte('\t')
			case 'v':
				cur.WriteByte('\v')
			case '\\', '\'', '"', '#', '$':
				cur.WriteByte(e)
			default:
				return fail("invalid sequence '\\%c' in -S", e)
			}
			if e != '_' || quote == '"' {
				inWord = true
			}
			i += 2
			continue
		}
		cur.WriteByte(c)
		inWord = true
		i++
	}
	if quote != 0 {
		return fail("no terminating quote in -S string")
	}
	flush()
	if debug {
		_, _ = inv.Stderr.Write([]byte("split -S:  " + inv.Quote(s) + "\n"))
		for k, w := range words {
			lead := " into:     "
			if k > 0 {
				lead = "     &     "
			}
			_, _ = inv.Stderr.Write([]byte(lead + inv.Quote(w) + "\n"))
		}
	}
	return words, applet.Result{}, true
}

// validName reports whether name is the name of a variable: a letter or _,
// and then letters, digits and _.
func validName(name string) bool {
	if name == "" {
		return false
	}
	for i, c := range name {
		if !(c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || i > 0 && c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}
