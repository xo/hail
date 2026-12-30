package interp

// This file follows the part of src/expansion.rs of brush-core that runs a
// command substitution, $(command) or `command`.

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"strings"
	"sync"

	"github.com/xo/hail/syntax"
)

// substitute runs the command of a command substitution in a subshell,
// and returns its output without the new lines at its end, as
// expand.Config.Subst asks. The subshell runs on the goroutine of s, which
// waits for it anyway, and a goroutine reads its output from a pipe (D6).
// The status of the substitution becomes $?.
//
// bash parses the command of $(command) when it reads the script, and a
// syntax error in it ends the shell. syntax.Reader does so too, so a
// syntax error found here is in a command that the shell did not read
// with a Reader, such as one in the body of a here-document. As in bash,
// substSyntax reports it, and the complete command that runs is abandoned
// with status 1. bash parses `command` when it runs, and a syntax error in
// it fails the substitution with status 2, and the shell goes on.
//
// bash parses the command again when it runs, one complete command at a
// time, with the aliases of that moment. hail parses the whole command
// first. With shopt expand_aliases on, outside the POSIX mode, it then
// reads the commands of more than one line again, one at a time, so that
// an alias that one of them defines takes effect in the next one.
func (s *Shell) substitute(text string, backquoted bool) (string, error) {
	s.reapCoprocs()
	saved := s.lineBase
	s.lineBase = s.line - 1
	opts := s.substOptions(backquoted)
	rd := syntax.NewReader(strings.NewReader(text))
	unit, err := rd.ReadAll(opts)
	if errors.Is(err, io.EOF) {
		unit, err = &syntax.InputUnit{Program: &syntax.Program{}, Line: 1}, nil
	}
	if err != nil {
		// A here-document that does not end ends with the command, with a
		// warning, as in bash.
		unit, err = s.parseAtEnd(unit, err)
	}
	if err != nil && backquoted {
		s.syntaxError(err, unit)
	}
	s.lineBase = saved
	if err != nil {
		if !backquoted {
			s.substSyntax(text + ")")
			s.status = 1
			if s.inPrompt {
				return "", nil
			}
			return "", &discardError{status: 1}
		}
		s.status = 2
		s.substs++
		return "", nil
	}
	if !backquoted {
		text, unit = reprintSubst(text, unit, opts)
	}
	prog := unit.Program
	if word, ok := inputOnly(prog); ok {
		return s.substFile(word)
	}
	if err := s.canSubshell(); err != nil {
		return "", err
	}
	r, w, err := newPipe()
	if err != nil {
		s.errorf("cannot make pipe for command substitution: %s", errText(err))
		s.status = 1
		return "", &discardError{status: 1}
	}
	sub := s.subshell()
	// Outside POSIX mode, set -e does not reach a command substitution,
	// unless shopt inherit_errexit is on.
	if !s.opts.on("posix") && !s.opts.shopt["inherit_errexit"] {
		sub.opts.set["errexit"] = false
	}
	sub.files.set(1, w)
	sub.lineBase, sub.src = s.line-1, unit.Expanded
	// break and continue in it end it, as in bash.
	sub.loopDepth = s.loopDepth
	// set -x marks each level of command substitution with one more
	// character of PS4, as bash does.
	sub.substDepth++
	// bash does not run reset_terminating_signals in a command
	// substitution (childIgnores).
	sub.termsReset = s.termsReset
	sub.onTop = s.onTopShell()
	var out bytes.Buffer
	read := make(chan struct{})
	go func() {
		defer close(read)
		_, _ = io.Copy(&out, r.r)
	}()
	again := opts.Aliases != nil && len(prog.CompleteCommands) > 1
	status := sub.runInSubshell(func() error {
		if again {
			sub.quietRead = true
			_, err := sub.runInputAt(strings.NewReader(text), false, s.line-1)
			return err
		}
		return sub.runProgram(prog)
	})
	childEnded(s.pending)
	// The copy ends when every writer of the pipe closed it, which can be
	// after the subshell ends, as for a job that the subshell started.
	<-read
	r.release()
	s.status = status
	s.substs++
	return s.substOutput(out.Bytes()), nil
}

