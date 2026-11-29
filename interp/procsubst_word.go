package interp

// This file runs a process substitution inside a word, such as the
// <(command) of x=<(command) or of a<(command)b. bash reads it as part of
// the word, and syntax gives it as a syntax.WordPieceProcessSubstitution.
// brush has no such piece. A process substitution that is a whole word
// runs in runSimple, as in brush.

import (
	"errors"
	"io"
	"strings"

	"github.com/xo/hail/syntax"
)

// procScope holds the process substitutions in the words of one command.
// bash closes them when the command ends.
type procScope struct {
	// fds holds the descriptors that the command gets with its
	// redirections, while live is false.
	fds []procFd
	// temps holds the temporary files on Windows (D12).
	temps []procTemp
	// live is true when a new descriptor goes into the table of the shell
	// at once. opened then holds each one, to close when the command ends.
	live   bool
	opened []procFd
}

// openProcScope starts a scope for the process substitutions in the words
// of a compound command, such as the words of for and case. The function
// that it returns ends the scope: it closes the descriptors that the scope
// put into the table, if the table still holds them, and removes the
// temporary files.
func (s *Shell) openProcScope() func() {
	scope := &procScope{live: true}
	outer := s.procScope
	s.procScope = scope
	return func() {
		s.procScope = outer
		for _, p := range scope.opened {
			if s.files.get(p.fd) == p.end {
				s.files.close(p.fd)
			}
		}
		if len(scope.temps) > 0 {
			s.endProcTemps(scope.temps)
		}
	}
}

// procSubstText starts the process substitution of a word, as
// expand.Config.ProcSubst asks: the command is the text between "<(" or
// ">(" and ")". It returns the name of the file, such as /dev/fd/63.
//
// bash parses the command when it reads the script, and so does
// syntax.Reader. hail parses it again when the word expands, and a syntax
// error then ends the shell, as for a command substitution (substitute).
func (s *Shell) procSubstText(kind syntax.ProcessSubstitutionKind, command string) (string, error) {
	saved := s.lineBase
	s.lineBase = s.line - 1
	unit, err := syntax.NewReader(strings.NewReader(command)).ReadAll(s.readOptions())
	if errors.Is(err, io.EOF) {
		unit, err = &syntax.InputUnit{Program: &syntax.Program{}, Line: 1}, nil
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
	item := &syntax.CommandPrefixOrSuffixItemProcessSubstitution{Kind: kind}
	for _, c := range unit.Program.CompleteCommands {
		item.Command.List.Items = append(item.Command.List.Items, c.Items...)
	}
	scope := s.procScope
	if scope == nil {
		// No command holds the scope, as in a prompt. The descriptor stays
		// in the table of the shell.
		scope = &procScope{live: true}
	}
	if s.fam.win {
		return s.procSubstTemp(item, &scope.temps)
	}
	name, err := s.procSubstWord(item, &scope.fds)
	if err != nil || !scope.live {
		return name, err
	}
	p := scope.fds[len(scope.fds)-1]
	scope.fds = scope.fds[:len(scope.fds)-1]
	s.files.set(p.fd, p.end)
	scope.opened = append(scope.opened, p)
	return name, nil
}
