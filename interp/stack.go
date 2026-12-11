package interp

// This file follows src/callstack.rs and src/wellknownvars.rs of
// brush-core: the arrays that bash keeps up to date, FUNCNAME,
// BASH_SOURCE, BASH_LINENO, PIPESTATUS, BASH_VERSINFO and GROUPS.

import (
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/expand"
)

// frame is a frame of the call stack: a function that runs, a file that .
// runs, or the script of the shell at the bottom.
type frame struct {
	// name is the name of the function, "source" for a file of ., or
	// "main" for the script.
	name string
	// source is the file that holds the function, the file of ., or the
	// script.
	source string
	// line is the line of the caller that called the function or ran
	// the file, or 0 for the script.
	line int
	// args are the arguments of the frame, for BASH_ARGV and BASH_ARGC.
	// pushed is false for a function that ran without shopt extdebug,
	// whose arguments bash does not record.
	args   []string
	pushed bool
	// function is true for the frame of a function, and redirected for
	// a function that a command with redirections called.
	function, redirected bool
}

// pushFrame adds a frame to the call stack, and returns the function that
// removes it.
func (s *Shell) pushFrame(f frame) func() {
	s.frames = append(s.frames, f)
	s.updateStack()
	return func() {
		s.frames = s.frames[:len(s.frames)-1]
		s.updateStack()
	}
}

// updateStack sets FUNCNAME, BASH_SOURCE and BASH_LINENO from the call
// stack, innermost frame first. As in bash, FUNCNAME has elements only in
// a function.
func (s *Shell) updateStack() {
	n := len(s.frames)
	names := make([]string, 0, n)
	sources := make([]string, 0, n)
	lines := make([]string, 0, n)
	for i := n - 1; i >= 0; i-- {
		f := s.frames[i]
		names = append(names, f.name)
		sources = append(sources, f.source)
		lines = append(lines, strconv.Itoa(f.line))
	}
	if s.funcDepth == 0 && !s.exitStack {
		names = nil
	}
	s.setSpecialArray("FUNCNAME", names, false)
	s.setSpecialArray("BASH_SOURCE", sources, true)
	s.setSpecialArray("BASH_LINENO", lines, true)
	s.updateArgv()
}

// updateArgv sets BASH_ARGV and BASH_ARGC from the call stack, innermost
// frame first: the arguments of each frame in reverse, and their number.
// The bottom holds the arguments that the shell started with. A function
// that ran without shopt extdebug records nothing, and leaves both arrays
// as they were, as in bash.
func (s *Shell) updateArgv() {
	var argv, argc []string
	for i := len(s.frames) - 1; i >= 0; i-- {
		f := s.frames[i]
		if f.name == "main" && i == 0 && !f.function || !f.pushed {
			continue
		}
		argc = append(argc, strconv.Itoa(len(f.args)))
		for j := len(f.args) - 1; j >= 0; j-- {
			argv = append(argv, f.args[j])
		}
	}
	// The bottom holds the arguments of the shell itself, once a script
	// read one of the arrays outside a function (markRead).
	if s.argvInit {
		argc = append(argc, strconv.Itoa(len(s.startArgs)))
		for j := len(s.startArgs) - 1; j >= 0; j-- {
			argv = append(argv, s.startArgs[j])
		}
	}
	for _, name := range []string{"BASH_ARGV", "BASH_ARGC"} {
		if v := s.vars.scopes[0].vars[name]; v != nil && v.readonly {
			return
		}
	}
	s.setSpecialArray("BASH_ARGV", argv, true)
	s.setSpecialArray("BASH_ARGC", argc, true)
}

// setSpecialArray sets the global indexed array name to values, as the
// shell itself does. An empty list leaves the array declared and unset,
// unless set is true.
func (s *Shell) setSpecialArray(name string, values []string, set bool) {
	v, ok := s.vars.scopes[0].vars[name]
	if !ok {
		v = &variable{}
		s.vars.scopes[0].vars[name] = v
	}
	switch name {
	case "FUNCNAME", "GROUPS", "BASH_ARGC", "BASH_ARGV", "BASH_SOURCE", "BASH_LINENO":
		// A script cannot assign these, as in bash.
		v.noassign = true
	}
	v.kind, v.value = expand.Indexed, ""
	v.idx = &indexedArray{}
	for i, val := range values {
		v.idx.set(int64(i), val)
	}
	v.set = set || len(values) > 0
}

