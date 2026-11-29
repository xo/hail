package repl

// This file reads the commands of an interactive shell that has no line
// editor, such as hail -i with a pipe on standard input. It writes what
// readline writes when it cannot edit: the prompt, and then the line that it
// read.

import (
	"io"
	"strings"

	"github.com/xo/hail/interp"
)

// plain reads one line at a time from descriptor 0 of the shell.
type plain struct {
	sh  *interp.Shell
	buf [1]byte
}

// newPlain returns a reader of plain lines for sh.
func newPlain(sh *interp.Shell) *plain {
	return &plain{sh: sh}
}

// read reads the lines of one command: the first after PS1, and each line
// after it after PS2, until the parser says that the command is complete.
func (p *plain) read() (string, error) {
	prompt := p.sh.Prompt("PS1")
	var text strings.Builder
	for {
		_, _ = io.WriteString(p.sh.Stderr(), stripMarks(prompt))
		line, eof := p.readLine()
		if line != "" {
			echo := line
			if !strings.HasSuffix(echo, "\n") {
				echo += "\n"
			}
			_, _ = io.WriteString(p.sh.Stderr(), echo)
		}
		text.WriteString(line)
		switch {
		case eof:
			return text.String(), io.EOF
		case !p.sh.Incomplete(text.String()):
			return text.String(), nil
		}
		prompt = p.sh.Prompt("PS2")
	}
}

// readLine reads one line, one byte at a time, so that a command that
// reads descriptor 0 finds the rest of the input. It returns the line with
// its new line, and whether the input ended.
func (p *plain) readLine() (string, bool) {
	in := p.sh.Stdin()
	var b strings.Builder
	for {
		n, err := in.Read(p.buf[:])
		if n > 0 {
			b.WriteByte(p.buf[0])
			if p.buf[0] == '\n' {
				return b.String(), false
			}
		}
		if err != nil {
			// A later read of the shell, after ignoreeof, reads again.
			return b.String(), true
		}
	}
}

// close does nothing: a plain reader holds no terminal.
func (p *plain) close() {}

// stripMarks removes the bytes 1 and 2 that mark the text of a prompt that
// takes no width, as readline does when it writes a prompt that it does not
// edit.
func stripMarks(s string) string {
	if !strings.ContainsAny(s, "\x01\x02") {
		return s
	}
	return strings.NewReplacer("\x01", "", "\x02", "").Replace(s)
}
