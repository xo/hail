package applet

import (
	"unicode/utf8"
)

// The control characters that a lineInput acts on, as stty shows them by
// default, and the end of the input of Windows.
const (
	keyEOF       = 0x04 // Ctrl-D
	keyBackspace = 0x08
	keyKill      = 0x15 // Ctrl-U
	keyWinEOF    = 0x1a // Ctrl-Z
	keyDelete    = 0x7f
)

// maxLineInput is the longest line that a lineInput holds, as in the line
// discipline of Linux. It drops the characters after it.
const maxLineInput = 4095

// lineInput is the line that the user types while a session of Windows reads
// whole lines. A terminal of Unix does this work in the kernel. The console of
// Windows does it only for ReadConsole, and a session reads the keys one by
// one, so that the end of its context can end the wait (W329).
type lineInput struct {
	line []byte
}

// add takes the keys p. It returns the lines that ended, each with its
// newline, what to echo, and whether the input ended with Ctrl-D or Ctrl-Z at
// the start of a line. The keys after the end of the input are lost.
func (l *lineInput) add(p []byte) (lines, echo []byte, ended bool) {
	for _, c := range p {
		switch c {
		case '\r', '\n':
			lines = append(append(lines, l.line...), '\n')
			echo = append(echo, '\r', '\n')
			l.reset()
		case keyEOF, keyWinEOF:
			if len(l.line) == 0 {
				return lines, echo, true
			}
			lines = append(lines, l.line...)
			l.reset()
		case keyBackspace, keyDelete:
			echo = l.erase(echo)
		case keyKill:
			for len(l.line) > 0 {
				echo = l.erase(echo)
			}
		default:
			if len(l.line) >= maxLineInput {
				continue
			}
			l.line = append(l.line, c)
			if c < 0x20 {
				echo = append(echo, '^', c+'@')
			} else {
				echo = append(echo, c)
			}
		}
	}
	return lines, echo, false
}

// erase removes the last character of the line, and adds to echo what
// removes it from the screen.
func (l *lineInput) erase(echo []byte) []byte {
	if len(l.line) == 0 {
		return echo
	}
	r, n := utf8.DecodeLastRune(l.line)
	i := len(l.line) - n
	clear(l.line[i:])
	l.line = l.line[:i]
	echo = append(echo, "\b \b"...)
	if r < 0x20 {
		// The echo of a control character has two columns, as in ^A.
		echo = append(echo, "\b \b"...)
	}
	return echo
}

// reset empties the line, and clears its bytes, which can be a password.
func (l *lineInput) reset() {
	clear(l.line)
	l.line = l.line[:0]
}
