package repl

// This file gives the shell the key bindings of rline, as an
// interp.KeyBinder, so that bind, set -o vi and the key bindings of
// config.yaml change the keys that rline runs (rline's D76). It also adds
// the functions of bash that readline does not have and that hail can
// run, as commands of rline (rline's D58). A command of hail can run a
// command of rline after it, with a completer of its own (rline's D80),
// give the terminal to a shell command while it runs (rline's D81), see
// the mark and the numeric argument (rline's D82), and kill text onto the
// kill ring (rline's D83).

import (
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/xo/hail/interp"
	"github.com/xo/rline"
)

// Bind binds seq in keymap to the function name, or to a macro when name
// is in double quotes. It implements interp.KeyBinder.
func (t *terminal) Bind(keymap, seq, name string) error {
	return keyError(t.p.Bind(keymap, seq, name))
}

// Unbind takes away what seq in keymap runs. It implements
// interp.KeyBinder.
func (t *terminal) Unbind(keymap, seq string) error {
	return keyError(t.p.Unbind(keymap, seq))
}

// BindShellCommand binds seq in keymap to a shell command, as bind -x
// does. Each sequence gets a command of rline of its own, which runs the
// shell command through interp.Shell.RunKeyCommand. The command has the
// terminal while it runs, as in bash: rline takes the line off the screen,
// the command writes where the line was and can read what the user types,
// and rline then draws the prompt and the line again below. It implements
// interp.KeyBinder.
func (t *terminal) BindShellCommand(keymap, seq, command string) error {
	name := "hail-shell-command-" + keymap + "-" + hex.EncodeToString([]byte(seq))
	err := t.p.AddCommand(name, rline.CommandFunc(func(l *rline.Line) {
		in := interp.KeyLine{
			Text:       l.Text(),
			Point:      l.Cursor(),
			Mark:       l.Mark(),
			Count:      l.Count(),
			CountGiven: l.CountGiven(),
		}
		out := in
		// The command writes to the descriptors of the shell, which lead
		// to the terminal, and not through rw. It takes the signals that
		// arrive while it runs itself.
		_ = l.Release(func(io.ReadWriter) error {
			t.waiting.Store(false)
			defer t.waiting.Store(true)
			out = t.sh.RunKeyCommand(command, in)
			return nil
		})
		if out.Text != in.Text || out.Point != in.Point {
			l.Replace(out.Text, out.Point)
		}
		l.SetMark(out.Mark)
	}))
	if err != nil {
		return keyError(err)
	}
	return keyError(t.p.Bind(keymap, seq, name))
}

// SetVariable sets a variable of readline. It implements interp.KeyBinder.
func (t *terminal) SetVariable(name, value string) error {
	return keyError(t.p.SetVariable(name, value))
}

// Variables returns every variable of readline with its value now. It
// implements interp.KeyBinder.
func (t *terminal) Variables() map[string]string {
	return t.p.Variables()
}

// keyError turns an error of rline into the error of interp for the same
// fault, which the shell prints as bash does.
func keyError(err error) error {
	pairs := []struct{ rline, interp error }{
		{rline.ErrUnknownCommand, interp.ErrUnknownFunction},
		{rline.ErrUnknownKeymap, interp.ErrUnknownKeymap},
		{rline.ErrUnknownVariable, interp.ErrUnknownVariable},
		{rline.ErrInvalidSequence, interp.ErrInvalidSequence},
		{rline.ErrInvalidValue, interp.ErrInvalidValue},
	}
	for _, p := range pairs {
		if errors.Is(err, p.rline) {
			return fmt.Errorf("%w: %w", p.interp, err)
		}
	}
	return err
}

// commands returns the functions of bash that readline does not have, as
// commands of rline. bash binds "\e/", "\e!", "\e$", "\e~" and "\e@" to
// the five that complete, the same keys after Ctrl-X to the five that list
// the completions, "\e\C-f", "\e\C-b", "\e\C-d" and "\e\C-t" to the
// commands of shell words, "\eg", "\C-x*" and "\C-xg" to the three of
// patterns, "\e\C-i" to dynamic-complete-history, "\C-x\C-v" to
// display-shell-version, "\C-x\C-e" to edit-and-execute-command, and v of
// vi command mode to vi-edit-and-execute-command. Shell.SetKeyBinder binds
// them so in rline too. bash binds no key to dabbrev-expand.
func (t *terminal) commands() map[string]rline.Command {
	return map[string]rline.Command{
		"complete-filename":             t.completeAs(interp.CompleteFile, "complete"),
		"complete-command":              t.completeAs(interp.CompleteCommand, "complete"),
		"complete-variable":             t.completeAs(interp.CompleteVariable, "complete"),
		"complete-username":             t.completeAs(interp.CompleteUser, "complete"),
		"complete-hostname":             t.completeAs(interp.CompleteHost, "complete"),
		"possible-filename-completions": t.completeAs(interp.CompleteFile, "possible-completions"),
		"possible-command-completions":  t.completeAs(interp.CompleteCommand, "possible-completions"),
		"possible-variable-completions": t.completeAs(interp.CompleteVariable, "possible-completions"),
		"possible-username-completions": t.completeAs(interp.CompleteUser, "possible-completions"),
		"possible-hostname-completions": t.completeAs(interp.CompleteHost, "possible-completions"),
		"glob-complete-word":            t.completeGlob("complete", true),
		"glob-expand-word":              t.completeGlob("insert-completions", false),
		"glob-list-expansions":          t.completeGlob("possible-completions", false),
		"dynamic-complete-history":      t.completeHistory(),
		"dabbrev-expand":                t.dabbrevExpand(),
		"display-shell-version":         rline.CommandFunc(displayShellVersion),
		"shell-forward-word":            rline.CommandFunc(shellForwardWord),
		"shell-backward-word":           rline.CommandFunc(shellBackwardWord),
		"shell-kill-word":               rline.CommandFunc(shellKillWord),
		"shell-backward-kill-word":      rline.CommandFunc(shellBackwardKillWord),
		"shell-transpose-words":         rline.CommandFunc(shellTransposeWords),
		"edit-and-execute-command":      t.editAndExecute(false),
		"vi-edit-and-execute-command":   t.editAndExecute(true),
	}
}

