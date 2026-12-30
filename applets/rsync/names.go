package rsync

import (
	"strings"

	"github.com/xo/hail/applet"
)

// This file holds --files-from.

// maxNames is the largest file of names.
const maxNames = 1 << 30

// splitNames returns the names in text. A line that starts with "#" or ";" is
// a comment, unless the names end with zero bytes.
func splitNames(text string, from0 bool, each func(name string)) {
	if from0 {
		for name := range strings.SplitSeq(text, "\x00") {
			if name != "" {
				each(name)
			}
		}
		return
	}
	for line := range strings.FieldsFuncSeq(text, func(c rune) bool { return c == '\n' || c == '\r' }) {
		if line[0] != '#' && line[0] != ';' {
			each(line)
		}
	}
}

// clientNames makes the names of a file of this side the sources.
func (s *session) clientNames() error {
	if strings.HasPrefix(s.o.filesFrom, ":") {
		return usageError("--files-from: hail cannot read the names from the receiving side")
	}
	text, err := s.readRules(s.o.filesFrom)
	if err != nil {
		return namesError(s.o.filesFrom, err)
	}
	s.names = func(each func(string)) { splitNames(text, s.o.from0, each) }
	return nil
}

// namesError is the error for the file name of --files-from.
func namesError(name string, err error) error {
	return &exitError{code: exitUsage, text: "failed to open files-from file " + name + ": " + reason(err)}
}

// serverNames makes the names that the client sends the sources, or those of
// a file of this side.
func (s *session) serverNames() error {
	if s.o.filesFrom != "-" {
		return s.clientNames()
	}
	s.names = func(each func(string)) {
		total := 0
		var name []byte
		for {
			b := s.conn.readByte()
			if b != 0 {
				if name, total = append(name, b), total+1; len(name) > maxPath || total > maxNames {
					failf(exitStream, "the names of --files-from are too long")
				}
				continue
			}
			if len(name) == 0 {
				return
			}
			each(string(name))
			name = name[:0]
		}
	}
	return nil
}

// forwardNames sends the names of a file of this side to the sender, in a
// task, because the sender answers before it has all of them.
func (s *session) forwardNames() (*applet.Task, error) {
	text, err := s.readRules(s.o.filesFrom)
	if err != nil {
		return nil, namesError(s.o.filesFrom, err)
	}
	return applet.Go(func() {
		if err := guard(func() {
			splitNames(text, s.o.from0, func(name string) { s.conn.writeString(name + "\x00") })
			s.conn.writeByte(0)
			s.conn.flush()
		}); err != nil {
			s.over(err)
		}
	}), nil
}
