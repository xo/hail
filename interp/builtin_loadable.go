package interp

// This file follows dyn_load_builtin and dyn_unload_builtin of
// builtins/enable.def of bash, for the builtins that hail holds in place
// of a shared object. bash loads a builtin from a shared object with
// enable -f. hail is pure Go and loads no code. It holds the loadable
// builtins that the tests of bash build, and enable -f turns one on when
// the file it names exists. hail does not read the file.

import (
	"io/fs"
	"slices"
	"strings"

	"github.com/xo/hail/pattern"
)

// loadable is a builtin that bash builds as a shared object, and that
// enable -f turns on: its function and its help, as the struct builtin of
// the shared object holds them.
type loadable struct {
	run      builtin
	synopsis string
	doc      []string
}

// loadables holds the loadable builtins of hail.
var loadables = map[string]loadable{
	// strmatch is the builtin that the bash test glob-bracket builds.
	"strmatch": {
		run:      builtinStrmatch,
		synopsis: "strmatch string pattern",
		doc:      []string{"This is a builtin to test the behavior of strmatch"},
	},
	// z jumps to a directory that the user goes to often, as z.sh of
	// github.com/rupa/z does (builtin_z.go). config.yaml turns it on.
	// Its function is set in init, because it reaches this table through
	// the dispatch of commands.
	"z": {
		synopsis: "z [-cehlrtx] args",
		doc: []string{
			"Change to the directory that best matches args.",
			"",
			"z ranks the directories that the shell records before each prompt",
			"in its data file, by how often and how recently they were used.",
			"_Z_DATA names the file. Without it, the file is hail/z in the",
			"state directory of the user, such as ~/.local/state/hail/z.",
			"",
			"Options:",
			"  -c  match only below the working directory",
			"  -e  print the best match, and do not change to it",
			"  -h  print a short help",
			"  -l  list the matches and their ranks",
			"  -r  rank by how often a directory was used",
			"  -t  rank by how recently a directory was used",
			"  -x  remove the working directory from the data file",
		},
	},
}

// loadedBuiltin returns the function of the builtin name when enable -f
// turned it on.
func (s *Shell) loadedBuiltin(name string) (builtin, bool) {
	if !s.loaded[name] {
		return nil, false
	}
	return loadables[name].run, true
}

// loadedNames returns the names of the builtins that enable -f turned on,
// sorted.
func (s *Shell) loadedNames() []string {
	var names []string
	for name, ok := range s.loaded {
		if ok {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

// enableLoad is enable -f file name..., as dyn_load_builtin of bash. It
// turns on each name that is a loadable builtin of hail, when file
// exists. With quiet, a file that does not exist gives no message, as
// for enable name, which tries a file with the name of the builtin. off
// turns the builtins on disabled, as -n asks.
func (s *Shell) enableLoad(file string, names []string, off, quiet bool) int {
	for _, name := range names {
		if _, ok := loadables[name]; !ok && !strings.Contains(name, "/") {
			if !quiet {
				s.errorf("enable: cannot open shared object: hail does not load builtins")
			}
			return 1
		}
	}
	if msg := s.findLoadable(file); msg != "" {
		if !quiet {
			s.errorf("enable: cannot open shared object %s: %s", file, msg)
		}
		return 1
	}
	status := 1
	for _, name := range names {
		if strings.Contains(name, "/") {
			s.errorf("enable: %s: builtin names may not contain slashes", name)
			continue
		}
		if s.loaded == nil {
			s.loaded = make(map[string]bool)
		}
		s.loaded[name] = true
		if off {
			s.disabled[name] = true
		} else {
			delete(s.disabled, name)
		}
		status = 0
	}
	return status
}

// findLoadable finds the file of enable -f as bash does: a name with a
// "/" as it is, and any other name in $BASH_LOADABLES_PATH or else in the
// working directory. It returns what dlerror would report when the file
// cannot be opened, and "" when it can.
func (s *Shell) findLoadable(file string) string {
	exists := func(path string) (bool, bool) {
		fsys, name, err := s.resolve(path)
		if err != nil {
			return false, false
		}
		info, err := fs.Stat(fsys, name)
		if err != nil {
			return false, false
		}
		return true, info.IsDir()
	}
	if strings.Contains(file, "/") {
		switch ok, dir := exists(file); {
		case !ok:
			return file + ": cannot open shared object file: No such file or directory"
		case dir:
			return file + ": cannot read file data: Is a directory"
		}
		return ""
	}
	if path, ok := s.vars.get("BASH_LOADABLES_PATH"); ok && path != "" {
		for _, dir := range s.splitPath(path) {
			if ok, isDir := exists(s.joinDir(dir, file)); ok && !isDir {
				return ""
			}
		}
		// bash opens nothing, and dlerror has no message.
		return "(null)"
	}
	if ok, dir := exists(file); ok && !dir {
		return ""
	}
	// bash opens the name made absolute, and dlerror has no message.
	return "(null)"
}

// enableUnload is enable -d name, as dyn_unload_builtin of bash.
func (s *Shell) enableUnload(name string) int {
	if s.loaded[name] {
		delete(s.loaded, name)
		delete(s.disabled, name)
		return 0
	}
	if _, ok := builtins[name]; !ok {
		s.errorf("enable: %s: not a shell builtin", name)
		return 1
	}
	s.errorf("enable: %s: not dynamically loaded", name)
	return 1
}

// builtinStrmatch is strmatch string pattern, the loadable builtin of the
// bash test glob-bracket. It matches the string against the pattern as
// strmatch of bash does with FNM_PATHNAME, FNM_PERIOD and FNM_EXTMATCH,
// and returns 0 on a match, 1 when there is none, and 2 without a
// pattern.
func builtinStrmatch(s *Shell, args []string) (int, error) {
	if len(args) < 3 {
		return 2, nil
	}
	mode := pattern.ExtGlob | pattern.PathName | pattern.Period | s.charMode()
	if pattern.Compile(args[2], mode).Match(args[1]) {
		return 0, nil
	}
	return 1, nil
}