// substSyntax reports the syntax error in "$(" and command, the text of a
// command substitution that the shell expands and did not read with the
// script, such as one in the body of a here-document. bash parses the
// command when it expands the text, from the "$(" to the end of the text,
// as if the "$(" were on the line after the line of the command that runs.
// Its errors name "command substitution", and show the lines of the text
// without the "$(". substSyntax returns false when the parser finds no
// error.
func (s *Shell) substSyntax(command string) bool {
	rd := syntax.NewReader(strings.NewReader("$(" + command))
	unit, err := rd.ReadAll(s.substOptions(false))
	if err == nil || errors.Is(err, io.EOF) {
		return false
	}
	unit.Text = strings.TrimPrefix(unit.Text, "$(")
	saved, savedParse := s.lineBase, s.substParse
	s.lineBase, s.substParse = s.line, true
	s.syntaxError(err, unit)
	s.lineBase, s.substParse = saved, savedParse
	return true
}

// substOptions returns the options to read the command of a command
// substitution with, when it runs. In the POSIX mode, bash expanded the
// aliases of $(command) and ${ command; } when it read the script, and
// expands none when the command runs. It expands those of `command` when
// it runs, as in the other mode.
func (s *Shell) substOptions(backquoted bool) syntax.ParserOptions {
	opts := s.readOptions()
	if s.opts.on("posix") && !backquoted {
		opts.Aliases = nil
	}
	return opts
}

// substOutput returns the output of a command substitution without the
// new lines at its end. bash drops each null byte, with a warning.
func (s *Shell) substOutput(out []byte) string {
	if bytes.IndexByte(out, 0) >= 0 {
		s.errorf("warning: command substitution: ignored null byte in input")
		out = bytes.ReplaceAll(out, []byte{0}, nil)
	}
	return s.trimSubst(string(out))
}

// inputOnly returns the word of a program that is one redirection of
// standard input from a file and nothing else, as $(<file) is.
func inputOnly(prog *syntax.Program) (string, bool) {
	if len(prog.CompleteCommands) != 1 {
		return "", false
	}
	items := prog.CompleteCommands[0].Items
	if len(items) != 1 || items[0].Separator == syntax.SeparatorOperatorAsync {
		return "", false
	}
	ao := &items[0].AndOrList
	if len(ao.Additional) > 0 || ao.First.Bang || ao.First.Timed != nil || len(ao.First.Seq) != 1 {
		return "", false
	}
	simple, ok := ao.First.Seq[0].(*syntax.CommandSimple)
	if !ok {
		return "", false
	}
	c := &simple.Command
	if c.WordOrName != nil || c.Suffix != nil || c.Prefix == nil || len(c.Prefix.Items) != 1 {
		return "", false
	}
	item, ok := c.Prefix.Items[0].(*syntax.CommandPrefixOrSuffixItemIoRedirect)
	if !ok {
		return "", false
	}
	r, ok := item.Redirect.(*syntax.IoRedirectFile)
	if !ok || r.Kind != syntax.IoFileRedirectKindRead || fdOr(r.Fd, 0) != 0 {
		return "", false
	}
	target, ok := r.Target.(*syntax.IoFileRedirectTargetFilename)
	if !ok {
		return "", false
	}
	return target.Word.Value, true
}

// substFile gives $(<file): the text of the file, read by the shell itself,
// as bash reads it.
func (s *Shell) substFile(word string) (string, error) {
	s.substs++
	name, err := s.redirectTarget(word)
	if err != nil {
		if re, ok := err.(*redirectError); ok {
			s.errorf("%s", re.msg)
			s.status = 1
			return "", nil
		}
		return "", err
	}
	var data []byte
	if fd, ok := devFd(name); ok {
		data, err = s.readFd(fd)
	} else {
		var fsys fs.FS
		var n string
		fsys, n, err = s.resolve(name)
		if err == nil {
			data, err = fs.ReadFile(fsys, n)
		}
	}
	if err != nil {
		s.errorf("%s: %s", name, errText(err))
		s.status = 1
		return "", nil
	}
	s.status = 0
	return s.substOutput(data), nil
}

// readFd reads the descriptor fd of the shell to its end.
func (s *Shell) readFd(fd int) ([]byte, error) {
	r, err := s.files.reader(fd)
	if err != nil {
		return nil, err
	}
	return io.ReadAll(r)
}

