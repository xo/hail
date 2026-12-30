package moreutils

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"runtime"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// The editors for a user who names none. vi is that of the reference. nano
// is an applet of hail, so that a system without vi has an editor too.
var defaultEditors = []string{"vi", "nano"}

// Edit runs the editor of the user on the file name, with the files of inv,
// and waits for its end. The editor is the value of VISUAL, or of EDITOR,
// split at its blanks, and a variable without a word counts as not set.
// Edit returns false when the editor did not start or did not end well,
// after a message.
func Edit(ctx context.Context, inv *applet.Invocation, name string) bool {
	// An editor can use Ctrl-C as a key, and only the editor acts on it.
	_, stop := inv.CatchSignals(inv.Unignored(applet.SIGINT, applet.SIGQUIT)...)
	defer stop()
	name = Argument(inv, name)
	var argv []string
	for _, v := range []string{"VISUAL", "EDITOR"} {
		if argv = strings.Fields(inv.Env.Get(v)); len(argv) > 0 {
			break
		}
	}
	if len(argv) > 0 {
		res, err := runEditor(ctx, inv, append(argv, name))
		return edited(ctx, inv, strings.Join(argv, " "), res, err)
	}
	for _, e := range defaultEditors {
		res, err := runEditor(ctx, inv, []string{e, name})
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		return edited(ctx, inv, e, res, err)
	}
	inv.Errorf("no editor: neither %s is there, and VISUAL and EDITOR name none", strings.Join(defaultEditors, " nor "))
	return false
}

// runEditor runs the editor argv. An applet that is a job of an interactive
// shell runs in a copy of hail, whose runner finds only the files on PATH. So
// where PATH has no nano, runEditor starts the nano of hail by itself.
func runEditor(ctx context.Context, inv *applet.Invocation, argv []string) (applet.Result, error) {
	res, err := Run(ctx, inv, argv)
	if argv[0] == "nano" && errors.Is(err, fs.ErrNotExist) {
		if self := inv.SelfOf("nano"); self != nil {
			return Run(ctx, inv, append(self, argv[1:]...))
		}
	}
	return res, err
}

// edited reports whether the editor ended well, and writes a message when it
// did not.
func edited(ctx context.Context, inv *applet.Invocation, editor string, res applet.Result, err error) bool {
	switch {
	case ctx.Err() != nil:
		return false
	case err != nil:
		inv.Errorf("%s: %s", Shown(inv, 2, editor), RunErrorText(err))
	case res.Status == 0 && res.Signal == 0:
		return true
	}
	fmt.Fprintf(inv.Stderr, "%s exited nonzero, aborting\n", Shown(inv, 2, editor))
	return false
}

// Terminal holds the terminal of a user whose standard input or output is a
// pipe.
type Terminal struct {
	In, Out vfs.File
}

// OpenTerminal opens the terminal of the process: /dev/tty, and the console
// on Windows. The caller closes it.
func OpenTerminal(inv *applet.Invocation) (*Terminal, error) {
	f, err := inv.OpenFile("/dev/tty", vfs.O_RDWR, 0)
	if err == nil {
		return &Terminal{In: f, Out: f}, nil
	}
	if runtime.GOOS != "windows" {
		return nil, fmt.Errorf("opening the terminal: %w", err)
	}
	in, err := inv.OpenFile(`\\.\CONIN$`, vfs.O_RDWR, 0)
	if err != nil {
		return nil, fmt.Errorf("opening the console: %w", err)
	}
	out, err := inv.OpenFile(`\\.\CONOUT$`, vfs.O_RDWR, 0)
	if err != nil {
		_ = in.Close()
		return nil, fmt.Errorf("opening the console: %w", err)
	}
	return &Terminal{In: in, Out: out}, nil
}

// Close closes the terminal.
func (t *Terminal) Close() {
	_ = t.In.Close()
	if t.Out != t.In {
		_ = t.Out.Close()
	}
}
