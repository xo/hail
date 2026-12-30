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
	"github.com/xo/hail/syntax"
)

// usageError prints the message of an option that a builtin does not take,
// and its usage, and returns status 2.
func (s *Shell) usageError(name, opt, usage string) int {
	s.markFatal(fatalUsage)
	s.errorf("%s: %s: invalid option", name, opt)
	_, _ = s.files.writer(2).Write([]byte(name + ": usage: " + usage + "\n"))
	return 2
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
	for n, name := range rest {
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
		if base, index, literal, ok := s.unsetSubscript(name, s.argRefs.ref(len(args)-len(rest)+n, len(args))); ok {
			if st, err := s.unsetElementKey(base, index, literal); st != 0 || err != nil {
				if err != nil {
					return 1, err
				}
				status = st
			}
			continue
		}
		if name == "BASH_SOURCE" || name == "BASH_LINENO" || name == "BASH_ARGV" || name == "BASH_ARGC" {
			// The shell keeps these arrays, and unset refuses them, as in
			// bash.
			s.errorf("unset: %s: cannot unset", name)
			status = 1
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
			if isLocaleVar(name) {
				// bash sets the locale again, also when nothing changes.
				s.localeChanged(name)
			}
			continue
		}
		unset := s.vars.unset
		if s.opts.shopt["localvar_unset"] {
			unset = s.vars.unsetLocal
		}
		if flags['n'] {
			if v := s.vars.lookupRaw(name); v != nil && !v.nameref {
				// unset -n leaves a variable that is no name reference.
				continue
			}
			unset = s.vars.unsetRaw
		}
		if err := unset(name); err != nil {
			s.markFatal(fatalAssign)
			target := name
			if !flags['n'] {
				// The message names the variable that a name reference
				// refers to, as in bash.
				target = s.refTarget(name)
			}
			s.errorf("unset: %s: cannot unset: readonly variable", target)
			status = 1
		} else if name == "IGNOREEOF" {
			// With no IGNOREEOF, ignoreeof is off, as in bash.
			s.opts.set["ignoreeof"] = false
		} else if isLocaleVar(name) {
			s.localeChanged(name)
		} else if name == "POSIXLY_CORRECT" {
			// So is the POSIX mode with no POSIXLY_CORRECT, unless a
			// variable of a scope around it is still set.
			s.posixVarChanged()
		} else if name == "PATH" {
			// With no PATH, hash forgets the commands it remembers, as
			// when PATH is set.
			clear(s.hash)
		}
	}
	return status, nil
}

// arrayRefArgs records which arguments of a simple command were written as
// references to elements, as in unset a[$k], as fix_arrayref_words of bash
// 5.3 marks them W_ARRAYREF. unset does not expand the subscript of such
// an argument again.
type arrayRefArgs struct {
	// refs holds the indices of those arguments in the words of the
	// command, args the words, and n the number of the words.
	refs map[int]bool
	args []string
	n    int
}

// has reports whether one of the arguments that were written as references
// to elements is word, as printf -v and read find their names.
func (r arrayRefArgs) has(word string) bool {
	for i := range r.refs {
		if i < len(r.args) && r.args[i] == word {
			return true
		}
	}
	return false
}

// ref reports whether the argument i of a builtin that got n arguments,
// its name first, was written as a reference to an element. The words of
// the command can start with others, as in command unset a[1].
func (r arrayRefArgs) ref(i, n int) bool {
	return r.refs[r.n-n+i]
}

// isArrayRefText reports whether the word text, as written, is a
// reference to an element of an array, as valid_array_reference of bash
// finds it: a name, and a subscript that is not empty and ends the word.
func isArrayRefText(text string) bool {
	i := strings.IndexByte(text, '[')
	if i <= 0 || !validName(text[:i]) {
		return false
	}
	end, ok := syntax.SubscriptEnd(text, i)
	return ok && end == len(text)-1 && end > i+1
}

// unsetSubscript splits the argument name of unset, as in a[k], into the
// name of the array and the subscript. literal is true when the key of an
// associative array is the subscript as it is, with no expansion: for an
// argument written as a reference to an element (ref), whose subscript is
// all the text up to the last "]", and with shopt array_expand_once on.
func (s *Shell) unsetSubscript(name string, ref bool) (base, index string, literal, ok bool) {
	base, index, ok = splitSubscript(name)
	if !ok {
		return "", "", false, false
	}
	v := s.vars.lookup(base)
	if v == nil || v.kind != expand.Associative {
		return base, index, false, true
	}
	if !ref && s.expandOnce() {
		// The subscript ends at the first "]", which must end the name.
		if strings.IndexByte(index, ']') >= 0 {
			return "", "", false, false
		}
		ref = true
	}
	return base, index, ref, true
}

