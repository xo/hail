package repl

// This file reads the commands of an interactive shell on a terminal,
// through rline. It follows the parts of brush-interactive that drive its
// line editors: the prompt, the history and completion.

import (
	"errors"
	"io"
	"strconv"
	"sync/atomic"

	"github.com/xo/hail/interp"
	"github.com/xo/rline"
)

// historyLimit is the most entries of the history of the shell that the
// editor holds, for Up and for the search of the history. The editor takes
// a new copy of the whole list when the history changes other than at its
// end, such as after history -c, so the limit bounds the time of that copy.
const historyLimit = 10000

// terminal reads each command with rline.
type terminal struct {
	sh *interp.Shell
	p  *rline.Prompt
	// synced is the number of entries of the history of the shell that the
	// editor holds, and version the version of the history at that time.
	synced, version int
	// plainLine is true while read -e reads a line, which ends at Enter
	// whatever it holds.
	plainLine bool
	// editReq is set when the user edited the line in an editor and ran
	// it, as edit-and-execute-command does, until read returns it.
	editReq *editRequest
	// waiting is true while rline waits for the next key of a command at
	// the prompt of the shell, and not while a shell command of a key
	// runs. It is read from other goroutines (wakeAtPrompt).
	waiting atomic.Bool
}

// newTerminal starts rline on the terminal of cfg.
func newTerminal(sh *interp.Shell, cfg Config) (*terminal, error) {
	t := &terminal{sh: sh, version: -1}
	var opts []rline.Option
	if cfg.Terminal != nil {
		// The terminal of the host takes the keys, the drawing and the
		// errors. A nil *os.File would not do: TinyGo stops on its Fd.
		opts = append(opts, rline.WithTerminal(cfg.Terminal), rline.WithStderr(cfg.Terminal))
	} else {
		opts = append(opts,
			rline.WithStdin(cfg.Stdin),
			rline.WithStdout(cfg.Stderr),
			rline.WithStderr(cfg.Stderr))
	}
	opts = append(opts,
		// The prompt is the whole of PS1, so rline adds no marker (D15).
		rline.WithPrompt("", ""),
		rline.WithAppName("bash"),
		// The shell keeps the history, as bash keeps it and not readline:
		// HISTCONTROL, HISTIGNORE, history -s and the history file. rline
		// adds no line itself and keeps every copy of a line, and
		// syncHistory gives it what the shell keeps. rline has no file of
		// its own, so it writes none after a line.
		rline.WithHistory(true),
		rline.WithHistoryLimit(historyLimit),
		rline.WithHistoryDuplicates(true),
		rline.WithManualHistory(true),
		rline.WithContinue(func(text string) bool { return !t.plainLine && sh.Incomplete(text) }),
		rline.WithCompleter(rline.CompleterFunc(t.complete)),
		rline.WithColor(cfg.Color),
		rline.WithViMode(cfg.Vi),
		// After Ctrl-C gives a line up, the shell runs the trap of SIGINT
		// and then writes the newline, as bash does (rline's D121).
		rline.WithManualInterruptNewline(true),
		// The shell acts on the signals that arrive while rline waits for a
		// key (interp.Shell.AtPrompt). rline must not catch them too: it
		// sends each one again, and a trap then runs two times (W308).
		rline.WithHandledSignals(sh.HandlesSignal),
		// bash pairs no brace and no quote as the user types.
		rline.WithBraceInsertion(false),
		rline.WithAutoPairs(""),
		rline.WithHints(false),
		// A row that fills the terminal goes on at the left edge of the
		// next row, with no mark, as in bash (rline's D86). PS2 starts each
		// line after the first at the left edge too.
		rline.WithWrapMark(false),
		rline.WithMultilineIndent(false),
	)
	for name, cmd := range t.commands() {
		opts = append(opts, rline.WithCommand(name, cmd))
	}
	if cfg.InputrcFile != "" {
		opts = append(opts, rline.WithInputrcFile(cfg.InputrcFile))
	} else {
		opts = append(opts, rline.WithUserInputrc(true))
	}
	var hl *highlighter
	if cfg.Color {
		var err error
		if hl, err = newHighlighter(); err != nil {
			return nil, err
		}
		opts = append(opts, rline.WithHighlighter(rline.HighlighterFunc(hl.highlight)))
	}
	p, err := rline.New(opts...)
	if err != nil {
		return nil, err
	}
	t.p = p
	// rline does not see a signal that ends the shell, so the shell puts the
	// terminal back.
	sh.SetEditorCloser(t.close)
	// bash draws the prompt in no color of its own: PS1 gives its colors.
	p.DefineStyle("rline-prompt", "")
	if hl != nil {
		hl.defineStyles(p, cfg.Style, cfg.Styles)
	}
	return t, nil
}

