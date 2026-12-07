package diff

import "math"

// This file finds the lines that change from one file to the other. It
// follows the algorithm of the paper by Eugene W. Myers, "An O(ND)
// Difference Algorithm and Its Variations", Algorithmica 1 (1986). The
// variant in linear space finds the middle of a shortest edit script from
// both ends at once, and divides the problem there. Several scripts of the
// same length can exist. The order of the search and the moves of the
// changes after it are chosen so that the applet picks the script that GNU
// diff picks, which the tests compare.
//
// The rules that make the search fast on large files were found by tests
// of GNU diff 3.12 on chosen inputs: which lines go before the search
// (discard), when a search stops (the limit), which point it then takes
// (furthest), and which parts after it are searched in full.

// analysis holds the state of one comparison of two sequences of classes.
// Equal lines have equal classes.
type analysis struct {
	// a and b are the classes of the lines that the search sees, after
	// discard takes lines out.
	a, b []int
	// ca and cb mark the lines of a and b that change.
	ca, cb []bool
	// fd and bd hold the furthest x on each diagonal, forward and
	// backward, at the index diagonal+off.
	fd, bd []int
	off    int
	// limit is the number of edits after which a search gives up the
	// shortest script, or 0 for no limit.
	limit int
	// done ends the search early when it closes.
	done <-chan struct{}
}

// compare returns the changed lines of the two files whose lines have the
// classes a and b.
//
// Unless minimal is true, a search that needs more edits than about the
// square root of the number of lines stops at the point that it reached
// furthest, so that two large files with many changes take time that is
// not quadratic. The part of the problem on the side of that point that
// the search reached is then searched in full, and the other part with
// the limit again. done ends the work early when it closes, and the result is
// then of no use.
//
// rawA and rawB are the classes of the lines as bytes, before the options
// that ignore case and white space. The lines that match as bytes at the
// start and at the end take no part in the search, as GNU diff takes them
// out before it reads the lines.
func compare(done <-chan struct{}, a, b, rawA, rawB []int, horizon int, minimal bool) (changedA, changedB []bool) {
	changedA = make([]bool, len(a))
	changedB = make([]bool, len(b))
	// The lines that match at the start and at the end do not change.
	// The search sees horizon of them at each side.
	pre := 0
	for pre < len(a) && pre < len(b) && rawA[pre] == rawB[pre] {
		pre++
	}
	suf := 0
	for suf < len(a)-pre && suf < len(b)-pre && rawA[len(a)-1-suf] == rawB[len(b)-1-suf] {
		suf++
	}
	pre = max(pre-horizon, 0)
	suf = max(suf-horizon, 0)
	ma, mb := a[pre:len(a)-suf], b[pre:len(b)-suf]
	// A line with no equal line in the other file always changes. The
	// search runs on the other lines only.
	top := 0
	for _, c := range ma {
		top = max(top, c+1)
	}
	for _, c := range mb {
		top = max(top, c+1)
	}
	countA := make([]int32, top)
	countB := make([]int32, top)
	for _, c := range ma {
		countA[c]++
	}
	for _, c := range mb {
		countB[c]++
	}
	keepA := discard(ma, countB, changedA[pre:], minimal)
	keepB := discard(mb, countA, changedB[pre:], minimal)
	an := &analysis{
		a:    make([]int, len(keepA)),
		b:    make([]int, len(keepB)),
		ca:   make([]bool, len(keepA)),
		cb:   make([]bool, len(keepB)),
		done: done,
	}
	if !minimal {
		an.limit = 1
		for n := len(keepA) + len(keepB) + 3; n != 0; n >>= 2 {
			an.limit <<= 1
		}
		an.limit = max(an.limit, 4096)
	}
	for i, k := range keepA {
		an.a[i] = ma[k]
	}
	for i, k := range keepB {
		an.b[i] = mb[k]
	}
	// The diagonals run from -len(b)-1 to len(a)+1, with one more at each
	// side for the edges of the search.
	n := len(an.a) + len(an.b) + 3
	an.fd = make([]int, n)
	an.bd = make([]int, n)
	an.off = len(an.b) + 1
	an.seq(0, len(an.a), 0, len(an.b), minimal)
	for i, k := range keepA {
		changedA[pre+k] = an.ca[i]
	}
	for i, k := range keepB {
		changedB[pre+k] = an.cb[i]
	}
	ea, eb := len(a)-suf, len(b)-suf
	shift(ma, changedA[pre:ea], changedB[pre:eb])
	shift(mb, changedB[pre:eb], changedA[pre:ea])
	return changedA, changedB
}

