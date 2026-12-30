package applet

import (
	"strings"
	"testing"
)

// TestLineInput types keys into the line of a session of Windows.
func TestLineInput(t *testing.T) {
	for _, tt := range []struct {
		name, keys, lines, echo string
		ended                   bool
	}{
		{"enter", "yes\r", "yes\n", "yes\r\n", false},
		{"newline", "a\nb\n", "a\nb\n", "a\r\nb\r\n", false},
		{"no enter", "yes", "", "yes", false},
		{"backspace", "ab\bc\x7f\x7fd\r", "d\n", "ab\b \bc\b \b\b \bd\r\n", false},
		{"backspace at the start", "\b\x7fa\r", "a\n", "a\r\n", false},
		{"backspace of UTF-8", "é\x7fa\r", "a\n", "é\b \ba\r\n", false},
		{"backspace of a control character", "\x01\x7f\r", "\n", "^A\b \b\b \b\r\n", false},
		{"kill", "abc\x15d\r", "d\n", "abc\b \b\b \b\b \bd\r\n", false},
		{"arrow", "\x1b[A\r", "\x1b[A\n", "^[[A\r\n", false},
		{"end", "\x04", "", "", true},
		{"end of Windows", "\x1a", "", "", true},
		{"end after text", "ab\x04", "ab", "ab", false},
		{"end after a line", "a\r\x04b", "a\n", "a\r\n", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			// The keys come in one part, and one byte at a time.
			for _, parts := range [][]string{{tt.keys}, strings.SplitAfter(tt.keys, "")} {
				var l lineInput
				var lines, echo []byte
				ended := false
				for _, p := range parts {
					a, b, e := l.add([]byte(p))
					lines, echo = append(lines, a...), append(echo, b...)
					if e {
						ended = true
						break
					}
				}
				if string(lines) != tt.lines || string(echo) != tt.echo || ended != tt.ended {
					t.Errorf("%q gave %q, the echo %q and the end %v, want %q, %q and %v", parts, lines, echo, ended, tt.lines, tt.echo, tt.ended)
				}
			}
		})
	}
}

// TestLineInputLimit types a line without an end.
func TestLineInputLimit(t *testing.T) {
	var l lineInput
	for range 3 {
		l.add([]byte(strings.Repeat("a", 3000)))
	}
	if lines, _, _ := l.add([]byte("\r")); len(lines) != maxLineInput+1 {
		t.Errorf("the line has %d bytes, want %d", len(lines), maxLineInput+1)
	}
}
