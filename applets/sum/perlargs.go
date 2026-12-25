package sum

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// perlFlag is a flag of a program that reads its arguments with
// Getopt::Long of Perl.
type perlFlag struct {
	// names holds the long name, and then the letter if it has one.
	names []string
	// number is true for a flag that takes a whole number.
	number bool
	// set takes the number, or 0 for a flag without one.
	set func(int64)
}

// parsePerlArgs reads the arguments args as Getopt::Long of Perl reads them
// with bundling, as in -bc. Two dashes start a long name, in upper or lower
// case, which can be cut short. A plus starts one too, unless posix is
// true, which is for POSIXLY_CORRECT and also ends the flags at the first
// operand. It returns the operands, and a line for each mistake.
func parsePerlArgs(args []string, posix bool, flags []perlFlag) (operands, problems []string) {
	problem := func(format string, args ...any) {
		problems = append(problems, fmt.Sprintf(format, args...))
	}
	// value sets the flag f, which the message calls name, from the
	// argument s.
	value := func(f *perlFlag, name, s string) {
		if n, rest, ok := perlNumber(s); ok && rest == "" {
			f.set(n)
			return
		}
		problem("Value \"%s\" invalid for option %s (integer number expected)", s, name)
	}
	// next sets the flag f. A flag with a number takes the next argument.
	next := func(f *perlFlag, name string) {
		switch {
		case !f.number:
			f.set(0)
		case len(args) == 0:
			problem("Option %s requires an argument", name)
		default:
			s := args[0]
			args = args[1:]
			value(f, name, s)
		}
	}
	for len(args) > 0 {
		a := args[0]
		args = args[1:]
		switch {
		case a == "--":
			return append(operands, args...), problems
		case strings.HasPrefix(a, "--"):
			name, s, joined := a[2:], "", false
			// The name holds at least one byte, which can be "=".
			if i := strings.IndexByte(name[1:], '='); i >= 0 {
				name, s, joined = name[:i+1], name[i+2:], true
			}
			f, name, matches := findPerlFlag(flags, name)
			switch {
			case len(matches) > 1:
				problem("Option %s is ambiguous (%s)", name, strings.Join(matches, ", "))
			case f == nil:
				problem("Unknown option: %s", name)
			case !joined:
				next(f, name)
			case !f.number:
				problem("Option %s does not take an argument", name)
			case s == "":
				problem("Option %s requires an argument", name)
			default:
				value(f, name, s)
			}
		case len(a) > 1 && a[0] == '-':
			name, rest := a[1:2], a[2:]
			i := slices.IndexFunc(flags, func(f perlFlag) bool { return slices.Contains(f.names, name) })
			switch {
			case i < 0:
				problem("Unknown option: %s", name)
			case !flags[i].number || rest == "":
				next(&flags[i], name)
			default:
				// A number in the same word ends at "_", which counts as
				// a part of it all the same.
				n, after, ok := perlNumber(rest)
				if s, _, cut := strings.Cut(rest[:len(rest)-len(after)], "_"); ok && cut {
					n, _, _ = perlNumber(s)
				}
				if !ok {
					value(&flags[i], name, rest)
					break
				}
				flags[i].set(n)
				rest = after
			}
			// What follows the flag in the word is a word of flags again.
			// So "-b-t" is -b and --t.
			if rest != "" {
				args = append([]string{"-" + rest}, args...)
			}
		case strings.HasPrefix(a, "+") && !posix:
			f, name, matches := findPerlFlag(flags, a[1:])
			switch {
			case len(matches) > 1:
				problem("Option %s is ambiguous (%s)", name, strings.Join(matches, ", "))
			case name == "":
				problem("Missing option after +")
			case f == nil:
				problem("Unknown option: %s", name[:1])
			default:
				next(f, name)
			}
		case posix:
			return append(append(operands, a), args...), problems
		default:
			operands = append(operands, a)
		}
	}
	return operands, problems
}

// findPerlFlag finds the flag of the long name name, or of the start of one,
// in any case. A flag of one letter keeps its case, so "u" is the start of
// UNIVERSAL and not U. It returns the name for a message, and every long
// name that matches when more than one flag does.
func findPerlFlag(flags []perlFlag, name string) (*perlFlag, string, []string) {
	name = strings.ToLower(name)
	var found *perlFlag
	var matches []string
	for i := range flags {
		for _, n := range flags[i].names {
			if len(n) > 1 {
				n = strings.ToLower(n)
			}
			if n == name {
				return &flags[i], name, nil
			}
			if name != "" && strings.HasPrefix(n, name) {
				found = &flags[i]
				matches = append(matches, n)
			}
		}
	}
	switch len(matches) {
	case 0:
		return nil, name, nil
	case 1:
		return found, matches[0], nil
	}
	slices.Sort(matches)
	return nil, name, matches
}

// perlNumber reads the whole number at the start of s, which can have a
// sign, and "_" between its digits. It returns what follows the number. A
// number that does not fit in 64 bits becomes -1, which no flag takes.
func perlNumber(s string) (n int64, rest string, ok bool) {
	i := 0
	if s != "" && (s[0] == '+' || s[0] == '-') {
		i++
	}
	digits := s[i:]
	digits = digits[:len(digits)-len(strings.TrimLeft(digits, "0123456789_"))]
	plain := strings.ReplaceAll(digits, "_", "")
	if plain == "" {
		return 0, s, false
	}
	rest = s[i+len(digits):]
	n, err := strconv.ParseInt(plain, 10, 64)
	switch {
	case err != nil:
		return -1, rest, true
	case s[0] == '-':
		n = -n
	}
	return n, rest, true
}
