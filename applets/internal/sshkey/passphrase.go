package sshkey

import (
	"bytes"
	"context"
	"io"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// maxPassphrase is the longest passphrase that a prompt takes, as in
// OpenSSH.
const maxPassphrase = 1023

// Prompt says how ReadPassphrase asks.
type Prompt struct {
	// Text is the text of the prompt.
	Text string
	// Echo shows what the user types.
	Echo bool
	// Stdin allows the passphrase to come from the standard input when
	// there is no terminal and no program for the prompt.
	Stdin bool
	// Askpass asks only with the program of SSH_ASKPASS, as a program
	// without a terminal does.
	Askpass bool
	// Confirm asks for a permission and not for a passphrase.
	Confirm bool
}

// ReadPassphrase asks the user for a passphrase, as read_passphrase of
// OpenSSH does: on /dev/tty without an echo, with the program of the
// variable SSH_ASKPASS, or from the standard input. SSH_ASKPASS_REQUIRE,
// DISPLAY and WAYLAND_DISPLAY select the way. ok is false when no answer
// came. The caller clears the answer when it is done with it.
func ReadPassphrase(ctx context.Context, inv *applet.Invocation, p Prompt) (pass []byte, ok bool) {
	allow := inv.Env.Get("DISPLAY") != "" || inv.Env.Get("WAYLAND_DISPLAY") != ""
	use := false
	switch strings.ToLower(inv.Env.Get("SSH_ASKPASS_REQUIRE")) {
	case "force":
		use, allow = true, true
	case "prefer":
		use = allow
	case "never":
		allow = false
	}
	use = use || p.Askpass
	if !use && p.Stdin {
		use = !inv.IsTerminal(0)
	}
	if p.Askpass && !allow {
		return nil, false
	}
	if use && allow {
		return askpass(ctx, inv, p)
	}
	if pass, ok, opened := readTTY(ctx, inv, p); opened {
		return pass, ok
	}
	if p.Stdin {
		_, _ = io.WriteString(inv.Stderr, p.Text)
		return readLine(inv.Stdin)
	}
	if allow {
		return askpass(ctx, inv, p)
	}
	return nil, false
}

// readTTY asks on /dev/tty. opened is false when there is no terminal.
func readTTY(ctx context.Context, inv *applet.Invocation, p Prompt) (pass []byte, ok, opened bool) {
	f, err := inv.OpenFile("/dev/tty", vfs.O_RDWR, 0)
	if err != nil {
		return nil, false, false
	}
	defer func() { _ = f.Close() }()
	s, err := inv.OpenSession(f, f)
	if err != nil {
		return nil, false, false
	}
	defer func() { _ = s.Close() }()
	mode := applet.Mode{Echo: p.Echo, Lines: true, Signals: true, Newline: true, Flow: true}
	if s.SetMode(mode) != nil {
		// Without the mode, the terminal can show the passphrase.
		return nil, false, true
	}
	prompt := p.Text
	if !p.Stdin {
		prompt = "\r" + prompt
	}
	_, _ = io.WriteString(f, prompt)
	if !p.Echo {
		defer func() { _, _ = io.WriteString(f, "\n") }()
	}
	var buf []byte
	for {
		ev, err := s.Next(ctx, -1)
		if err != nil {
			clear(buf)
			return nil, false, true
		}
		switch ev.Kind {
		case applet.EventResume:
			_, _ = io.WriteString(f, prompt)
		case applet.EventHangup:
			return buf, len(buf) > 0, true
		case applet.EventInput:
			i := bytes.IndexAny(ev.Input, "\r\n")
			in := ev.Input
			if i >= 0 {
				in = in[:i]
			}
			// A longer line loses its end, as in OpenSSH.
			buf = append(buf, in[:min(len(in), maxPassphrase-len(buf))]...)
			clear(ev.Input)
			if i >= 0 {
				return buf, true, true
			}
		}
	}
}

// readLine reads one line of r a byte at a time, so that the rest stays
// for the next prompt.
func readLine(r io.Reader) ([]byte, bool) {
	var buf []byte
	var c [1]byte
	for {
		n, err := r.Read(c[:])
		if n == 1 {
			if c[0] == '\n' || c[0] == '\r' {
				return buf, true
			}
			if len(buf) < maxPassphrase {
				buf = append(buf, c[0])
			}
		}
		if err != nil {
			return buf, true
		}
	}
}

// limited keeps the first bytes that a program writes.
type limited struct {
	buf []byte
}

// Write keeps the start of p.
func (l *limited) Write(p []byte) (int, error) {
	l.buf = append(l.buf, p[:min(len(p), maxPassphrase-len(l.buf))]...)
	return len(p), nil
}

// askpass asks with the program of SSH_ASKPASS, which gets the prompt as
// its argument and writes the answer to its standard output.
func askpass(ctx context.Context, inv *applet.Invocation, p Prompt) ([]byte, bool) {
	prog, ok := inv.Env.Lookup("SSH_ASKPASS")
	if !ok {
		prog = "/usr/lib/ssh/ssh-askpass"
	}
	if inv.Runner == nil || prog == "" {
		return nil, false
	}
	child, out := *inv, &limited{buf: make([]byte, 0, maxPassphrase)}
	child.Stdout = out
	if p.Confirm {
		child.Env = SetEnv(inv.Env, "SSH_ASKPASS_PROMPT", "confirm")
	}
	res, err := inv.Runner.Run(ctx, &child, []string{prog, p.Text})
	if err != nil || res.Status != 0 {
		if err != nil {
			(&Log{W: inv.Stderr}).Errorf("ssh_askpass: exec(%s): %s", prog, applet.ErrorText(err))
		}
		clear(out.buf)
		return nil, false
	}
	pass := out.buf
	if i := bytes.IndexAny(pass, "\r\n"); i >= 0 {
		pass = pass[:i]
	}
	return pass, true
}

// SetEnv returns a copy of env where the variable name has the value value.
func SetEnv(env applet.Environ, name, value string) applet.Environ {
	out := make(applet.Environ, 0, len(env)+1)
	for _, kv := range env {
		if !strings.HasPrefix(kv, name+"=") {
			out = append(out, kv)
		}
	}
	return append(out, name+"="+value)
}

// AskPermission asks the user to allow what text says, with the program of
// SSH_ASKPASS. An empty answer and "yes" allow it.
func AskPermission(ctx context.Context, inv *applet.Invocation, text string) bool {
	a, ok := ReadPassphrase(ctx, inv, Prompt{Text: text, Askpass: true, Confirm: true})
	return ok && (len(a) == 0 || strings.EqualFold(string(a), "yes"))
}
