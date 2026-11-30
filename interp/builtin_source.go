package interp

// This file follows dot.rs and exec.rs of brush-builtins, for . (source)
// and exec.

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"maps"
	"strings"

	"github.com/xo/hail/vfs"
)

// builtinSource is . and source. It runs the commands of a file in the
// shell itself. A name without a "/" is looked up in the directories of -p,
// or else in PATH, and then in the directory of the shell, as in bash.
func builtinSource(s *Shell, args []string) (int, error) {
	name := args[0]
	usage := name + " [-p path] filename [arguments]"
	opts, rest, oerr := parseOpts(args[1:], "p:")
	if oerr != nil {
		s.markFatal(fatalUsage)
		return s.optFailed(name, oerr, usage), nil
	}
	if len(rest) == 0 {
		s.markFatal(fatalUsage)
		s.errorf("%s: filename argument required", name)
		_, _ = s.files.writer(2).Write([]byte(name + ": usage: " + usage + "\n"))
		return 2, nil
	}
	dirs, hasPath := "", false
	for _, o := range opts {
		dirs, hasPath = o.arg, true
	}
	args = append([]string{name}, rest...)
	file := rest[0]
	if (hasPath || s.hasSlash(file)) && s.refused(name, file) {
		return 1, nil
	}
	path, found := s.findSource(file, dirs, hasPath)
	if !found {
		s.markFatal(fatalAssign)
		s.errorf("%s: %s: file not found", name, printableName(file))
		return 1, nil
	}
	var data []byte
	var err error
	if fd, ok := devFd(path); ok {
		// /dev/stdin and /dev/fd/N name the descriptors of the shell.
		var r io.Reader
		if r, err = s.files.reader(fd); err == nil {
			data, err = io.ReadAll(r)
		}
	} else {
		if s.isDir(path) {
			// NetBSD reads a directory as a file, and Linux fails with
			// EISDIR, so the shell checks first, as bash does.
			s.markFatal(fatalAssign)
			s.errorf("%s: %s: is a directory", name, file)
			return 1, nil
		}
		data, err = s.readFile(path)
	}
	if err != nil {
		s.markFatal(fatalAssign)
		s.errorf("%s: %s", file, errText(err))
		return 1, nil
	}
	data, ok := dropNULs(data)
	if !ok {
		s.errorf("%s: %s: cannot execute binary file", name, path)
		return 126, nil
	}
	if len(args) > 2 {
		// The file gets the arguments as its positional parameters. The
		// shell gets its own back after it, unless set gave new ones
		// outside a function, as maybe_pop_dollar_vars of bash does.
		saved, count := s.params, s.paramsSet
		s.params = append([]string(nil), args[2:]...)
		defer func() {
			if s.paramsSet == count || s.funcDepth > 0 {
				s.params = saved
			}
		}()
	}
	savedSource, savedHidden, savedTag, line := s.source, s.hidden, s.trapTag, s.line
	popFrame := s.pushFrame(frame{name: "source", source: file, line: line, args: args[1:], pushed: true})
	// A syntax error in the file names the file, also in a trap.
	s.source, s.trapTag = file, ""
	s.sourceDepth++
	if !s.functrace() {
		// The file does not inherit the trap DEBUG without set -T, as in
		// bash. A trap that it sets runs in it.
		hidden := make(map[int]*trap, len(savedHidden)+1)
		maps.Copy(hidden, savedHidden)
		hidden[trapDebug] = s.traps[trapDebug]
		s.hidden = hidden
	}
	status, err := s.runInput(bytes.NewReader(data), false)
	if discard := (*discardError)(nil); errors.As(err, &discard) && discard.assign && s.subshellDepth == 0 {
		// An error of an assignment ends only the file, as
		// parse_and_execute of bash ends it.
		status, err = discard.status, nil
	}
	s.sourceDepth--
	s.source, s.trapTag = savedSource, savedTag
	popFrame()
	var ret *returnError
	if errors.As(err, &ret) {
		status, err = ret.status, nil
	}
	if err == nil {
		// The trap RETURN runs after the file left the call stack, on the
		// line of the command ., as in bash. It sees $? from before
		// return.
		s.status = status
		if ret != nil {
			s.status = ret.prev
		}
		s.line = line
		err = s.runReturnTrap()
		s.status = status
	}
	// bash shows the trap DEBUG again only after the trap RETURN.
	s.hidden = savedHidden
	return status, err
}

