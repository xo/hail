package diff

import "math"

// hunk is one run of changes: the lines a0 to a1 of the first file become
// the lines b0 to b1 of the second, both ranges half open and counted from
// 0. One of the ranges can be empty.
type hunk struct {
	a0, a1, b0, b1 int
	// ignore is true when every line of the hunk can change without a
	// report, under -B and -I.
	ignore bool
}

// script returns the runs of changes that the changed lines of both files
// make.
func script(ca, cb []bool) []hunk {
	var hs []hunk
	i, j := 0, 0
	for i < len(ca) || j < len(cb) {
		if (i < len(ca) && ca[i]) || (j < len(cb) && cb[j]) {
			h := hunk{a0: i, b0: j}
			for i < len(ca) && ca[i] {
				i++
			}
			for j < len(cb) && cb[j] {
				j++
			}
			h.a1, h.b1 = i, j
			hs = append(hs, h)
			continue
		}
		i++
		j++
	}
	return hs
}

// markIgnored sets ignore on each hunk whose lines ig ignores.
func markIgnored(hs []hunk, a, b *text, ig *ignorer) {
	if ig == nil {
		return
	}
	for k := range hs {
		h := &hs[k]
		h.ignore = true
		for i := h.a0; i < h.a1 && h.ignore; i++ {
			h.ignore = ig.ignores(a.lines[i])
		}
		for i := h.b0; i < h.b1 && h.ignore; i++ {
			h.ignore = ig.ignores(b.lines[i])
		}
	}
}

// reported returns the hunks that are not ignored.
func reported(hs []hunk) []hunk {
	var out []hunk
	for _, h := range hs {
		if !h.ignore {
			out = append(out, h)
		}
	}
	return out
}

// groups splits the hunks into the groups that a format with context lines
// of context shows together. A hunk joins the group before it when fewer
// than 2*context+1 lines that do not change lie between them, so that the
// context lines of the two touch. An ignored hunk joins only when it lies
// within the context lines of the hunk before it. A group of ignored hunks
// only is left out.
func groups(hs []hunk, context int) [][]hunk {
	var gs [][]hunk
	for i := 0; i < len(hs); {
		start := i
		for i+1 < len(hs) {
			gap := hs[i+1].a0 - hs[i].a1
			limit := 2*context + 1
			if context > (math.MaxInt-1)/2 {
				limit = math.MaxInt
			}
			if hs[i+1].ignore {
				limit = context
			}
			if gap >= limit {
				break
			}
			i++
		}
		i++
		g := hs[start:i]
		if len(reported(g)) > 0 {
			gs = append(gs, g)
		}
	}
	return gs
}
