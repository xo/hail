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
	// error. When either is not a terminal, or Editing is false, the shell
	// reads plain lines from its descriptor 0.
	Stdin, Stderr *os.File
	// Terminal is a terminal that the host gives, such as xterm.js in a
	// web page, where there is no file to read keys from. When it is set,
	// the line editor reads keys from it and draws on it, and Stdin and
	// Stderr are not used (rline's D79).
	Terminal rline.Terminal
	// Editing turns on the line editor. --noediting turns it off.
	Editing bool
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
func Run(sh *interp.Shell, cfg Config) int {
	var r reader = newPlain(sh)
	if cfg.Editing && (cfg.Terminal != nil || interp.IsTerminal(cfg.Stdin) && interp.IsTerminal(cfg.Stderr)) {
		t, err := newTerminal(sh, cfg)
		switch {
		case err != nil:
			name, _ := sh.Param("0")
			fmt.Fprintf(sh.Stderr(), "%s: starting the line editor: %v\n", name, err)
		case !t.p.Interactive():
			// rline cannot edit, such as with TERM=dumb. Its plain reader
			// reads ahead, so the shell reads plain lines itself.
			t.close()
		default:
			r = t
			sh.SetLineEditor(t.edit)
			defer sh.SetLineEditor(nil)
			// bind, set -o vi and the key bindings of config.yaml change
			// the keys of rline from here on, after the changes that the
			// startup files made.
			sh.SetKeyBinder(t)
			defer sh.SetKeyBinder(nil)
			// A trap and a notice of set -b run while rline waits for a
			// key.
			sh.SetPromptWaker(t.wakeAtPrompt)
			defer sh.SetPromptWaker(nil)
		}
	}
	defer r.close()
	for {
		if sh.BeforePrompt() {
			return sh.Finish()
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
			sh.LineInterrupted()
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