// The marks of discard.
const (
	// stay is a line that the search sees.
	stay = iota
	// gone is a line with no equal line in the other file.
	gone
	// maybe is a line with many equal lines in the other file, which
	// goes when lines that go surround it.
	maybe
)

// discard marks the lines of lines that the search does not see as
// changed, and returns the indexes of the other lines. count holds the
// number of lines of each class in the other file. With minimal, every
// line stays.
//
// A line with no equal line in the other file always changes. A line with
// many equal lines in the other file can match in many places and makes
// the search slow. It goes too when it is inside a run of lines that go,
// and not near the ends of the run. GNU diff does the same, so that the
// two find the same script.
func discard(lines []int, count []int32, changed []bool, minimal bool) []int {
	keep := make([]int, 0, len(lines))
	if minimal {
		for i := range lines {
			keep = append(keep, i)
		}
		return keep
	}
	// many is 5 for fewer than 256 lines, and doubles for each factor
	// of 4 in the number of lines after that.
	many := int32(5)
	for t := len(lines) / 64 >> 2; t > 0; t >>= 2 {
		many *= 2
	}
	marks := make([]byte, len(lines))
	for i, c := range lines {
		switch n := count[c]; {
		case n == 0:
			marks[i] = gone
		case n > many:
			marks[i] = maybe
		}
	}
	settle(marks)
	for i, m := range marks {
		if m != stay {
			changed[i] = true
			continue
		}
		keep = append(keep, i)
	}
	return keep
}

// settle decides each line marked maybe in marks: it goes, or it stays.
// A run is a sequence of lines that all go or maybe go, and that starts
// and ends with a line that goes.
func settle(marks []byte) {
	for i := 0; i < len(marks); {
		switch marks[i] {
		case stay:
			i++
			continue
		case maybe:
			// It comes before the first line of a run that goes.
			marks[i] = stay
			i++
			continue
		}
		next := i
		maybes := 0
		for next < len(marks) && marks[next] != stay {
			if marks[next] == maybe {
				maybes++
			}
			next++
		}
		end := next
		for marks[end-1] == maybe {
			end--
			marks[end] = stay
			maybes--
		}
		settleRun(marks[i:end], maybes)
		i = next
	}
}

// settleRun decides the lines marked maybe in the run run, which holds
// maybes of them.
func settleRun(run []byte, maybes int) {
	// A run where a quarter of the lines or more are maybe keeps them
	// all.
	if maybes*4 > len(run) {
		for j, m := range run {
			if m == maybe {
				run[j] = stay
			}
		}
		return
	}
	// A sequence of at least long lines marked maybe stays. long is 2
	// for a run of fewer than 16 lines, and grows with the square root
	// of its length.
	long := 1
	for t := len(run) >> 4; t > 0; t >>= 2 {
		long <<= 1
	}
	long++
	for j := 0; j < len(run); {
		if run[j] != maybe {
			j++
			continue
		}
		k := j
		for k < len(run) && run[k] == maybe {
			k++
		}
		if k-j >= long {
			clear(run[j:k])
		}
		j = k
	}
	// Near each end of the run, a line marked maybe stays, up to the
	// first 3 lines that go in a row, or the first line that goes at
	// least 8 lines from the end.
	near := func(at func(j int) *byte) {
		inRow := 0
		for j := 0; j < len(run); j++ {
			m := at(j)
			if j >= 8 && *m == gone {
				return
			}
			switch *m {
			case maybe:
				*m = stay
				inRow = 0
			case stay:
				inRow = 0
			default:
				inRow++
			}
			if inRow == 3 {
				return
			}
		}
	}
	near(func(j int) *byte { return &run[j] })
	near(func(j int) *byte { return &run[len(run)-1-j] })
}