// funcSubstitute runs the command of the ${ command; } of bash 5.3 in the
// shell itself, as expand.Config.FuncSubst asks, and returns its output
// without the new lines at its end. With value true, for ${| command; },
// the output goes where it went, and funcSubstitute returns the value of
// REPLY after the command, as it is.
//
// As in function_substitute of bash, the command runs as the body of a
// function with no name: local makes variables of its own, and return
// ends it. The positional parameters are those of the caller. REPLY is a
// local variable of ${| command; }, unset at first. set -e and set -v are
// off in it, unless shopt inherit_errexit is on. Its status becomes $?.
func (s *Shell) funcSubstitute(text string, value bool) (string, error) {
	if strings.TrimLeft(text, " \t\n") == "" {
		return "", nil
	}
	saved := s.lineBase
	s.lineBase = s.line - 1
	opts := s.substOptions(false)
	rd := syntax.NewReader(strings.NewReader(text))
	unit, err := rd.ReadAll(opts)
	if errors.Is(err, io.EOF) {
		unit, err = &syntax.InputUnit{Program: &syntax.Program{}, Line: 1}, nil
	}
	if err != nil {
		unit, err = s.parseAtEnd(unit, err)
	}
	if err != nil {
		s.syntaxError(err, unit)
	}
	s.lineBase = saved
	if err != nil {
		s.status = 2
		if s.opts.interactive {
			return "", &discardError{status: 2}
		}
		return "", &exitError{status: 2}
	}

	var out *substBuffer
	if !value {
		out = &substBuffer{}
		savedOut := s.files.get(1)
		if savedOut != nil {
			savedOut.hold()
		}
		s.files.set(1, newOpenFile(nil, out, nil, nil))
		defer func() {
			if savedOut != nil {
				s.files.set(1, savedOut)
			} else {
				s.files.close(1)
			}
		}()
	}
	savedErrexit, savedVerbose := s.opts.set["errexit"], s.opts.set["verbose"]
	inherit := s.opts.shopt["inherit_errexit"] || s.opts.on("posix")
	if !inherit {
		s.opts.set["errexit"] = false
	}
	s.opts.set["verbose"] = false
	savedBase, savedSrc, savedGetopt := s.lineBase, s.src, s.getopt
	s.lineBase, s.src = s.line-1, unit.Expanded
	s.funcDepth++
	s.vars.push(true)
	if value {
		if _, err := s.vars.declareIn(s.vars.localScope(), "REPLY"); err != nil {
			s.errorf("%s", err)
		}
	}
	defer func() {
		if !inherit {
			s.opts.set["errexit"] = savedErrexit
		}
		s.opts.set["verbose"] = savedVerbose
		s.lineBase, s.src = savedBase, savedSrc
	}()

	var result string
	err = s.runFuncSubst(text, unit.Program, opts.Aliases != nil)
	var ret *returnError
	if errors.As(err, &ret) {
		s.status = ret.status
		err = nil
	}
	if value {
		if v, ok := s.vars.get("REPLY"); ok {
			result = v
		}
	} else {
		result = s.substOutput(out.bytes())
	}
	sc := s.vars.localScope()
	if sc != nil && sc.vars["OPTIND"] != nil {
		s.getopt = savedGetopt
	}
	s.vars.pop()
	if sc != nil {
		s.localeRestored(sc)
	}
	s.funcDepth--
	if err != nil {
		return "", err
	}
	s.substs++
	return result, nil
}

// runFuncSubst runs prog, the command of a ${ command; } whose text is
// text. As for $(command), with aliases, it reads the commands of more
// than one line again, one at a time, so that an alias that one of them
// defines takes effect in the next one.
func (s *Shell) runFuncSubst(text string, prog *syntax.Program, aliases bool) error {
	if !aliases || len(prog.CompleteCommands) < 2 {
		return s.runProgram(prog)
	}
	saved := s.quietRead
	s.quietRead = true
	defer func() { s.quietRead = saved }()
	_, err := s.runInputAt(strings.NewReader(text), false, s.line-1)
	return err
}

// substBuffer holds the output of a ${ command; }, as the file that bash
// gives it does. The goroutines that copy the output of children can write
// to it at once, so it takes a lock.
type substBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

// Write adds p to the output.
func (b *substBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

// bytes returns the output so far.
func (b *substBuffer) bytes() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Bytes()
}
