package tput

import (
	"strings"

	"github.com/xo/hail/applets/internal/tinfo"
	"github.com/xo/terminfo"
)

// The kinds of a capability.
const (
	flag = iota
	number
	text
)

// capability is a capability of an entry.
type capability struct {
	kind int
	on   bool
	num  int
	// str is the string, or nil when the entry lacks it.
	str []byte
	// extended is true for a string that is not one of the standard ones.
	extended bool
}

// find returns the capability name of ti. It reports false for a name that is
// neither standard nor in the entry.
func find(ti *terminfo.Terminfo, name string) (capability, bool) {
	for i := range terminfo.CapCountBool {
		if terminfo.BoolCapNameShort(i) == name {
			return capability{kind: flag, on: ti.Bools[i]}, true
		}
	}
	for i, n := range ti.ExtBoolNames {
		if string(n) == name {
			return capability{kind: flag, on: ti.ExtBools[i]}, true
		}
	}
	num := func(m map[int]int, i int) capability {
		n, ok := m[i]
		if !ok || n < 0 {
			n = -1
		}
		return capability{kind: number, num: n}
	}
	for i := range terminfo.CapCountNum {
		if terminfo.NumCapNameShort(i) == name {
			return num(ti.Nums, i), true
		}
	}
	for i, n := range ti.ExtNumNames {
		if string(n) == name {
			return num(ti.ExtNums, i), true
		}
	}
	for i := range terminfo.CapCountString {
		if terminfo.StringCapNameShort(i) == name {
			return capability{kind: text, str: ti.Strings[i]}, true
		}
	}
	for i, n := range ti.ExtStringNames {
		if string(n) == name {
			return capability{kind: text, str: ti.ExtStrings[i], extended: true}, true
		}
	}
	return capability{}, false
}

// fromTermcap returns the name in terminfo of the capability name of termcap,
// such as "colors" for "Co". It reports false for a name that termcap lacks.
// tput of FreeBSD knows these names. ncurses knows them only when its build
// supports termcap.
func fromTermcap(name string) (string, bool) {
	if len(name) != 2 {
		return "", false
	}
	for _, k := range [...]struct {
		count         int
		termcap, info func(int) string
	}{
		{terminfo.CapCountBool, terminfo.BoolCapNameTermcap, terminfo.BoolCapNameShort},
		{terminfo.CapCountNum, terminfo.NumCapNameTermcap, terminfo.NumCapNameShort},
		{terminfo.CapCountString, terminfo.StringCapNameTermcap, terminfo.StringCapNameShort},
	} {
		for i := range k.count {
			if k.termcap(i) == name {
				return k.info(i), true
			}
		}
	}
	return "", false
}

// maxParams is the number of parameters that a string can have.
const maxParams = 9

// shape is what the parameters of a string are.
type shape struct {
	// texts has a bit for each parameter that is a string: 1 for the first.
	texts int
	// count is the number of parameters that the string takes.
	count int
}

// shapes returns the shape of the standard and the extended strings that take a
// string as a parameter. Each other one takes numbers.
func shapes(name string) (shape, bool) {
	switch name {
	case "pfkey", "pfloc", "pfx", "pln":
		return shape{texts: 0b10, count: 2}, true
	case "pfxl":
		return shape{texts: 0b110, count: 3}, true
	case "Cs":
		return shape{texts: 0b1, count: 1}, true
	case "Ms":
		return shape{texts: 0b11, count: 2}, true
	}
	return shape{}, false
}

