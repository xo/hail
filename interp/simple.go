package interp

// This file follows the part of src/interp.rs of brush-core that runs a
// simple command, and src/commands.rs, which finds what the name of a
// command means.

import (
	"errors"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/expand"
	"github.com/xo/hail/syntax"
)

// expandConfig returns the configuration of an expansion in the shell.
func (s *Shell) expandConfig() *expand.Config {
	sh := s.opts.shopt
	return &expand.Config{
		Env:               s,
		NoUnset:           s.opts.on("nounset"),
		NoGlob:            s.opts.on("noglob"),
		NoBrace:           !s.opts.on("braceexpand"),
		Options:           s.parserOptions(),
		Namespace:         s.ns,
		Dir:               s.dir,
		ExtGlob:           sh["extglob"],
		NullGlob:          sh["nullglob"],
		FailGlob:          sh["failglob"],
		NoCaseGlob:        sh["nocaseglob"],
		DotGlob:           sh["dotglob"],
		GlobStar:          sh["globstar"],
		NoCaseMatch:       sh["nocasematch"],
		GlobSkipDots:      sh["globskipdots"],
		PatsubReplacement: sh["patsub_replacement"],
		UTF8:              s.utf8Locale(),
		Big5:              s.big5Locale(),
		Warn:              func(msg string) { s.errorf("%s", msg) },
		ErrExit:           s.opts.on("errexit"),
		Subst:             s.substitute,
		FuncSubst:         s.funcSubstitute,
		ProcSubst:         s.procSubstText,
		Prompt:            s.expandPrompt,
	}
}

// expandFailed reports an error of expansion. An unset variable under set
// -u, and ${x:?}, end a shell that is not interactive, with status 1, or
// 127 in the program of -c, as in bash. In the POSIX mode, so do a bad
// substitution and an error of $((expression)). So does an expansion that
// hail does not give yet, so that no wrong text runs. Any other error, such
// as a division by zero in a subscript, abandons the complete command with
// status 1, and the shell goes on with the next one.
func (s *Shell) expandFailed(err error) error {
	return s.expansionFailed(err, true)
}

// expansionFailed is expandFailed. With posixFatal false, as for the word
// of a redirection, a bad substitution and an error of $((expression)) do
// not end the shell in the POSIX mode, as in bash.
func (s *Shell) expansionFailed(err error, posixFatal bool) error {
	if _, ok := statusOf(err); ok {
		// A command substitution ended the shell, or abandoned the
		// command, and printed its message.
		return err
	}
	if loop := (*loopError)(nil); errors.As(err, &loop) {
		// A break or a continue in a ${ command; } ends the loop around
		// the command, as in bash.
		return err
	}
	var unclosed *expand.UnclosedSubstError
	if errors.As(err, &unclosed) {
		if s.substSyntax(unclosed.Command) {
			s.status = 1
			return &discardError{status: 1}
		}
		err = &expand.BadSubstitutionError{Text: unclosed.Text}
	}
	s.errorf("%s", err.Error())
	var unset *expand.UnsetError
	var param *expand.ParameterError
	var unsupported *expand.UnsupportedError
	var bad *expand.BadSubstitutionError
	var arith *expand.ArithExpansionError
	fatal := errors.As(err, &unset) || errors.As(err, &param) ||
		posixFatal && s.opts.on("posix") && (errors.As(err, &bad) || errors.As(err, &arith))
	switch {
	case fatal && !s.opts.interactive:
		status := 1
		if s.subshellDepth == 0 && s.commandString && s.sourceDepth == 0 {
			status = 127
		}
		s.status = status
		return s.errorExit(status)
	case errors.As(err, &unsupported):
		s.status = 1
		return &exitError{status: 1}
	case s.opts.on("errexit") && reportsError(err):
		// bash reports these errors with report_error, which ends the
		// shell with set -e, even where set -e ignores a status that is
		// not 0, as in "echo ${x!} || :".
		s.status = 1
		return &exitError{status: 1}
	}
	if status, ok := s.errexitReport(err); ok {
		s.status = status
		return s.errorExit(status)
	}
	s.status = 1
	return &discardError{status: 1, goOn: true}
}

// errexitReport returns the status that ends the shell after the error
// err of an expansion, and true, when set -e is on and bash reports err
// with report_error, which then ends the shell: no match of failglob, a
// bad substitution, and the errors of indirection and of assignment in an
// expansion. The status is 1 for the errors where bash sets it first, and
// otherwise $?, or 1 when $? is 0. eval and . in a context where set -e
// does not apply turn this off (errexitOff).
func (s *Shell) errexitReport(err error) (int, bool) {
	if !s.opts.on("errexit") || s.errexitOff > 0 {
		return 0, false
	}
	var ro *errReadonly
	if errors.As(err, &ro) {
		return s.reportedExit(s.status)
	}
	var noMatch *expand.NoMatchError
	var bad *expand.BadSubstitutionError
	var msg *expand.MessageError
	switch {
	case errors.As(err, &noMatch), errors.As(err, &bad):
		return 1, true
	case errors.As(err, &msg):
		switch {
		case strings.HasSuffix(msg.Msg, "substring expression < 0"):
			// bash reports this with internal_error, which does not end
			// the shell.
			return 0, false
		case strings.HasSuffix(msg.Msg, ": cannot assign in this way") || s.status == 0:
			return 1, true
		}
		return s.status, true
	}
	return 0, false
}

// reportedExit returns the status that ends the shell after an error that
// bash reports with report_error, and true, when set -e is on there
// (errexitReport). The status is prev, the status before the error, or 1
// when prev is 0.
func (s *Shell) reportedExit(prev int) (int, bool) {
	if !s.opts.on("errexit") || s.errexitOff > 0 {
		return 0, false
	}
	if prev == 0 {
		prev = 1
	}
	return prev, true
}

