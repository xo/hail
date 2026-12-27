package interp

// This file follows src/shell/execution.rs of brush-core: how the shell
// reads a program and runs it.
//
// brush parses the whole program before it runs it. bash reads one complete
// command, runs it, and then reads the next one. So a command that reads
// standard input reads the rest of a script that comes from standard input,
// and a syntax error stops the program only when bash reaches it. hail does
// as bash does.

import (
	"errors"
	"io"
	"strconv"
	"strings"

	"github.com/xo/hail/syntax"
)

// Run reads the program from r and runs it, one complete command at a time.
// It returns the exit status of the shell. Run reads r one byte at a time,
// so that a child that reads the same input finds the rest of it, as in
// bash.
func (s *Shell) Run(r io.Reader) int {
	status, err := s.runInput(r, true)
	if st, ok := statusOf(err); ok {
		status = st
	}
	return s.end(status)
}

// end runs what bash runs when the shell ends with status: the trap EXIT,
// and then the saving of the history. It returns the status that the
// shell ends with.
func (s *Shell) end(status int) int {
	status = s.runExitTrap(status)
	if s.isTop() && !s.opts.interactive && s.fam.busy.running() {
		// The shell closes its descriptors first, as its process does
		// when it ends in bash, so that a job that reads a pipe from the
		// shell, such as a coprocess, sees the end of it.
		s.files.releaseAll()
		s.fam.busy.wait()
	}
	s.saveHistory()
	if s.isTop() && s.opts.interactive && s.opts.shopt["login_shell"] && s.opts.shopt["huponexit"] {
		// An interactive login shell with huponexit sends SIGHUP to its
		// jobs as it ends.
		s.hangUpJobs()
	}
	if s.isTop() {
		s.fam.releaseKeepers()
	}
	s.releaseTerminal()
	return status
}

// RunString runs the program src, as Run does.
func (s *Shell) RunString(src string) int {
	return s.Run(strings.NewReader(src))
}

// RunStdin reads the program from descriptor 0 of the shell and runs it, as
// Run does. A command that changes descriptor 0, such as exec <file, also
// changes where the program comes from, as in bash.
func (s *Shell) RunStdin() int {
	return s.Run(stdinReader{s: s})
}

// stdinReader reads descriptor 0 of a shell, whatever file it is now.
type stdinReader struct {
	s *Shell
}

// Read reads descriptor 0. A closed descriptor reads as the end of the
// input.
func (r stdinReader) Read(p []byte) (int, error) {
	in, err := r.s.files.reader(0)
	if err != nil {
		return 0, io.EOF
	}
	return in.Read(p)
}

// runInput runs the program that r holds. top is true for the program of
// the shell, and false for a file that . runs.
//
// A syntax error ends the program with status 2. In the program of the
// shell, it ends the shell, with an exitError. A discardError abandons one
// complete command of the program of the shell, which then goes on with the
// next one. Any other error that runInput returns is a change of the flow,
// such as exit.
func (s *Shell) runInput(r io.Reader, top bool) (int, error) {
	return s.runInputAt(r, top, 0)
}

