package nano

import (
	"bytes"
	"sort"
)

// This file holds the text of the editor: a piece table with its undo
// (EDITOR.md, "The text"). The bytes that the editor read stay in one
// buffer that never changes. Each insert goes to the end of a second
// buffer. The text is a slice of pieces, and each piece names a span of one
// of the two buffers. An undo puts back the pieces of a change, and copies
// no text. The bytes of the file stay as they are, with each line end and
// each byte that is not UTF-8.

// The buffers of a piece.
const (
	bufOrig = iota
	bufAdd
)

// chunkSize is the most bytes of the file that one piece holds when the
// editor reads it, so that a search for a line in a piece stays short.
const chunkSize = 64 << 10

// pieceCost is about the bytes that one piece takes in a change of the
// undo, and changeCost the bytes of a change without its pieces. The
// budget of the undo counts them.
const (
	pieceCost  = 48
	changeCost = 96
)

// piece is a span of one of the two buffers.
type piece struct {
	buf uint8
	off int
	n   int
	// seps counts the bytes in the span that end a line.
	seps int
}

// change is one change of the text, as the undo keeps it. It replaced the
// pieces old at the index at with the pieces new.
type change struct {
	at       int
	old, new []piece
	// before and after are the offsets of the cursor before and after
	// the change.
	before, after int
	// id names the state of the text after the change, so that the
	// editor knows whether the text is the one that it saved.
	id int
}

// cost returns about the bytes that the change c holds.
func (c *change) cost() int {
	return changeCost + pieceCost*(len(c.old)+len(c.new))
}

// text is the text of the editor.
type text struct {
	orig, add []byte
	// sep is the byte that ends a line: '\n' for a file of Unix or DOS,
	// and '\r' for a file of the old Mac.
	sep    byte
	pieces []piece

	// starts holds the offset of the start of each piece, and lines the
	// count of line ends before each piece. Each has one more entry, for
	// the end of the text. They are built again after a change.
	starts, lines []int
	built         bool

	// undo holds the changes, and done counts the changes that apply
	// now. The changes after done can be done again.
	undo []change
	done int
	// cost is the sum of the costs of the changes in undo. When budget
	// is above zero and cost passes it, the oldest changes go.
	cost, budget int
	// lastID is the id of the last change that was made. base is the id
	// of the state before the first change that the undo holds: 0 for
	// the text that the editor read, until the budget drops a change.
	lastID, base int
}

// newText returns a text that holds data, whose lines end with sep.
func newText(data []byte, sep byte) *text {
	t := &text{orig: data, sep: sep}
	for off := 0; off < len(data); off += chunkSize {
		n := min(chunkSize, len(data)-off)
		t.pieces = append(t.pieces, piece{buf: bufOrig, off: off, n: n, seps: bytes.Count(data[off:off+n], []byte{sep})})
	}
	return t
}

// bytesOf returns the bytes of the piece p.
func (t *text) bytesOf(p piece) []byte {
	if p.buf == bufOrig {
		return t.orig[p.off : p.off+p.n]
	}
	return t.add[p.off : p.off+p.n]
}

// index builds the offsets and the counts of lines of the pieces.
func (t *text) index() {
	if t.built {
		return
	}
	t.starts = t.starts[:0]
	t.lines = t.lines[:0]
	off, seps := 0, 0
	for _, p := range t.pieces {
		t.starts = append(t.starts, off)
		t.lines = append(t.lines, seps)
		off += p.n
		seps += p.seps
	}
	t.starts = append(t.starts, off)
	t.lines = append(t.lines, seps)
	t.built = true
}

// Len returns the length of the text in bytes.
func (t *text) Len() int {
	t.index()
	return t.starts[len(t.starts)-1]
}

// Lines returns the count of lines. A text with n line ends has n+1
// lines, and the last one is empty when the text ends with a line end.
func (t *text) Lines() int {
	t.index()
	return t.lines[len(t.lines)-1] + 1
}

// find returns the index of the piece that holds the offset off, and the
// offset in it. An offset at the end of the text gives the count of
// pieces and 0.
func (t *text) find(off int) (int, int) {
	t.index()
	if off >= t.starts[len(t.starts)-1] {
		return len(t.pieces), 0
	}
	off = max(off, 0)
	i := sort.Search(len(t.pieces), func(i int) bool { return t.starts[i+1] > off })
	return i, off - t.starts[i]
}

