package interp

// This file follows eval.rs of brush-builtins: eval, which joins its
// arguments with spaces and runs the text as commands of the shell.

import (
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
	if s.noErrExit > 0 {
		// bash turns set -e off while eval runs in a context where it
		// does not apply, so that an error of an expansion does not end
		// the shell (errexitReport).
		s.errexitOff++
		defer func() { s.errexitOff-- }()
	}
	return s.evalString(strings.Join(args, " "))
}

// evalString runs text as eval does, and returns its status. The text sees
// the $? of the command before it.
func (s *Shell) evalString(text string) (int, error) {
	s.evalDepth++
	defer func() { s.evalDepth-- }()
	line := s.line
	status, err := s.runInputAt(strings.NewReader(text), false, s.line-1)
	s.line = line
	return status, err
}
