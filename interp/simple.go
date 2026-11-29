package interp

// This file follows the part of src/interp.rs of brush-core that runs a
// simple command, and src/commands.rs, which finds what the name of a
// command means.

import (
	"errors"
	"io"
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
		Warn:              func(msg string) { s.errorf("%s", msg) },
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
		return &exitError{status: status}
	case errors.As(err, &unsupported):
		s.status = 1
		return &exitError{status: 1}
	}
	s.status = 1
	return &discardError{status: 1}
}

// runSimple runs a simple command.
func (s *Shell) runSimple(c *syntax.SimpleCommand) error {
	loc, hasLoc := c.Location()
	if hasLoc {
		s.line = s.lineBase + loc.Start.Line
	}
	s.curSimple = c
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
	var assigns []*syntax.Assignment
	var redirects []syntax.IoRedirect
	var args []string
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
	// arrays holds, for each argument of a declaration builtin, the
	// assignment of an array that the builtin expands itself, or nil.
	var arrays []*syntax.Assignment
	declaration := false
	cfg := s.expandConfig()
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
		first := len(args) == 0
		args = append(args, fields...)
		for range fields {
			arrays = append(arrays, nil)
		}
		if first && len(args) > 0 {
			_, declaration = declarationBuiltins[args[0]]
		}
		return nil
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
			return s.expandFailed(err)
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
				if declaration {
					var arg string
					arg, err = s.assignmentArg(&item.Assignment)
					args = append(args, arg)
					var array *syntax.Assignment
					if _, ok := item.Assignment.Value.(*syntax.AssignmentValueArray); ok {
						array = &item.Assignment
					}
					arrays = append(arrays, array)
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
				return s.expandFailed(err)
			}
		}
	}
	if len(args) == 0 {
		return s.runAssignments(assigns, redirects, substs)
	}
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
	for _, r := range redirects {
		if err := s.redirect(r); err != nil {
			err = s.redirectFailed(err)
			if err == nil && s.opts.on("posix") && specialBuiltins[args[0]] && !s.opts.interactive {
				// A redirection error of a special builtin ends a shell in
				// POSIX mode.
				return &exitError{status: s.status}
			}
			return err
		}
	}
	// exec with no command changes the descriptors of the shell itself.
	if args[0] == "exec" && len(args) == 1 {
		saved.releaseAll()
		saved.fds, s.files.fds = s.files.fds, saved.fds
		saved.private, s.files.private = s.files.private, saved.private
		s.status = 0
		return nil
	}
	before = s.files.snapshot()
	if len(assigns) > 0 && s.opts.on("posix") && specialBuiltins[args[0]] &&
		s.builtinEnabled(args[0]) && s.funcs[args[0]] == nil {
		// In POSIX mode, the assignments before a special builtin stay
		// after it.
		for _, a := range assigns {
			if err := s.assign(a, false); err != nil {
				return err
			}
		}
		assigns = nil
	}
	if len(assigns) > 0 {
		// The assignments before a command go to a scope of their own,
		// which ends with the command.
		s.vars.push(false)
		defer s.vars.pop()
		for _, a := range assigns {
			if err := s.assign(a, true); err != nil {
				return err
			}
		}
	}
	if !declaration || slices.IndexFunc(arrays, func(a *syntax.Assignment) bool { return a != nil }) < 0 || s.funcs[args[0]] != nil {
		// A declaration builtin with arrays traces itself, after the
		// arrays.
		s.trace(args)
	}
	err := s.runArgs(args, arrays)
	s.setUnderscore(args[len(args)-1])
	if err != nil {
		return err
	}
	return s.checkErrExit()
}