// LineStart returns the offset of the start of the line n, from 0. A line
// past the last one gives the length of the text.
func (t *text) LineStart(n int) int {
	t.index()
	if n <= 0 {
		return 0
	}
	if n > t.lines[len(t.lines)-1] {
		return t.starts[len(t.starts)-1]
	}
	// the piece that holds the line end number n, from 1
	i := sort.Search(len(t.pieces), func(i int) bool { return t.lines[i+1] >= n })
	b := t.bytesOf(t.pieces[i])
	k := n - t.lines[i]
	pos := 0
	for range k {
		j := bytes.IndexByte(b[pos:], t.sep)
		pos += j + 1
	}
	return t.starts[i] + pos
}

// LineOf returns the line that holds the offset off.
func (t *text) LineOf(off int) int {
	i, in := t.find(off)
	if i == len(t.pieces) {
		return t.Lines() - 1
	}
	return t.lines[i] + bytes.Count(t.bytesOf(t.pieces[i])[:in], []byte{t.sep})
}

// Slice returns a copy of the bytes from the offset from to the offset to.
func (t *text) Slice(from, to int) []byte {
	from, to = max(from, 0), min(to, t.Len())
	if from >= to {
		return nil
	}
	out := make([]byte, 0, to-from)
	i, in := t.find(from)
	for ; i < len(t.pieces) && len(out) < to-from; i++ {
		b := t.bytesOf(t.pieces[i])[in:]
		in = 0
		out = append(out, b[:min(len(b), to-from-len(out))]...)
	}
	return out
}

// Line returns the bytes of the line n without its line end, and the
// length of the line end: 0 for the last line, 2 for CR LF and 1 for the
// rest.
func (t *text) Line(n int) ([]byte, int) {
	start := t.LineStart(n)
	if n >= t.Lines()-1 {
		return t.Slice(start, t.Len()), 0
	}
	end := t.LineStart(n+1) - 1
	b := t.Slice(start, end)
	if t.sep == '\n' && len(b) > 0 && b[len(b)-1] == '\r' {
		return b[:len(b)-1], 2
	}
	return b, 1
}

// split returns the pieces of p before and after the offset in of it.
func (t *text) split(p piece, in int) (piece, piece) {
	b := t.bytesOf(p)
	left := piece{buf: p.buf, off: p.off, n: in, seps: bytes.Count(b[:in], []byte{t.sep})}
	right := piece{buf: p.buf, off: p.off + in, n: p.n - in, seps: p.seps - left.seps}
	return left, right
}

// joins reports whether the piece b follows the piece a in its buffer, so
// that one piece can hold both.
func joins(a, b piece) bool {
	return a.buf == b.buf && a.off+a.n == b.off
}

// Replace deletes del bytes at the offset off, and inserts ins there. It
// records the change for the undo, with the offsets of the cursor before
// and after it. With merge, the change joins the last change when the two
// touch, so that one undo takes back a run of keys.
func (t *text) Replace(off, del int, ins []byte, merge bool, before, after int) {
	size := t.Len()
	off = min(max(off, 0), size)
	del = min(max(del, 0), size-off)
	if del == 0 && len(ins) == 0 {
		return
	}
	i, in := t.find(off)
	j, jn := t.find(off + del)
	var nw []piece
	if in > 0 {
		left, _ := t.split(t.pieces[i], in)
		nw = append(nw, left)
	}
	if len(ins) > 0 {
		p := piece{buf: bufAdd, off: len(t.add), n: len(ins), seps: bytes.Count(ins, []byte{t.sep})}
		t.add = append(t.add, ins...)
		nw = append(nw, p)
	}
	end := j
	if jn > 0 {
		_, right := t.split(t.pieces[j], jn)
		nw = append(nw, right)
		end = j + 1
	}
	// Join the new pieces with their neighbors, so that a run of keys
	// makes one piece and not one piece for each key.
	at := i
	if at > 0 && len(nw) > 0 && joins(t.pieces[at-1], nw[0]) {
		at--
		nw[0] = piece{buf: nw[0].buf, off: t.pieces[at].off, n: t.pieces[at].n + nw[0].n, seps: t.pieces[at].seps + nw[0].seps}
	}
	if end < len(t.pieces) && len(nw) > 0 && joins(nw[len(nw)-1], t.pieces[end]) {
		last := &nw[len(nw)-1]
		last.n += t.pieces[end].n
		last.seps += t.pieces[end].seps
		end++
	}
	nw = coalesce(nw)
	c := change{at: at, old: clonePieces(t.pieces[at:end]), new: nw, before: before, after: after}
	t.record(c, merge)
	t.apply(c.at, len(c.old), c.new)
}

