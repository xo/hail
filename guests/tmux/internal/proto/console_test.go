package proto

import (
	"bytes"
	"errors"
	"testing"
)

func FuzzParseConsoleSize(f *testing.F) {
	f.Add(ConsoleSize{80, 24, 640, 384}.Append(nil))
	f.Add(ConsoleSize{Cols: 1 << 16}.Append(nil))
	f.Add(ConsoleSize{Rows: -1}.Append(nil))
	f.Add([]byte{1, 2, 3})
	f.Fuzz(func(t *testing.T, b []byte) {
		s, err := ParseConsoleSize(b)
		if err != nil {
			if !errors.Is(err, ErrData) || s != (ConsoleSize{}) {
				t.Errorf("got %v and %v", s, err)
			}
			return
		}
		for _, n := range []int{s.Cols, s.Rows, s.XPixel, s.YPixel} {
			if n < 0 || n > 65535 {
				t.Errorf("the size is %v", s)
			}
		}
		if got := s.Append(nil); !bytes.Equal(got, b) {
			t.Errorf("%v gives %x and not %x", s, got, b)
		}
	})
}

func TestConsoleTypes(t *testing.T) {
	for typ, want := range map[Type]bool{TypeIdentifyConsole - 1: false, TypeIdentifyConsole: true, TypeConsoleOutput: true, TypeConsoleOutput + 1: false} {
		if typ.IsConsole() != want {
			t.Errorf("IsConsole of %d is %t", typ, !want)
		}
	}
}