// seq marks the changes between a[xoff:xlim] and b[yoff:ylim]. Without
// minimal, a search can stop at its limit of edits.
func (an *analysis) seq(xoff, xlim, yoff, ylim int, minimal bool) {
	for {
		select {
		case <-an.done:
			return
		default:
		}
		// Lines that match at both ends do not change.
		for xoff < xlim && yoff < ylim && an.a[xoff] == an.b[yoff] {
			xoff++
			yoff++
		}
		for xlim > xoff && ylim > yoff && an.a[xlim-1] == an.b[ylim-1] {
			xlim--
			ylim--
		}
		switch {
		case xoff == xlim:
			for y := yoff; y < ylim; y++ {
				an.cb[y] = true
			}
			return
		case yoff == ylim:
			for x := xoff; x < xlim; x++ {
				an.ca[x] = true
			}
			return
		}
		xmid, ymid, loMin, hiMin := an.middle(xoff, xlim, yoff, ylim, minimal)
		if (xmid == xoff && ymid == yoff) || (xmid == xlim && ymid == ylim) {
			// A split at an end makes no progress. It cannot come from
			// a search that runs to its end, but take every line as
			// changed rather than loop.
			for x := xoff; x < xlim; x++ {
				an.ca[x] = true
			}
			for y := yoff; y < ylim; y++ {
				an.cb[y] = true
			}
			return
		}
		// Recurse on the smaller half, and loop on the other, so that
		// the depth of the stack stays small.
		if xmid-xoff+ymid-yoff < xlim-xmid+ylim-ymid {
			an.seq(xoff, xmid, yoff, ymid, loMin)
			xoff, yoff, minimal = xmid, ymid, hiMin
		} else {
			an.seq(xmid, xlim, ymid, ylim, hiMin)
			xlim, ylim, minimal = xmid, ymid, loMin
		}
	}
}

// middle returns a point on a shortest edit script from (xoff, yoff) to
// (xlim, ylim). The first and the last lines of both ranges differ.
//
// Without minimal, a search that passes the limit of edits returns the
// point that it reached furthest instead. loMin and hiMin then say which
// half of the problem is searched in full after: the half on the side of
// the search that won, which a shortest script joins. After a search that
// ends where the two searches meet, both halves are searched in full.
//
// The diagonal k holds the points where x-y = k. The forward search starts
// on the diagonal xoff-yoff, and the backward search on xlim-ylim. Each
// step extends each search by one edit, and the searches stop where they
// meet.
func (an *analysis) middle(xoff, xlim, yoff, ylim int, minimal bool) (x, y int, loMin, hiMin bool) {
	a, b, fd, bd, off := an.a, an.b, an.fd, an.bd, an.off
	dmin, dmax := xoff-ylim, xlim-yoff
	fmid, bmid := xoff-yoff, xlim-ylim
	fmin, fmax := fmid, fmid
	bmin, bmax := bmid, bmid
	odd := (fmid-bmid)&1 != 0
	fd[off+fmid] = xoff
	bd[off+bmid] = xlim
	for c := 1; ; c++ {
		if c&255 == 0 {
			select {
			case <-an.done:
				return (xoff + xlim) / 2, (yoff + ylim) / 2, true, true
			default:
			}
		}
		if !minimal && an.limit > 0 && c > an.limit {
			x, y, forward := an.furthest(xoff, xlim, yoff, ylim, fmin, fmax, bmin, bmax)
			return x, y, forward, !forward
		}
		// Extend the forward search by one diagonal at each side,
		// inside the box.
		if fmin > dmin {
			fmin--
			fd[off+fmin-1] = -1
		} else {
			fmin++
		}
		if fmax < dmax {
			fmax++
			fd[off+fmax+1] = -1
		} else {
			fmax--
		}
		for d := fmax; d >= fmin; d -= 2 {
			lo, hi := fd[off+d-1], fd[off+d+1]
			x := hi
			if lo >= hi {
				x = lo + 1
			}
			y := x - d
			for x < xlim && y < ylim && a[x] == b[y] {
				x++
				y++
			}
			fd[off+d] = x
			if odd && bmin <= d && d <= bmax && bd[off+d] <= x {
				return x, y, true, true
			}
		}
		// Extend the backward search in the same way.
		if bmin > dmin {
			bmin--
			bd[off+bmin-1] = math.MaxInt
		} else {
			bmin++
		}
		if bmax < dmax {
			bmax++
			bd[off+bmax+1] = math.MaxInt
		} else {
			bmax--
		}
		for d := bmax; d >= bmin; d -= 2 {
			lo, hi := bd[off+d-1], bd[off+d+1]
			x := hi - 1
			if lo < hi {
				x = lo
			}
			y := x - d
			for x > xoff && y > yoff && a[x-1] == b[y-1] {
				x--
				y--
			}
			bd[off+d] = x
			if !odd && fmin <= d && d <= fmax && x <= fd[off+d] {
				return x, y, true, true
			}
		}
	}
}

