package interp

// This file follows umask.rs of brush-builtins: umask, which shows and sets
// the umask of the shell. The umask is a field of the shell state, and
// umask never calls syscall.Umask (D7). The shell applies it to each file
// that it creates. A child whose umask differs from the umask of hail
// starts through a copy of hail, which sets the umask and then runs the
// child (D6, proc.Attr.Umask).

import (
	"io/fs"
	"strconv"
	"strings"
)

// builtinUmask is umask.
func builtinUmask(s *Shell, args []string) (int, error) {
	flags, rest, bad := parseFlags(args[1:], "pS")
	if bad != "" {
		return s.usageError("umask", bad, "umask [-p] [-S] [mode]"), nil
	}
	if len(rest) == 0 {
		text := "0" + strconv.FormatUint(uint64(s.umask&0o777), 8)
		text = strings.Repeat("0", max(0, 4-len(text))) + text
		if flags['S'] {
			text = symbolicMode(^s.umask & 0o777)
			if flags['p'] {
				text = "-S " + text
			}
		}
		if flags['p'] {
			text = "umask " + text
		}
		return s.writeOut("umask", text+"\n")
	}
	mode := rest[0]
	if mode[0] >= '0' && mode[0] <= '9' {
		n, err := strconv.ParseUint(mode, 8, 32)
		if err != nil || n > 0o7777 {
			s.errorf("umask: %s: octal number out of range", mode)
			return 1, nil
		}
		s.umask = fs.FileMode(n) & 0o777
		return 0, nil
	}
	perm, msg := applySymbolic(^s.umask&0o777, mode)
	if msg != "" {
		s.errorf("umask: %s", msg)
		return 1, nil
	}
	s.umask = ^perm & 0o777
	if flags['S'] {
		return s.writeOut("umask", symbolicMode(perm)+"\n")
	}
	return 0, nil
}

// symbolicMode returns the permissions perm as umask -S prints them, such
// as u=rwx,g=rx,o=rx.
func symbolicMode(perm fs.FileMode) string {
	part := func(who string, shift uint) string {
		bits := perm >> shift & 7
		out := who + "="
		if bits&4 != 0 {
			out += "r"
		}
		if bits&2 != 0 {
			out += "w"
		}
		if bits&1 != 0 {
			out += "x"
		}
		return out
	}
	return part("u", 6) + "," + part("g", 3) + "," + part("o", 0)
}

// applySymbolic applies the symbolic mode of chmod, such as u=rwx,go-w, to
// the permissions perm. The message is not empty when the mode is not
// valid.
func applySymbolic(perm fs.FileMode, mode string) (fs.FileMode, string) {
	orig := perm
	for _, clause := range strings.Split(mode, ",") {
		i := 0
		var who fs.FileMode
		for i < len(clause) && strings.IndexByte("ugoa", clause[i]) >= 0 {
			switch clause[i] {
			case 'u':
				who |= 0o700
			case 'g':
				who |= 0o070
			case 'o':
				who |= 0o007
			case 'a':
				who |= 0o777
			}
			i++
		}
		if who == 0 {
			who = 0o777
		}
		if i >= len(clause) {
			return 0, "`" + clause[len(clause)-1:] + "': invalid symbolic mode operator"
		}
		for i < len(clause) {
			op := clause[i]
			if op != '+' && op != '-' && op != '=' {
				return 0, "`" + string(op) + "': invalid symbolic mode operator"
			}
			i++
			var bits fs.FileMode
			for i < len(clause) && strings.IndexByte("+-=", clause[i]) < 0 {
				switch c := clause[i]; c {
				case 'r':
					bits |= 0o444
				case 'w':
					bits |= 0o222
				case 'x':
					bits |= 0o111
				case 'X':
					// X adds execute when some execute bit was on before
					// the mode.
					if orig&0o111 != 0 {
						bits |= 0o111
					}
				case 's', 't':
				case 'u', 'g', 'o':
					shift := map[byte]uint{'u': 6, 'g': 3, 'o': 0}[c]
					b := perm >> shift & 7
					bits |= b<<6 | b<<3 | b
				default:
					return 0, "`" + string(c) + "': invalid symbolic mode character"
				}
				i++
			}
			bits &= who
			switch op {
			case '+':
				perm |= bits
			case '-':
				perm &^= bits
			case '=':
				perm = perm&^who | bits
			}
		}
	}
	return perm, ""
}
