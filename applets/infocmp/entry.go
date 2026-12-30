package infocmp

import (
	"slices"
	"strings"

	"github.com/xo/hail/applets/internal/tinfo"
	"github.com/xo/terminfo"
)

// The values of a capability that is not there. A flag has 0 for that, and a
// number has -1. An entry can also cancel a capability, which it would have
// from the entry that it uses.
const (
	absent    = -1
	cancelled = -2
)

// str is the value of a string capability.
type str struct {
	// state is 0 for a string that is there, absent or cancelled.
	state int
	s     string
}

// ok reports whether the string is there.
func (s str) ok() bool { return s.state == 0 }

// entry is the description of a terminal. Each list holds the standard
// capabilities in the order of the compiled entry, and then the extended ones
// in the order of their names.
type entry struct {
	// names holds the names of the terminal, with "|" between them.
	names string
	bools []int
	nums  []int
	strs  []str
	// extBools, extNums and extStrs are the names of the extended
	// capabilities.
	extBools, extNums, extStrs []string
	// uses holds the names of the entries that this one uses, for an entry of
	// a source file.
	uses []string
	// savedSgr is the string sgr while a listing for termcap leaves it out.
	savedSgr str
}

// newEntry returns the entry ti, with its extended capabilities when extended
// is true.
func newEntry(ti *terminfo.Terminfo, extended bool) *entry {
	e := &entry{
		names: tinfo.Printable(strings.Join(ti.Names, "|")),
		bools: make([]int, terminfo.CapCountBool),
		nums:  make([]int, terminfo.CapCountNum),
		strs:  make([]str, terminfo.CapCountString),
	}
	flag := func(on, missing bool) int {
		switch {
		case missing:
			return cancelled
		case on:
			return 1
		}
		return 0
	}
	num := func(m map[int]int, i int) int {
		if n, ok := m[i]; ok {
			return n
		}
		return absent
	}
	text := func(b []byte, missing bool) str {
		switch {
		case missing:
			return str{state: cancelled}
		case b == nil:
			return str{state: absent}
		}
		return str{s: string(b)}
	}
	for i := range e.bools {
		e.bools[i] = flag(ti.Bools[i], ti.BoolsM[i])
	}
	for i := range e.nums {
		e.nums[i] = num(ti.Nums, i)
	}
	for i := range e.strs {
		e.strs[i] = text(ti.Strings[i], ti.StringsM[i])
	}
	if !extended {
		return e
	}
	for _, i := range byName(ti.ExtBoolNames) {
		e.extBools = append(e.extBools, tinfo.Printable(string(ti.ExtBoolNames[i])))
		e.bools = append(e.bools, flag(ti.ExtBools[i], ti.ExtBoolsM[i]))
	}
	for _, i := range byName(ti.ExtNumNames) {
		e.extNums = append(e.extNums, tinfo.Printable(string(ti.ExtNumNames[i])))
		e.nums = append(e.nums, num(ti.ExtNums, i))
	}
	for _, i := range byName(ti.ExtStringNames) {
		e.extStrs = append(e.extStrs, tinfo.Printable(string(ti.ExtStringNames[i])))
		e.strs = append(e.strs, text(ti.ExtStrings[i], ti.ExtStringsM[i]))
	}
	return e
}

// byName returns the keys of names in the order of the names.
func byName(names map[int][]byte) []int {
	keys := make([]int, 0, len(names))
	for i := range names {
		keys = append(keys, i)
	}
	slices.SortFunc(keys, func(a, b int) int {
		if c := strings.Compare(string(names[a]), string(names[b])); c != 0 {
			return c
		}
		return a - b
	})
	return keys
}