// runInputAt runs the program that r holds, as runInput does. base is the
// number of the line before the first line of the program, for a program
// that starts within another one, as the text of eval does.
//
// syntax.Reader reads one complete command at a time, with the options of
// the shell at that moment, so that shopt extglob and an alias that a
// command defines take effect from the next command.
func (s *Shell) runInputAt(r io.Reader, top bool, base int) (int, error) {
	if s.fam.win {
		// bash on Windows drops the CR of each CRLF (windows.go).
		r = &crReader{r: r}
	}
	var hr *histReader
	if top {
		hr = &histReader{s: s, r: r, line: base}
		r = hr
	}
	rd := syntax.NewReader(r)
	rd.SetLine(base + 1)
	saved := s.lineBase
	defer func() { s.lineBase = saved }()
	// The program of the shell adds its lines to the history, with set -o
	// history on, as bash does in shell_getc. The shell sets the variables
	// of the history first when the option is on at the start.
	if top && s.recordsHistory() {
		s.startHistory()
	}
	ran := false
	for {
		unit, err := rd.ReadCommand(s.readOptions())
		// bash notifies as it reads each line, with the number of that
		// line. It reads a script from a file or from the standard input
		// up to a line past the end, but not -c, eval or a file of ., which
		// it reads from a string.
		if unit != nil {
			s.notifyAndCleanup(unit.Line)
		} else if top && !s.commandString {
			s.notifyAndCleanup(rd.Line())
		}
		if hr != nil {
			hr.commandRead()
		}
		if errors.Is(err, io.EOF) {
			if !ran && !top {
				// eval and . give 0 for a text without a command, such as
				// a comment, whatever $? was before.
				return 0, nil
			}
			return s.status, nil
		}
		if top && s.recordsHistory() {
			s.recordLines(splitLines(unit.Text))
		}
		if s.dump != nil && top {
			s.dumpUnit(unit.Text, unit.Line)
		}
		if s.opts.on("verbose") && !s.quietRead {
			v := unit.Text
			if !strings.HasSuffix(v, "\n") {
				v += "\n"
			}
			_, _ = io.WriteString(s.files.writer(2), v)
		}
		s.lineBase = unit.Line - 1
		if err != nil {
			unit, err = s.parseAtEnd(unit, err)
		}
		atEnd, _ := err.(syntax.ErrParsingAtEndOfInput)
		if arr := (syntax.ErrParsingInArray{}); errors.As(err, &arr) || atEnd.Array != nil {
			// bash drops the rest of the line after an error in the value
			// of an array, and goes on with the next line, with status 1.
			// The end of the input in the value is such an error. A shell
			// in POSIX mode that is not interactive ends.
			s.syntaxError(err, unit)
			s.status = 1
			ran = true
			if s.opts.on("posix") && !s.opts.interactive {
				// bash ends the whole shell, even from eval or a file
				// that . runs, with status 127 in the program of -c.
				status := 1
				if s.commandString {
					status = 127
				}
				s.status = status
				return status, &exitError{status: status}
			}
			continue
		}
		if err != nil {
			s.syntaxError(err, unit)
			s.status = 2
			if status, ok := s.substSyntaxExit(err); ok {
				s.status = status
				return status, &exitError{status: status}
			}
			if count := (syntax.ErrHereDocumentCount{}); errors.As(err, &count) {
				// bash ends the shell, even in eval or in a file that .
				// runs. In eval, the status is 1.
				status := 2
				if s.evalDepth > 0 {
					status = 1
				}
				s.status = status
				return status, &exitError{status: status}
			}
			if top {
				return 2, &exitError{status: 2}
			}
			// eval or . then fails as a special builtin, which ends a
			// shell in POSIX mode that is not interactive.
			s.markFatal(fatalUsage)
			return 2, nil
		}
		for _, left := range unit.HereDocsLeft {
			plural := ""
			if left.Count != 1 {
				plural = "s"
			}
			_, _ = io.WriteString(s.files.writer(2), s.name+": line "+strconv.Itoa(s.lineBase+left.Line)+
				": warning: command substitution: "+strconv.Itoa(left.Count)+" unterminated here-document"+plural+"\n")
		}
		for _, cut := range unit.HereDocCuts {
			// bash ends such a body at the ")" of the command
			// substitution, and warns as it reads the command.
			_, _ = io.WriteString(s.files.writer(2), s.name+": line "+strconv.Itoa(s.lineBase+cut.EndLine)+
				": warning: here-document at line "+strconv.Itoa(s.lineBase+cut.Line)+" delimited by end-of-file (wanted `"+cut.Tag+"')\n")
		}
		prog := unit.Program
		ran = ran || len(prog.CompleteCommands) > 0
		if top && !s.commandString && len(prog.CompleteCommands) > 0 {
			// bash counts each command that it reads from its input, for
			// \# of a prompt.
			s.cmdNumber++
		}
		savedSrc := s.src
		s.src = unit.Expanded
		// bash reads the whole command before it runs it, and a command
		// that names no line of its own, such as a select with a bad
		// name, names the line where the reading stopped.
		s.line = unit.Line + strings.Count(strings.TrimSuffix(unit.Expanded, "\n"), "\n")
		if top && !s.commandString {
			// bash clears stdin_redir before each command that it reads
			// from a script or from its standard input, in reader_loop.
			// A redirection of the input of a loop then reaches only the
			// jobs of & in that loop. The text of -c, of . and of eval
			// keeps it.
			s.stdinRedir = false
		}
		err = s.runProgram(prog)
		s.src = savedSrc
		if err != nil {
			var discard *discardError
			if errors.As(err, &discard) && discard.keep && top && s.commandString && !s.opts.interactive {
				// The error of too many arguments cleans up the top level
				// in bash (no_args), which ends the program of -c with
				// status 1. A script goes on with its next command.
				s.status = 1
				return 1, &exitError{status: 1}
			}
			if !errors.As(err, &discard) || !s.discardsOne(top, discard) {
				return s.status, err
			}
			s.status = discard.status
		}
		if s.opts.on("onecmd") {
			// set -t ends the shell after one command.
			return s.status, &exitError{status: s.status}
		}
	}
}

