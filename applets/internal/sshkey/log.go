package sshkey

import (
	"fmt"
	"io"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/xo/hail/applet"
)

// Log writes the messages of a program of OpenSSH to its standard error.
// OpenSSH ends each message with a carriage return and a newline, so that a
// terminal in the raw mode shows it well.
type Log struct {
	W io.Writer
	// Verbose is how many times -v was given.
	Verbose int
	// Quiet leaves out the messages of Infof, as -q does for some
	// programs.
	Quiet bool
}

// Errorf writes an error. A byte that can control a terminal is written
// as three octal digits, and a backslash as two, as in OpenSSH.
func (l *Log) Errorf(format string, args ...any) {
	if l != nil && l.W != nil {
		_, _ = io.WriteString(l.W, visible(fmt.Sprintf(format, args...))+"\r\n")
	}
}

// visible returns s as strnvis with VIS_SAFE and VIS_OCTAL gives it.
func visible(s string) string {
	var sb strings.Builder
	for i := range len(s) {
		switch c := s[i]; {
		case c == '\\':
			sb.WriteString(`\\`)
		case c >= ' ' && c < 0x7f, c == '\t', c == '\n', c == '\b', c == '\a', c == '\r':
			sb.WriteByte(c)
		default:
			fmt.Fprintf(&sb, `\%03o`, c)
		}
	}
	return sb.String()
}

// Printable returns s for a terminal, as mprintf of OpenSSH writes it. A
// character that the locale of inv cannot print is written as octal digits.
func Printable(inv *applet.Invocation, s string) string {
	utf := inv.UTF8()
	var sb strings.Builder
	for i := 0; i < len(s); {
		r, n := rune(s[i]), 1
		if utf {
			r, n = utf8.DecodeRuneInString(s[i:])
		}
		switch {
		case r == '\n', r == '\t', r == '\r', r >= ' ' && r < 0x7f,
			utf && r >= 0x80 && !(r == utf8.RuneError && n == 1) && unicode.IsPrint(r):
			sb.WriteString(s[i : i+n])
		default:
			for _, c := range []byte(s[i : i+n]) {
				fmt.Fprintf(&sb, `\%03o`, c)
			}
		}
		i += n
	}
	return sb.String()
}

// Infof writes a message that is no error, unless l is quiet.
func (l *Log) Infof(format string, args ...any) {
	if l != nil && !l.Quiet {
		l.Errorf(format, args...)
	}
}

// Verbosef writes a message that only -v shows.
func (l *Log) Verbosef(format string, args ...any) {
	if l != nil && l.Verbose > 0 {
		l.Errorf(format, args...)
	}
}