// funcFile returns the file of a function that the shell defines now, as
// make_function_def of bash names it: the file that . reads, or else main
// in an interactive shell, or else $0.
func (s *Shell) funcFile() string {
	switch {
	case s.source != "":
		return s.source
	case s.opts.interactive:
		return "main"
	}
	return s.name
}

// setPipeStatus sets PIPESTATUS to the statuses of the commands of the
// last pipeline.
func (s *Shell) setPipeStatus(statuses ...int) {
	values := make([]string, len(statuses))
	for i, st := range statuses {
		values[i] = strconv.Itoa(st)
	}
	s.setSpecialArray("PIPESTATUS", values, true)
}

// initArrays sets the arrays that bash sets when it starts.
func (s *Shell) initArrays(script bool) {
	s.startArgs = slices.Clone(s.params)
	if script {
		s.frames = []frame{{name: "main", source: s.name}}
	}
	s.updateStack()
	major, rest, _ := strings.Cut(BashVersion, ".")
	minor, rest, _ := strings.Cut(rest, ".")
	patch, rest, _ := strings.Cut(rest, "(")
	build, rest, _ := strings.Cut(rest, ")")
	release := strings.TrimPrefix(rest, "-")
	s.setSpecialArray("BASH_VERSINFO", []string{major, minor, patch, build, release, machType()}, true)
	s.vars.scopes[0].vars["BASH_VERSINFO"].readonly = true
	if groups := s.groupIDs(); len(groups) > 0 {
		s.setSpecialArray("GROUPS", groups, true)
	}
}

// MachType returns the type of the machine, as $MACHTYPE gives it, such as
// x86_64-pc-linux-gnu.
func MachType() string {
	return machType()
}

// machType returns the type of the machine, as $MACHTYPE and
// ${BASH_VERSINFO[5]} give it, such as x86_64-pc-linux-gnu.
func machType() string {
	return machTypeOf(runtime.GOOS, runtime.GOARCH)
}

// machTypeOf returns the type of the machine for the system goos and the
// architecture goarch, as config.guess names it when bash is built there.
// On Linux, the vendor is pc for the processors of Intel, and unknown for
// any other, as in aarch64-unknown-linux-gnu.
func machTypeOf(goos, goarch string) string {
	arch := goarch
	switch arch {
	case "amd64":
		arch = "x86_64"
	case "arm64":
		arch = "aarch64"
	case "386":
		arch = "i686"
	}
	switch goos {
	case "linux":
		if arch == "x86_64" || arch == "i686" {
			return arch + "-pc-linux-gnu"
		}
		return arch + "-unknown-linux-gnu"
	case "darwin":
		return arch + "-apple-darwin"
	case "windows":
		return arch + "-pc-msys"
	}
	return arch + "-unknown-" + goos
}

// lazyArrays are the arrays that bash fills only when a script reads them.
// A list of the variables shows each of them empty until then.
var lazyArrays = map[string]bool{"DIRSTACK": true}

// listed returns the variable v of the name name as a list of the
// variables shows it: empty for an array of lazyArrays that no script read
// yet.
func (s *Shell) listed(name string, v *variable) *variable {
	if !lazyArrays[name] || s.readLazy[name] || v.kind != expand.Indexed {
		return v
	}
	c := *v
	c.idx = &indexedArray{}
	return &c
}

// markRead records that a script read the variable name, for listed. A
// read of BASH_ARGV or BASH_ARGC outside a function adds the arguments of
// the shell to them, as init_bash_argv of bash does on the first read.
func (s *Shell) markRead(name string) {
	if (name == "BASH_ARGV" || name == "BASH_ARGC") && !s.argvInit && s.funcDepth == 0 {
		s.argvInit = true
		s.updateArgv()
	}
	if lazyArrays[name] {
		if s.readLazy == nil {
			s.readLazy = make(map[string]bool)
		}
		s.readLazy[name] = true
	}
}