// setUnderscore sets $_, unless a readonly variable _ holds it.
func (s *Shell) setUnderscore(v string) {
	if lv := s.vars.lookup("_"); lv != nil && lv.readonly {
		return
	}
	s.underscore = v
	s.unexportUnderscore()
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
				return s.redirectFailed(err)
			}
		}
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
		}
		return v, err
	})
	if err == nil {
		if temp || s.opts.on("allexport") {
			if v := s.vars.lookup(a.Name.BaseName()); v != nil {
				v.exported = true
			}
		}
		return nil
	}
	var ro *errReadonly
	var circ *errCircular
	if errors.As(err, &circ) {
		s.errorf("%s", err.Error())
		s.status = 1
		if !temp {
			return &discardError{status: 1}
		}
		return nil
	}
	if errors.As(err, &ro) {
		// An assignment to a readonly variable abandons the complete
		// command. Before a command, it is skipped, and the command runs.
		s.errorf("%s", err.Error())
		s.status = 1
		if !temp || s.opts.on("posix") {
			// In POSIX mode, the command after the assignment does not
			// run.
			return &discardError{status: 1}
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
	return assignmentNameText(a) + op + value, nil
}

// redirectFailed reports a redirection that failed. The command does not
// run, and its status is 1. An error of expansion ends the shell, as for a
// word of the command.
func (s *Shell) redirectFailed(err error) error {
	var re *redirectError
	if !errors.As(err, &re) {
		return s.expansionFailed(err, false)
	}
	s.errorf("%s", re.msg)
	s.status = 1
	return s.checkErrExit()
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
	posixSpecial := s.opts.on("posix") && specialBuiltins[name] && s.builtinEnabled(name)
	if fn, ok := s.funcs[name]; ok && look&lookFuncs != 0 && !posixSpecial {
		return s.call(fn, args)
	}
	if look&lookBuiltins != 0 && s.builtinEnabled(name) {
		s.fatal = fatalNone
		if len(args) > 1 && args[1] == "--help" && !noHelpOption[name] {
			// A builtin prints its help on --help, and fails with status
			// 2, as in bash.
			s.status = 2
			if t, ok := helpTopics[name]; ok {
				_, _ = s.writeOut(name, name+": "+t.synopsis+"\n    "+t.short+"\n")
			}
			return s.specialFailed(name, plain, nil)
		}
		if d, ok := declarationBuiltins[name]; ok {
			status, err := d(s, args, arrays)
			s.status = status
			return s.specialFailed(name, plain, err)
		}
		if b, ok := builtins[name]; ok {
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
	return ok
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
	switch {
	case errors.As(err, &exit):
		return err
	case errors.As(err, &discard):
		return &exitError{status: discard.status}
	case kind == fatalAssign:
		return &exitError{status: s.status}
	case (kind == fatalUsage || s.status == 2) && s.noErrExit == 0:
		return &exitError{status: s.status}
	}
	return err
}

// specialBuiltins are the special builtins of POSIX.
var specialBuiltins = map[string]bool{
	"break": true, ":": true, ".": true, "continue": true, "eval": true,
	"exec": true, "exit": true, "export": true, "readonly": true,
	"return": true, "set": true, "shift": true, "times": true, "trap": true,
	"unset": true,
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
	savedOpts := s.savedOpts
	s.savedOpts = nil
	s.params = append([]string(nil), args[1:]...)
	s.loopDepth = 0
	s.lineBase, s.source, s.src = fn.lineBase, fn.source, fn.src
	source := fn.source
	switch {
	case source != "":
	case s.opts.interactive:
		source = "main"
	default:
		source = s.name
	}
	s.funcDepth++
	popFrame := s.pushFrame(frame{name: args[0], source: source, line: s.line,
		args: args[1:], pushed: s.opts.shopt["extdebug"], function: true})
	s.vars.push(true)
	showTraps := s.hideTraps(fn.trace)
	savedGetopt := s.getopt
	defer func() {
		showTraps()
		// A function with a local OPTIND gives back where getopts stood in
		// a word of bundled options, as execute_function of bash does, so
		// that a getopts loop that calls the function goes on after it.
		if sc := s.vars.localScope(); sc != nil && sc.vars["OPTIND"] != nil {
			s.getopt = savedGetopt
		}
		s.vars.pop()
		s.funcDepth--
		popFrame()
		s.params, s.loopDepth, s.lineBase, s.source, s.src = savedParams, savedLoop, savedBase, savedSource, savedSrc
		if s.savedOpts != nil {
			s.opts.set = s.savedOpts.set
		}
		s.savedOpts = savedOpts
	}()
	if _, ok := s.activeTrap(trapDebug); ok {
		// A function that inherits the trap DEBUG runs it as it starts,
		// as bash does.
		if err := s.runDebugTrap(s.bashCommand()); err != nil && err != errSkip {
			return err
		}
	}
	err := s.runCompound(fn.def.Body.Command, fn.def.Body.Redirects)
	var ret *returnError
	if errors.As(err, &ret) {
		s.status = ret.status
		err = nil
	}
	if err == nil {
		err = s.runReturnTrap()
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

// traceAssign prints an assignment for set -x.
func (s *Shell) traceAssign(name, value string) {
	if !s.opts.on("xtrace") {
		return
	}
	s.traceLine(name + "=" + traceQuote(value))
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
	// The first character repeats once for each level of source, as in
	// bash.
	if n := s.sourceDepth + s.trapDepth + s.substDepth; v != "" && n > 0 {
		v = strings.Repeat(v[:1], n) + v
	}
	return v
}

// traceQuote quotes s for the output of set -x, as bash does: in single
// quotes when s holds a character that is special to the shell.
func traceQuote(s string) string {
	if s == "" {
		return "''"
	}
	special := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case strings.IndexByte("_./:@%+,=-", c) >= 0:
		case (c == '#' || c == '~') && i > 0:
			// A comment and a tilde start only at the start of a word.
		default:
			special = true
		}
	}
	if !special {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