// reportsError reports whether bash prints the error of expansion err with
// report_error: a bad substitution, a glob that matches nothing with shopt
// failglob, a bad subscript, and a bad indirection.
func reportsError(err error) bool {
	var bad *expand.BadSubstitutionError
	var nomatch *expand.NoMatchError
	var sub *badSubscript
	var msg *expand.MessageError
	switch {
	case errors.As(err, &bad), errors.As(err, &nomatch), errors.As(err, &sub):
		return true
	case errors.As(err, &msg):
		return strings.HasPrefix(msg.Msg, "bad substitution") ||
			strings.HasSuffix(msg.Msg, ": bad array subscript") ||
			strings.HasSuffix(msg.Msg, ": invalid indirect expansion") ||
			strings.HasSuffix(msg.Msg, ": invalid variable name")
	}
	return false
}

// runSimple runs a simple command.
func (s *Shell) runSimple(c *syntax.SimpleCommand) error {
	line, hasLoc := simpleLine(c)
	if hasLoc {
		s.line = s.lineBase + line
	}
	s.adjustLine()
	s.curSimple = c
	errTrap := s.errTrapSet()
	// The commands of the trap DEBUG and of the words are not the command
	// of the stage or of the job (stageCommand). It is again as the
	// command runs.
	stage := s.stageCommand
	s.stageCommand = false
	if s.debugDone {
		// The shell ran the trap DEBUG of this stage of a pipeline.
		s.debugDone = false
		s.setBashCommand(commandString(c.String()))
	} else if err := s.runDebugTrap(commandString(c.String())); err != nil {
		if err == errSkip {
			// shopt extdebug skips the command when the trap fails.
			return nil
		}
		return err
	}
	substs := s.substs
	// scope holds the process substitutions of the command, which it gets
	// with its redirections.
	scope := &procScope{}
	outer := s.procScope
	s.procScope = scope
	defer func() {
		s.procScope = outer
		if !scope.live {
			releaseProcFds(scope.fds)
		}
		if len(scope.temps) > 0 {
			s.endProcTemps(scope.temps)
		}
	}()
	w, err := s.simpleWords(c, scope)
	if err != nil {
		return err
	}
	assigns, redirects, args, arrays, refs, declaration := w.assigns, w.redirects, w.args, w.arrays, w.refs, w.declaration
	// bash forgets the name of a command when it ends.
	prevName, prevPrev, prevTemp := s.cmdName, s.prevCmdName, s.cmdTemp
	defer func() { s.cmdName, s.prevCmdName, s.cmdTemp = "", prevPrev, prevTemp }()
	s.cmdTemp = nil
	s.prevCmdName = prevName
	if len(args) == 0 {
		s.cmdName = ""
		return s.runAssignments(assigns, redirects, substs)
	}
	s.cmdName = args[0]
	saved := s.files
	s.files = saved.clone()
	// before is the table after the redirections of the command. The
	// changes that the command makes to it stay after the command.
	var before map[int]*openFile
	defer func() {
		if before != nil {
			saved.keepChanges(s.files, before)
		}
		s.files.releaseAll()
		s.files = saved
	}()
	// From here on, a process substitution in a word goes into the table
	// of the command at once, as in x=<(command) before the name.
	for _, p := range scope.fds {
		s.files.set(p.fd, p.end)
	}
	scope.fds, scope.live = nil, true
	// A declaration builtin with arrays traces itself, after the arrays.
	traceArgs := !declaration || slices.IndexFunc(arrays, func(a *syntax.Assignment) bool { return a != nil }) < 0 || s.funcs[args[0]] != nil
	if traceArgs && len(assigns) == 0 {
		// bash traces the words before it makes the redirections.
		s.trace(args)
		traceArgs = false
	}
	for _, r := range redirects {
		if err := s.redirect(r); err != nil {
			if re := (*redirectError)(nil); errors.As(err, &re) && re.discard != nil &&
				s.funcs[args[0]] == nil && !s.builtinEnabled(args[0]) {
				// bash makes the redirections of an external command after
				// it forks, and the discard ends the child only.
				s.status = 1
				return s.checkErrExit()
			}
			err = s.redirectFailed(err)
			if err == nil && s.opts.on("posix") && specialBuiltins[args[0]] && !s.opts.interactive {
				// A redirection error of a special builtin ends a shell in
				// POSIX mode.
				return &exitError{status: s.status}
			}
			return err
		}
	}
	s.keepFdVars(saved)
	// exec with no command changes the descriptors of the shell itself, and
	// so does command exec.
	if args[0] == "exec" && execKeeps(args) || len(args) == 2 && args[0] == "command" && args[1] == "exec" && s.funcs["command"] == nil {
		saved.releaseAll()
		saved.fds, s.files.fds = s.files.fds, saved.fds
		saved.private, s.files.private = s.files.private, saved.private
		s.status = 0
		return nil
	}
	before = s.files.snapshot()
	// A function that the command calls records that its call has
	// redirections (errorExit).
	s.callRedirected = len(redirects) > 0
	if declaration && s.funcs[args[0]] != nil && !(s.opts.on("posix") && specialBuiltins[args[0]]) {
		if err := s.declareArrays(args, arrays); err != nil {
			return err
		}
	}
	if len(assigns) > 0 && s.opts.on("posix") && specialBuiltins[args[0]] &&
		s.builtinEnabled(args[0]) && s.funcs[args[0]] == nil {
		// In POSIX mode, the assignments before a special builtin stay
		// after it, and keep the export attribute that bash gives them.
		for _, a := range assigns {
			if err := s.assign(a, false); err != nil {
				return err
			}
			if v := s.vars.lookup(a.Name.BaseName()); v != nil {
				v.exported = true
				// A variable of the assignments before a function that
				// runs this builtin outlives the function (popTemp).
				v.propagate = s.vars.inTemp(a.Name.BaseName())
			}
		}
		assigns = nil
	}
	if len(assigns) > 0 {
		// The assignments before a command go to a scope of their own,
		// which ends with the command.
		s.vars.push(false)
		defer s.popTemp()
		s.cmdTemp = s.vars.scopes[len(s.vars.scopes)-1]
		if (args[0] == "eval" || args[0] == "source" || args[0] == ".") && s.funcs[args[0]] == nil {
			s.cmdTemp.env = envBuiltin
		}
		for _, a := range assigns {
			if a.Name.BaseName() == "POSIXLY_CORRECT" {
				// bash saves the options that the POSIX mode changes, and
				// they come back when the command ends (assign_in_env).
				s.savePosixOptions()
			}
			if err := s.assign(a, true); err != nil {
				return err
			}
		}
	}
	if traceArgs {
		s.trace(args)
	}
	savedRefs := s.argRefs
	s.argRefs = arrayRefArgs{refs: refs, args: args, n: len(args)}
	s.stageCommand = stage
	err = s.runArgs(args, arrays)
	s.argRefs = savedRefs
	last := args[len(args)-1]
	if n := len(args) - 1; n < len(arrays) && arrays[n] != nil {
		// As in bash, the last argument of declare a=(1 2) is the name
		// of the array, as set -x prints it.
		last = arrays[n].Name.BaseName()
	}
	s.setUnderscore(last)
	if err != nil || s.stageSimple == c {
		return err
	}
	if hasLoc {
		// A function moved the line. The trap ERR names the line of the
		// command.
		s.line = s.lineBase + line
	}
	return s.checkErrExitTrap(errTrap)
}

