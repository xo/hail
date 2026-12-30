package tset

import (
	"fmt"
	"strings"
)

// The tests of a speed in a mapping. Each is a bit, so that ">=" is two bits.
const (
	above = 1 << iota
	equal
	below
	not
)

// mapping gives the type of the terminal for a port and a speed. It is the
// argument [PORT][TEST SPEED:]TYPE of -m.
type mapping struct {
	// port is the type that TERM holds, or "" for any type.
	port string
	kind string
	// test holds the bits of the test, or 0 for no test.
	test, speed int
}

// speeds holds the speeds that a mapping can name. 134.5 is 134. tset of
// ncurses 6.6 finds no speed above 134, because it stops its search there, and
// its manual does not say so. hail finds each one.
var speeds = [...]int{
	0, 50, 75, 110, 134, 150, 200, 300, 600, 1200, 1800, 2400, 4800, 9600,
	19200, 38400, 57600, 115200, 230400, 460800, 500000, 576000, 921600,
	1000000, 1152000, 1500000, 2000000, 2500000, 3000000, 3500000, 4000000,
}

// parseMapping reads the mapping arg. port is the port of an old flag, such as
// "dialup" for -d, or "" for -m.
func parseMapping(port, arg string) (mapping, error) {
	bad := fmt.Errorf("illegal -m option format: %s", arg)
	i := strings.IndexAny(arg, "><@=!:")
	if i < 0 {
		return mapping{port: port, kind: arg}, nil
	}
	m, rest := mapping{port: arg[:i]}, arg[i:]
	tests := strings.IndexFunc(rest, func(r rune) bool { return !strings.ContainsRune("><@=!", r) })
	if tests < 0 {
		return m, bad
	}
	for _, c := range rest[:tests] {
		switch c {
		case '<':
			m.test |= below
		case '>':
			m.test |= above
		case '!':
			m.test |= not
		default:
			m.test |= equal
		}
	}
	if m.test&(above|below) == above|below {
		return m, bad
	}
	speed, kind, ok := strings.Cut(rest[tests:], ":")
	if !ok || speed == "" && m.test != 0 {
		return m, bad
	}
	if speed != "" {
		var err error
		if m.speed, err = parseSpeed(speed); err != nil {
			return m, err
		}
	}
	m.kind = kind
	// A "!" with no other test gives all three bits, which mapped never takes,
	// as in ncurses.
	if m.test&not != 0 {
		m.test = ^m.test & (equal | above | below)
	}
	if port != "" {
		if m.port != "" {
			return m, bad
		}
		m.port = port
	}
	return m, nil
}

// parseSpeed reads a speed, with or without a B before it.
func parseSpeed(s string) (int, error) {
	s = strings.TrimPrefix(s, "B")
	if s == "134.5" {
		return 134, nil
	}
	for _, n := range speeds {
		if fmt.Sprint(n) == s {
			return n, nil
		}
	}
	return 0, fmt.Errorf("unknown baud rate %s", s)
}

// mapped returns the type of the first mapping of list that fits the type kind
// and the speed baud, or kind.
func mapped(list []mapping, kind string, baud int) string {
	for _, m := range list {
		if m.port != "" && m.port != kind {
			continue
		}
		have := equal
		switch {
		case baud > m.speed:
			have = above
		case baud < m.speed:
			have = below
		}
		if m.test == 0 || m.test&have != 0 && m.test != above|equal|below {
			return m.kind
		}
	}
	return kind
}
