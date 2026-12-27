package interp

// This file follows type_.rs, command.rs, builtin_.rs and enable.rs of
// brush-builtins: type and command -v and -V, which describe what a name
// runs, command and builtin, which run a name of some kinds only, and
// enable, which turns builtins off and on.

import (
	"slices"
	"strings"

	"github.com/xo/hail/vfs"
)

// keywords are the reserved words of bash, as type names them.
var keywords = map[string]bool{
	"!": true, "case": true, "coproc": true, "do": true, "done": true,
	"elif": true, "else": true, "esac": true, "fi": true, "for": true,
	"function": true, "if": true, "in": true, "select": true, "then": true,
	"until": true, "while": true, "{": true, "}": true, "time": true,
	"[[": true, "]]": true,
}

// describeMode selects what describe prints.
type describeMode int

// The forms of describe: type with no option, type -t, command -v, and
// type -p and -P.
const (
	describeLong describeMode = iota
	describeKind
	describeShort
	describePath
)

// describeOpts holds the options of type.
type describeOpts struct {
	mode describeMode
	// all lists every meaning of the name, as type -a does.
	all bool
	// noFuncs leaves out functions, as type -f does.
	noFuncs bool
	// forcePath searches PATH even for a builtin, as type -P does.
	forcePath bool
	// path is the PATH to search, or "" for $PATH. command -p sets it.
	path string
	// absPath names a file that the search of PATH found by its absolute
	// path, as command -V does with CDESC_ABSPATH of bash.
	absPath bool
}

// describe writes what name means to b, as type and command -v print it,
// and reports whether name means anything.
func (s *Shell) describe(b *strings.Builder, name string, o describeOpts) bool {
	found := false
	if o.forcePath {
		return s.describeFiles(b, name, o)
	}
	// bash finds an alias only with shopt expand_aliases on, as when it
	// reads a command.
	// type -p finds an alias, a keyword and a function, and prints
	// nothing for them, as in bash.
	if v, ok := s.aliases[name]; ok && s.opts.shopt["expand_aliases"] {
		found = true
		switch o.mode {
		case describeLong:
			b.WriteString(name + " is aliased to `" + v + "'\n")
		case describeKind:
			b.WriteString("alias\n")
		case describeShort:
			b.WriteString("alias " + name + "=" + singleQuote(v) + "\n")
		}
		if !o.all {
			return true
		}
	}
	if keywords[name] {
		found = true
		switch o.mode {
		case describeLong:
			b.WriteString(name + " is a shell keyword\n")
		case describeKind:
			b.WriteString("keyword\n")
		case describeShort:
			b.WriteString(name + "\n")
		}
		if !o.all {
			return true
		}
	}
	// In POSIX mode, bash finds a special builtin before a function.
	posixSpecial := s.opts.on("posix") && specialBuiltins[name] && s.builtinEnabled(name)
	if posixSpecial {
		if s.describeBuiltin(b, name, o) {
			return true
		}
		found = true
	}
	if fn, ok := s.funcs[name]; ok && !o.noFuncs {
		found = true
		switch o.mode {
		case describeLong:
			b.WriteString(name + " is a function\n" + s.funcText(name, fn) + "\n")
		case describeKind:
			b.WriteString("function\n")
		case describeShort:
			b.WriteString(name + "\n")
		}
		if !o.all {
			return true
		}
	}
	if !posixSpecial && s.builtinEnabled(name) {
		if s.describeBuiltin(b, name, o) {
			return true
		}
		found = true
	}
	if s.appletFirst(name) != nil {
		if s.describeApplet(b, name, o) {
			return true
		}
		found = true
	}
	switch {
	case s.describeFiles(b, name, o):
		return true
	case !found && s.appletFallback() && firstApplet(s.finder(), name) != nil:
		// No file has the name, and the applet runs (W226).
		s.describeApplet(b, name, o)
		return true
	}
	return found
}

// describeApplet writes the applet name to b for describe, when hailapplets
// runs it before a file on PATH (D118), or when PATH has no file for it and
// applet_fallback is on. It reports whether describe stops
// there, as describeBuiltin does. The applet has no file, so type -p prints
// nothing for it.
func (s *Shell) describeApplet(b *strings.Builder, name string, o describeOpts) bool {
	switch o.mode {
	case describeLong:
		b.WriteString(name + " is an applet of hail\n")
	case describeKind:
		b.WriteString("applet\n")
	case describeShort:
		b.WriteString(name + "\n")
	}
	return !o.all
}

// describeBuiltin writes the builtin name to b for describe. It reports
// whether describe stops there, because o does not ask for every meaning.
func (s *Shell) describeBuiltin(b *strings.Builder, name string, o describeOpts) bool {
	switch o.mode {
	case describeLong:
		if s.opts.on("posix") && specialBuiltins[name] {
			// bash names the special builtins in POSIX mode.
			b.WriteString(name + " is a special shell builtin\n")
			break
		}
		b.WriteString(name + " is a shell builtin\n")
	case describeKind:
		b.WriteString("builtin\n")
	case describeShort:
		b.WriteString(name + "\n")
	}
	return !o.all
}