// expand returns the string of the capability c, named name, with the
// parameters args in it. It returns the number of the parameters that it used,
// and "missing" or "extra" when their number is not what the string takes.
func expand(ti *terminfo.Terminfo, name string, c capability, args []string, vars *variables) (s string, used int, warning string) {
	if len(args) == 0 {
		return string(c.str), 0, "missing"
	}
	have := analyze(c.str)
	known, special := shapes(name)
	want := have.count
	if special {
		want = known.count
	}
	// ncurses counts the numbers at the start, and then the strings that the
	// capability takes.
	for used < len(args) {
		n, rest, ok := tinfo.Strtol(args[used])
		if !ok || rest != "" || n < 0 {
			break
		}
		used++
	}
	if special {
		for i := range known.count {
			if used == i && known.texts>>i&1 != 0 {
				used++
			}
		}
	}
	switch {
	case want < used:
		warning = "extra"
	case want > used:
		warning = "missing"
	}
	params := make([]any, maxParams)
	for i := range params {
		arg := ""
		if i < len(args) {
			arg = args[i]
		}
		if have.texts>>i&1 != 0 {
			params[i] = arg
			continue
		}
		n, rest, _ := tinfo.Strtol(arg)
		if rest != "" {
			n = 0
		}
		params[i] = int(int32(n))
	}
	// ncurses writes nothing for an entry that uses a string where the capability
	// has a number, or the other way around.
	if have.texts != 0 && have.texts != known.texts {
		return "", used, warning
	}
	return print(c.str, have, params, vars), used, warning
}

// usage is what a string does with its parameters.
type usage struct {
	shape
	// highest is the highest number of a parameter after %p.
	highest int
	// pops is the number of values that the string takes from an empty stack.
	pops int
}

// analyze finds what the string s does with its parameters, as
// _nc_tparm_analyze of ncurses does.
func analyze(s []byte) usage {
	var u usage
	level, last := -1, -1
	bump := func() {
		if level < 0 && u.pops < 2 {
			u.pops++
		}
	}
	at := func(i int) byte {
		if i < len(s) {
			return s[i]
		}
		return 0
	}
	for i := 0; i < len(s); i++ {
		if s[i] != '%' {
			continue
		}
		i = skipFormat(s, i+1)
		switch c := at(i); c {
		case 'd', 'o', 'x', 'X', 'c':
			if last <= 0 {
				bump()
			}
			level--
			last = -1
		case 'l', 's':
			if last > 0 {
				level--
				u.texts |= 1 << (last - 1)
			}
			bump()
		case 'p':
			i++
			if n := int(at(i)) - '0'; n >= 0 && n <= maxParams {
				level++
				last = n
				u.highest = max(u.highest, n)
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
			for i++; at(i) >= '0' && at(i) <= '9'; i++ {
			}
		case '+', '-', '*', '/', 'm', 'A', 'O', '&', '|', '^', '=', '<', '>':
			bump()
			level--
			last = -1
		case '!', '~':
			bump()
			last = -1
		}
	}
	u.count = max(u.highest, u.pops)
	return u
}

// skipFormat returns the index after the flags, the width and the precision of
// a format, which start at i.
func skipFormat(s []byte, i int) int {
	minus := false
	for ; i < len(s); i++ {
		switch c := s[i]; {
		case c == ':':
			minus = true
		case c == '.' || c == '#' || c == ' ' || c >= '0' && c <= '9' || c == '-' && minus:
		default:
			return i
		}
	}
	return i
}

// variables is the set of the variables A to Z that the strings of a run have
// used. A is the lowest bit.
type variables uint32

// print returns the string s with the parameters params in it. vars holds the
// variables that the run has used before, and gets those of s.
func print(s []byte, u usage, params []any, vars *variables) string {
	// A string of termcap takes its parameters without %p, from a stack that
	// holds them. The module has no such stack, so each one goes on it first.
	if u.highest == 0 && u.pops > 0 {
		push := "%p2%p1"
		if before, after, ok := strings.Cut(string(s), "%i"); ok {
			// %i of ncurses writes the first two parameters to the stack
			// again, in the other order.
			s, push = []byte(before+after), "%i%p1%p2"
		}
		if u.pops == 1 {
			push = strings.Replace(push, "%p2", "", 1)
		}
		s = append([]byte(push), s...)
	}
	// The variables A to Z of the module last as long as its process, which
	// can be the shell. Those of a run of tput start at 0, and the next string
	// of the run sees what this one sets.
	var reset strings.Builder
	for c := 'A'; c <= 'Z'; c++ {
		bit := variables(1) << (c - 'A')
		if *vars&bit == 0 && (strings.Contains(string(s), "%g"+string(c)) || strings.Contains(string(s), "%P"+string(c))) {
			reset.WriteString("%{0}%P" + string(c))
			*vars |= bit
		}
	}
	if reset.Len() > 0 {
		s = append([]byte(reset.String()), s...)
	}
	return terminfo.Printf(s, params...)
}