// errTrapSet reports whether the trap ERR runs here. It is not inlined,
// to keep the frame of runSimple small for the stack of a goroutine under
// TinyGo (D28).
//
//go:noinline
func (s *Shell) errTrapSet() bool {
	_, ok := s.activeTrap(trapErr)
	return ok
}

// adjustLine makes the line of a command in a function count from the
// start of the function, in an interactive shell outside ., as
// ADJUST_LINE_NUMBER of bash does for a simple command, ((, for (( and
// [[. LINENO, BASH_LINENO and caller then give that line. The first line
// of the function is 1. It also keeps the line for the trap ERR after a
// redirection fails (noteErrLine).
func (s *Shell) adjustLine() {
	if s.funcDepth != 0 && s.funcLine != 0 && s.opts.interactive && s.sourceDepth == 0 {
		s.line -= s.funcLine - 1
		if s.line <= 0 {
			s.line = 1
		}
	}
	s.noteErrLine()
}

// noteErrLine keeps the line of the shell as the line of the trap ERR
// after a redirection of a compound command fails, as SET_LINE_NUMBER of
// bash keeps line_number_for_err_trap. A simple command, a subshell, ((
// and [[ set it, and the commands of the trap ERR do not.
func (s *Shell) noteErrLine() {
	if !s.running[trapErr] {
		s.errLine = s.line
	}
}

// popTemp drops the scope of the assignments before a command. In the
// POSIX mode, a variable of the scope that an assignment before a special
// builtin set, as in f() { a=3 readonly a; }; a=7 f, goes to the scope
// around it, as propagate_temp_var of bash does.
func (s *Shell) popTemp() {
	sc := s.vars.scopes[len(s.vars.scopes)-1]
	s.vars.pop()
	if sc.vars["POSIXLY_CORRECT"] != nil {
		// The POSIX mode follows POSIXLY_CORRECT again, as
		// dispose_temporary_env of bash makes it.
		defer s.posixVarChanged()
	}
	if !s.opts.on("posix") {
		return
	}
	for name, v := range sc.vars {
		if !v.propagate {
			continue
		}
		t := s.vars.lookupRaw(name)
		if t == nil {
			t = &variable{}
			s.vars.scopes[0].vars[name] = t
		} else if t.readonly {
			continue
		}
		*t = *v.clone()
		t.propagate = false
	}
}

// setUnderscore sets $_, unless a readonly variable _ holds it. As
// bind_lastarg of bash does, it gives the variable _ the value too, so that
// declare -p _ shows it, and takes the export attribute away from it.
func (s *Shell) setUnderscore(v string) {
	lv := s.vars.lookup("_")
	switch {
	case lv == nil:
		lv, _ = s.vars.set("_", v)
	case lv.readonly:
		return
	case lv.kind == expand.Scalar:
		lv.value, lv.set = v, true
	}
	s.underscore = v
	if lv != nil {
		lv.exported = false
	}
}

// unexportUnderscore takes the export attribute away from the variable _,
// as bind_lastarg of bash does each time it sets $_. So a _ that the shell
// inherited stays in the environment of exec only until the first command,
// or in an interactive shell until the first prompt. A program that the
// shell starts gets _ with its path in any case (start).
func (s *Shell) unexportUnderscore() {
	if lv := s.vars.lookup("_"); lv != nil && !lv.readonly {
		lv.exported = false
	}
}

// runAssignments runs a simple command that has no command name: its
// assignments change the variables of the shell, and its redirections open
// and close their files. Its status is that of the last command
// substitution that it ran, or 0. substs is s.substs before the command.
func (s *Shell) runAssignments(assigns []*syntax.Assignment, redirects []syntax.IoRedirect, substs int) error {
	for _, a := range assigns {
		if err := s.assign(a, false); err != nil {
			return err
		}
	}
	if s.substs == substs {
		s.status = 0
	}
	s.setUnderscore("")
	if len(redirects) > 0 {
		saved := s.files
		s.files = saved.clone()
		defer func() {
			s.files.releaseAll()
			s.files = saved
		}()
		for _, r := range redirects {
			if err := s.redirect(r); err != nil {
				s.keepFdVars(saved)
				return s.redirectFailed(err)
			}
		}
		s.keepFdVars(saved)
	}
	if s.substs != substs {
		// A command substitution that failed fails the command, and set -e
		// applies, as in x=$(false).
		return s.checkErrExit()
	}
	return nil
}

