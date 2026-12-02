package interp

// This file follows stdin_redirection and stdin_redirects of redir.c of
// bash 5.3, which decide whether a job of & reads /dev/null.

import (
	"strconv"
	"strings"

	"github.com/xo/hail/syntax"
)

// stdinRedirects reports whether one of the redirections changes the
// standard input, as stdin_redirects of bash decides. Like bash, it counts
// every <, <>, here-document and here-string, whatever its descriptor, and
// a duplication or a close of descriptor 0. A move does not count.
func stdinRedirects(l *syntax.RedirectList) bool {
	if l == nil {
		return false
	}
	for _, r := range l.Items {
		switch r := r.(type) {
		case *syntax.IoRedirectHereDocument, *syntax.IoRedirectHereString:
			return true
		case *syntax.IoRedirectFile:
			switch r.Kind {
			case syntax.IoFileRedirectKindRead, syntax.IoFileRedirectKindReadAndWrite:
				return true
			case syntax.IoFileRedirectKindDuplicateInput, syntax.IoFileRedirectKindDuplicateOutput:
				if t, ok := r.Target.(*syntax.IoFileRedirectTargetDuplicate); ok && len(t.Word.Value) > 1 && t.Word.Value[len(t.Word.Value)-1] == '-' {
					// A move, such as 0<&3-.
					continue
				}
				fd := syntax.IoFd(1)
				if r.Kind == syntax.IoFileRedirectKindDuplicateInput {
					fd = 0
				}
				if r.Fd != nil {
					fd = *r.Fd
				}
				close := false
				if t, ok := r.Target.(*syntax.IoFileRedirectTargetDuplicate); ok && t.Word.Value == "-" {
					close = true
				}
				if fd == 0 && (r.Kind == syntax.IoFileRedirectKindDuplicateInput || close) {
					return true
				}
			}
		}
	}
	return false
}

// controlStructure reports whether bash counts the redirections of the
// compound command c for the standard input of the jobs in it, as
// shell_control_structure of bash does. A subshell and a coprocess do not
// count.
func controlStructure(c syntax.CompoundCommand) bool {
	switch c.(type) {
	case *syntax.CompoundCommandSubshell, *syntax.CompoundCommandCoprocess:
		return false
	}
	return true
}

// compoundLine moves the line of the shell for the compound command c, as
// bash does before it makes the redirections of c, and returns the line
// that c moves to after them, or 0. An error in a redirection of a
// compound command names the line that the shell is at: a subshell is at
// its last line, and any other command at the line before it, such as the
// last line of the command that the shell read. A loop over words, an
// arithmetic command, an arithmetic loop and a coprocess then move to
// their own line. select checks its name first (runSelect), and [[ ]]
// moves to its line itself (runExtendedTest).
func (s *Shell) compoundLine(c syntax.CompoundCommand) int {
	loc, ok := c.Location()
	if !ok {
		return 0
	}
	switch c.(type) {
	case *syntax.CompoundCommandSubshell:
		s.line = s.lineBase + loc.End.Line
		s.noteErrLine()
	case *syntax.CompoundCommandForClause, *syntax.CompoundCommandArithmetic,
		*syntax.CompoundCommandArithmeticForClause, *syntax.CompoundCommandCoprocess:
		return s.lineBase + loc.Start.Line
	}
	return 0
}

// noteStdinRedir sets stdinRedir for the compound command c with the
// redirections, as bash sets stdin_redir. A control structure with
// redirections sets it for good. A subshell and a coprocess take it from
// their own redirections, and restore is then true: the caller puts back
// saved after them.
func (s *Shell) noteStdinRedir(c syntax.CompoundCommand, redirects *syntax.RedirectList) (saved, restore bool) {
	switch {
	case controlStructure(c) && redirects != nil && len(redirects.Items) > 0:
		s.stdinRedir = stdinRedirects(redirects)
	case !controlStructure(c):
		saved = s.stdinRedir
		s.stdinRedir = stdinRedirects(redirects)
		return saved, true
	}
	return false, false
}

// reprintSubst returns the text of the command of a command substitution
// that spans more than one line as bash runs it: the text that bash prints
// again after it reads it (syntax.SubstText), and that text read. The
// lines of the commands, such as in an error, are then the lines of bash.
// A text of one line, or one read with aliases, stays as it is, with unit,
// the text read.
func reprintSubst(text string, unit *syntax.InputUnit, opts syntax.ParserOptions) (string, *syntax.InputUnit) {
	if opts.Aliases != nil || !strings.Contains(strings.TrimRight(text, " \t\n"), "\n") {
		return text, unit
	}
	printed, ok := syntax.SubstText(text, opts)
	if !ok || printed == text {
		return text, unit
	}
	again, err := syntax.NewReader(strings.NewReader(printed)).ReadAll(opts)
	if err != nil || again == nil {
		return text, unit
	}
	return printed, again
}

// simpleLine returns the line of the simple command c, as bash counts it:
// the line where its first word ends, such as the last line of x=$(...)
// over more lines. A command that starts with a redirection has the line
// where it starts. ok is false when c has no location.
func simpleLine(c *syntax.SimpleCommand) (int, bool) {
	var first interface{ Location() (syntax.Span, bool) }
	switch {
	case c.Prefix != nil && len(c.Prefix.Items) > 0:
		first = c.Prefix.Items[0]
	case c.WordOrName != nil:
		first = c.WordOrName
	}
	if first != nil {
		if span, ok := first.Location(); ok {
			return span.End.Line, true
		}
	}
	span, ok := c.Location()
	return span.Start.Line, ok
}

// startLine returns the line where the node n starts, or line when n has no
// location.
func startLine(n interface{ Location() (syntax.Span, bool) }, line int) int {
	if loc, ok := n.Location(); ok {
		return loc.Start.Line
	}
	return line
}

// badDupName returns the name that bash gives in the error of a
// duplication of a descriptor that is not open, as redirection_error of
// bash guesses which descriptor is bad. For a number as the script wrote
// it, it is that number, num. The parser of bash reads digits as a number
// only when they fit in an int. For a word such as $fd, it is the word as
// the script wrote it, raw, when the redirection names the descriptor that
// the operator takes by default, and the descriptor fd otherwise. A move
// with a word, such as $fd-, names fd.
func badDupName(fd int, num, raw string, r *syntax.IoRedirectFile) string {
	digits, move := strings.CutSuffix(raw, "-")
	if allDigits(digits) {
		if _, err := strconv.ParseInt(digits, 10, 32); err == nil {
			return num
		}
	}
	if move {
		return strconv.Itoa(fd)
	}
	def := 1
	if r.Kind == syntax.IoFileRedirectKindDuplicateInput {
		def = 0
	}
	if fd == def {
		return raw
	}
	return strconv.Itoa(fd)
}
