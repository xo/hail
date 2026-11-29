package interp

// This file follows set.rs and unset.rs of brush-builtins, for unset and
// set. builtin_declare.go holds declare, typeset, local, export and
// readonly.

import (
	"errors"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/expand"
)

// usageError prints the message of an option that a builtin does not take,
// and its usage, and returns status 2.
func (s *Shell) usageError(name, opt, usage string) int {
	s.markFatal(fatalUsage)
	s.errorf("%s: %s: invalid option", name, opt)
	_, _ = s.files.writer(2).Write([]byte(name + ": usage: " + usage + "\n"))
	return 2
}

// unsupportedOption reports an option of a builtin that hail takes and does
// not support, such as set -r, and returns status 1.
func (s *Shell) unsupportedOption(name, opt string) (int, error) {
	s.errorf("%s: %s: hail does not support this option yet", name, opt)
	return 1, nil
}

// parseFlags reads the options of a builtin from args, which hold the
// arguments after the name. allowed holds the letters that it takes. It
// returns the letters found, the arguments after the options, and the
// first option that it does not take.
func parseFlags(args []string, allowed string) (map[byte]bool, []string, string) {
	flags := make(map[byte]bool)
	for len(args) > 0 {
		a := args[0]
		if a == "--" {
			return flags, args[1:], ""
		}
		if len(a) < 2 || a[0] != '-' {
			break
		}
		for i := 1; i < len(a); i++ {
			if strings.IndexByte(allowed, a[i]) < 0 {
				return nil, nil, "-" + string(a[i])
			}
			flags[a[i]] = true
		}
		args = args[1:]
	}
	return flags, args, ""
}

// builtinUnset is unset.
func builtinUnset(s *Shell, args []string) (int, error) {
	flags, rest, bad := parseFlags(args[1:], "fvn")
	if bad != "" {
		return s.usageError("unset", bad, "unset [-f] [-v] [-n] [name ...]"), nil
	}
	if flags['f'] && flags['v'] {
		s.errorf("unset: cannot simultaneously unset a function and a variable")
		return 1, nil
	}
	status := 0
	for _, name := range rest {
		if flags['f'] {
			if fn := s.funcs[name]; fn != nil && fn.readonly {
				s.errorf("unset: %s: cannot unset: readonly function", name)
				status = 1
				continue
			}
			delete(s.funcs, name)
			continue
		}
		if base, index, ok := s.refElement(name); ok && !flags['n'] && validName(name) {
			// unset through a reference to an element unsets the element.
			if st, err := s.unsetElement(base, index); st != 0 || err != nil {
				if err != nil {
					return 1, err
				}
				status = st
			}
			continue
		}
		if base, index, ok := splitSubscript(name); ok && !flags['f'] {
			if st, err := s.unsetElement(base, index); st != 0 || err != nil {
				if err != nil {
					return 1, err
				}
				status = st
			}
			continue
		}
		if name == "BASH_SOURCE" || name == "BASH_LINENO" || name == "BASH_ARGV" || name == "BASH_ARGC" {
			// The shell keeps these arrays, and unset leaves them, as in
			// bash.
			continue
		}
		if !validName(name) {
			if !flags['v'] {
				// unset with no -v takes a name that no variable can have
				// for the name of a function, such as [.
				if fn := s.funcs[name]; fn != nil && fn.readonly {
					s.errorf("unset: %s: cannot unset: readonly function", name)
					status = 1
					continue
				}
				delete(s.funcs, name)
				continue
			}
			s.markFatal(fatalAssign)
			s.errorf("unset: `%s': not a valid identifier", name)
			status = 1
			continue
		}
		if s.vars.lookupRaw(name) == nil && !flags['v'] {
			if fn := s.funcs[name]; fn != nil && fn.readonly {
				s.errorf("unset: %s: cannot unset: readonly function", name)
				status = 1
				continue
			}
			delete(s.funcs, name)
			continue
		}
		unset := s.vars.unset
		if flags['n'] {
			if v := s.vars.lookupRaw(name); v != nil && !v.nameref {
				// unset -n leaves a variable that is no name reference.
				continue
			}
			unset = s.vars.unsetRaw
		}
		if err := unset(name); err != nil {
			s.markFatal(fatalAssign)
			s.errorf("unset: %s: cannot unset: readonly variable", name)
			status = 1
		} else if name == "IGNOREEOF" {
			// With no IGNOREEOF, ignoreeof is off, as in bash.
			s.opts.set["ignoreeof"] = false
		}
	}
	return status, nil
}