// assign runs an assignment. With temp, the variable goes to the scope of
// the command that runs next, and is exported to it.
func (s *Shell) assign(a *syntax.Assignment, temp bool) error {
	if _, ok := a.Name.(*syntax.AssignmentNameArrayElementName); ok && temp {
		// An element is no variable of the environment of a command. bash
		// skips it with an error, and the command runs.
		s.errorf("`%s': not a valid identifier", assignmentNameText(a))
		return nil
	}
	if arr, ok := a.Value.(*syntax.AssignmentValueArray); ok && temp {
		// Before a command, bash takes the words in parentheses as one
		// string, "(" and the words joined with a space and ")", which it
		// expands as the value of a scalar, as in d=(1 2) env.
		a = &syntax.Assignment{Name: a.Name, Append: a.Append, Value: &syntax.AssignmentValueScalar{Word: arrayText(arr)}}
	}
	err := s.assignTo(a, func(name string) (*variable, error) {
		if !temp {
			return s.vars.declare(name), nil
		}
		if target, ok := s.vars.ref(name); ok && validName(target) {
			// An assignment before a command through a name reference
			// sets the variable that it refers to, for the command.
			name = target
		}
		// The variable of the command starts with the value and the
		// attributes of the variable that it hides, for += and declare -i.
		sc := s.vars.scopes[len(s.vars.scopes)-1]
		outer := s.vars.lookup(name)
		_, exists := sc.vars[name]
		v, err := s.vars.declareIn(sc, name)
		if err == nil && !exists && outer != nil {
			*v = *outer.clone()
			// A name reference that refers to nothing gets the value, as
			// a variable of its own, as in bash.
			v.nameref = false
		}
		return v, err
	})
	if err == nil {
		// set -a exports the variable of an assignment of a word, as
		// name=word, even to an array, as bash does. It does not export
		// for an element, as name[i]=word, or for words in parentheses.
		_, elem := a.Name.(*syntax.AssignmentNameArrayElementName)
		_, scalar := a.Value.(*syntax.AssignmentValueScalar)
		if temp || s.opts.on("allexport") && scalar && !elem {
			if v := s.vars.lookup(a.Name.BaseName()); v != nil {
				v.exported = true
			}
		}
		return nil
	}
	var ro *errReadonly
	var circ *errCircular
	var inv *errInvalidRef
	if bad := (*errBadElement)(nil); errors.As(err, &bad) {
		s.status = 1
		if s.opts.on("errexit") {
			// As in bash, set -e ends the shell after a bad element,
			// even where it ignores a status that is not 0.
			return &exitError{status: 1}
		}
		return &discardError{status: 1, goOn: true}
	}
	if errors.As(err, &circ) {
		s.errorf("%s", err.Error())
		s.status = 1
		if !temp {
			return &discardError{status: 1}
		}
		return nil
	}
	if errors.As(err, &ro) || errors.As(err, &inv) {
		// An assignment to a readonly variable abandons the complete
		// command. Before a command, it is skipped, and the command runs.
		// So does a value that a name reference cannot hold.
		s.errorf("%s", err.Error())
		prev := s.status
		s.status = 1
		if ro != nil {
			if status, ok := s.reportedExit(prev); ok {
				// bash reports it with report_error, which ends the shell
				// with set -e.
				s.status = status
				return s.errorExit(status)
			}
		}
		if ro != nil && !temp && s.opts.on("posix") && !s.opts.interactive {
			// In the POSIX mode, an assignment to a readonly variable
			// that stays, alone or before a special builtin, ends a shell
			// that is not interactive, as in bash: with status 1, or 127
			// in the program of -c.
			if s.subshellDepth == 0 && s.commandString && s.sourceDepth == 0 {
				s.status = 127
			}
			return &exitError{status: s.status}
		}
		if ro != nil && s.opts.on("errexit") {
			// As in bash, set -e ends the shell after an assignment to a
			// readonly variable, even before a command, and even where
			// it ignores a status that is not 0, as in "x=1 || :".
			return &exitError{status: 1}
		}
		if !temp || s.opts.on("posix") {
			// In POSIX mode, the command after the assignment does not
			// run. The text of eval or . goes on, as after an error of an
			// expansion.
			return &discardError{status: 1, goOn: ro != nil}
		}
		return nil
	}
	return s.expandFailed(err)
}

// assignmentText returns the text of an assignment, for a message.
func assignmentText(a *syntax.Assignment) string {
	op := "="
	if a.Append {
		op = "+="
	}
	switch v := a.Value.(type) {
	case *syntax.AssignmentValueScalar:
		return assignmentNameText(a) + op + v.Word.Value
	}
	return assignmentNameText(a) + op + "(...)"
}

// arrayText returns the words of the value of an array as bash writes them
// in an assignment word: in parentheses, joined with a space.
func arrayText(arr *syntax.AssignmentValueArray) syntax.Word {
	var b strings.Builder
	b.WriteByte('(')
	for i, el := range arr.Elements {
		if i > 0 {
			b.WriteByte(' ')
		}
		if el.Key != nil {
			b.WriteString("[" + el.Key.Value + "]")
			if el.Append {
				b.WriteString("+=")
			} else {
				b.WriteByte('=')
			}
		}
		b.WriteString(el.Value.Value)
	}
	b.WriteByte(')')
	return syntax.Word{Value: b.String()}
}

// assignmentArg expands an argument of a declaration builtin, such as the
// a=$x of export a=$x. The value is not split into fields. The value of an
// array stays as it was written, and the builtin expands it.
func (s *Shell) assignmentArg(a *syntax.Assignment) (string, error) {
	op := "="
	if a.Append {
		op = "+="
	}
	scalar, ok := a.Value.(*syntax.AssignmentValueScalar)
	if !ok {
		return assignmentText(a), nil
	}
	value, err := expand.Assignment(s.expandConfig(), scalar.Word.Value)
	if err != nil {
		return "", err
	}
	name := assignmentNameText(a)
	if el, ok := a.Name.(*syntax.AssignmentNameArrayElementName); ok {
		// bash expands the subscript with the rest of the word, and the
		// builtin reads the result, as in declare a["k"]=v.
		index, err := expand.Literal(s.expandConfig(), el.Index)
		if err != nil {
			return "", err
		}
		name = el.Name + "[" + index + "]"
	}
	return name + op + value, nil
}