// discardsOne reports whether the discard d abandons only one complete
// command of the input that runs, so that the input goes on with the next
// one. It does in the program of the shell. bash runs the text of ., eval,
// fc and bind -x through parse_and_execute, which goes on after a discard
// outside a subshell, in an interactive shell or after an error of an
// expansion (discardError.goOn). Elsewhere a discard abandons the whole
// input.
func (s *Shell) discardsOne(top bool, d *discardError) bool {
	if top {
		return true
	}
	return (s.opts.interactive || d.goOn) && s.subshellDepth == 0 && (s.sourceDepth > 0 || s.evalDepth > 0)
}

// parseAtEnd reads again a command that the end of the input cut short,
// as bash does at the end of its input. A backslash at the very end is a
// backslash. A here-document that does not end ends there, with a warning.
// err is the error of the first read.
func (s *Shell) parseAtEnd(unit *syntax.InputUnit, err error) (*syntax.InputUnit, error) {
	var tok syntax.ErrTokenizing
	if !errors.As(err, &tok) {
		return unit, err
	}
	src := unit.Text
	switch inner := tok.Inner.(type) {
	case syntax.ErrUnterminatedEscapeSequence:
		if !strings.HasSuffix(src, "\\") {
			return unit, err
		}
		src += "\\"
	case syntax.ErrUnterminatedHereDocuments:
		// bash names the last line of the input.
		line := s.lineBase + strings.Count(src, "\n")
		if !strings.HasSuffix(src, "\n") {
			line++
			src += "\n"
		}
		tags := strings.Split(inner.Tags, ", ")
		positions := strings.Split(inner.Positions, ", ")
		bodyLines := strings.Split(inner.BodyLines, ", ")
		for i, tag := range tags {
			// The error names each tag as it is written. bash names the
			// line that ends the body, without the quotes.
			tag = syntax.UnquoteHereTag(strings.Trim(tag, "`"))
			at := ""
			if i < len(positions) {
				at, _, _ = strings.Cut(positions[i], ",")
			}
			if n, err := strconv.Atoi(at); err == nil {
				at = strconv.Itoa(s.lineBase + n)
			}
			// bash names the line after which it reads the body, which is
			// the last line when no new line came before the end.
			switch {
			case i >= len(bodyLines) || bodyLines[i] == "":
			case bodyLines[i] == "0":
				at = strconv.Itoa(line)
			default:
				n, _ := strconv.Atoi(bodyLines[i])
				at = strconv.Itoa(s.lineBase + n)
			}
			_, _ = io.WriteString(s.files.writer(2), s.name+": line "+strconv.Itoa(line)+
				": warning: here-document at line "+at+" delimited by end-of-file (wanted `"+tag+"')\n")
			src += tag + "\n"
		}
	default:
		return unit, err
	}
	rd := syntax.NewReader(strings.NewReader(src))
	rd.SetLine(unit.Line)
	again, err := rd.ReadAll(s.readOptions())
	if _, atEnd := err.(syntax.ErrParsingAtEndOfInput); again == nil || atEnd || errors.As(err, &tok) {
		// The input ended inside the command, after the bodies too. The
		// lines of the tags added above are not lines of the input.
		return unit, err
	}
	return again, err
}