// align gives the entries the same extended capabilities, so that one place
// means one capability in each of them.
func align(entries []*entry) {
	// The compiled form holds each cancelled capability as a string. It is
	// a flag or a number when another entry says so.
	var bools, nums, strs []string
	for _, e := range entries {
		bools = append(bools, e.extBools...)
		nums = append(nums, e.extNums...)
	}
	for _, e := range entries {
		std := terminfo.CapCountString
		for i := 0; i < len(e.extStrs); {
			name := e.extStrs[i]
			isBool, isNum := slices.Contains(bools, name), slices.Contains(nums, name)
			if e.strs[std+i].state != cancelled || !isBool && !isNum {
				i++
				continue
			}
			e.extStrs = slices.Delete(e.extStrs, i, i+1)
			e.strs = slices.Delete(e.strs, std+i, std+i+1)
			if isNum && !isBool {
				e.extNums, e.nums = append(e.extNums, name), append(e.nums, cancelled)
			}
		}
		strs = append(strs, e.extStrs...)
	}
	for _, list := range []*[]string{&bools, &nums, &strs} {
		slices.Sort(*list)
		*list = slices.Compact(*list)
	}
	for _, e := range entries {
		e.bools = realign(e.bools, terminfo.CapCountBool, e.extBools, bools, 0)
		e.nums = realign(e.nums, terminfo.CapCountNum, e.extNums, nums, absent)
		e.strs = realign(e.strs, terminfo.CapCountString, e.extStrs, strs, str{state: absent})
		e.extBools, e.extNums, e.extStrs = bools, nums, strs
	}
}

// realign returns values, whose first std values are the standard ones, with
// one value for each name of want. have names the values that are there, and
// none is the value of the others.
func realign[T any](values []T, std int, have, want []string, none T) []T {
	out := slices.Clone(values[:std])
	for _, name := range want {
		v := none
		if i := slices.Index(have, name); i >= 0 {
			v = values[std+i]
		}
		out = append(out, v)
	}
	return out
}

// kind is a kind of capability.
type kind int

const (
	boolean kind = iota
	number
	text
)

// count returns the number of the capabilities of the kind k in e.
func (e *entry) count(k kind) int {
	switch k {
	case boolean:
		return len(e.bools)
	case number:
		return len(e.nums)
	default:
		return len(e.strs)
	}
}

// standard returns the number of the standard capabilities of the kind k.
func standard(k kind) int {
	switch k {
	case boolean:
		return terminfo.CapCountBool
	case number:
		return terminfo.CapCountNum
	default:
		return terminfo.CapCountString
	}
}

// form is a set of names for the capabilities.
type form int

const (
	// terminfoNames are the short names of terminfo.
	terminfoNames form = iota
	// variableNames are the names of the variables of C.
	variableNames
	// termcapNames are the names of termcap.
	termcapNames
)

// name returns the name of the capability i of the kind k in the form names.
func (e *entry) name(k kind, i int, names form) string {
	if std := standard(k); i >= std {
		return [][]string{e.extBools, e.extNums, e.extStrs}[k][i-std]
	}
	return [...][3]func(int) string{
		terminfoNames: {terminfo.BoolCapNameShort, terminfo.NumCapNameShort, terminfo.StringCapNameShort},
		variableNames: {terminfo.BoolCapName, terminfo.NumCapName, terminfo.StringCapName},
		termcapNames:  {terminfo.BoolCapNameTermcap, terminfo.NumCapNameTermcap, terminfo.StringCapNameTermcap},
	}[names][k](i)
}

// The ways to sort the capabilities.
const (
	sortDefault = iota
	sortNone
	sortShort
	sortLong
	sortTermcap
)

// order returns the places of the capabilities of the kind k in the order of
// the names that mode asks for. The extended ones come last.
func (e *entry) order(k kind, mode int) []int {
	list := make([]int, e.count(k))
	for i := range list {
		list[i] = i
	}
	if mode != sortNone {
		names := [...]form{sortShort: terminfoNames, sortLong: variableNames, sortTermcap: termcapNames}[mode]
		slices.SortStableFunc(list[:standard(k)], func(a, b int) int {
			return strings.Compare(e.name(k, a, names), e.name(k, b, names))
		})
	}
	return list
}

// written returns the number of the standard capabilities of the kind k that
// are not only for termcap.
func written(k kind) int {
	bools, nums, strs := tinfo.Written()
	return [...]int{boolean: bools, number: nums, text: strs}[k]
}
