package repl

// This file reads the commands of an interactive shell that has no line
// editor, such as hail -i with a pipe on standard input. It writes the
// prompt. When readline would read the line in bash, it also writes the line
// that it read, as readline does on a file that is not a terminal. On a
// terminal, the terminal shows the line as the user types it.

import (
	"errors"
	"io"
	"strings"

	"github.com/xo/hail/interp"
	"github.com/xo/rline"
)

// plain reads one line at a time from descriptor 0 of the shell.
type plain struct {
	sh *interp.Shell
}

// newPlain returns a reader of plain lines for sh.
func newPlain(sh *interp.Shell) *plain {
	return &plain{sh: sh}
}

// read reads the lines of one command: the first after PS1, and each line
// after it after PS2, until the parser says that the command is complete.
//
// A line that the end of the input ends, with no new line, is a whole line,
// as in bash. The shell runs it, and reads again. A terminal gives such a
// line on Ctrl-D after some text, and the next Ctrl-D ends the input.
func (p *plain) read() (string, error) {
	prompt := p.sh.Prompt("PS1")
	var text strings.Builder
	for {
		// bash reports the jobs before PS2 too.
		p.sh.NotifyJobs()
		_, _ = io.WriteString(p.sh.Stderr(), stripMarks(prompt))
		line, err := p.sh.ReadCommandLine()
		switch {
		case errors.Is(err, interp.ErrLineInterrupted):
			return "", rline.ErrInterrupted
		case errors.Is(err, interp.ErrEndAtPrompt):
			return "", errExitAtPrompt
		}
		eof := err != nil
		if eof && line != "" {
			line += "\n"
			eof = false
		}
		if line != "" && p.sh.EchoesInput() {
			_, _ = io.WriteString(p.sh.Stderr(), line)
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
