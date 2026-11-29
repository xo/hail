package interp

// This file follows the part of src/expansion.rs of brush-core that runs a
// command substitution, $(command) or `command`.

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"strings"

	"github.com/xo/hail/syntax"
)

// substitute runs the command of a command substitution in a subshell,
// and returns its output without the new lines at its end, as
// expand.Config.Subst asks. The subshell runs on the goroutine of s, which
// waits for it anyway, and a goroutine reads its output from a pipe (D6).
// The status of the substitution becomes $?.
//
// bash parses the command of $(command) when it reads the script, and a
// syntax error in it ends the script. hail parses the command when it
// runs. A syntax error then ends the shell, as in bash, after the commands
// before it ran. bash parses `command` when it runs, and a syntax error in
// it fails the substitution with status 2, and the shell goes on.
//
// bash parses the command again when it runs, one complete command at a
// time, with the aliases of that moment. hail parses the whole command
// first, for its syntax errors. With shopt expand_aliases on, it then
// reads the commands of more than one line again, one at a time, so that
// an alias that one of them defines takes effect in the next one.
func (s *Shell) substitute(text string, backquoted bool) (string, error) {
	saved := s.lineBase
	s.lineBase = s.line - 1
	rd := syntax.NewReader(strings.NewReader(text))
	unit, err := rd.ReadAll(s.readOptions())
	if errors.Is(err, io.EOF) {
		unit, err = &syntax.InputUnit{Program: &syntax.Program{}, Line: 1}, nil
	}
	if err != nil {
		// A here-document that does not end ends with the command, with a
		// warning, as in bash.
		unit, err = s.parseAtEnd(unit, err)
	}
	if err != nil {
		s.syntaxError(err, unit.Expanded)
	}
	s.lineBase = saved
	if err != nil {
		s.status = 2
		switch {
		case backquoted:
			s.substs++
			return "", nil
		case s.opts.interactive:
			return "", &discardError{status: 2}
		}
		return "", &exitError{status: 2}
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
	var out bytes.Buffer
	read := make(chan struct{})
	go func() {
		defer close(read)
		_, _ = io.Copy(&out, r.r)
	}()
	again := s.opts.shopt["expand_aliases"] && len(prog.CompleteCommands) > 1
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
