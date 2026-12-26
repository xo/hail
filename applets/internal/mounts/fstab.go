package mounts

import (
	"strconv"
	"strings"
)

// FstabEntry is one line of an fstab.
type FstabEntry struct {
	Source, Target, Type, Options string
	// Freq and Pass are the numbers for dump(8) and for fsck(8).
	Freq, Pass int
}

// ParseFstab reads the lines of an fstab. It returns the numbers of the lines
// that it cannot read too. The numbers at the end of a line can be missing,
// and the options too. A text after the numbers is no error.
func ParseFstab(data string) (list []FstabEntry, bad []int) {
	n := 0
	for line := range strings.SplitSeq(data, "\n") {
		n++
		f := strings.FieldsFunc(line, func(r rune) bool { return r == ' ' || r == '\t' || r == '\r' })
		if len(f) == 0 || f[0][0] == '#' {
			continue
		}
		if e, ok := fstabEntry(f); ok {
			list = append(list, e)
		} else {
			bad = append(bad, n)
		}
	}
	return list, bad
}

// fstabEntry returns the entry of the fields f, or false when a field is
// missing or a number is none.
func fstabEntry(f []string) (e FstabEntry, ok bool) {
	if len(f) < 3 {
		return e, false
	}
	e = FstabEntry{Source: Unescape(f[0]), Target: Unescape(f[1]), Type: Unescape(f[2])}
	if len(f) > 3 {
		e.Options = Unescape(f[3])
	}
	for i, to := range [...]*int{&e.Freq, &e.Pass} {
		if len(f) > 4+i {
			var err error
			if *to, err = strconv.Atoi(f[4+i]); err != nil {
				return e, false
			}
		}
	}
	return e, true
}
