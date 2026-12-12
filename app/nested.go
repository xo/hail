package app

// This file starts a new shell in the process of the shell, for the names
// hail, sh, bash and rbash, where hail cannot start a process, as in the
// browser build and under WASI. A program that runs a shell, such as a
// guest of D52 that runs sh -c for its command \!, or the user who types
// hail at the prompt, then gets one, as a copy of hail would give it.

import (
	"context"
	"io"
	"sync"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/interp"
	"github.com/xo/hail/proc"
)

// shellNames are the names that start a shell in the process of the
// shell.
var shellNames = []string{"hail", "sh", "bash", "rbash"}

// canStart is proc.CanStart. A test of the browser build replaces it.
var canStart = proc.CanStart

// withShells returns the registry lookup with a command for each name of
// shellNames, where hail cannot start a process. Elsewhere such a name runs
// the file that the search finds, which is a copy of hail or another
// shell, and lookup stays as it is. A nil lookup stays nil.
func withShells(lookup func(string) *applet.Command) func(string) *applet.Command {
	if lookup == nil || canStart {
		return lookup
	}
	shells := make(map[string]*applet.Command, len(shellNames))
	for _, name := range shellNames {
		shells[name] = &applet.Command{Name: name, Run: runNested}
	}
	return func(name string) *applet.Command {
		if cmd, ok := shells[name]; ok {
			return cmd
		}
		return lookup(name)
	}
}

// runNested runs a new shell with the command line, the files, the
// directory, the environment and the terminal of the invocation inv. When
// ctx ends, as after Ctrl-C, the new shell abandons the command that it
// runs, as the shell does, and an interactive one goes on.
func runNested(ctx context.Context, inv *applet.Invocation) applet.Result {
	term := &nestedTerminal{inv: inv, ctx: ctx}
	defer term.close()
	var mu sync.Mutex
	var sh *interp.Shell
	stop := context.AfterFunc(ctx, func() {
		mu.Lock()
		defer mu.Unlock()
		if sh != nil {
			sh.Interrupt()
		}
	})
	defer stop()
	h := &host{
		args:   inv.Args,
		env:    inv.Env,
		stdin:  inv.Stdin,
		stdout: inv.Stdout,
		stderr: inv.Stderr,
		umask:  inv.Umask,
		dir:    inv.Dir,
		ns:     inv.FS,
		terms:  inv.Host.Terms,
		users:  inv.Host.Users,
		system: inv.Host.System,
		started: func(s *interp.Shell) {
			mu.Lock()
			defer mu.Unlock()
			sh = s
		},
	}
	if isStandIn(inv.FS) {
		// The new shell runs the applet of a link to the file that stands
		// for hail, as the shell that started it does (W135).
		h.standIn = standInPath
	}
	if inv.IsTerminal(0) && inv.IsTerminal(2) {
		// An interactive shell edits its lines on the terminal of the
		// invocation, through a session that it opens when it reads its
		// first line.
		h.term = term
	}
	return applet.Exit(run(h))
}

// nestedTerminal is the terminal of an interactive shell that runNested
// starts. It opens a session of the terminal of its invocation when the
// line editor first uses it, so that a shell that edits no line, such as
// sh -c, takes no input from the terminal.
type nestedTerminal struct {
	inv *applet.Invocation
	ctx context.Context

	once sync.Once
	sess *applet.Session
	lt   *applet.LineTerminal
	err  error
}

// open opens the session, once.
func (t *nestedTerminal) open() error {
	t.once.Do(func() {
		t.sess, t.err = t.inv.OpenSession(t.inv.Stdin, t.inv.Stdout)
		if t.err == nil {
			t.lt = t.sess.Terminal(t.ctx, t.inv.Stdout)
		}
	})
	return t.err
}

// close closes the session, if the line editor opened one. The shell has
// ended, so no method runs at the same time.
func (t *nestedTerminal) close() {
	if t.sess != nil {
		_ = t.sess.Close()
	}
}

// Read reads the keys of the terminal.
func (t *nestedTerminal) Read(p []byte) (int, error) {
	if err := t.open(); err != nil {
		return 0, err
	}
	return t.lt.Read(p)
}

// Write writes to the standard output of the invocation.
func (t *nestedTerminal) Write(p []byte) (int, error) {
	return t.inv.Stdout.Write(p) //nolint:wrapcheck // the error of the terminal, as it is
}

// Size returns the size of the window, or 80 by 24.
func (t *nestedTerminal) Size() (cols, rows int) {
	if t.open() != nil {
		return 80, 24
	}
	return t.lt.Size()
}

// Resized returns a channel that gets a value when the size changes.
func (t *nestedTerminal) Resized() <-chan struct{} {
	if t.open() != nil {
		return nil
	}
	return t.lt.Resized()
}

// SetRaw turns raw mode on or off.
func (t *nestedTerminal) SetRaw(on bool) error {
	if err := t.open(); err != nil {
		return err
	}
	return t.lt.SetRaw(on)
}

var _ io.ReadWriter = (*nestedTerminal)(nil)
