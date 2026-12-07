package expand

import (
	"math"

	"github.com/xo/hail/applet"
)

// tabs holds the tab stops of -t.
type tabs struct {
	// stops holds the columns of the tab stops, ascending.
	stops []uint64
	// extend is N of /N: after the last stop, the stops are at each
	// multiple of N.
	extend uint64
	// increment is N of +N: after the last stop, the stops are every N
	// columns from it.
	increment uint64
}

// tabError is a list of tab stops that is not valid. msg is the text of
// GNU.
type tabError struct {
	msg string
}

func (e *tabError) Error() string {
	return e.msg
}

// parseTabs reads the lists of tab stops lists, in order, as -t takes
// them.
func parseTabs(inv *applet.Invocation, lists []string) (*tabs, error) {
	t := &tabs{}
	for _, s := range lists {
		if err := t.parse(inv, s); err != nil {
			return nil, err
		}
	}
	if err := t.check(); err != nil {
		return nil, err
	}
	if len(t.stops) == 0 && t.extend == 0 && t.increment == 0 {
		t.extend = 8
	}
	if len(t.stops) == 1 && t.extend == 0 && t.increment == 0 {
		t.extend, t.stops = t.stops[0], nil
	}
	return t, nil
}

// parse reads one list s.
func (t *tabs) parse(inv *applet.Invocation, s string) error {
	var val uint64
	have, extend, increment := false, false, false
	start := 0
	end := func() error {
		if !have {
			return nil
		}
		have = false
		wasExtend, wasIncrement := extend, increment
		extend, increment = false, false
		switch {
		case wasExtend:
			t.extend = val
		case wasIncrement:
			t.increment = val
		case t.extend != 0:
			return &tabError{"'/' specifier only allowed with the last value"}
		case t.increment != 0:
			return &tabError{"'+' specifier only allowed with the last value"}
		default:
			t.stops = append(t.stops, val)
		}
		return nil
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == ',' || c == ' ' || c == '\t':
			if err := end(); err != nil {
				return err
			}
		case c == '/' || c == '+':
			if have {
				return &tabError{"'" + string(c) + "' specifier not at start of number: " + inv.Quote(s[i:])}
			}
			extend, increment = c == '/', c == '+'
		case '0' <= c && c <= '9':
			if !have {
				val, have, start = 0, true, i
			}
			d := uint64(c - '0')
			if val > (math.MaxInt64-d)/10 {
				j := i
				for j < len(s) && '0' <= s[j] && s[j] <= '9' {
					j++
				}
				return &tabError{"tab stop is too large " + inv.Quote(s[start:j])}
			}
			val = val*10 + d
		default:
			return &tabError{"tab size contains invalid character(s): " + inv.Quote(s[i:])}
		}
	}
	return end()
}

// check checks the stops.
func (t *tabs) check() error {
	var prev uint64
	for _, v := range t.stops {
		switch {
		case v == 0:
			return &tabError{"tab size cannot be 0"}
		case v <= prev:
			return &tabError{"tab sizes must be ascending"}
		}
		prev = v
	}
	if t.extend != 0 && t.increment != 0 {
		return &tabError{"'/' specifier is mutually exclusive with '+'"}
	}
	return nil
}

// next returns the tab stop after the column col, and false when no stop
// comes after it.
func (t *tabs) next(col uint64) (uint64, bool) {
	for _, v := range t.stops {
		if v > col {
			return v, true
		}
	}
	var last uint64
	if len(t.stops) > 0 {
		last = t.stops[len(t.stops)-1]
	}
	switch {
	case t.extend != 0:
		return col + t.extend - col%t.extend, true
	case t.increment != 0:
		return col + t.increment - (col-last)%t.increment, true
	}
	return 0, false
}

// isStop reports whether the column col is a tab stop.
func (t *tabs) isStop(col uint64) bool {
	if col == 0 {
		return false
	}
	v, ok := t.next(col - 1)
	return ok && v == col
}