// declareArrays assigns the arrays among the arguments args of a
// declaration builtin whose name a function shadows, as in declare a=(1 2).
// bash assigns such an array when it expands the words of the command,
// with the declare builtin, as expand_declaration_argument does. The word
// becomes the name of the array, which the function gets. arrays holds
// the assignment of each argument that is an array, or nil.
//
// The option words before the array give their attributes: -A or -a and
// -g, as fix_assignment_words of bash finds them, and the attributes that
// change a value, such as -i or +u. export and readonly assign a global
// array.
func (s *Shell) declareArrays(args []string, arrays []*syntax.Assignment) error {
	local := args[0] == "declare" || args[0] == "typeset" || args[0] == "local"
	assoc, array, global := false, false, !local
	for i := 1; i < len(args) && i < len(arrays); i++ {
		a := arrays[i]
		if a == nil {
			if w := args[i]; len(w) > 1 && w[0] == '-' {
				switch {
				case strings.IndexByte(w[1:], 'A') >= 0:
					assoc = true
				case strings.IndexByte(w[1:], 'a') >= 0:
					array = true
				}
				global = global || strings.IndexByte(w[1:], 'g') >= 0
			}
			continue
		}
		on, off := "", ""
		switch {
		case assoc:
			on += "A"
		case array:
			on += "a"
		}
		if global {
			on += "g"
		}
		for _, w := range args[1:i] {
			if len(w) < 2 || (w[0] != '-' && w[0] != '+') || w == "--" {
				break
			}
			for _, c := range w[1:] {
				if strings.ContainsRune("Iilcu", c) {
					if w[0] == '-' {
						on += string(c)
					} else {
						off += string(c)
					}
				}
			}
		}
		decl := []string{"declare"}
		if off != "" {
			decl = append(decl, "+"+off)
		}
		if on != "" {
			decl = append(decl, "-"+on)
		}
		declArrays := make([]*syntax.Assignment, len(decl), len(decl)+1)
		decl = append(decl, args[i])
		declArrays = append(declArrays, a)
		if err := s.dispatch(decl, declArrays, lookBuiltins); err != nil {
			return err
		}
		if s.status != 0 {
			return &discardError{status: s.status}
		}
		args[i] = assignmentNameText(a)
		arrays[i] = nil
	}
	return nil
}

// redirectFailed reports a redirection that failed. The command does not
// run, and its status is 1. An error of expansion ends the shell, as for a
// word of the command.
func (s *Shell) redirectFailed(err error) error {
	return s.redirectFailedAt(err, 0)
}

// redirectFailedAt is redirectFailed, and the trap ERR runs on errLine when
// it is not 0. bash names the line that it read in the error of a
// redirection of a compound command, and runs the trap ERR on the line of
// the last command that set it (noteErrLine).
func (s *Shell) redirectFailedAt(err error, errLine int) error {
	var re *redirectError
	if !errors.As(err, &re) {
		return s.expansionFailed(err, false)
	}
	if re.discard != nil {
		return re.discard
	}
	s.errorf("%s", re.msg)
	s.status = 1
	if errLine == 0 {
		return s.checkErrExit()
	}
	line := s.line
	s.line = errLine
	err = s.checkErrExit()
	s.line = line
	return err
}

// runArgs runs the command that args name, after its expansion: a
// function, a builtin or an external command, in that order, as bash does
// when it is not in POSIX mode. arrays holds the assignments of arrays of
// the arguments of a declaration builtin, or nil.
func (s *Shell) runArgs(args []string, arrays []*syntax.Assignment) error {
	return s.dispatch(args, arrays, lookFuncs|lookBuiltins|lookFiles)
}

// The kinds of command that dispatch looks for, as the builtins command
// and builtin ask.
const (
	lookFuncs = 1 << iota
	lookBuiltins
	lookFiles
)

// dispatch runs the command that args name, of the kinds that look
// selects. In POSIX mode, a special builtin comes before a function, as
// POSIX asks.
func (s *Shell) dispatch(args []string, arrays []*syntax.Assignment, look int) error {
	name := args[0]
	// plain is true when command or builtin runs this builtin. The flag
	// holds for this command only, and not for the commands that it runs.
	plain := s.plainBuiltin
	s.plainBuiltin = false
	stage := s.stageCommand
	s.stageCommand = false
	if strings.HasPrefix(name, "%") && look == lookFuncs|lookBuiltins|lookFiles {
		return s.runJobSpec(args)
	}
	posixSpecial := s.opts.on("posix") && specialBuiltins[name] && s.builtinEnabled(name)
	if fn, ok := s.funcs[name]; ok && look&lookFuncs != 0 && !posixSpecial {
		if stage {
			// bash runs the function in the process of the stage or of
			// the job, so a signal to that process ends it, and not only
			// the programs of the function.
			s.pending.direct.Store(false)
		}
		return s.call(fn, args)
	}
	if look&lookBuiltins != 0 && s.builtinEnabled(name) {
		if ran, err := s.runBuiltin(name, args, arrays, plain, stage); ran {
			return err
		}
		if b, ok := s.loadedBuiltin(name); ok {
			status, err := b(s, args)
			s.status = status
			return s.specialFailed(name, plain, err)
		}
	}
	if look&lookFiles == 0 {
		s.errorf("%s: not a shell builtin", name)
		s.status = 1
		return nil
	}
	return s.runExternal(args)
}

// runBuiltin runs the builtin name, which is on, for dispatch. It reports
// false when no builtin has the name. It is a function of its own, so that
// the frame of dispatch, which a call of a function goes through, stays
// small for the stack of a goroutine under TinyGo (D28). stage is true when
// the builtin is the command of a stage of a pipeline or of a job
// (stageCommand).
//
//go:noinline
func (s *Shell) runBuiltin(name string, args []string, arrays []*syntax.Assignment, plain, stage bool) (bool, error) {
	if stage && name != "exec" && name != "command" {
		// bash runs a builtin of a stage or of a job in the process of
		// the stage or of the job, so a signal to that process ends it,
		// and not only the programs that the builtin runs. exec and
		// command run a program in its place. A builtin that a trap or
		// a function runs leaves the stage as it is: the trap DEBUG
		// runs before the program of a job of bats, which is then still
		// the process of the job.
		s.pending.direct.Store(false)
	}
	s.fatal = fatalNone
	if len(args) > 1 && args[1] == "--help" && !noHelpOption[name] && !s.loaded[name] {
		// A builtin prints its help on --help, and fails with status
		// 2, as in bash. A loadable builtin reads its own arguments.
		s.status = 2
		text := ""
		if g := s.gnuTexts(); g != nil {
			text = g.builtinHelp(name)
		} else if t, ok := s.helpTopics()[name]; ok {
			text = name + ": " + t.synopsis + "\n    " + t.short + "\n"
		}
		// bash does not check the write of the help, and reports no
		// error of it.
		if _, err := s.writeStdout(name, text, true); err != nil {
			return true, err
		}
		return true, s.specialFailed(name, plain, nil)
	}
	simple := s.stageSimple != nil && s.curSimple == s.stageSimple
	if d, ok := declarationBuiltins[name]; ok {
		s.declStatus = 0
		status, err := d(s, args, arrays)
		if stage && s.declStatus != 0 {
			// bash runs the command of a stage in a process of its
			// own, which ends with the special status of the builtin,
			// such as 260, modulo 256. In the shell itself,
			// builtin_status makes it 1.
			status = s.declStatus & 0xff
		}
		s.status = status
		return true, s.stageDiscard(simple, s.specialFailed(name, plain, err))
	}
	if b, ok := builtins[name]; ok {
		status, err := b(s, args)
		s.status = status
		return true, s.stageDiscard(simple, s.specialFailed(name, plain, err))
	}
	return false, nil
}