// findSource finds the file of . and source, as source_builtin of bash
// does. A name with a "/" is the file. Another name is looked up in dirs,
// the path of -p when hasPath is true, where "" stands for ".", or else in
// PATH with shopt sourcepath. When the search finds nothing, the name is a
// file in the directory of the shell, except with -p and in POSIX mode,
// where found is false.
func (s *Shell) findSource(file, dirs string, hasPath bool) (string, bool) {
	if s.hasSlash(file) {
		return file, true
	}
	switch {
	case hasPath:
		if dirs == "" {
			dirs = "."
		}
	case s.opts.shopt["sourcepath"]:
		dirs, _ = s.vars.get("PATH")
	}
	if hasPath || s.opts.shopt["sourcepath"] {
		for _, dir := range strings.Split(dirs, ":") {
			if dir == "" {
				dir = "."
			}
			candidate := s.joinDir(dir, file)
			fsys, name, err := s.resolve(candidate)
			if err != nil {
				continue
			}
			if info, err := fs.Stat(fsys, name); err == nil && !info.IsDir() && vfs.Access(fsys, name, vfs.AccessRead) == nil {
				return candidate, true
			}
		}
	}
	if hasPath || s.opts.on("posix") {
		return "", false
	}
	return file, true
}

// builtinExec is exec with a command. exec with no command, which changes
// the descriptors of the shell, runs in runSimple. exec runs the command
// and then ends the shell, or the subshell, with its status, as if the
// command had replaced it. A subshell runs on a goroutine and has no
// process to replace (D6), and the jobs of the shell go on while the
// command runs, as they go on in bash.
func builtinExec(s *Shell, args []string) (int, error) {
	clearEnv, login, argv0 := false, false, ""
	rest := args[1:]
	for len(rest) > 0 && len(rest[0]) > 1 && rest[0][0] == '-' {
		a := rest[0]
		rest = rest[1:]
		if a == "--" {
			break
		}
		for i := 1; i < len(a); i++ {
			switch a[i] {
			case 'c':
				clearEnv = true
			case 'l':
				login = true
			case 'a':
				// The name is the rest of the word, or the next word.
				if i+1 < len(a) {
					argv0 = a[i+1:]
				} else if len(rest) > 0 {
					argv0, rest = rest[0], rest[1:]
				} else {
					s.errorf("exec: -a: option requires an argument")
					return 2, nil
				}
				i = len(a)
			default:
				return s.usageError("exec", "-"+string(a[i]), "exec [-cl] [-a name] [command [argument ...]] [redirection ...]"), nil
			}
		}
	}
	if len(rest) == 0 {
		return 0, nil
	}
	if s.refused("exec", "") {
		return 1, nil
	}
	path, err := s.lookPath(rest[0])
	if err != nil {
		status := 127
		switch {
		case errors.Is(err, errNotFound) && s.isDir(rest[0]):
			// bash looks for the name in the working directory after the
			// search fails (file_isdir).
			s.errorf("exec: %s: cannot execute: Is a directory", rest[0])
			status = 126
		case errors.Is(err, errNotFound):
			s.errorf("exec: %s: not found", rest[0])
		case errors.Is(err, errIsDir):
			s.errorf("%s: %s", rest[0], errText(err))
			status = 126
		default:
			s.errorf("%s: %s", rest[0], errText(err))
		}
		if s.keepAfterExec() {
			return status, nil
		}
		return status, &exitError{status: status}
	}
	argv := append([]string(nil), rest...)
	if argv0 != "" {
		argv[0] = argv0
	}
	if login {
		argv[0] = "-" + argv[0]
	}
	env := s.environ()
	if clearEnv {
		env = nil
	}
	s.startErr = false
	status := s.startEnv(path, argv, env)
	if s.startErr && s.keepAfterExec() {
		return status, nil
	}
	return status, &exitError{status: status}
}

// dropNULs drops the NUL bytes of the text of a file that . runs, as
// evalfile_internal of bash does. bash removes a NUL and then steps over
// the byte that takes its place, so the second NUL of two in a row stays.
// The text then ends at the first NUL that stays, as a string of C does.
// ok is false for a file with more than 256 NULs that bash removes, which
// bash takes for a binary file.
func dropNULs(data []byte) (out []byte, ok bool) {
	i := bytes.IndexByte(data, 0)
	if i < 0 {
		return data, true
	}
	out = append([]byte(nil), data[:i]...)
	removed := 0
	for i < len(data) {
		if data[i] != 0 {
			out = append(out, data[i])
			i++
			continue
		}
		removed++
		if removed > 256 {
			return nil, false
		}
		// The byte after the NUL stays, whatever it is.
		if i+1 < len(data) {
			out = append(out, data[i+1])
		}
		i += 2
	}
	if j := bytes.IndexByte(out, 0); j >= 0 {
		out = out[:j]
	}
	return out, true
}

// keepAfterExec reports whether the shell goes on after exec could not run
// its command, as in bash: an interactive shell, or a shell with shopt
// execfail, goes on, but never a subshell.
func (s *Shell) keepAfterExec() bool {
	return s.subshellDepth == 0 && (s.opts.interactive || s.opts.shopt["execfail"])
}
