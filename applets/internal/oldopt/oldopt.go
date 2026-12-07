// Package oldopt helps the applets that take the old numeric options of
// POSIX, such as head -5, tail +3 and fold -80. The GNU programs read the
// old form in the first argument by hand, before getopt. A digit that
// getopt finds later in a cluster of short flags is an error: "head:
// invalid trailing option -- 2".
package oldopt

import "strings"

// Flags describes the short and long flags of an applet, so that [Digit]
// walks the arguments as getopt walks them.
type Flags struct {
	// Short holds every short flag letter.
	Short string
	// ShortArg holds the short flag letters that take a value.
	ShortArg string
	// LongArg holds the long names that take a value, such as "lines".
	LongArg []string
	// Posix is true when the flags end at the first operand, as under
	// POSIXLY_CORRECT.
	Posix bool
}

// Digit walks args, the arguments after the name of the program, as getopt
// walks them, and returns the first digit that getopt finds as a short
// flag. It returns false when it finds none, or when getopt stops at an
// unknown flag before it, which the parse of ox then reports.
func Digit(args []string, f Flags) (byte, bool) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--":
			return 0, false
		case strings.HasPrefix(a, "--"):
			name, _, eq := strings.Cut(a[2:], "=")
			if !eq && takesArg(name, f.LongArg) {
				i++
			}
			continue
		case len(a) < 2 || a[0] != '-':
			if f.Posix {
				return 0, false
			}
			continue
		}
		for j := 1; j < len(a); j++ {
			c := a[j]
			switch {
			case '0' <= c && c <= '9':
				return c, true
			case strings.IndexByte(f.ShortArg, c) >= 0:
				if j == len(a)-1 {
					i++
				}
				j = len(a)
			case strings.IndexByte(f.Short, c) < 0:
				return 0, false
			}
		}
	}
	return 0, false
}

// takesArg reports whether the long flag name, which can be an
// abbreviation, is one of the names names.
func takesArg(name string, names []string) bool {
	for _, n := range names {
		if strings.HasPrefix(n, name) && name != "" {
			return true
		}
	}
	return false
}

// Alone returns args with each short flag of letters on a word of its own,
// where getopt reads it in a cluster of short flags, as "-wf1" becomes "-w"
// and "-f1". A flag of GNU whose long form takes an optional value, such as
// --whitespace-delimited[=trimmed] of cut, can take no value in its short
// form -w. ox gives a short flag the same optional value as its long form,
// and takes the rest of the cluster as that value.
func Alone(args []string, f Flags, letters string) []string {
	out := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--":
			return append(out, args[i:]...)
		case strings.HasPrefix(a, "--"):
			out = append(out, a)
			name, _, eq := strings.Cut(a[2:], "=")
			if !eq && takesArg(name, f.LongArg) && i+1 < len(args) {
				i++
				out = append(out, args[i])
			}
			continue
		case len(a) < 2 || a[0] != '-':
			if f.Posix {
				return append(out, args[i:]...)
			}
			out = append(out, a)
			continue
		}
		start := 1
		for j := 1; j < len(a); j++ {
			c := a[j]
			if strings.IndexByte(f.ShortArg, c) >= 0 {
				if j == len(a)-1 && i+1 < len(args) {
					out = append(out, "-"+a[start:])
					i++
					out = append(out, args[i])
					start = len(a)
				}
				break
			}
			if strings.IndexByte(letters, c) >= 0 {
				if j > start {
					out = append(out, "-"+a[start:j])
				}
				out = append(out, "-"+string(c))
				start = j + 1
			}
		}
		if start < len(a) {
			out = append(out, "-"+a[start:])
		}
	}
	return out
}

// Number returns args with each digit that getopt finds as a short flag
// turned into the flag flag with the rest of the word as its value, as
// fold reads -5 as -w 5 and -s3 as -s -w 3. GNU fold and others take the
// digits as flags in this way, anywhere on the command line.
func Number(args []string, f Flags, flag byte) []string {
	out := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--":
			return append(out, args[i:]...)
		case strings.HasPrefix(a, "--"):
			out = append(out, a)
			name, _, eq := strings.Cut(a[2:], "=")
			if !eq && takesArg(name, f.LongArg) && i+1 < len(args) {
				i++
				out = append(out, args[i])
			}
			continue
		case len(a) < 2 || a[0] != '-':
			if f.Posix {
				return append(out, args[i:]...)
			}
			out = append(out, a)
			continue
		}
		word := a
		for j := 1; j < len(a); j++ {
			c := a[j]
			if '0' <= c && c <= '9' {
				if j > 1 {
					out = append(out, a[:j])
				}
				word = "-" + string(flag) + a[j:]
				break
			}
			if strings.IndexByte(f.ShortArg, c) >= 0 {
				if j == len(a)-1 && i+1 < len(args) {
					out = append(out, a)
					i++
					word = args[i]
				}
				break
			}
		}
		out = append(out, word)
	}
	return out
}