// describeFiles writes the files that name runs, from the table of hash
// or PATH.
func (s *Shell) describeFiles(b *strings.Builder, name string, o describeOpts) bool {
	var paths []string
	hashed := false
	if o.forcePath && o.path == "" && !strings.Contains(name, "/") {
		// type -P names the path that hash remembers first. A look in
		// the table counts as a hit, as in bash.
		if p, ok := s.hashSearch(name); ok {
			paths = []string{p}
			if !o.all {
				b.WriteString(p + "\n")
				return true
			}
		}
	}
	switch {
	case strings.Contains(name, "/"):
		if p, err := s.searchPath(name, ""); err == nil && s.access(s.exeFile(p), vfs.AccessExec) {
			paths = []string{p}
		}
	case o.all:
		paths = append(paths, s.allPaths(name)...)
	default:
		var p string
		var err error
		if !o.forcePath {
			// command -p looks in the table of hash too, as bash does.
			p, hashed = s.hashSearch(name)
		}
		if hashed {
			paths = []string{p}
		} else if p, err = s.searchPath(name, o.path); err == nil {
			// bash names a file of PATH that does not run, when no file
			// runs.
			if _, set := s.vars.get("PATH"); !set && o.path == "" && p == name && (o.mode == describePath || o.mode == describeShort) {
				// With PATH unset, bash finds the command in the working
				// directory, and names it by its full path.
				p = s.joinDir(s.dir, p)
			} else if o.absPath && !vfs.IsAbs(p) {
				p = s.cwdPath(p)
			}
			paths = []string{p}
		}
	}
	for _, p := range paths {
		switch o.mode {
		case describeLong:
			if hashed {
				b.WriteString(name + " is hashed (" + p + ")\n")
			} else {
				b.WriteString(name + " is " + p + "\n")
			}
		case describeKind:
			b.WriteString("file\n")
		case describeShort, describePath:
			b.WriteString(p + "\n")
		}
	}
	return len(paths) > 0
}

// cwdPath returns the relative path p after the working directory, as
// sh_makepath of bash does with MP_DOCWD and MP_RMDOT. A "./" at the start
// of p is dropped. The two parts are joined with a "/", unless the
// directory ends with one.
func (s *Shell) cwdPath(p string) string {
	return s.joinDir(s.dir, strings.TrimPrefix(p, "./"))
}

// builtinType is type.
func builtinType(s *Shell, args []string) (int, error) {
	flags, names, bad := parseFlags(args[1:], "afptP")
	if bad != "" {
		return s.usageError("type", bad, "type [-afptP] name [name ...]"), nil
	}
	// The last of -t, -p and -P chooses what type prints, and -P anywhere
	// searches PATH only, as in bash.
	o := describeOpts{all: flags['a'], noFuncs: flags['f'], forcePath: flags['P']}
	switch lastFlag(args[1:], "tpP") {
	case 't':
		o.mode = describeKind
	case 'p', 'P':
		o.mode = describePath
	}
	status := 0
	var b strings.Builder
	for _, name := range names {
		if !s.describe(&b, name, o) {
			status = 1
			if o.mode == describeLong {
				if st, err := s.writeOut("type", b.String()); st != 0 || err != nil {
					return st, err
				}
				b.Reset()
				s.errorf("type: %s: not found", name)
			}
		}
	}
	if st, err := s.writeOut("type", b.String()); st != 0 || err != nil {
		return st, err
	}
	return status, nil
}

// defaultPath is the value of PATH that command -p searches, which finds
// the standard utilities. bash takes it from confstr(_CS_PATH), and glibc
// gives /bin:/usr/bin. bash on Linux is the reference on every system
// (D43).
const defaultPath = "/bin:/usr/bin"