// incomplete reports whether the text src needs more input before it runs:
// it stops in the middle of a command, or it ends with a backslash and a
// new line. err is the error of the parse of src.
func incomplete(src string, err error, opts syntax.ParserOptions) bool {
	var tok syntax.ErrTokenizing
	switch {
	case err == nil:
		return strings.HasSuffix(src, "\\\n") && syntax.CheckInput(src, opts) == syntax.InputIncomplete
	case errors.As(err, &tok):
		return tok.Inner.IsIncomplete()
	}
	_, atEnd := err.(syntax.ErrParsingAtEndOfInput)
	return atEnd
}

// parserOptions returns the options of the parser for the options of the
// shell.
func (s *Shell) parserOptions() syntax.ParserOptions {
	opts := syntax.DefaultParserOptions()
	opts.EnableExtendedGlobbing = s.opts.shopt["extglob"]
	opts.PosixMode = s.opts.on("posix")
	opts.Big5 = s.big5Locale()
	return opts
}

// readOptions returns the options of the parser for a command that the
// shell reads: the options of parserOptions, and the aliases with shopt
// expand_aliases on. The parsers of words take no aliases.
func (s *Shell) readOptions() syntax.ParserOptions {
	opts := s.parserOptions()
	if s.opts.shopt["expand_aliases"] {
		opts.Aliases = s.alias
	}
	return opts
}

// alias returns the text of the alias name, and whether it is one.
func (s *Shell) alias(name string) (string, bool) {
	v, ok := s.aliases[name]
	return v, ok
}

// runProgram runs the complete commands of a program.
func (s *Shell) runProgram(prog *syntax.Program) error {
	if s.opts.on("noexec") {
		return nil
	}
	for i := range prog.CompleteCommands {
		if err := s.runList(&prog.CompleteCommands[i]); err != nil {
			return err
		}
	}
	return nil
}

