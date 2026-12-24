package sftp

import (
	"fmt"
	"io"
	"strings"
)

// Level is the level of a message, as OpenSSH orders them.
type Level int

// The levels of OpenSSH.
const (
	LevelQuiet Level = iota
	LevelFatal
	LevelError
	LevelInfo
	LevelVerbose
	LevelDebug1
	LevelDebug2
	LevelDebug3
)

// ParseLevel returns the level with the name s, in any case.
func ParseLevel(s string) (Level, bool) {
	switch strings.ToUpper(s) {
	case "QUIET":
		return LevelQuiet, true
	case "FATAL":
		return LevelFatal, true
	case "ERROR":
		return LevelError, true
	case "INFO":
		return LevelInfo, true
	case "VERBOSE":
		return LevelVerbose, true
	case "DEBUG", "DEBUG1":
		return LevelDebug1, true
	case "DEBUG2":
		return LevelDebug2, true
	case "DEBUG3":
		return LevelDebug3, true
	}
	return 0, false
}

// maxMessage is the longest message that a [Log] writes.
const maxMessage = 1023

// Log writes messages as the log of OpenSSH writes them to the standard
// error: each byte that is not printable ASCII becomes a backslash and
// three octal digits, and each line ends with CR and LF. A nil Log drops
// every message.
type Log struct {
	// W gets the messages.
	W io.Writer
	// Level is the last level that W gets.
	Level Level
	// Prefix comes before each message, such as "scp: ".
	Prefix string
	// Sink gets each message in place of W, without the prefix and the
	// line end, unless it is nil.
	Sink func(l Level, text string)
}

// Enabled reports whether l writes a message of the level level.
func (l *Log) Enabled(level Level) bool {
	return l != nil && level <= l.Level && level != LevelQuiet
}

// Printf writes a message of the level level.
func (l *Log) Printf(level Level, format string, args ...any) {
	if !l.Enabled(level) {
		return
	}
	s := fmt.Sprintf(format, args...)
	if level >= LevelDebug1 {
		s = fmt.Sprintf("debug%d: %s", level-LevelDebug1+1, s)
	}
	s = clip(vis(clip(s, maxMessage)), maxMessage)
	if l.Sink != nil {
		l.Sink(level, s)
		return
	}
	_, _ = io.WriteString(l.W, clip(l.Prefix+clip(s, maxMessage-2)+"\r\n", maxMessage))
}

// Errorf writes a message of the level [LevelError].
func (l *Log) Errorf(format string, args ...any) { l.Printf(LevelError, format, args...) }

// Debugf writes a message of the level [LevelDebug1].
func (l *Log) Debugf(format string, args ...any) { l.Printf(LevelDebug1, format, args...) }

// clip returns the first n bytes of s.
func clip(s string, n int) string {
	return s[:min(len(s), n)]
}

// vis returns s with each byte that a terminal must not get as a backslash
// and three octal digits, and with each backslash twice, as strnvis with
// VIS_SAFE and VIS_OCTAL gives it.
func vis(s string) string {
	var b strings.Builder
	for i := range len(s) {
		switch c := s[i]; {
		case c == '\\':
			b.WriteString(`\\`)
		case c >= ' ' && c < 0x7f, c == '\t', c == '\n', c == '\b', c == '\a', c == '\r':
			b.WriteByte(c)
		default:
			fmt.Fprintf(&b, "\\%03o", c)
		}
	}
	return b.String()
}