// splitSubscript splits name[index] into the name and the index.
func splitSubscript(s string) (string, string, bool) {
	i := strings.IndexByte(s, '[')
	if i <= 0 || !strings.HasSuffix(s, "]") || !validName(s[:i]) {
		return "", "", false
	}
	return s[:i], s[i+1 : len(s)-1], true
}

// unsetElement unsets the element name[index]. The index @ or * removes
// every element, and keeps the variable. An element of a scalar is the
// scalar itself at the index 0.
func (s *Shell) unsetElement(name, index string) (int, error) {
	v := s.vars.lookup(name)
	if v == nil {
		return 0, nil
	}
	if v.readonly {
		s.markFatal(fatalAssign)
		s.errorf("unset: %s: cannot unset: readonly variable", name)
		return 1, nil
	}
	if (index == "@" || index == "*") && v.kind != expand.Associative {
		if v.kind == expand.Scalar {
			return 0, s.vars.unset(name)
		}
		v.clear()
		return 0, nil
	}
	key, err := s.elementKey(v, name, index)
	if err != nil {
		var bad *badSubscript
		if errors.As(err, &bad) {
			s.errorf("unset: [%s]: bad array subscript", index)
			return 1, nil
		}
		return 1, s.expandFailed(err)
	}
	switch v.kind {
	case expand.Associative:
		v.assoc.unset(key)
	case expand.Indexed:
		i, _ := strconv.ParseInt(key, 10, 64)
		v.idx.unset(i)
	default:
		if key == "0" {
			return 0, s.vars.unset(name)
		}
	}
	return 0, nil
}

// setQuote quotes a value as set prints it, as bash does: as it is when it
// holds no character that is special to the shell, as \' when it is one
// single quote, in single quotes, or as an ANSI-C quote when it holds a
// control character.
func setQuote(v string) string {
	switch {
	case hasControl(v):
		return ansiQuote(v)
	case v == "'":
		return `\'`
	case !hasShellMeta(v):
		return v
	}
	return "'" + strings.ReplaceAll(v, "'", `'\''`) + "'"
}

// hasShellMeta reports whether v holds a character that is special to the
// shell, as sh_contains_shell_metas of bash does. A tilde is special at the
// start and after "=" or ":", and "#" at the start.
func hasShellMeta(v string) bool {
	for i := 0; i < len(v); i++ {
		switch c := v[i]; c {
		case ' ', '\t', '\n', '\'', '"', '\\', '|', '&', ';', '(', ')', '<', '>', '!', '{', '}', '*', '[', '?', ']', '^', '$', '`':
			return true
		case '~':
			if i == 0 || v[i-1] == '=' || v[i-1] == ':' {
				return true
			}
		case '#':
			if i == 0 {
				return true
			}
		}
	}
	return false
}

// hasControl reports whether v holds a control character.
func hasControl(v string) bool {
	for i := 0; i < len(v); i++ {
		if v[i] < 0x20 || v[i] == 0x7f {
			return true
		}
	}
	return false
}

