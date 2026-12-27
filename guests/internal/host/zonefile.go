//go:build !tinygo && !js && !wasip1

package host

import (
	"encoding/binary"
	"math"
	"time"
)

// lastChange is the year of the last change of the clock that ZoneFile writes
// one by one. The rule at the end of the file gives the later ones. The data of
// Morocco, which has no rule, ends in 2087.
const lastChange = 2100

// Offset holds the offset of a time zone from UTC between two changes of the
// clock.
type Offset struct {
	// Start and End are the seconds since the epoch of the changes. The
	// offset holds from Start until just before End.
	Start, End int64
	// East is the offset in seconds east of UTC.
	East int
	// Summer reports whether it is summer time.
	Summer bool
	// Name is the abbreviation of the zone, as in EST.
	Name string
}

// OffsetAt returns the offset of the zone loc at the seconds sec since the
// epoch.
func OffsetAt(loc *time.Location, sec int64) Offset {
	t := time.Unix(sec, 0).In(loc)
	o := Offset{Start: math.MinInt64, End: math.MaxInt64, Summer: t.IsDST()}
	o.Name, o.East = t.Zone()
	start, _ := t.ZoneBounds()
	end := boundAfter(t)
	if !start.IsZero() {
		o.Start = start.Unix()
	}
	if !end.IsZero() {
		o.End = end.Unix()
	}
	return o
}

// ZoneFile returns the time zone loc in the format of a file of the database
// of time zones (RFC 9636), for an interpreter that reads such a file, on a
// system that has none.
func ZoneFile(loc *time.Location) []byte {
	type kind struct {
		east   int
		summer bool
		name   string
	}
	var (
		kinds []kind
		names []byte
		at    []byte
		index []byte
		types []byte
	)
	indexOf := func(o Offset) byte {
		k := kind{o.East, o.Summer, o.Name}
		for i, have := range kinds {
			if have == k {
				return byte(i)
			}
		}
		kinds = append(kinds, k)
		types = binary.BigEndian.AppendUint32(types, uint32(int32(k.east)))
		summer := byte(0)
		if k.summer {
			summer = 1
		}
		types = append(types, summer, byte(len(names)))
		names = append(append(names, k.name...), 0)
		return byte(len(kinds) - 1)
	}
	limit := time.Date(lastChange, time.January, 1, 0, 0, 0, 0, time.UTC)
	// The first kind is the one before the first change.
	o := OffsetAt(loc, math.MinInt32*4)
	last := indexOf(o)
	for o.End < limit.Unix() {
		o = OffsetAt(loc, o.End)
		if i := indexOf(o); i != last {
			at = binary.BigEndian.AppendUint64(at, uint64(o.Start))
			index = append(index, i)
			last = i
		}
	}
	header := func(changes, kinds, names int) []byte {
		b := append([]byte("TZif2"), make([]byte, 15)...)
		for _, n := range []int{0, 0, 0, changes, kinds, names} {
			b = binary.BigEndian.AppendUint32(b, uint32(n))
		}
		return b
	}
	// The first block is the one of version 1. Each reader of version 2 skips
	// it.
	b := append(header(0, 1, 1), make([]byte, 7)...)
	b = append(b, header(len(index), len(kinds), len(names))...)
	for _, part := range [][]byte{at, index, types, names} {
		b = append(b, part...)
	}
	return append(b, "\n"+Zone(limit, loc)+"\n"...)
}
