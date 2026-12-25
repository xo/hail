// Package ranges reads the lists of positions that cut takes, such as
// "1,3-5,7-", and answers whether a position is in a list. The rules come
// from what cut of GNU coreutils 9.12 does. No code of GNU is in it.
package ranges

import (
	"math"
	"strconv"

	"github.com/xo/hail/internal/ptrsort"
)

// Open is the end of a range with no end, as in "3-".
const Open = math.MaxUint64

// Range holds the positions from Lo to Hi, counted from 1.
type Range struct {
	Lo, Hi uint64
}

// Error is an error in a list. Kind says which, and Text holds the part of
// the list that it names, if any.
type Error struct {
	Kind Kind
	Text string
}

// Kind is the kind of an [Error].
type Kind int

// The kinds of [Error].
const (
	// Zero is a position 0, or an empty item.
	Zero Kind = iota
	// Decreasing is a range whose end comes before its start.
	Decreasing
	// NoEndpoint is a range of a dash alone.
	NoEndpoint
	// BadRange is a range with two dashes.
	BadRange
	// Invalid is an item that is not a number, quoted in Text.
	Invalid
	// TooLarge is a number too large, quoted in Text.
	TooLarge
)

func (e *Error) Error() string {
	return "invalid list: " + strconv.Itoa(int(e.Kind)) + " " + e.Text
}

// List is a list of ranges, sorted, with no two that overlap. Two ranges can
// touch, because cut writes its output delimiter between them.
type List []Range

// Parse reads the list s. Items are separated by commas, spaces or tabs.
func Parse(s string) (List, error) {
	var list List
	i := 0
	for {
		// One item ends at a comma, a blank or the end.
		j := i
		for j < len(s) && !sep(s[j]) {
			j++
		}
		r, err := item(s[i:j])
		if err != nil {
			return nil, err
		}
		list = append(list, r)
		if j >= len(s) {
			break
		}
		i = j + 1
	}
	return merge(list), nil
}

// sep reports whether c separates items.
func sep(c byte) bool {
	return c == ',' || c == ' ' || c == '\t'
}

// item reads one item of a list.
func item(s string) (Range, error) {
	lo, hi := uint64(0), uint64(0)
	loSet, hiSet, dash := false, false, false
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == '-':
			if dash {
				return Range{}, &Error{Kind: BadRange}
			}
			dash = true
			i++
		case '0' <= c && c <= '9':
			j := i
			var v uint64
			for j < len(s) && '0' <= s[j] && s[j] <= '9' {
				d := uint64(s[j] - '0')
				if v > (math.MaxUint64-1-d)/10 {
					k := j
					for k < len(s) && '0' <= s[k] && s[k] <= '9' {
						k++
					}
					return Range{}, &Error{Kind: TooLarge, Text: s[i:k]}
				}
				v = v*10 + d
				j++
			}
			if dash {
				hi, hiSet = v, true
			} else {
				lo, loSet = v, true
			}
			i = j
		default:
			return Range{}, &Error{Kind: Invalid, Text: s[i:]}
		}
	}
	switch {
	case !dash && lo == 0:
		return Range{}, &Error{Kind: Zero}
	case !dash:
		return Range{lo, lo}, nil
	case !loSet && !hiSet:
		return Range{}, &Error{Kind: NoEndpoint}
	case loSet && lo == 0:
		return Range{}, &Error{Kind: Zero}
	}
	if !loSet {
		lo = 1
	}
	if !hiSet {
		return Range{lo, Open}, nil
	}
	if hi < lo {
		return Range{}, &Error{Kind: Decreasing}
	}
	return Range{lo, hi}, nil
}

// merge sorts the ranges of list and joins the ones that overlap.
func merge(list List) List {
	ptrsort.Func(list, func(a, b *Range) int {
		switch {
		case a.Lo < b.Lo:
			return -1
		case a.Lo > b.Lo:
			return 1
		}
		return 0
	})
	var out List
	for _, r := range list {
		if n := len(out); n > 0 && r.Lo <= out[n-1].Hi {
			out[n-1].Hi = max(out[n-1].Hi, r.Hi)
			continue
		}
		out = append(out, r)
	}
	return out
}

// Complement returns the positions that are not in l.
func (l List) Complement() List {
	var out List
	next := uint64(1)
	for _, r := range l {
		if r.Lo > next {
			out = append(out, Range{next, r.Lo - 1})
		}
		if r.Hi == Open {
			return out
		}
		next = r.Hi + 1
	}
	return append(out, Range{next, Open})
}

// Cursor walks the positions of a line in order, and says for each whether
// it is in the list, and whether it starts a range.
type Cursor struct {
	list List
	i    int
	pos  uint64
}

// Cursor returns a cursor at the start of a line.
func (l List) Cursor() Cursor {
	return Cursor{list: l}
}

// Next moves to the next position, and reports whether it is in the list,
// and whether it is the first position of its range.
func (c *Cursor) Next() (in, start bool) {
	c.pos++
	for c.i < len(c.list) && c.list[c.i].Hi < c.pos {
		c.i++
	}
	if c.i >= len(c.list) || c.list[c.i].Lo > c.pos {
		return false, false
	}
	return true, c.list[c.i].Lo == c.pos
}

// Past reports whether no position after the current one is in the list.
func (c *Cursor) Past() bool {
	return c.i >= len(c.list) || c.i == len(c.list)-1 && c.list[c.i].Hi != Open && c.list[c.i].Hi <= c.pos
}