// stageDiscard returns the error of a builtin that a stage of a pipeline
// runs as its command, when stage is true. bash runs that builtin in the
// child of the stage, which ends with status 1 when the builtin abandons
// the command, as exit 1 2 does. Any other error stays as it is.
func (s *Shell) stageDiscard(stage bool, err error) error {
	var discard *discardError
	if !stage || !errors.As(err, &discard) {
		return err
	}
	s.status = 1
	return &exitError{status: 1}
}

// noHelpOption holds the builtins that take --help as an operand.
var noHelpOption = map[string]bool{
	"echo": true, "test": true, "[": true, ":": true, "true": true, "false": true,
}

// builtinEnabled reports whether name is a builtin that enable -n did not
// turn off. A name with a "/" is never a builtin.
func (s *Shell) builtinEnabled(name string) bool {
	if strings.Contains(name, "/") || s.disabled[name] {
		return false
	}
	_, ok := builtins[name]
	if !ok {
		_, ok = declarationBuiltins[name]
	}
	return ok || s.loaded[name]
}

// The kinds of error of a special builtin that end a shell in POSIX mode.
const (
	fatalNone = iota
	// fatalUsage is a usage error, such as an option that the builtin
	// does not take. It ends the shell unless the status is tested, as in
	// the condition of if.
	fatalUsage
	// fatalAssign is an error of an assignment, such as one to a readonly
	// variable or to a name that is not valid. It always ends the shell.
	fatalAssign
)

// markFatal records an error of the builtin that runs, which ends a shell
// in POSIX mode when the builtin is special.
func (s *Shell) markFatal(kind int) {
	if kind > s.fatal {
		s.fatal = kind
	}
}

// specialFailed applies the rule of POSIX for an error of a special
// builtin: in POSIX mode, a shell that is not interactive ends, as bash
// ends it. Outside POSIX mode, err passes as it is.
func (s *Shell) specialFailed(name string, plain bool, err error) error {
	kind := s.fatal
	s.fatal = fatalNone
	if !s.opts.on("posix") || !specialBuiltins[name] || s.opts.interactive || plain {
		return err
	}
	var discard *discardError
	var exit *exitError
	var ret *returnError
	switch {
	case errors.As(err, &exit), errors.As(err, &ret):
		// return 2 is no error of return.
		return err
	case errors.As(err, &discard):
		if discard.keep {
			return err
		}
		return &exitError{status: discard.status}
	case kind == fatalAssign:
		return &exitError{status: s.status}
	case (kind == fatalUsage || s.status == 2 && !passStatus[name]) && s.noErrExit == 0:
		return &exitError{status: s.status}
	}
	return err
}

// passStatus are the special builtins whose status can come from another
// command: the last command that eval or . ran, or the argument of return.
// A status of 2 from them is not an error of the builtin.
var passStatus = map[string]bool{".": true, "eval": true, "return": true, "source": true}

// specialBuiltins are the special builtins of POSIX, and source, which
// bash makes special too.
var specialBuiltins = map[string]bool{
	"break": true, ":": true, ".": true, "continue": true, "eval": true,
	"exec": true, "exit": true, "export": true, "readonly": true,
	"return": true, "set": true, "shift": true, "source": true, "times": true,
	"trap": true, "unset": true,
}

