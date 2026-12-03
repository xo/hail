package repl

// This file follows interactive_shell.rs of brush-interactive: the loop of
// an interactive shell.

import (
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/xo/hail/interp"
	"github.com/xo/rline"
	"github.com/xo/transit/styles"
)

// Config is how the interactive shell reads its commands.
type Config struct {
	// Stdin is the terminal that the user types on, and Stderr the
	// terminal that the prompts go to, as bash writes them to standard
	// error. When either is not a terminal, or set -o emacs and set -o vi
	// are off, as after --noediting, the shell reads plain lines from its
	// descriptor 0.
	Stdin, Stderr *os.File
	// Terminal is a terminal that the host gives, such as xterm.js in a
	// web page, where there is no file to read keys from. When it is set,
	// the line editor reads keys from it and draws on it, and Stdin and
	// Stderr are not used (rline's D79).
	Terminal rline.Terminal
	// Color colors the line as the user types it.
	Color bool
	// Vi starts the editor in vi mode, as set -o vi does.
	Vi bool
	// Style is the style of transit that colors the line. nil colors it in
	// DefaultStyle.
	Style *styles.Style
	// Styles maps the name of a capture of the highlight query of transit,
	// such as "keyword" or "string", to the style that draws it: a style
	// string of transit, such as "bold #c678dd", or the spec of a style of
	// rline, such as "bold ansi-fuchsia". It wins over Style. A name also
	// applies to each capture name that it starts, before a dot.
	Styles map[string]string
	// InputrcFile is the inputrc file to read in place of the user's, as
	// $INPUTRC names it. Empty reads the file of the user, as readline
	// does.
	InputrcFile string
}

// reader reads the text of one command.
type reader interface {
	// read returns the text of one command, with its lines. It returns
	// io.EOF when the input ended, with the text read before the end, and
	// rline.ErrInterrupted when the user gave the line up with Ctrl-C.
	read() (string, error)
	// close gives the terminal back as it was.
	close()
}

// Run runs the interactive shell sh until it ends, and returns the status
// that hail exits with. The caller sets sh up first: SetInteractive, the
// startup files and LoadHistory.
//
// As in bash, the shell reads each line with the line editor while set -o
// emacs or set -o vi is on, and reads plain lines while both are off, as
// after --noediting or set +o emacs. It starts the editor at the first
// line that it edits.
func Run(sh *interp.Shell, cfg Config) int {
	plainReader := newPlain(sh)
	ed := &editor{sh: sh, cfg: cfg}
	defer ed.stop()
	for {
		if sh.BeforePrompt() {
			return sh.Finish()
		}
		var r reader = plainReader
		if t := ed.terminal(); t != nil {
			r = t
		}
		text, err := r.read()
		var edit *editRequest
		switch {
		case errors.As(err, &edit):
			// The line ran already, through the editor.
			if edit.exit {
				return sh.Finish()
			}
			continue
		case errors.Is(err, io.EOF):
			if text != "" && sh.RunInteractive(text) {
				return sh.Finish()
			}
			if sh.AtEndOfInput() {
				return sh.Finish()
			}
			continue
		case errors.Is(err, rline.ErrInterrupted):
			// A trap that ends the shell leaves the cursor after its
			// output, as in bash.
			if sh.LineInterrupted() {
				return sh.Finish()
			}
			if t, ok := r.(*terminal); ok {
				t.endInterrupted()
			}
			continue
		case errors.Is(err, errExitAtPrompt):
			return sh.Finish()
		case err != nil:
			fmt.Fprintf(sh.Stderr(), "hail: reading a command: %v\n", err)
			return sh.Finish()
		}
		if sh.RunInteractive(text) {
			return sh.Finish()
		}
	}
}

// editor starts the line editor of an interactive shell when the shell
// first edits a line, and keeps it for the lines after.
type editor struct {
	sh  *interp.Shell
	cfg Config
	// t is the editor, and tried is true once the shell tried to start
	// it. undo gives the shell back as it was before the editor started.
	t     *terminal
	tried bool
	undo  []func()
}

// terminal returns the editor of the terminal of the shell, which it starts
// the first time, or nil when the shell does not edit its lines now. It
// is nil too when no terminal can be edited on, such as a pipe, or with
// TERM=emacs, where rline does not edit.
func (e *editor) terminal() *terminal {
	if !e.sh.LineEditing() {
		return nil
	}
	if !e.tried {
		e.tried = true
		e.start()
	}
	return e.t
}

// start starts the editor on the terminal of the configuration.
func (e *editor) start() {
	sh, cfg := e.sh, e.cfg
	if cfg.Terminal == nil && (!interp.IsTerminal(cfg.Stdin) || !interp.IsTerminal(cfg.Stderr)) {
		return
	}
	t, err := newTerminal(sh, cfg)
	switch {
	case err != nil:
		name, _ := sh.Param("0")
		fmt.Fprintf(sh.Stderr(), "%s: starting the line editor: %v\n", name, err)
		return
	case !t.p.Interactive():
		// rline cannot edit, such as with TERM=emacs. Its plain reader
		// reads ahead, so the shell reads plain lines itself.
		t.close()
		return
	}
	e.t = t
	sh.SetLineEditor(t.edit)
	// bind, set -o vi and the key bindings of config.yaml change the keys
	// of rline from here on, after the changes that came before it.
	sh.SetKeyBinder(t)
	// A trap and a notice of set -b run while rline waits for a key.
	sh.SetPromptWaker(t.wakeAtPrompt)
	e.undo = append(e.undo, func() {
		sh.SetPromptWaker(nil)
		sh.SetKeyBinder(nil)
		sh.SetLineEditor(nil)
		t.close()
	})
}

// stop gives the shell and the terminal back as they were.
func (e *editor) stop() {
	for _, f := range e.undo {
		f()
	}
}
