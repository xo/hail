package interp

// This file follows eval.rs of brush-builtins: eval, which joins its
// arguments with spaces and runs the text as commands of the shell.

import (
	"errors"
	"strings"
)

// builtinEval is eval. The lines of the text count on from the line of
// eval, as in bash, and a syntax error names eval. eval takes no option,
// as no_options of bash checks.
func builtinEval(s *Shell, args []string) (int, error) {
	_, args, oerr := parseOpts(args[1:], "")
	if oerr != nil {
		s.markFatal(fatalUsage)
		return s.optFailed("eval", oerr, "eval [arg ...]"), nil
	}
	if len(args) == 0 {
		return 0, nil
	}
	return s.evalString(strings.Join(args, " "))
}

// evalString runs text as eval does, and returns its status.
func (s *Shell) evalString(text string) (int, error) {
	s.evalDepth++
	defer func() { s.evalDepth-- }()
	s.status = 0
	line := s.line
	status, err := s.runInputAt(strings.NewReader(text), false, s.line-1)
	s.line = line
	if discard := (*discardError)(nil); errors.As(err, &discard) && discard.assign && s.subshellDepth == 0 {
		// An error of an assignment ends only the text, as
		// parse_and_execute of bash ends it.
		s.status = discard.status
		return discard.status, nil
	}
	return status, err
}