// completeAs returns a command that runs the command of rline called name,
// such as complete or possible-completions, with a completer that
// completes the word at the cursor as kind, whatever the word is, as
// complete-filename, possible-filename-completions and their kin do in
// bash.
func (t *terminal) completeAs(kind interp.CompletionKind, name string) rline.Command {
	completer := rline.CompleterFunc(func(c *rline.Completion, _ string) {
		req := request(c.Text(), c.Cursor())
		req.Kind = kind
		addCompletions(c, req.Point-req.Start, t.sh.CompleteAs(req))
	})
	return rline.CommandFunc(func(l *rline.Line) {
		l.Complete(name, completer)
	})
}

// completeGlob returns a command that runs the command of rline called
// name with a completer that reads the word at the cursor as a pattern,
// and offers the names of the files that it matches, as the commands of
// patterns of bash do. A "*" goes after the word first when the user typed
// a numeric argument, and for glob-complete-word, with star, in emacs mode.
func (t *terminal) completeGlob(name string, star bool) rline.Command {
	return rline.CommandFunc(func(l *rline.Line) {
		addStar := l.CountGiven() || star && t.p.Variables()["editing-mode"] != "vi"
		l.Complete(name, rline.CompleterFunc(func(c *rline.Completion, _ string) {
			req := request(c.Text(), c.Cursor())
			req.Kind = interp.CompleteGlob
			del := req.Point - req.Start
			if addStar {
				req.Line = req.Line[:req.Point] + "*" + req.Line[req.Point:]
				req.Point++
			}
			addCompletions(c, del, t.sh.CompleteAs(req))
		}))
	})
}

// completeHistory returns a command that completes the word at the cursor
// with the words of the lines of the history, as dynamic-complete-history
// does in bash.
func (t *terminal) completeHistory() rline.Command {
	completer := rline.CompleterFunc(func(c *rline.Completion, _ string) {
		req := request(c.Text(), c.Cursor())
		word := req.Line[req.Start:req.Point]
		var list []interp.Completion
		for _, w := range historyWords(t.sh.History()) {
			if strings.HasPrefix(w, word) {
				list = append(list, interp.Completion{Text: w, Suffix: " "})
			}
		}
		addCompletions(c, len(word), list)
	})
	return rline.CommandFunc(func(l *rline.Line) {
		l.Complete("complete", completer)
	})
}

// dabbrevExpand returns a command that puts in the words of the history
// that start with the word at the cursor, one at a time, as
// dabbrev-expand does in bash: menu-complete with the words of the newest
// line first, in the order of the history and not sorted, and with no
// space after the word. A second press puts in the next word, as rline
// gives menu-complete the command before this one as the command that ran
// last (rline's D84).
func (t *terminal) dabbrevExpand() rline.Command {
	completer := rline.CompleterFunc(func(c *rline.Completion, _ string) {
		c.KeepOrder()
		req := request(c.Text(), c.Cursor())
		word := req.Line[req.Start:req.Point]
		for _, w := range dabbrevWords(t.sh.History(), word) {
			if !c.AddCandidate(rline.Candidate{Replacement: w, DeleteBefore: len(word)}) {
				return
			}
		}
	})
	return rline.CommandFunc(func(l *rline.Line) {
		l.Complete("menu-complete", completer)
	})
}

// displayShellVersion writes the version of bash that hail follows below
// the line, keeps the line, and draws it again below, as
// display-shell-version does in bash (rline's D85).
func displayShellVersion(l *rline.Line) {
	l.Print(interp.ShellVersion())
}

// addCompletions offers each completion in list to c. Each one replaces
// the del bytes before the cursor.
func addCompletions(c *rline.Completion, del int, list []interp.Completion) {
	for _, comp := range list {
		cand := rline.Candidate{
			Replacement:  comp.Text,
			Display:      comp.Display,
			DeleteBefore: del,
			Suffix:       comp.Suffix,
			Mode:         comp.Mode,
		}
		if !c.AddCandidate(cand) {
			return
		}
	}
}

// editRequest is the error of read when the user edited the line in an
// editor and ran it, as edit-and-execute-command does. exit is true when
// what ran ended the shell.
type editRequest struct {
	exit bool
}

// Error implements error.
func (e *editRequest) Error() string {
	return "edit and execute the command"
}

// editAndExecute returns a command that edits the line in an editor and
// runs the result, as edit-and-execute-command does in bash, or
// vi-edit-and-execute-command with vi. bash accepts the line first, so
// that it stays on the screen above what the editor and the command write,
// and draws no prompt after them. Line.AcceptAndRelease does the same
// (rline's D85): the shell runs the editor and the command while rline has
// left raw mode, and read then returns the line with an editRequest, so
// that the loop does not run the line again.
func (t *terminal) editAndExecute(vi bool) rline.Command {
	return rline.CommandFunc(func(l *rline.Line) {
		text := l.Text()
		req := &editRequest{}
		_ = l.AcceptAndRelease(func(io.ReadWriter) error {
			t.waiting.Store(false)
			req.exit = t.sh.EditAndExecute(text, vi)
			return nil
		})
		t.editReq = req
	})
}
