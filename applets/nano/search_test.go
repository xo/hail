package nano

import (
	"bytes"
	"context"
	"testing"
)

// FuzzSearch searches random texts for random patterns, forward and back
// (D55). A search must not panic, and a match must lie in one line of the
// text. A fixed pattern that the case must match finds that text.
func FuzzSearch(f *testing.F) {
	f.Add([]byte("foo\nbar\r\nFoo"), "foo", uint16(2), uint8(0))
	f.Add([]byte("aaaa\naaaa"), "(a*)*b", uint16(0), uint8(1))
	f.Add([]byte("x\xffy\n中文"), "文", uint16(9), uint8(2))
	f.Add([]byte(""), "^$", uint16(0), uint8(3))
	f.Fuzz(func(t *testing.T, data []byte, pattern string, from uint16, mode uint8) {
		if len(data) > 1<<12 || len(pattern) > 64 || pattern == "" {
			return
		}
		e := &editor{ctx: context.Background(), t: newText(data, '\n')}
		e.regexp, e.matchCase = mode&1 != 0, mode&2 != 0
		re, err := e.compile(pattern)
		if err != nil {
			return
		}
		at := int(from) % (len(data) + 1)
		for _, back := range []bool{false, true} {
			var start int
			var m []int
			var ok bool
			if back {
				start, m, _, ok = e.findBack(re, at)
			} else {
				start, m, _, ok = e.findForward(re, at, true)
			}
			if !ok {
				continue
			}
			if start != m[0] || m[0] < 0 || m[1] < m[0] || m[1] > len(data) {
				t.Fatalf("match %v at %d in a text of %d bytes", m, start, len(data))
			}
			n := e.t.LineOf(m[0])
			line, _ := e.t.Line(n)
			if end := e.t.LineStart(n) + len(line); m[1] > end {
				t.Fatalf("match %v passes the end of line %d at %d", m, n, end)
			}
			if e.matchCase && !e.regexp && !bytes.Equal(data[m[0]:m[1]], []byte(pattern)) {
				t.Fatalf("the fixed pattern %q found %q", pattern, data[m[0]:m[1]])
			}
		}
	})
}