// coalesce joins each run of pieces that follow each other in a buffer.
func coalesce(ps []piece) []piece {
	out := ps[:0]
	for _, p := range ps {
		if p.n == 0 {
			continue
		}
		if k := len(out); k > 0 && joins(out[k-1], p) {
			out[k-1].n += p.n
			out[k-1].seps += p.seps
			continue
		}
		out = append(out, p)
	}
	return out
}

// clonePieces returns a copy of ps.
func clonePieces(ps []piece) []piece {
	return append([]piece(nil), ps...)
}

// apply replaces n pieces at the index at with the pieces ps.
func (t *text) apply(at, n int, ps []piece) {
	tail := clonePieces(t.pieces[at+n:])
	t.pieces = append(append(t.pieces[:at], ps...), tail...)
	t.built = false
}

// record adds the change c, which is not applied yet, to the undo. It
// drops the changes that were undone, and the oldest changes past the
// budget.
func (t *text) record(c change, merge bool) {
	t.undo = t.undo[:t.done]
	t.lastID++
	c.id = t.lastID
	if merge && t.done > 0 {
		last := &t.undo[t.done-1]
		if c.at <= last.at+len(last.new) && c.at+len(c.old) >= last.at {
			t.cost -= last.cost()
			*last = t.merge(*last, c)
			t.cost += last.cost()
			return
		}
	}
	t.undo = append(t.undo, c)
	t.done++
	t.cost += c.cost()
	for t.budget > 0 && t.cost > t.budget && t.done > 1 {
		t.cost -= t.undo[0].cost()
		t.base = t.undo[0].id
		t.undo = append(t.undo[:0], t.undo[1:]...)
		t.done--
	}
}

// merge returns one change that does what a does and then b does. b
// follows a, and the spans of the two touch. The pieces now hold the text
// after a and before b.
func (t *text) merge(a, b change) change {
	lo := min(a.at, b.at)
	hi := max(a.at+len(a.new), b.at+len(b.old))
	var old, nw []piece
	old = append(old, t.pieces[lo:a.at]...)
	old = append(old, a.old...)
	old = append(old, t.pieces[a.at+len(a.new):hi]...)
	nw = append(nw, t.pieces[lo:b.at]...)
	nw = append(nw, b.new...)
	nw = append(nw, t.pieces[b.at+len(b.old):hi]...)
	return change{at: lo, old: old, new: nw, before: a.before, after: b.after, id: b.id}
}

// Undo takes back the last change, and returns the offset of the cursor
// before it. It returns false when there is no change to take back.
func (t *text) Undo() (int, bool) {
	if t.done == 0 {
		return 0, false
	}
	t.done--
	c := t.undo[t.done]
	t.apply(c.at, len(c.new), c.old)
	return c.before, true
}

// Redo makes again the last change that was taken back, and returns the
// offset of the cursor after it. It returns false when there is none.
func (t *text) Redo() (int, bool) {
	if t.done == len(t.undo) {
		return 0, false
	}
	c := t.undo[t.done]
	t.done++
	t.apply(c.at, len(c.old), c.new)
	return c.after, true
}

// State returns the id of the state of the text: the id of the last change
// that applies now, or the id of the first state that the undo holds. The
// editor keeps the state that it saved, and the text is changed when the
// state differs.
func (t *text) State() int {
	if t.done == 0 {
		return t.base
	}
	return t.undo[t.done-1].id
}

// Bytes returns a copy of the whole text.
func (t *text) Bytes() []byte {
	return t.Slice(0, t.Len())
}
