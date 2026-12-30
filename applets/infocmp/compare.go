package infocmp

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/xo/terminfo"
)

// The comparisons.
const (
	compareNone = iota
	// compareDiffer lists what differs between two entries.
	compareDiffer
	// compareCommon lists what the entries have in common.
	compareCommon
	// compareNeither lists what no entry has.
	compareNeither
	// compareUses shows the first entry as a change of the others.
	compareUses
)

// maxText is the longest text of a string that a comparison shows.
const maxText = 1024 - 3

// comparison compares entries that have the same extended capabilities.
type comparison struct {
	*format
	mode    int
	entries []*entry
	// quiet leaves out the headers.
	quiet bool
	// noPads compares strings without their padding.
	noPads bool
	out    strings.Builder
}

// run returns the text of the comparison.
func (c *comparison) run() string {
	first := c.entries[0]
	for _, k := range []kind{boolean, number, text} {
		if !c.quiet {
			c.out.WriteString("    comparing " + [...]string{"booleans", "numbers", "strings"}[k] + ".\n")
		}
		last := written(k)
		for _, i := range first.order(k, c.sort) {
			name := first.name(k, i, c.names)
			if c.hidden(name) || !c.extended && i > last {
				continue
			}
			c.compare(k, i, name)
		}
	}
	c.compareUses()
	return c.out.String()
}

// compareUses compares the entries that the entries use. Only an entry of a
// source file says that.
func (c *comparison) compareUses() {
	first := c.entries[0].uses
	list := func(uses []string) string {
		if len(uses) == 0 {
			return "NULL"
		}
		return strings.Join(uses, " ")
	}
	switch c.mode {
	case compareDiffer:
		if second := c.entries[1].uses; !sameUses(first, second) {
			fmt.Fprintf(&c.out, "\tuse: %s, %s.\n", list(first), list(second))
		}
	case compareCommon, compareNeither:
		for _, e := range c.entries[1:] {
			if !sameUses(first, e.uses) {
				return
			}
		}
		if (len(first) == 0) != (c.mode == compareNeither) {
			return
		}
		if len(first) == 0 {
			c.out.WriteString("\t!use.\n")
		} else {
			fmt.Fprintf(&c.out, "\tuse: %s.\n", list(first))
		}
	}
}

// sameUses reports whether a and b hold the same names, in any order.
func sameUses(a, b []string) bool {
	return len(a) == len(b) && !slices.ContainsFunc(a, func(name string) bool { return !slices.Contains(b, name) })
}

// compare compares the capability i of the kind k.
func (c *comparison) compare(k kind, i int, name string) {
	first := c.entries[0]
	switch c.mode {
	case compareDiffer:
		second := c.entries[1]
		if c.missing(first, k, i) && c.missing(second, k, i) || c.same(first, second, k, i) {
			return
		}
		a, b := c.value(first, k, i), c.value(second, k, i)
		switch sep := ", "; {
		case k == text && a == b:
		case k == boolean && !c.quiet:
			fmt.Fprintf(&c.out, "\t%s: %s:%s.\n", name, a, b)
		default:
			fmt.Fprintf(&c.out, "\t%s: %s%s%s.\n", name, a, sep, b)
		}
		return
	case compareCommon, compareNeither:
		if first.lacks(k, i) != (c.mode == compareNeither) {
			return
		}
		for _, e := range c.entries[1:] {
			if !c.same(first, e, k, i) {
				return
			}
		}
	}
	if c.mode == compareNeither {
		fmt.Fprintf(&c.out, "\t!%s.\n", name)
		return
	}
	v := c.value(first, k, i)
	if k == text && !first.strs[i].ok() {
		v = "''"
	}
	fmt.Fprintf(&c.out, "\t%s= %s.\n", name, v)
}

// lacks reports whether the entry says nothing about the capability i of the
// kind k. An entry always says something about a flag.
func (e *entry) lacks(k kind, i int) bool {
	switch k {
	case boolean:
		return e.bools[i] == absent
	case number:
		return e.nums[i] == absent
	default:
		return e.strs[i].state == absent
	}
}

// missing reports whether the entry e has no value for the capability i of the
// kind k that a comparison shows. A quiet comparison shows a cancelled one.
func (c *comparison) missing(e *entry, k kind, i int) bool {
	if e.lacks(k, i) {
		return true
	}
	if c.quiet {
		return false
	}
	switch k {
	case boolean:
		return e.bools[i] < 0
	case number:
		return e.nums[i] < 0
	default:
		return !e.strs[i].ok()
	}
}

// same reports whether a and b have the same value for the capability i of the
// kind k.
func (c *comparison) same(a, b *entry, k kind, i int) bool {
	switch k {
	case boolean:
		return a.bools[i] == b.bools[i]
	case number:
		return a.nums[i] == b.nums[i]
	default:
		return sameString(i, a.strs[i], b.strs[i], c.noPads)
	}
}

// sameString reports whether a and b are the same value of the string i. With
// noPads, padding does not count.
func sameString(i int, a, b str, noPads bool) bool {
	if a.ok() && b.ok() && noPads && i != terminfo.AcsChars {
		return stripPads(a.s) == stripPads(b.s)
	}
	return a == b
}

// stripPads returns s without its marks of padding, such as "$<5>".
func stripPads(s string) string {
	var b strings.Builder
	for {
		before, after, ok := strings.Cut(s, "$<")
		b.WriteString(before)
		if !ok {
			return b.String()
		}
		s = strings.TrimLeft(after, "0123456789.*/>")
	}
}

// value returns the text of the capability i of the kind k of e.
func (c *comparison) value(e *entry, k kind, i int) string {
	none, off := "NULL", "NULL"
	if c.quiet {
		none, off = "-", "@"
	}
	state := 0
	switch k {
	case boolean:
		if state = e.bools[i]; state >= 0 {
			return [...]string{"F", "T"}[min(state, 1)]
		}
	case number:
		if state = e.nums[i]; state >= 0 {
			return strconv.Itoa(state)
		}
	default:
		if state = e.strs[i].state; state == 0 {
			s := c.expand(e.strs[i].s)
			if c.mode == compareDiffer {
				s = s[:min(len(s), maxText)]
			}
			return "'" + s + "'"
		}
	}
	if state == absent {
		return none
	}
	return off
}

// changes returns the predicate that shows the entry first as a change of the
// entries used. The first of them that has a capability gives its value.
func changes(first *entry, used []*entry, noPads bool) predicate {
	return func(k kind, i int) (show, on bool) {
		switch k {
		case boolean:
			set := 0
			for _, e := range used {
				if set = e.bools[i]; set != 0 {
					break
				}
			}
			return set != first.bools[i], set == 0
		case number:
			n := absent
			for _, e := range used {
				if e.nums[i] >= 0 {
					n = e.nums[i]
					break
				}
			}
			return n != first.nums[i], true
		default:
			s := str{state: absent}
			for _, e := range used {
				if e.strs[i].state != absent {
					s = e.strs[i]
					break
				}
			}
			own := first.strs[i]
			switch {
			case s.state == cancelled:
				return own.state != absent, true
			case s.state == absent && own.state == absent:
				return false, false
			}
			return s.state == absent || own.state == absent || !sameString(i, s, own, noPads), true
		}
	}
}