// syntaxError prints the error of a program that does not parse, as bash
// prints it. The offsets of err count the text of unit with its aliases
// expanded. bash repeats the line as it was written.
func (s *Shell) syntaxError(err error, unit *syntax.InputUnit) {
	src := unit.Expanded
	lineAt := func(src string, off int) string {
		if unit.Text == unit.Expanded {
			return lineAt(src, off)
		}
		n := strings.Count(src[:min(off, len(src))], "\n")
		lines := strings.Split(unit.Text, "\n")
		if n < len(lines) {
			return lines[n]
		}
		return lineAt(src, off)
	}
	where := s.name + ": "
	if s.opts.interactive {
		// An interactive bash names itself by the last part of its path.
		where = s.prefix()
	}
	if s.source != "" {
		// An error in a file that . runs names that file, as in bash,
		// also in eval there.
		where = s.source + ": "
	}
	switch {
	case s.substParse:
		where += "command substitution: "
	case s.evalDepth > 0:
		where += "eval: "
	case s.trapTag != "":
		where += s.trapTag + ": "
	case s.commandString && s.source == "":
		where += "-c: "
	}
	w := s.files.writer(2)
	var near syntax.ErrParsingNear
	var tok syntax.ErrTokenizing
	var atEnd syntax.ErrParsingAtEndOfInput
	var subst syntax.ErrSubstSyntax
	if errors.As(err, &subst) {
		s.substSyntaxError(w, where, subst, src, lineAt)
		return
	}
	var cond syntax.ErrCondSyntax
	if errors.As(err, &cond) {
		s.condSyntaxError(w, where, cond, src, lineAt)
		return
	}
	var arithFor syntax.ErrArithForExpressions
	if errors.As(err, &arithFor) {
		if !s.terseSyntax() {
			where += "line " + strconv.Itoa(s.lineBase+arithFor.Position.Line) + ": "
		}
		_, _ = io.WriteString(w, where+arithFor.Message()+"\n")
		_, _ = io.WriteString(w, where+"syntax error: `(("+arithFor.Text+"))'\n")
		return
	}
	if s.terseSyntax() {
		// An interactive bash names no line and does not repeat the
		// line, except in a file that . runs.
		if errors.As(err, &near) {
			_, _ = io.WriteString(w, s.prefix()+"syntax error near unexpected token `"+tokenAt(src, near.Position.Offset)+"'\n")
			return
		}
		if errors.As(err, &atEnd) && atEnd.Array != nil {
			_, _ = io.WriteString(w, s.prefix()+"unexpected EOF while looking for matching `)'\n")
			return
		}
		if !errors.As(err, &tok) {
			_, _ = io.WriteString(w, s.prefix()+s.endOfFileMessage(src, atEnd)+"\n")
			return
		}
	}
	switch {
	case errors.As(err, &near):
		line := s.lineBase + near.Position.Line
		token := tokenAt(src, near.Position.Offset)
		where += "line " + strconv.Itoa(line) + ": "
		_, _ = io.WriteString(w, where+"syntax error near unexpected token `"+token+"'\n")
		_, _ = io.WriteString(w, where+"`"+lineAt(src, near.Position.Offset)+"'\n")
	case errors.As(err, &tok):
		line := s.lineBase + strings.Count(src, "\n")
		if tok.Position != nil {
			line = s.lineBase + tok.Position.Line
		}
		msg := "syntax error: unexpected end of file"
		// bash names the line where a quote starts.
		switch inner := tok.Inner.(type) {
		case syntax.ErrUnterminatedSingleQuote:
			msg = "unexpected EOF while looking for matching `''"
			line = s.lineBase + inner.Pos.Line
		case syntax.ErrUnterminatedAnsiCQuote:
			msg = "unexpected EOF while looking for matching `''"
			line = s.lineBase + inner.Pos.Line
		case syntax.ErrUnterminatedDoubleQuote:
			msg = "unexpected EOF while looking for matching `\"'"
			line = s.lineBase + inner.Pos.Line
		case syntax.ErrUnterminatedBackquote:
			msg = "unexpected EOF while looking for matching ``'"
			line = s.lineBase + inner.Pos.Line
		case syntax.ErrUnterminatedCommandSubstitution, syntax.ErrUnterminatedExpansion:
			// bash parses the command as it reads it, and names the line
			// after the last one, as at the end of a compound command.
			msg = "unexpected EOF while looking for matching `)'"
			line = s.lineAfterEnd(src)
		case syntax.ErrUnterminatedFunctionSubstitution:
			msg = "unexpected EOF while looking for matching `}'"
			line = s.lineAfterEnd(src)
		case syntax.ErrUnterminatedVariable:
			// bash names the line where the expansion starts.
			msg = "unexpected EOF while looking for matching `}'"
			line = s.lineBase + inner.Pos.Line
		case syntax.ErrUnterminatedSubscript:
			msg = "unexpected EOF while looking for matching `]'"
		case syntax.ErrHereDocumentCount:
			msg = "maximum here-document count exceeded"
			line = s.lineBase + inner.Pos.Line
		case syntax.ErrUnterminatedArithmeticCommand:
			msg = "unexpected EOF while looking for matching `)'"
			line = s.lineBase + inner.Pos.Line
		}
		if !s.terseSyntax() {
			where += "line " + strconv.Itoa(line) + ": "
		}
		_, _ = io.WriteString(w, where+msg+"\n")
	case errors.As(err, &atEnd) && atEnd.Array != nil:
		// bash names the line of the "(" of the array.
		if !s.terseSyntax() {
			where += "line " + strconv.Itoa(s.lineBase+atEnd.Array.Line) + ": "
		}
		_, _ = io.WriteString(w, where+"unexpected EOF while looking for matching `)'\n")
	default:
		if cond, ok := syntax.CondErrorAtEnd(src, s.parserOptions()); ok && cond.Message != "" {
			// bash reports the error in [[ ]] first.
			_, _ = io.WriteString(w, where+"line "+strconv.Itoa(s.lineBase+cond.MessageLine)+": "+cond.Message+"\n")
		}
		line := s.lineAfterEnd(src)
		_, _ = io.WriteString(w, where+"line "+strconv.Itoa(line)+": "+s.endOfFileMessage(src, atEnd)+"\n")
	}
}

