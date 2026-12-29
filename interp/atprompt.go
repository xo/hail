package interp

// This file lets the line editor of an interactive shell run what bash runs
// while readline waits for a key: the trap of a signal that arrives, and
// with set -b the notice of a job that changed. The editor, rline, runs
// Shell.AtPrompt on the goroutine that reads the line, so the shell runs
// nothing else at the same time, and draws the prompt and the line again
// below what it writes. bash writes the same text after the line, and does
// not draw the line again.

import (
	"io"
	"slices"
)

// SetPromptWaker gives the shell wake, which the shell calls from any
// goroutine when a signal reaches the shell at the top, and when a job
// changes with set -b. wake asks the line editor to run AtPrompt while it
// waits for a key, and reports whether the editor waits. When it does not,
// the shell acts as it does without wake: it takes the signal at its next
// safe point, and prints the notice at once. A nil wake takes it away.
func (s *Shell) SetPromptWaker(wake func() bool) {
	if wake == nil {
		s.fam.top.prompt.Store(nil)
		s.fam.ctl.prompt.Store(nil)
		return
	}
	s.fam.top.prompt.Store(&wake)
	s.fam.ctl.prompt.Store(&wake)
}

// SetEditorCloser gives the shell the function that gives the terminal back from
// the line editor. The shell calls it before a signal ends it, because the
// terminal can be in raw mode then.
func (s *Shell) SetEditorCloser(closeEditor func()) {
	s.fam.closeEditor = closeEditor
}

// AtPrompt runs what waits for the shell at the top while the line editor
// waits for a key, as bash runs it while readline waits. With set -b, it
// writes to w the notices of the jobs that changed. It then acts on the
// signals in the queue of the shell that bash acts on at the prompt: it
// runs the trap, ignores the signal, or ends the shell. The other signals
// wait in the queue for the next command, unless a trap runs: the traps
// that wait run after its command, as bash runs every trap that waits. It
// reports whether the shell must end, because a trap ran exit. Finish then
// gives the status.
func (s *Shell) AtPrompt(w io.Writer) bool {
	if !s.isTop() {
		return false
	}
	if text := s.fam.ctl.asyncNotices(); text != "" {
		_, _ = io.WriteString(w, text)
	}
	sigs := s.pending.peek()
	slices.Sort(sigs)
	for _, n := range slices.Compact(sigs) {
		if !promptSignal(n) && !s.endsAtOnce(n) {
			continue
		}
		s.pending.drop(n)
		if err := s.actOn(n); err != nil {
			return s.interactiveEnd(err)
		}
	}
	return false
}

// promptSignal reports whether bash acts on the signal n while readline
// waits for a key. readline catches these signals, and bash runs a trap at
// the prompt only for a signal that reaches it through the handler of
// readline. A trap of any other signal, such as SIGUSR1 or SIGCHLD, runs
// after the user ends the line, before the command, as in bash 5.3.
func promptSignal(n int) bool {
	switch n {
	case sigINT, sigTERM, sigHUP, sigQUIT, sigALRM, sigTSTP, sigTTIN, sigTTOU, sigWINCH:
		return true
	}
	return false
}

// wakePrompt calls the function of SetPromptWaker in p, and reports what it
// reports. It reports false when there is none.
func wakePrompt(p *func() bool) bool {
	return p != nil && (*p)()
}
