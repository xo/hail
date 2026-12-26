package interp

// This file follows src/interactive_shell.rs of brush-interactive and the
// reader loop of bash, in part: what an interactive shell does around each
// command that the user types. Package repl reads the lines, through rline
// on a terminal, and calls the functions of this file in this order:
//
//	sh.SetInteractive(true)
//	sh.SourceFile(...)     // the startup files, by D19
//	sh.LoadHistory()
//	for {
//		if sh.BeforePrompt() { break }
//		ps1 := sh.Prompt("PS1")
//		sh.NotifyJobs()
//		text := read(ps1, sh.Prompt("PS2"), sh.Incomplete)
//		if sh.RunInteractive(text) { break }
//	}
//	os.Exit(sh.Finish())

import (
	"errors"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/xo/hail/expand"
	"github.com/xo/hail/syntax"
)

// interactiveState is what an interactive shell keeps between commands.
type interactiveState struct {
	// lines counts the lines that the shell read, for LINENO, which counts
	// up through the whole session in an interactive bash.
	lines int
	// eofs counts the ends of input in a row that ignoreeof refused.
	eofs int
}

// LoadHistory reads the history file, as an interactive shell does after
// its startup files.
func (s *Shell) LoadHistory() {
	s.loadHistory()
}

// Stdin returns a reader of descriptor 0 of the shell, whatever file it is
// at the time of the read. A command such as exec <file changes it.
func (s *Shell) Stdin() io.Reader {
	return stdinReader{s: s}
}

// Incomplete reports whether text, the lines that the user typed so far,
// needs more lines before it runs, as bash shows PS2 then. A text that is
// wrong is complete: it runs, and the shell reports the error.
func (s *Shell) Incomplete(text string) bool {
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	opts := s.readOptions()
	_, err := syntax.NewParser(strings.NewReader(text), opts).ParseProgram()
	return incomplete(text, err, opts)
}

// SourceFile runs the file at path in the shell, as . does, if the file
// exists, as bash runs a startup file. It reports whether the shell must
// end, because the file ran exit.
func (s *Shell) SourceFile(path string) bool {
	if _, err := s.stat(path, false); err != nil {
		return false
	}
	_, err := builtinSource(s, []string{".", path})
	var exit *exitError
	if errors.As(err, &exit) {
		s.status = exit.status
		return true
	}
	return false
}

// Interrupt abandons the command that the shell runs, as Ctrl-C does in an
// interactive bash: the shell stops before the next command of the list
// or of a loop, with status 130. A job of & goes on. Interrupt is safe to
// call from another goroutine, such as the one that receives SIGINT.
func (s *Shell) Interrupt() {
	s.fam.interrupted.Store(true)
	s.fam.top.wake()
}

// LineInterrupted records that the user gave up the line with Ctrl-C at
// the prompt of the line editor: $? is 130, as in bash. The trap of SIGINT
// then runs, as bash runs it when readline gives up the line. It reports
// whether the shell must end, because the trap ran exit. Finish then gives
// the status.
func (s *Shell) LineInterrupted() bool {
	s.status = 128 + sigINT
	t := s.traps[sigINT]
	if t == nil || t.action == "" || t.inherited {
		return false
	}
	if err := s.runTrap(sigINT, t.action); err != nil {
		return s.interactiveEnd(err)
	}
	return false
}

// BeforePrompt runs what bash runs before it shows PS1: the commands of
// PROMPT_COMMAND, one for each element when it is an array. $? and $_ stay
// as they were, as in bash. Then it records the working directory for z,
// when config.yaml turned z on, as the hook that z.sh adds at the end of
// PROMPT_COMMAND does. It reports whether the shell must end, because a
// command of PROMPT_COMMAND ran exit. Finish then gives the status.
func (s *Shell) BeforePrompt() bool {
	if s.promptCommand() {
		return true
	}
	s.zRecord()
	return false
}

