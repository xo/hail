package tinfo

import (
	"strings"

	"github.com/xo/terminfo"
)

// Written returns the numbers of the flags, the numbers and the strings that a
// compiled entry holds without the extended capabilities. The capabilities
// after those are only for termcap, and their names start with "OT".
func Written() (bools, nums, strs int) {
	count := func(last int, name func(int) string) int {
		for i := range last {
			if strings.HasPrefix(name(i), "OT") {
				return i
			}
		}
		return last
	}
	return count(terminfo.CapCountBool, terminfo.BoolCapNameShort),
		count(terminfo.CapCountNum, terminfo.NumCapNameShort),
		count(terminfo.CapCountString, terminfo.StringCapNameShort)
}

// Plain returns the entry ti without its extended capabilities and those that
// are only for termcap, as tic and infocmp compile it without -x.
func Plain(ti *terminfo.Terminfo) *terminfo.Terminfo {
	bools, nums, strs := Written()
	c := *ti
	c.Bools, c.BoolsM = below(ti.Bools, bools), below(ti.BoolsM, bools)
	c.Nums, c.NumsM = below(ti.Nums, nums), below(ti.NumsM, nums)
	c.Strings, c.StringsM = below(ti.Strings, strs), below(ti.StringsM, strs)
	c.ExtBools, c.ExtBoolsM, c.ExtBoolNames = nil, nil, nil
	c.ExtNums, c.ExtNumNames = nil, nil
	c.ExtStrings, c.ExtStringsM, c.ExtStringNames = nil, nil, nil
	return &c
}

// below returns the values of m for the capabilities before last.
func below[T any](m map[int]T, last int) map[int]T {
	out := make(map[int]T, len(m))
	for i, v := range m {
		if i < last {
			out[i] = v
		}
	}
	return out
}
