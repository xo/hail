package ssh

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// maxAnswer is the longest answer of the user, in bytes, as in OpenSSH.
const maxAnswer = 1024

// errNoPrompt is the error of a question that no one can answer.
var errNoPrompt = errors.New("no terminal and no program can ask the user")

// prompt asks the user the question text on the terminal, and returns the
// line that the user types. echo shows what the user types. Without a
// terminal, the program of SSH_ASKPASS asks. The answer never goes to the
// log. BatchMode asks nothing.
func (c *client) prompt(ctx context.Context, text string, echo bool) ([]byte, error) {
	if c.conf.yes("batchmode", false) {
		return nil, errNoPrompt
	}
	env := c.inv.Env
	program := env.Get("SSH_ASKPASS")
	display := env.Get("DISPLAY") != "" || env.Get("WAYLAND_DISPLAY") != ""
	require := strings.ToLower(env.Get("SSH_ASKPASS_REQUIRE"))
	switch {
	case program == "" || require == "never":
		program = ""
	case require == "force", require == "prefer" && display:
		return c.askProgram(ctx, program, text)
	case !display:
		program = ""
	}
	tty, err := c.inv.OpenFile("/dev/tty", vfs.O_RDWR, 0)
	if err != nil {
		if program != "" {
			return c.askProgram(ctx, program, text)
		}
		return nil, errNoPrompt
	}
	defer tty.Close()
	return c.askTerminal(ctx, tty, text, echo)
}

// askTerminal asks on the terminal tty.
func (c *client) askTerminal(ctx context.Context, tty vfs.File, text string, echo bool) ([]byte, error) {
	s, err := c.inv.OpenSession(tty, tty)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	if err := s.SetMode(applet.Mode{Echo: echo, Lines: true, Signals: true, Newline: true, Flow: true}); err != nil {
		// Without the mode, the terminal would show a password.
		return nil, err
	}
	if _, err := io.WriteString(tty, text); err != nil {
		return nil, err
	}
	var line []byte
	for {
		ev, err := s.Next(ctx, -1)
		if err != nil {
			return nil, err
		}
		switch ev.Kind {
		case applet.EventHangup:
			return nil, io.EOF
		case applet.EventInput:
			i := bytes.IndexByte(ev.Input, '\n')
			if i < 0 {
				i = len(ev.Input)
			}
			line = append(line, ev.Input[:i]...)
			if len(line) > maxAnswer {
				clear(line)
				return nil, errors.New("the answer is too long")
			}
			if i < len(ev.Input) || len(ev.Input) == 0 {
				if !echo {
					_, _ = io.WriteString(tty, "\n")
				}
				return bytes.TrimSuffix(line, []byte("\r")), nil
			}
		}
	}
}

// answer collects the output of the program of SSH_ASKPASS, up to a bound.
type answer struct {
	buf []byte
}

func (a *answer) Write(p []byte) (int, error) {
	if len(a.buf)+len(p) > maxAnswer {
		return 0, errors.New("the answer is too long")
	}
	a.buf = append(a.buf, p...)
	return len(p), nil
}

// askProgram asks through the program of SSH_ASKPASS, which writes the
// answer to its standard output.
func (c *client) askProgram(ctx context.Context, program, text string) ([]byte, error) {
	if c.inv.Runner == nil {
		return nil, errNoPrompt
	}
	child := *c.inv
	var out answer
	child.Stdin, child.Stdout = strings.NewReader(""), &out
	res, err := c.inv.Runner.Run(ctx, &child, []string{program, text})
	if err != nil {
		return nil, err
	}
	if res.Status != 0 {
		return nil, errNoPrompt
	}
	line, _, _ := bytes.Cut(out.buf, []byte("\n"))
	return bytes.TrimSuffix(line, []byte("\r")), nil
}