// read reads one command. PS1 starts its first line, and PS2 each line
// after it.
func (t *terminal) read() (string, error) {
	t.syncHistory()
	if t.sh.ShoptOn("checkwinsize") {
		// bash sets COLUMNS and LINES to the size of the terminal after
		// each command, with checkwinsize on.
		if cols, rows := t.p.Size(); cols > 0 && rows > 0 {
			_ = t.sh.Assign("COLUMNS", strconv.Itoa(cols))
			_ = t.sh.Assign("LINES", strconv.Itoa(rows))
		}
	}
	t.p.SetPrompt("", t.sh.Prompt("PS2"))
	// At the end of the input, rline leaves the cursor after the prompt,
	// and the shell writes "exit" there. While rline waits for a key, a
	// trap and a notice of set -b run at once (wakeAtPrompt).
	prompt := t.sh.Prompt("PS1")
	t.sh.NotifyJobs()
	t.waiting.Store(true)
	cols, rows := t.p.Size()
	line, err := t.p.ReadLine(prompt)
	t.waiting.Store(false)
	if c, r := t.p.Size(); c > 0 && r > 0 && (c != cols || r != rows) {
		// readline sets COLUMNS and LINES when the window changes size
		// while it reads the line, so that the command sees the new size.
		_ = t.sh.Assign("COLUMNS", strconv.Itoa(c))
		_ = t.sh.Assign("LINES", strconv.Itoa(r))
	}
	// A key can switch between emacs and vi mode while the line is read.
	t.sh.SyncEditingMode()
	if req := t.editReq; req != nil {
		t.editReq = nil
		if err == nil {
			return line, req
		}
	}
	return line, err
}

// wakeAtPrompt asks rline to run the traps of the signals that arrived and
// the notices of set -b while it waits for a key, as bash runs them while
// readline waits, and reports whether rline waits. rline takes the line off
// the screen, runs them where the line was, and draws the prompt and the
// line again below (rline's D87). It is safe to call from any goroutine,
// and the shell calls it as interp.Shell.SetPromptWaker says.
func (t *terminal) wakeAtPrompt() bool {
	if !t.waiting.Load() {
		return false
	}
	t.p.RunAtPrompt(t.atPrompt)
	return true
}

// errExitAtPrompt is the error of read when a trap that ran at the prompt
// ended the shell, such as a trap that runs exit.
var errExitAtPrompt = errors.New("the shell ended at the prompt")

// atPrompt runs what waits for the shell, on the goroutine of ReadLine. A
// trap that runs exit ends the shell here, as bash ends in the trap. The
// error makes rline give up the line and return it from ReadLine (rline's
// D94), and the loop of Run then ends the shell.
func (t *terminal) atPrompt(w io.Writer) error {
	if t.sh.AtPrompt(w) {
		return errExitAtPrompt
	}
	return nil
}

// edit reads one line for read -e, after prompt, with no line after it.
// The line starts with text, as read -e -i gives it. Up walks the history
// of the shell, which holds the command that runs, as in bash. The line
// does not go to the history.
func (t *terminal) edit(prompt, text string) (string, error) {
	t.syncHistory()
	t.p.SetPrompt("", "")
	t.plainLine = true
	defer func() { t.plainLine, t.editReq = false, nil }()
	line, err := t.p.ReadLineWith(prompt, text)
	if errors.Is(err, rline.ErrInterrupted) {
		t.endInterrupted()
	}
	return line, err
}

// endInterrupted writes the newline after a line that Ctrl-C gave up.
// rline leaves it to the shell, so that the output of the trap of SIGINT
// goes before it, as in bash.
func (t *terminal) endInterrupted() {
	_, _ = t.p.WriteString("\n")
}

// syncHistory makes the history of the editor hold what the history of the
// shell holds, as the last command left it.
func (t *terminal) syncHistory() {
	entries := t.sh.History()
	if v := t.sh.HistoryVersion(); v != t.version || len(entries) < t.synced {
		t.p.ClearHistory()
		t.version, t.synced = v, 0
	}
	from := max(t.synced, len(entries)-historyLimit)
	for _, e := range entries[from:] {
		t.p.AddHistory(e)
	}
	t.synced = len(entries)
}

// close gives the terminal back as it was.
func (t *terminal) close() {
	_ = t.p.Close()
}