// promptCommand runs the commands of PROMPT_COMMAND, as BeforePrompt says.
func (s *Shell) promptCommand() bool {
	s.fam.interrupted.Store(false)
	// The jobs that changed since the last prompt. NotifyJobs prints those
	// that change from here on.
	s.notifyJobs()
	s.reapCoprocs()
	v := s.vars.lookup("PROMPT_COMMAND")
	if v == nil || !v.set {
		return false
	}
	var commands []string
	switch v.Kind() {
	case expand.Scalar:
		commands = []string{v.value}
	case expand.Indexed:
		commands = v.Values()
	default:
		// bash ignores an associative array.
		return false
	}
	defer s.quietly()()
	restore := s.keepStatus()
	// Each command starts at the last line that the shell read, as in
	// bash, which runs it at the line where its count of lines stands.
	base := 0
	if s.inter != nil && s.inter.lines > 0 {
		base = s.inter.lines - 1
	}
	for _, c := range commands {
		if c == "" {
			continue
		}
		// Each command sees the status of the last command that the user
		// typed.
		restore()
		_, err := s.runInputAt(strings.NewReader(c), false, base)
		var exit *exitError
		if errors.As(err, &exit) {
			s.status = exit.status
			return true
		}
	}
	restore()
	return false
}

// keepStatus saves $?, $_ and PIPESTATUS, and returns a function that puts
// them back, as bash keeps them across PROMPT_COMMAND and the expansion of
// a prompt.
func (s *Shell) keepStatus() func() {
	status, underscore := s.status, s.underscore
	var saved *variable
	if pipe := s.vars.scopes[0].vars["PIPESTATUS"]; pipe != nil {
		saved = pipe.clone()
	}
	return func() {
		s.status, s.underscore = status, underscore
		// bash puts $_ back with bind_lastarg, which unexports it.
		s.unexportUnderscore()
		if saved != nil {
			s.vars.scopes[0].vars["PIPESTATUS"] = saved.clone()
		}
	}
}

// RunInteractive runs text, one command that the user typed, with its
// lines, as an interactive bash runs it: it expands the history
// references, adds the text to the history, writes PS0, and runs the text.
// A syntax error or a failed expansion does not end the shell. It reports
// whether the shell must end, because the text ran exit. Finish then gives
// the status.
func (s *Shell) RunInteractive(text string) bool {
	s.fam.interrupted.Store(false)
	s.inter.eofs = 0
	if text == "" || !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	expanded, run := s.ExpandHistory(text)
	if expanded != "" {
		s.AddHistory(expanded)
	}
	if !run {
		return false
	}
	base := s.inter.lines
	s.inter.lines += strings.Count(expanded, "\n")
	if blank(expanded, s.parserOptions()) {
		return false
	}
	if ps0 := s.Prompt("PS0"); ps0 != "" {
		_, _ = io.WriteString(s.files.writer(2), stripMarks(ps0))
	}
	s.cmdNumber++
	// The traps of the signals that arrived while the user typed, such as
	// SIGUSR1, run before the command, as bash runs them as it starts to
	// execute the command. A SIGINT without a trap stopped the command
	// before, when Ctrl-C reached it (Shell.Interrupt), and does not stop
	// this one.
	if t := s.traps[sigINT]; t == nil || t.inherited {
		s.pending.drop(sigINT)
	}
	if err := s.runPending(); err != nil {
		return s.interactiveEnd(err)
	}
	// bash clears stdin_redir before each command that the user typed,
	// in reader_loop.
	s.stdinRedir = false
	_, err := s.runInputAt(strings.NewReader(expanded), false, base)
	return s.interactiveEnd(err)
}

// interactiveEnd takes the error of a command that the user typed. It
// reports whether the shell must end, because the command ran exit.
func (s *Shell) interactiveEnd(err error) bool {
	var exit *exitError
	var discard *discardError
	switch {
	case errors.As(err, &exit):
		s.status = exit.status
		return true
	case errors.As(err, &discard):
		s.status = discard.status
	}
	return false
}