// call runs the function fn with the arguments args. args[0] is its name.
// Past the depth that FUNCNEST allows, call prints the error of bash and
// returns the error that abandons the command.
func (s *Shell) call(fn *function, args []string) error {
	if limit := s.funcNest(); limit != 0 && s.funcDepth >= limit {
		s.errorf("%s: maximum function nesting level exceeded (%d)", args[0], s.funcDepth)
		s.status = 1
		return &discardError{status: 1}
	}
	savedParams, savedLoop, savedBase, savedSource, savedSrc := s.params, s.loopDepth, s.lineBase, s.source, s.src
	savedOpts, savedFuncLine := s.savedOpts, s.funcLine
	s.savedOpts = nil
	s.params = append([]string(nil), args[1:]...)
	s.loopDepth = 0
	s.lineBase, s.source, s.src = fn.lineBase, fn.source, fn.src
	s.funcDepth++
	redirected := s.callRedirected
	s.callRedirected = false
	popFrame := s.pushFrame(frame{name: args[0], source: fn.file, line: s.line,
		args: args[1:], pushed: s.opts.shopt["extdebug"], function: true, redirected: redirected})
	if n := len(s.vars.scopes) - 1; n > 0 && s.vars.scopes[n] == s.cmdTemp {
		// The assignments before the call (see scopeEnv).
		s.cmdTemp.env = envFunc
	}
	s.vars.push(true)
	showTraps := s.hideTraps(fn.trace)
	savedGetopt := s.getopt
	defer func() {
		showTraps()
		// A function with a local OPTIND gives back where getopts stood in
		// a word of bundled options, as execute_function of bash does, so
		// that a getopts loop that calls the function goes on after it.
		sc := s.vars.localScope()
		if sc != nil && sc.vars["OPTIND"] != nil {
			s.getopt = savedGetopt
		}
		s.vars.pop()
		if sc != nil && sc.vars["POSIXLY_CORRECT"] != nil {
			// A local POSIXLY_CORRECT ends with the function, and the POSIX
			// mode follows the variable around it.
			s.posixVarChanged()
		}
		s.funcDepth--
		popFrame()
		s.params, s.loopDepth, s.lineBase, s.source, s.src = savedParams, savedLoop, savedBase, savedSource, savedSrc
		s.funcLine = savedFuncLine
		if s.savedOpts != nil {
			// The options of local - come back as set -o puts them, with
			// what they do, as ignoreeof does to IGNOREEOF.
			saved := s.savedOpts.set
			for _, name := range slices.Sorted(maps.Keys(saved)) {
				if saved[name] != s.opts.set[name] {
					_ = s.SetOption(name, saved[name])
				}
			}
			for name, on := range s.opts.set {
				if on && !saved[name] {
					_ = s.SetOption(name, false)
				}
			}
			s.opts.set = saved
		}
		s.savedOpts = savedOpts
	}()
	// The trap DEBUG at the start and the trap RETURN at the end see the
	// line where the body starts in LINENO, as in bash.
	bodyLine := s.line
	if loc, ok := fn.def.Body.Location(); ok {
		bodyLine = fn.lineBase + loc.Start.Line
	}
	if _, ok := s.activeTrap(trapDebug); ok {
		// A function that inherits the trap DEBUG runs it as it starts,
		// as bash does.
		s.line = bodyLine
		if err := s.runDebugTrap(s.bashCommand()); err != nil && err != errSkip {
			return err
		}
	}
	s.funcLine = bodyLine
	// bash starts the function at the line of its body.
	s.line = s.lineBase + startLine(fn.def.Body.Command, s.line-s.lineBase)
	err := s.runCompound(fn.def.Body.Command, fn.def.Body.Redirects)
	var ret *returnError
	if errors.As(err, &ret) {
		// The trap RETURN sees $? from before return, as in bash.
		s.status = ret.prev
		err = nil
	}
	if err == nil {
		if _, ok := s.activeTrap(trapReturn); ok {
			s.line = bodyLine
		}
		err = s.runReturnTrap()
		if err == nil && ret != nil {
			s.status = ret.status
		}
	}
	return err
}

