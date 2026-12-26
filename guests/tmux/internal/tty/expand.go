package tty

import (
	"strings"

	"github.com/xo/terminfo"
)

// maxParams is the number of parameters that a capability can use.
const maxParams = 9

// expand puts the parameters into a capability as tiparm_s of ncurses does,
// which C tmux calls. A parameter is an int or a string. The result is empty
// when the capability uses another number of parameters or other types.
func expand(s string, params ...any) string {
	want, count, bare := usage(s)
	if len(params) == 0 || count != len(params) {
		return ""
	}
	for i, p := range params {
		if _, ok := p.(string); ok != want[i] {
			return ""
		}
	}
	if bare {
		// A capability in the style of termcap finds its parameters on the
		// stack. A %i then changes their order, and here it only does that at
		// the start, where such a capability has it.
		at := strings.IndexByte(s, '%')
		switch rest, first := strings.CutPrefix(s[at:], "%i"); {
		case first && count == 1:
			s = s[:at] + "%i%p1" + rest
		case first:
			s = s[:at] + "%i%p1%p2" + rest
		case count == 1:
			s = "%p1" + s
		default:
			s = "%p2%p1" + s
		}
	}
	return terminfo.Printf([]byte(s), params...)
}

// usage returns which parameters of a capability are strings, and how many it
// uses. bare says that it uses them without a %p. It counts as
// _nc_tparm_analyze of ncurses does.
func usage(s string) (isString [maxParams]bool, count int, bare bool) {
	// level is the depth of the stack less one, and last the parameter that
	// was pushed last. used counts the values that nothing pushed.
	level, last, used, highest := -1, -1, 0, 0
	pop := func() {
		if level < 0 && used < 2 {
			used++
		}
	}
	for i := 0; i < len(s); i++ {
		if s[i] != '%' {
			continue
		}
		i = skipFormat(s, i+1)
		if i >= len(s) {
			break
		}
		switch s[i] {
		case 'd', 'o', 'x', 'X', 'c':
			if last <= 0 {
				pop()
			}
			level--
			last = -1
		case 'l', 's':
			if last > 0 {
				level--
				isString[last-1] = true
			}
			pop()
		case 'p':
			i++
			if i < len(s) && s[i] >= '0' && s[i] <= '9' {
				level++
				last = int(s[i] - '0')
				highest = max(highest, last)
			}
		case 'P':
			i++
		case 'g':
			level++
			i++
		case '\'':
			level++
			i += 2
			last = -1
		case '{':
			level++
			i++
			for i < len(s) && s[i] >= '0' && s[i] <= '9' {
				i++
			}
		case '+', '-', '*', '/', 'm', 'A', 'O', '&', '|', '^', '=', '<', '>':
			pop()
			level--
			last = -1
		case '!', '~':
			pop()
			last = -1
		}
	}
	return isString, max(highest, used), highest == 0
}

// skipFormat returns the place of the verb of the format that starts at i, such
// as the d of :-5d.
func skipFormat(s string, i int) int {
	minus := false
	for ; i < len(s); i++ {
		switch c := s[i]; {
		case c == ':':
			minus = true
		case c == '-' && minus, c == '.', c == '#', c == ' ', c >= '0' && c <= '9':
		default:
			return i
		}
	}
	return i
}