// ansiQuote quotes v as $'...'.
func ansiQuote(v string) string {
	var b strings.Builder
	b.WriteString("$'")
	for i := 0; i < len(v); i++ {
		c := v[i]
		switch c {
		case '\a':
			b.WriteString(`\a`)
		case '\b':
			b.WriteString(`\b`)
		case 0x1b:
			b.WriteString(`\E`)
		case '\f':
			b.WriteString(`\f`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		case '\v':
			b.WriteString(`\v`)
		case '\\':
			b.WriteString(`\\`)
		case '\'':
			b.WriteString(`\'`)
		default:
			if c < 0x20 || c == 0x7f {
				b.WriteString(`\` + string('0'+c>>6) + string('0'+c>>3&7) + string('0'+c&7))
				continue
			}
			b.WriteByte(c)
		}
	}
	b.WriteByte('\'')
	return b.String()
}

// setUsage is the usage of set.
const setUsage = "set [-abefhkmnptuvxBCEHPT] [-o option-name] [--] [-] [arg ...]"

// builtinSet is set. It follows set_builtin of bash: a first pass rejects a
// letter that set does not take before any option changes, and a second
// pass applies the options in order.
func builtinSet(s *Shell, args []string) (int, error) {
	args = args[1:]
	if len(args) == 0 {
		return s.printSet()
	}
	if bad := checkSetFlags(args); bad != "" {
		return s.usageError("set", bad, setUsage), nil
	}
	assign := false
	i := 0
loop:
	for i < len(args) {
		a := args[i]
		switch {
		case a == "--":
			i, assign = i+1, true
			break loop
		case a == "-":
			// set - turns off -x and -v, and ends the options.
			_ = s.SetOption("xtrace", false)
			_ = s.SetOption("verbose", false)
			i++
			break loop
		case a == "" || a[0] != '-' && a[0] != '+':
			break loop
		}
		on := a[0] == '-'
		for j := 1; j < len(a); j++ {
			c := a[j]
			switch c {
			case 'o':
				// -o with no name, or with a word that looks like an
				// option, lists the options.
				if i+1 >= len(args) || args[i+1] == "" || args[i+1][0] == '-' || args[i+1][0] == '+' {
					if _, err := s.printOptions(on); err != nil {
						return 1, err
					}
					continue
				}
				i++
				if err := s.SetOption(args[i], on); err != nil {
					s.errorf("set: %s: invalid option name", args[i])
					return 2, nil
				}
			case 'r':
				// hail refuses the restricted mode rather than run without
				// its restrictions.
				return s.unsupportedOption("set", string(a[0])+"r")
			case 'i':
				return s.usageError("set", string(a[0])+"i", setUsage), nil
			default:
				if err := s.SetLetter(c, on); err != nil {
					s.errorf("set: %c%c: invalid option", a[0], c)
					_, _ = io.WriteString(s.files.writer(2), "set: usage: "+setUsage+"\n")
					return 1, nil
				}
			}
		}
		i++
	}
	if i < len(args) || assign {
		s.params = append([]string(nil), args[i:]...)
	}
	return 0, nil
}

// checkSetFlags checks the letters of the options of set before any of
// them applies, as the first pass of bash does. It stops at the first
// operand, at a lone "-" or "+", and at "--". It returns the first option
// that set does not take, or "".
func checkSetFlags(args []string) string {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if len(a) < 2 || a[0] != '-' && a[0] != '+' || a == "--" {
			return ""
		}
		for j := 1; j < len(a); j++ {
			c := a[j]
			switch {
			case c == 'o':
				if j == len(a)-1 && i+1 < len(args) {
					i++
				}
				j = len(a)
			case c == 'i', c == 'r':
			case optionOfLetter(c) == "":
				return string(a[0]) + string(c)
			}
		}
	}
	return ""
}

// printSet prints every variable as set does with no argument.
func (s *Shell) printSet() (int, error) {
	vars := s.vars.visible()
	names := make([]string, 0, len(vars))
	for name, v := range vars {
		if v.set {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	var b strings.Builder
	for _, name := range names {
		v := vars[name]
		s.refresh(v)
		if v.kind != expand.Scalar {
			b.WriteString(name + "=" + expand.ArrayLiteral(v) + "\n")
			continue
		}
		b.WriteString(name + "=" + setQuote(v.value) + "\n")
	}
	return s.writeOut("set", b.String())
}

// printOptions prints the options of set -o, as set -o prints them, or as
// commands that set them again for set +o.
func (s *Shell) printOptions(table bool) (int, error) {
	var b strings.Builder
	for _, opt := range setOptions {
		on := s.opts.on(opt.name)
		if table {
			state := "off"
			if on {
				state = "on"
			}
			name := opt.name
			if len(name) < 15 {
				name += strings.Repeat(" ", 15-len(name))
			}
			b.WriteString(name + "\t" + state + "\n")
			continue
		}
		sign := "+"
		if on {
			sign = "-"
		}
		b.WriteString("set " + sign + "o " + opt.name + "\n")
	}
	return s.writeOut("set", b.String())
}