// furthest returns the point that the forward or the backward search
// reached furthest from its start, after a search that took too long, and
// whether it is the point of the forward search.
func (an *analysis) furthest(xoff, xlim, yoff, ylim, fmin, fmax, bmin, bmax int) (x, y int, forward bool) {
	fx, fy, fbest := xoff, yoff, -1
	for d := fmax; d >= fmin; d -= 2 {
		x := min(an.fd[an.off+d], xlim)
		y := x - d
		if y > ylim {
			x, y = ylim+d, ylim
		}
		if x+y > fbest {
			fx, fy, fbest = x, y, x+y
		}
	}
	bx, by, bbest := xlim, ylim, math.MaxInt
	for d := bmax; d >= bmin; d -= 2 {
		x := max(an.bd[an.off+d], xoff)
		y := x - d
		if y < yoff {
			x, y = yoff+d, yoff
		}
		if x+y < bbest {
			bx, by, bbest = x, y, x+y
		}
	}
	if fbest-(xoff+yoff) > (xlim+ylim)-bbest {
		return fx, fy, true
	}
	return bx, by, false
}

// shift moves each run of changed lines of one file, whose classes are
// lines and whose changes are changed, as far down as it can go, and then
// back up to the lowest place where it meets a run of changes in the other
// file, whose changes are other. A run moves by one line when the line
// above it equals its last line, or the line below it equals its first
// line. Runs that touch merge. The moves keep the number of changes, and
// put an insertion beside a deletion, so that the output shows one change
// in place of two.
func shift(lines []int, changed, other []bool) {
	gap := gaps(other)
	n := len(lines)
	// u counts the lines of this file before i that do not change. The
	// u-th line that does not change in this file matches the u-th in
	// the other file.
	i, u := 0, 0
	for {
		for i < n && !changed[i] {
			i++
			u++
		}
		if i == n {
			return
		}
		start := i
		for i < n && changed[i] {
			i++
		}
		meet := -1
		for {
			length := i - start
			for start > 0 && lines[start-1] == lines[i-1] {
				start--
				i--
				changed[start], changed[i] = true, false
				u--
				for start > 0 && changed[start-1] {
					start--
				}
			}
			meet = -1
			if gap[u] {
				meet = i
			}
			for i < n && lines[start] == lines[i] {
				changed[start], changed[i] = false, true
				start++
				i++
				u++
				for i < n && changed[i] {
					i++
				}
				if gap[u] {
					meet = i
				}
			}
			if length == i-start {
				break
			}
		}
		for meet >= 0 && meet < i {
			start--
			i--
			changed[start], changed[i] = true, false
			u--
		}
	}
}

// gaps returns, for each u from 0 to the number of lines that do not
// change, whether a changed line comes just before the u-th line that does
// not change, or before the end for the last u.
func gaps(changed []bool) []bool {
	var gap []bool
	prev := false
	for _, c := range changed {
		if !c {
			gap = append(gap, prev)
		}
		prev = c
	}
	return append(gap, prev)
}
