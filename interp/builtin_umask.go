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
	if mode != "" && mode[0] >= '0' && mode[0] <= '9' {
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
// the permissions perm, as parse_symbolic_mode of bash does. The message
// is not empty when the mode is not valid.
func applySymbolic(perm fs.FileMode, mode string) (fs.FileMode, string) {
	initial := perm
	// at returns the byte at i, or 0 at the end, as the string of C ends.
	at := func(i int) byte {
		if i < len(mode) {
			return mode[i]
		}
		return 0
	}
	// copyOf copies the permissions of one class, at shift, of the initial
	// permissions to every class, as copyuser of bash does.
	copyOf := func(shift uint) fs.FileMode {
		b := initial >> shift & 7
		return b<<6 | b<<3 | b
	}
	i := 0
	for {
		var who fs.FileMode
		for ; strings.IndexByte("agou", at(i)) >= 0 && at(i) != 0; i++ {
			switch at(i) {
			case 'u':
				who |= 0o700
			case 'g':
				who |= 0o070
			case 'o':
				who |= 0o007
			case 'a':
				who |= 0o777
			}
		}
		if who == 0 {
			who = 0o777
		}
		for {
			op := at(i)
			i++
			if op != '+' && op != '-' && op != '=' {
				// A missing operator is the NUL that ends the string of
				// C, and bash prints it.
				return 0, "`" + string([]byte{op}) + "': invalid symbolic mode operator"
			}
			var bits fs.FileMode
			for ; strings.IndexByte("rwxXstugo", at(i)) >= 0 && at(i) != 0; i++ {
				switch at(i) {
				case 'u':
					bits = copyOf(6)
				case 'g':
					bits = copyOf(3)
				case 'o':
					bits = copyOf(0)
				case 'r':
					bits |= 0o444
				case 'w':
					bits |= 0o222
				case 'X':
					// X adds execute only when the initial permissions
					// have an execute bit.
					if initial&0o111 != 0 {
						bits |= 0o111
					}
				case 'x':
					bits |= 0o111
				}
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
			c := at(i)
			if c == '+' || c == '-' || c == '=' {
				continue
			}
			if c == 0 {
				return perm & 0o777, ""
			}
			if c != ',' {
				return 0, "`" + string([]byte{c}) + "': invalid symbolic mode character"
			}
			i++
			break
		}
	}
}