// EditAndExecute runs an editor on text, the line that the user typed,
// and then runs what the editor leaves, as edit-and-execute-command of
// bash does on Ctrl-X Ctrl-E. text goes to the history as it is, and fc
// edits it with $VISUAL, or else $EDITOR, or else emacs. With vi, as for
// the key v of vi mode, the last choice is vi. It reports whether the
// shell must end.
func (s *Shell) EditAndExecute(text string, vi bool) bool {
	s.fam.interrupted.Store(false)
	s.inter.eofs = 0
	editor := "emacs"
	if vi {
		editor = "vi"
	}
	// bash adds the line whatever the options of the history say, and
	// then an empty entry, which stands for the line of fc. fc edits the
	// entry before it, and puts what it runs in place of the empty one.
	s.addEntry(strings.TrimSuffix(text, "\n"))
	s.addEntry("")
	s.cmdNumber++
	_, err := s.evalString(`fc -e "${VISUAL:-${EDITOR:-` + editor + `}}"`)
	return s.interactiveEnd(err)
}

// AtEndOfInput tells the shell that the input ended, as Ctrl-D on an empty
// line ends it. It reports whether the shell must end. With set -o
// ignoreeof, the shell refuses IGNOREEOF ends in a row, and says how to
// leave. A value of IGNOREEOF that is not all digits counts as 10, as in
// bash. Otherwise the shell writes "exit", as bash does.
func (s *Shell) AtEndOfInput() bool {
	if s.opts.on("ignoreeof") {
		limit := 10
		if v, ok := s.vars.get("IGNOREEOF"); ok && v != "" && strings.Trim(v, "0123456789") == "" {
			if n, err := strconv.Atoi(v); err == nil {
				limit = n
			}
		}
		if s.inter.eofs < limit {
			s.inter.eofs++
			_, _ = io.WriteString(s.files.writer(2), "Use \"exit\" to leave the shell.\n")
			return false
		}
	}
	s.writeExit()
	s.logout()
	return true
}

// Finish ends an interactive shell, as bash does: it runs the trap EXIT and
// saves the history. It returns the status that the shell ends with.
func (s *Shell) Finish() int {
	return s.end(s.status)
}

// writeExit writes "exit", or "logout" in a login shell, as an interactive
// bash does when it ends.
func (s *Shell) writeExit() {
	word := "exit\n"
	if s.opts.shopt["login_shell"] {
		word = "logout\n"
	}
	_, _ = io.WriteString(s.files.writer(2), word)
}

// blank reports whether text holds no command, only blank lines and
// comments. bash does not count such a text as a command, for \#.
func blank(text string, opts syntax.ParserOptions) bool {
	if strings.TrimSpace(text) == "" {
		return true
	}
	prog, err := syntax.NewParser(strings.NewReader(text), opts).ParseProgram()
	return err == nil && len(prog.CompleteCommands) == 0
}

// stripMarks removes the bytes 1 and 2 that mark the text of a prompt that
// takes no width, for a prompt that no line editor draws, such as PS0.
func stripMarks(s string) string {
	if !strings.ContainsAny(s, "\x01\x02") {
		return s
	}
	return strings.NewReplacer("\x01", "", "\x02", "").Replace(s)
}

// Stderr returns a writer of descriptor 2 of the shell, whatever file it is
// at the time of the write, for the prompts of a shell that no line editor
// draws.
func (s *Shell) Stderr() io.Writer {
	return stderrWriter{s: s}
}

// stderrWriter writes to descriptor 2 of a shell.
type stderrWriter struct {
	s *Shell
}

// Write writes p to descriptor 2. A closed descriptor drops it.
func (w stderrWriter) Write(p []byte) (int, error) {
	return w.s.files.writer(2).Write(p)
}