// builtinCommand is command. With -v or -V, it describes the names.
// Otherwise it runs the command, as a builtin or a file and never as a
// function.
func builtinCommand(s *Shell, args []string) (int, error) {
	flags, rest, bad := parseFlags(args[1:], "pvV")
	if bad != "" {
		return s.usageError("command", bad, "command [-pVv] command [arg ...]"), nil
	}
	if len(rest) == 0 {
		return 0, nil
	}
	if flags['p'] && s.refused("command", "-p") {
		return 1, nil
	}
	if flags['v'] || flags['V'] {
		o := describeOpts{mode: describeShort}
		if lastFlag(args[1:], "vV") == 'V' {
			o.mode, o.absPath = describeLong, true
		}
		if flags['p'] {
			o.path = defaultPath
		}
		found := false
		var b strings.Builder
		for _, name := range rest {
			if s.describe(&b, name, o) {
				found = true
			} else if o.mode == describeLong {
				// The last of -v and -V wins, and -v reports nothing.
				if st, err := s.writeOut("command", b.String()); st != 0 || err != nil {
					return st, err
				}
				b.Reset()
				s.errorf("command: %s: not found", name)
			}
		}
		if st, err := s.writeOut("command", b.String()); st != 0 || err != nil {
			return st, err
		}
		return boolStatus(found), nil
	}
	// command runs a special builtin without its special properties.
	// With -p, a program comes from the default PATH only.
	saved, savedStd := s.plainBuiltin, s.stdPath
	s.plainBuiltin, s.stdPath = true, flags['p']
	err := s.dispatch(rest, nil, lookBuiltins|lookFiles)
	s.plainBuiltin, s.stdPath = saved, savedStd
	return s.status, err
}

// lastFlag returns the last of the letters of set that the options at the
// start of args give, or 0.
func lastFlag(args []string, set string) byte {
	var last byte
	for _, a := range args {
		if a == "--" || len(a) < 2 || a[0] != '-' {
			break
		}
		for i := 1; i < len(a); i++ {
			if strings.IndexByte(set, a[i]) >= 0 {
				last = a[i]
			}
		}
	}
	return last
}

// builtinBuiltin is builtin, which runs a builtin even when a function
// has its name.
func builtinBuiltin(s *Shell, args []string) (int, error) {
	if len(args) > 1 && len(args[1]) > 1 && args[1][0] == '-' && args[1] != "--" {
		return s.usageError("builtin", args[1][:2], "builtin [shell-builtin [arg ...]]"), nil
	}
	args = skipDashes(args[1:])
	if len(args) == 0 {
		return 0, nil
	}
	if !s.builtinEnabled(args[0]) {
		s.errorf("builtin: %s: not a shell builtin", args[0])
		return 1, nil
	}
	saved := s.plainBuiltin
	s.plainBuiltin = true
	err := s.dispatch(args, nil, lookBuiltins)
	s.plainBuiltin = saved
	return s.status, err
}

// builtinEnable is enable. It turns builtins off with -n and on again,
// and lists them. hail loads no code from a file. enable -f turns on a
// loadable builtin that hail holds, in builtin_loadable.go, and -d turns
// it off again. Every other -f fails.
func builtinEnable(s *Shell, args []string) (int, error) {
	const usage = "enable [-a] [-dnps] [-f filename] [name ...]"
	items, names, perr := parseOpts(args[1:], "adnpsf:")
	if perr != nil {
		return s.optFailed("enable", perr, usage), nil
	}
	flags := make(map[byte]bool)
	file := ""
	for _, it := range items {
		flags[it.c] = true
		if it.c == 'f' {
			file = it.arg
		}
	}
	if (flags['f'] || flags['d']) && s.refused("enable", "") {
		// A restricted shell loads and unloads no builtin, as in bash.
		return 1, nil
	}
	if len(names) > 0 && !flags['p'] && flags['f'] {
		return s.enableLoad(file, names, flags['n'], false), nil
	}
	if len(names) > 0 && !flags['p'] && flags['d'] {
		status := 0
		for _, name := range names {
			if s.enableUnload(name) != 0 {
				status = 1
			}
		}
		return status, nil
	}
	if len(names) == 0 || flags['p'] {
		all := make([]string, 0, len(builtins))
		for name := range builtins {
			all = append(all, name)
		}
		all = append(all, s.loadedNames()...)
		slices.Sort(all)
		var b strings.Builder
		for _, name := range all {
			off := s.disabled[name]
			switch {
			case flags['s'] && !specialBuiltins[name]:
			case flags['a']:
				if off {
					b.WriteString("enable -n " + name + "\n")
				} else {
					b.WriteString("enable " + name + "\n")
				}
			case flags['n'] && off:
				b.WriteString("enable -n " + name + "\n")
			case !flags['n'] && !off:
				b.WriteString("enable " + name + "\n")
			}
		}
		return s.writeOut("enable", b.String())
	}
	status := 0
	for _, name := range names {
		_, ok := builtins[name]
		if !ok && !s.loaded[name] && !flags['n'] && !s.opts.restricted {
			// bash tries enable -f name name for a name that is not a
			// builtin.
			ok = s.enableLoad(name, []string{name}, false, true) == 0
		}
		if !ok && !s.loaded[name] {
			s.errorf("enable: %s: not a shell builtin", name)
			status = 1
			continue
		}
		switch {
		case flags['n']:
			s.disabled[name] = true
		case s.disabled[name] && s.refused("enable", ""):
			// A restricted shell turns no builtin back on.
			status = 1
		default:
			delete(s.disabled, name)
		}
	}
	return status, nil
}
