package more

import (
	"bytes"
	"strings"
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of more and compares the answers with more of
// util-linux.
func TestGolden(t *testing.T) {
	applettest.Golden(t, More)
}

// TestSource checks the reads, the bytes put back and the moves of a
// source.
func TestSource(t *testing.T) {
	data := strings.Repeat("abcdefghij", 1000)
	s := newSource(strings.NewReader(data), true)
	var got []byte
	// The loop ends after one byte more than the data, even when getc
	// never reports the end.
	for range len(data) + 1 {
		c := s.getc()
		if c < 0 {
			break
		}
		got = append(got, byte(c))
	}
	if string(got) != data {
		t.Fatalf("read %d bytes, want %d", len(got), len(data))
	}
	if c := s.getc(); c != -1 {
		t.Errorf("getc at the end = %d, want -1", c)
	}
	if pos := s.tell(); pos != int64(len(data)) {
		t.Errorf("tell = %d, want %d", pos, len(data))
	}
	s.seek(5000)
	if c := s.getc(); c != 'a' {
		t.Errorf("getc after seek = %d, want %d", c, 'a')
	}
	s.ungetc('z')
	if c := s.getc(); c != 'z' {
		t.Errorf("getc after ungetc = %d, want %d", c, 'z')
	}
	if pos := s.tell(); pos != 5001 {
		t.Errorf("tell = %d, want 5001", pos)
	}
	// A reader that cannot seek stays where it is.
	p := newSource(bytes.NewBufferString("xy"), true)
	if pos := p.tell(); pos != -1 {
		t.Errorf("tell of a pipe = %d, want -1", pos)
	}
	p.getc()
	p.seek(0)
	if c := p.getc(); c != 'y' {
		t.Errorf("getc after seek of a pipe = %d, want %d", c, 'y')
	}
}

// TestOutput checks that the output buffers by lines on a terminal and by
// blocks otherwise.
func TestOutput(t *testing.T) {
	var w bytes.Buffer
	o := &output{w: &w, line: true}
	o.writeString("ab\ncd")
	if got := w.String(); got != "ab\n" {
		t.Errorf("on a terminal wrote %q, want %q", got, "ab\n")
	}
	o.flush()
	if got := w.String(); got != "ab\ncd" {
		t.Errorf("after flush wrote %q, want %q", got, "ab\ncd")
	}
	w.Reset()
	o = &output{w: &w}
	o.writeString("ab\ncd")
	if w.Len() != 0 {
		t.Errorf("off a terminal wrote %q before the block was full", w.String())
	}
	o.write(make([]byte, blockSize))
	if w.Len() != blockSize+5 {
		t.Errorf("off a terminal wrote %d bytes, want %d", w.Len(), blockSize+5)
	}
}