// Export sets the variable name to value and marks it for the environment
// of the commands that the shell starts, as export name=value does.
func (s *Shell) Export(name, value string) error {
	if err := s.assignVar(name, value, false); err != nil {
		return err
	}
	s.vars.declare(name).exported = true
	return nil
}

// SetAlias defines the alias name, as alias name=value does.
func (s *Shell) SetAlias(name, value string) {
	s.aliases[name] = value
}

// IsTerminal reports whether f is a terminal, as isatty does.
func IsTerminal(f *os.File) bool {
	return f != nil && isTerminal(f)
}

// ExpandString expands text as bash expands the value of BASH_ENV or ENV:
// parameters, command substitution and arithmetic, with no splitting and
// no globbing.
func (s *Shell) ExpandString(text string) (string, error) {
	return expand.Literal(s.expandConfig(), text)
}

// SetLineEditor gives the shell the line editor of its terminal, for read
// -e. edit shows prompt, starts the line with text, as read -i gives it,
// and returns the line that the user typed, without its new line, or an
// error at the end of the input. A nil edit takes the editor away.
func (s *Shell) SetLineEditor(edit func(prompt, text string) (string, error)) {
	s.lineEditor = edit
}

// The errors of ReadCommandLine.
var (
	// ErrLineInterrupted is the error of ReadCommandLine when the user
	// gave the line up with Ctrl-C.
	ErrLineInterrupted = errors.New("the line was interrupted")
	// ErrEndAtPrompt is the error of ReadCommandLine when a trap that ran
	// while the shell waited for the line ran exit. Finish then gives the
	// status.
	ErrEndAtPrompt = errors.New("the shell ended at the prompt")
)

// ReadCommandLine reads one line of a command from descriptor 0, for an
// interactive shell that reads its commands with no line editor. It reads
// one byte at a time, so that a command that reads descriptor 0 finds the
// rest of the input. It returns the line with its new line, or io.EOF with
// the text that came before the end of the input.
//
// While it waits, it acts on signals as bash does when it reads a line
// without readline. Ctrl-C ends the line on the screen and gives up the
// line, with ErrLineInterrupted. The trap of any other signal runs at once,
// and the read goes on.
func (s *Shell) ReadCommandLine() (string, error) {
	in, err := s.files.reader(0)
	if err != nil {
		return "", io.EOF
	}
	var f *os.File
	if of := s.files.get(0); of != nil {
		f = of.f
	}
	r := &byteReader{r: in, f: f, atPrompt: true}
	stop := r.watchSignals(s)
	defer stop()
	var line strings.Builder
	for {
		c, ok := r.readByte()
		if ok {
			line.WriteByte(c)
			if c == '\n' {
				return line.String(), nil
			}
			continue
		}
		switch {
		case r.err != nil:
			// A trap failed. Only exit ends the wait.
			if s.interactiveEnd(r.err) {
				return "", ErrEndAtPrompt
			}
			r.err, r.status = nil, 0
		case r.status == 128+sigINT:
			return "", ErrLineInterrupted
		case r.status != 0:
			r.status = 0
		default:
			return line.String(), io.EOF
		}
	}
}

// LineEditing reports whether the shell edits its lines now: set -o emacs
// or set -o vi is on. --noediting and set +o emacs turn it off, and bash
// then reads its lines without readline.
func (s *Shell) LineEditing() bool {
	return s.lineEditing()
}

// EchoesInput reports whether the shell writes each line that it reads at
// its prompt to its standard error, as bash does through readline when
// readline reads a file that is not a terminal. On a terminal, the
// terminal shows what the user types, and with --noediting or set +o
// emacs bash reads its lines without readline and writes nothing.
func (s *Shell) EchoesInput() bool {
	if !s.lineEditing() {
		return false
	}
	in := s.files.get(0)
	return in == nil || in.f == nil || !isTerminal(in.f)
}

// ShoptOn reports whether the option of shopt name is on.
func (s *Shell) ShoptOn(name string) bool {
	return s.opts.shopt[name]
}