// endOfFileMessage returns the message of a syntax error at the end of
// src. bash names the innermost compound command that is open, and its
// line.
func (s *Shell) endOfFileMessage(src string, atEnd syntax.ErrParsingAtEndOfInput) string {
	msg := "syntax error: unexpected end of file"
	if atEnd.Opener != nil {
		msg += " from `" + atEnd.Opener.Word + "' command on line " + strconv.Itoa(s.lineBase+atEnd.Opener.Line)
	} else if word, at, ok := openingWord(src); ok {
		msg += " from `" + word + "' command on line " + strconv.Itoa(s.lineBase+at)
	}
	return msg
}

// condSyntaxError prints a syntax error in [[ ]]: the message of the
// parser of [[ ]], when bash gives one, and the token where it stopped.
// lineAt returns the line of the input at an offset of src.
func (s *Shell) condSyntaxError(w io.Writer, where string, err syntax.ErrCondSyntax, src string, lineAt func(string, int) string) {
	near := "syntax error near `" + err.Near + "'"
	if s.terseSyntax() {
		if err.Message != "" {
			_, _ = io.WriteString(w, s.prefix()+err.Message+"\n")
		}
		_, _ = io.WriteString(w, s.prefix()+near+"\n")
		return
	}
	if err.Message != "" {
		_, _ = io.WriteString(w, where+"line "+strconv.Itoa(s.lineBase+err.MessageLine)+": "+err.Message+"\n")
	}
	where += "line " + strconv.Itoa(s.lineBase+err.NearPosition.Line) + ": "
	_, _ = io.WriteString(w, where+near+"\n")
	_, _ = io.WriteString(w, where+"`"+strings.TrimSuffix(lineAt(src, err.NearPosition.Offset), "\n")+"'\n")
}

// terseSyntax reports whether a syntax error names no line and does not
// repeat the line, as in an interactive bash, outside a file that . runs.
// bash parses the command of a command substitution that it expands, and
// the command of a trap, as a shell that is not interactive, and names the
// line.
func (s *Shell) terseSyntax() bool {
	return s.opts.interactive && s.source == "" && !s.substParse && s.trapDepth == 0
}

// substSyntaxExit returns the status with which a shell that is not
// interactive ends after err, when err is a syntax error in a command
// substitution, found as the shell read it. bash then ends the whole shell,
// even in eval or in a file that . runs, as parse_comsub does: with status
// 127 in the program of -c, 1 in eval or . in a script, and 2 otherwise.
func (s *Shell) substSyntaxExit(err error) (int, bool) {
	var subst syntax.ErrSubstSyntax
	if s.opts.interactive || !errors.As(err, &subst) {
		return 0, false
	}
	switch {
	case s.commandString:
		return 127, true
	case s.evalDepth > 0 || s.sourceDepth > 0:
		return 1, true
	}
	return 2, true
}