// validTarget reports whether name can be assigned by a builtin such as
// printf -v, read and wait -p, as validAssignTarget does. With shopt
// array_expand_once on, the subscript of an associative array ends at the
// first "]", or, for an argument written as a reference to an element, as
// in printf -v A[$k], at the last "]", as SET_VFLAGS of bash makes it.
func (s *Shell) validTarget(name string) bool {
	base, index, ok := splitSubscript(name)
	if !ok || !s.expandOnce() {
		return validAssignTarget(name)
	}
	if v := s.vars.lookup(base); v == nil || v.kind != expand.Associative {
		return validAssignTarget(name)
	}
	if s.argRefs.has(name) {
		return index != ""
	}
	return index != "" && strings.IndexByte(index, ']') < 0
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
//
// Through a name reference, as for declare -n r=a[1]; unset r, an element
// of a scalar other than 0 is left with no message, as in bash.
func (s *Shell) unsetElement(name, index string) (int, error) {
	if v := s.vars.lookup(name); v != nil && v.kind == expand.Scalar {
		if key, err := s.elementKey(v, name, index); err != nil || key != "0" {
			return 0, nil
		}
	}
	return s.unsetElementKey(name, index, false)
}

// unsetElementKey unsets the element name[index], as unsetElement does.
// With literal, the key of an associative array is index as it is, with
// no expansion.
func (s *Shell) unsetElementKey(name, index string, literal bool) (int, error) {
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
		// Up to the level 51 of compatibility, it unsets the whole array,
		// as in bash.
		if v.kind == expand.Scalar || s.compatLevel() <= 51 {
			return 0, s.vars.unset(name)
		}
		v.clear()
		return 0, nil
	}
	key, err := s.elementKeyOnce(v, name, index, literal || s.expandOnce())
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
		// A scalar has only the element 0, as in bash.
		s.errorf("unset: %s: not an array variable", name)
		return 1, nil
	}
	return 0, nil
}

// setQuote quotes a value as set prints it, as bash does: as it is when it
// holds no character that is special to the shell, and otherwise as ${x@Q}
// quotes it: in single quotes, as \' when it is one single quote, or as
// an ANSI-C quote when it holds a control character.
func setQuote(v string) string {
	q := expand.QuoteShell(v)
	if strings.HasPrefix(q, "$'") || v == "'" || hasShellMeta(v) {
		return q
	}
	return v
}

// posixSetQuote quotes a value as set prints it in POSIX mode, as
// print_var_value of bash does there: in single quotes when it holds a
// character that is special to the shell, as \' when it is one single
// quote, and as it is otherwise. A control character stays as it is, with
// no $'...'.
func posixSetQuote(v string) string {
	switch {
	case v == "'":
		return `\'`
	case hasShellMeta(v):
		return "'" + strings.ReplaceAll(v, "'", `'\''`) + "'"
	}
	return v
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
				if err := s.setOptionBuiltin(args[i], on); err != nil {
					s.errorf("set: %s: invalid option name", args[i])
					return 2, nil
				}
			case 'r':
				if !on {
					if s.opts.restricted {
						// A restricted shell stays restricted, as in bash.
						s.usageError("set", "+r", setUsage)
						return 1, nil
					}
					continue
				}
				s.Restrict()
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
		s.paramsSet++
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
				// The name of -o is the next word, unless that word looks
				// like an option, as NOTOPT of bash finds.
				if j == len(a)-1 && i+1 < len(args) && notOption(args[i+1]) {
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

// notOption reports whether the word w is no option of set: it does not
// start with "-" or "+", or it is one of them alone.
func notOption(w string) bool {
	return w == "" || w[0] != '-' && w[0] != '+' || len(w) == 1
}

// printSet prints every variable as set does with no argument.
func (s *Shell) printSet() (int, error) {
	vars := s.vars.visible()
	names := make([]string, 0, len(vars))
	for name, v := range vars {
		// A variable that the shell computes, which no script read yet,
		// has no value in bash.
		if v.set && !v.unseen {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	var b strings.Builder
	for _, name := range names {
		v := s.listed(name, vars[name])
		if v.kind == expand.Scalar {
			// A list shows BASH_ALIASES and BASH_CMDS as the last read or
			// assignment left them, as in bash.
			s.refresh(v)
		}
		if v.kind != expand.Scalar {
			b.WriteString(name + "=" + expand.ArrayLiteral(v) + "\n")
			continue
		}
		if s.opts.on("posix") {
			b.WriteString(name + "=" + posixSetQuote(v.value) + "\n")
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

// compatLevel returns the level of compatibility of the shell, as
// shell_compatibility_level of bash: 53 by default, the level that
// BASH_COMPAT names, as 5.1 or 51, or the level of a shopt option such as
// compat44.
func (s *Shell) compatLevel() int {
	for _, l := range []int{31, 32, 40, 41, 42, 43, 44} {
		if s.opts.shopt["compat"+strconv.Itoa(l)] {
			return l
		}
	}
	v, _ := s.vars.get("BASH_COMPAT")
	v = strings.Replace(v, ".", "", 1)
	if n, err := strconv.Atoi(v); err == nil && n >= 31 && n <= 53 {
		return n
	}
	return 53
}