// funcNest returns the deepest nesting of functions that FUNCNEST allows.
// It returns 0 for no limit: FUNCNEST is unset, is not a whole number, or
// is 0 or less. bash reads the value in the same way.
func (s *Shell) funcNest() int {
	v, ok := s.vars.get("FUNCNEST")
	if !ok {
		return 0
	}
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// trace prints a command for set -x.
func (s *Shell) trace(args []string) {
	if !s.opts.on("xtrace") {
		return
	}
	quoted := make([]string, len(args))
	for i, a := range args {
		quoted[i] = traceQuote(a)
	}
	s.traceLine(strings.Join(quoted, " "))
}

// traceAssign prints an assignment for set -x, as xtrace_print_assignment
// of bash does. An empty value stays empty.
func (s *Shell) traceAssign(name, value string) {
	if !s.opts.on("xtrace") {
		return
	}
	if value == "" {
		s.traceLine(name + "=")
		return
	}
	s.traceLine(name + "=" + traceQuote(value))
}

// traceAssignList prints the assignment of a list to an array for set -x.
// bash prints the elements as the script wrote them.
func (s *Shell) traceAssignList(name string, value *syntax.AssignmentValueArray) {
	if !s.opts.on("xtrace") {
		return
	}
	opts := s.parserOptions()
	parts := make([]string, len(value.Elements))
	for i := range value.Elements {
		e := &value.Elements[i]
		parts[i] = syntax.WordText(e.Value.Value, opts)
		if e.Key != nil {
			op := "]="
			if e.Append {
				op = "]+="
			}
			parts[i] = "[" + syntax.WordText(e.Key.Value, opts) + op + parts[i]
		}
	}
	s.traceLine(name + "=(" + strings.Join(parts, " ") + ")")
}

// traceLine prints a line of set -x, after PS4, on the descriptor that
// BASH_XTRACEFD names, or on standard error.
func (s *Shell) traceLine(line string) {
	_, _ = io.WriteString(s.files.writer(s.traceFd()), s.ps4()+line+"\n")
}

// traceFd returns the descriptor of the output of set -x.
func (s *Shell) traceFd() int {
	v, ok := s.vars.get("BASH_XTRACEFD")
	if !ok {
		return 2
	}
	fd, err := strconv.Atoi(v)
	if err != nil || s.files.get(fd) == nil {
		return 2
	}
	return fd
}

// checkTraceFd reports a value of BASH_XTRACEFD that names no open
// descriptor, as bash does when the variable is set.
func (s *Shell) checkTraceFd(name, value string) {
	if name != "BASH_XTRACEFD" || value == "" {
		return
	}
	if fd, err := strconv.Atoi(value); err == nil && s.files.get(fd) != nil {
		return
	}
	s.errorf("BASH_XTRACEFD: %s: invalid value for trace file descriptor", value)
}

// ps4 returns the expansion of PS4, the prefix of a line of set -x. PS4
// expands as a prompt, as in bash, with set -x off, so that a command
// substitution in PS4 does not trace itself without end.
func (s *Shell) ps4() string {
	ps4, ok := s.vars.get("PS4")
	if !ok {
		return ""
	}
	xtrace := s.opts.set["xtrace"]
	s.opts.set["xtrace"] = false
	v, _ := s.expandPrompt(ps4)
	s.opts.set["xtrace"] = xtrace
	// The first character repeats once for each level of source, eval,
	// trap and command substitution, as indirection_level of bash counts
	// them.
	if n := s.sourceDepth + s.evalDepth + s.trapDepth + s.substDepth; v != "" && n > 0 {
		v = strings.Repeat(v[:1], n) + v
	}
	return v
}

// traceQuote quotes s for the output of set -x, as xtrace_print_word_list
// of bash does: as $'...' when s holds a character that does not print,
// in single quotes when it holds a character that is special to the shell
// (sh_contains_shell_metas), and as it is otherwise.
func traceQuote(s string) string {
	switch {
	case s == "":
		return "''"
	case ansicShouldQuote(s):
		return ansicQuote(s)
	case containsShellMetas(s):
		return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
	}
	return s
}

// printableName returns the name of a file or a command as bash prints it
// in an error (printable_filename): as $'...' when it holds a character
// that does not print, and as it is otherwise.
func printableName(s string) string {
	if ansicShouldQuote(s) {
		return ansicQuote(s)
	}
	return s
}

// runJobSpec runs a command that starts with a job spec, as %1, as fg, as
// bash does. It stays out of dispatch, so that the frame of dispatch,
// which every call of a function holds, stays small for TinyGo (D28).
//
//go:noinline
func (s *Shell) runJobSpec(args []string) error {
	status, err := builtinFg(s, append([]string{"fg"}, args...))
	s.status = status
	return err
}

// declarationWord returns the word of the simple command c that names the
// command, as written, for the decision whether it is a declaration
// builtin, or "". bash decides from the text of the word before its
// expansion, as fix_assignment_words does, so "declare", \declare and
// $cmd name none. In the POSIX mode, it skips the words command before it,
// as POSIX asks.
func declarationWord(c *syntax.SimpleCommand, posix bool) string {
	if c.WordOrName == nil {
		return ""
	}
	name := c.WordOrName.Value
	if !posix || name != "command" || c.Suffix == nil {
		return name
	}
	for _, item := range c.Suffix.Items {
		var text string
		switch item := item.(type) {
		case *syntax.CommandPrefixOrSuffixItemWord:
			text = item.Word.Value
		case *syntax.CommandPrefixOrSuffixItemAssignmentWord:
			text = item.Word.Value
		case *syntax.CommandPrefixOrSuffixItemIoRedirect:
			continue
		default:
			return ""
		}
		if text != "command" {
			return text
		}
	}
	return ""
}

// simpleWords holds the parts of a simple command after the expansion of
// its words.
type simpleWords struct {
	assigns     []*syntax.Assignment
	redirects   []syntax.IoRedirect
	args        []string
	arrays      []*syntax.Assignment
	refs        map[int]bool
	declaration bool
}

// simpleWords expands the words of the simple command c, and sorts its
// assignments and redirections. The process substitutions of its words go
// into scope. It stays out of runSimple, so that its locals are not in the
// frame of runSimple while the command runs. Each level of a recursive
// function holds that frame, and TinyGo gives a goroutine a fixed stack
// (D28).
//
//go:noinline
func (s *Shell) simpleWords(c *syntax.SimpleCommand, scope *procScope) (simpleWords, error) {
	var w simpleWords
	var assigns []*syntax.Assignment
	var redirects []syntax.IoRedirect
	var args []string
	// arrays holds, for each argument of a declaration builtin, the
	// assignment of an array that the builtin expands itself, or nil.
	var arrays []*syntax.Assignment
	declaration := false
	cfg := s.expandConfig()
	refs := make(map[int]bool)
	addWord := func(w string, assignment bool) error {
		expandFields := expand.Fields
		if assignment && !s.opts.on("posix") {
			// Outside the POSIX mode, bash expands a tilde after the "="
			// of an argument such as FOO=~/bin, and after a ":" in it.
			expandFields = expand.AssignmentFields
		}
		fields, err := expandFields(cfg, w)
		if err != nil {
			return err
		}
		args = append(args, fields...)
		if len(fields) == 1 && isArrayRefText(w) {
			refs[len(args)-1] = true
		}
		for range fields {
			arrays = append(arrays, nil)
		}
		return nil
	}
	if name := declarationWord(c, s.opts.on("posix")); name != "" {
		_, declaration = declarationBuiltins[name]
		declaration = declaration && s.builtinEnabled(name)
	}
	if c.Prefix != nil {
		for _, item := range c.Prefix.Items {
			switch item := item.(type) {
			case *syntax.CommandPrefixOrSuffixItemIoRedirect:
				redirects = append(redirects, item.Redirect)
			case *syntax.CommandPrefixOrSuffixItemAssignmentWord:
				assigns = append(assigns, &item.Assignment)
			}
		}
	}
	if c.WordOrName != nil {
		if err := addWord(c.WordOrName.Value, false); err != nil {
			return w, s.expandFailed(err)
		}
	}
	if c.Suffix != nil {
		for _, item := range c.Suffix.Items {
			var err error
			switch item := item.(type) {
			case *syntax.CommandPrefixOrSuffixItemIoRedirect:
				redirects = append(redirects, item.Redirect)
			case *syntax.CommandPrefixOrSuffixItemWord:
				err = addWord(item.Word.Value, false)
			case *syntax.CommandPrefixOrSuffixItemAssignmentWord:
				if s.opts.on("keyword") {
					// set -k makes an assignment anywhere in the command an
					// assignment before it, as in bash.
					assigns = append(assigns, &item.Assignment)
					continue
				}
				if declaration {
					var arg string
					arg, err = s.assignmentArg(&item.Assignment)
					args = append(args, arg)
					var array *syntax.Assignment
					if _, ok := item.Assignment.Value.(*syntax.AssignmentValueArray); ok {
						array = &item.Assignment
					}
					arrays = append(arrays, array)
				} else if _, ok := item.Assignment.Value.(*syntax.AssignmentValueArray); ok && len(args) > 0 && args[0] == "alias" {
					// bash reads a=(1 2) after alias as an array, as after
					// declare. It assigns the array before alias runs, and
					// alias gets only the name, as expand_declaration_argument
					// does.
					if err = s.assign(&item.Assignment, false); err == nil {
						args = append(args, assignmentNameText(&item.Assignment))
						arrays = append(arrays, nil)
					}
				} else {
					err = addWord(item.Word.Value, true)
				}
			case *syntax.CommandPrefixOrSuffixItemProcessSubstitution:
				var name string
				if s.fam.win {
					name, err = s.procSubstTemp(item, &scope.temps)
				} else {
					name, err = s.procSubstWord(item, &scope.fds)
				}
				if err == nil {
					args = append(args, name)
					arrays = append(arrays, nil)
				}
			}
			if err != nil {
				return w, s.expandFailed(err)
			}
		}
	}
	w.assigns, w.redirects, w.args, w.arrays, w.refs, w.declaration = assigns, redirects, args, arrays, refs, declaration
	return w, nil
}