// substSyntaxError prints a syntax error in the command of a command
// substitution, which bash finds when it reads the script. bash names the
// token where its parser stops, and the closing character that it looked
// for, unless it stops at that character. lineAt returns the line of the
// input at an offset of src.
func (s *Shell) substSyntaxError(w io.Writer, where string, err syntax.ErrSubstSyntax, src string, lineAt func(string, int) string) {
	closer := string(err.Closer)
	var off, line int
	msg := "syntax error near unexpected token `" + closer + "'"
	if err.Near != nil {
		off, line = err.Near.Offset, err.Near.Line
		msg = "syntax error near unexpected token `" + tokenAt(src, off) + "' while looking for matching `" + closer + "'"
	} else {
		off = strings.LastIndex(src, closer)
		line = strings.Count(src[:max(off, 0)], "\n") + 1
	}
	if s.terseSyntax() {
		_, _ = io.WriteString(w, s.prefix()+msg+"\n")
		if s.evalDepth == 0 {
			// The parser of the line that holds the substitution fails
			// after it, with a message of its own, but not in eval.
			_, _ = io.WriteString(w, s.prefix()+"syntax error\n")
		}
		return
	}
	where += "line " + strconv.Itoa(s.lineBase+line) + ": "
	_, _ = io.WriteString(w, where+msg+"\n")
	_, _ = io.WriteString(w, where+"`"+strings.TrimSuffix(lineAt(src, max(off, 0)), "\n")+"'\n")
}

// lineAfterEnd returns the line after the last line of src, where bash
// finds the end of the input. bash counts a new line after the text, even
// when the text ends with none.
func (s *Shell) lineAfterEnd(src string) int {
	line := s.lineBase + strings.Count(src, "\n") + 1
	if !strings.HasSuffix(src, "\n") {
		line++
	}
	if n := len(src) - len(strings.TrimRight(src, `\`)); n%2 == 1 {
		// A backslash at the end escapes the new line that bash adds.
		line++
	}
	return line
}

// openingWord returns the first word of src when it opens a compound
// command, such as if or (, and its line in src.
func openingWord(src string) (string, int, bool) {
	trimmed := strings.TrimLeft(src, " \t\n")
	at := strings.Count(src[:len(src)-len(trimmed)], "\n") + 1
	word := tokenAt(trimmed, 0)
	switch word {
	case "if", "while", "until", "for", "case", "select", "{", "(", "[[":
		return word, at, true
	}
	return "", 0, false
}

// tokenAt returns the token of the shell that starts at the offset off of
// src, for a syntax error. The parser can fail at the new line after a
// reserved word that has no place there, such as fi. bash names the
// reserved word, and so does tokenAt.
func tokenAt(src string, off int) string {
	if off >= len(src) {
		return "newline"
	}
	rest := src[off:]
	if rest[0] == '\n' {
		fields := strings.Fields(src[strings.LastIndexByte(src[:off], '\n')+1 : off])
		if n := len(fields); n > 0 && reservedWords[fields[n-1]] {
			return fields[n-1]
		}
		return "newline"
	}
	for _, op := range []string{";;&", ";;", ";&", "&&", "||", "|&", ">>", "<<", "<&", ">&", "<>", "&>", ">|", ";", "&", "|", "(", ")", "<", ">"} {
		if strings.HasPrefix(rest, op) {
			return op
		}
	}
	end := strings.IndexAny(rest, " \t\n;&|()<>")
	if end < 0 {
		return rest
	}
	return rest[:end]
}

// reservedWords are the reserved words that can end a line.
var reservedWords = map[string]bool{
	"then": true, "else": true, "elif": true, "fi": true, "do": true,
	"done": true, "esac": true, "}": true, "in": true,
}

// lineAt returns the line of src that holds the offset off, without its new
// line.
func lineAt(src string, off int) string {
	off = min(off, len(src))
	start := strings.LastIndexByte(src[:off], '\n') + 1
	end := strings.IndexByte(src[off:], '\n')
	if end < 0 {
		return src[start:]
	}
	return src[start : off+end]
}

// splitLines splits text into its lines, each with its new line. The last
// line can have none.
func splitLines(text string) []string {
	lines := strings.SplitAfter(text, "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}
