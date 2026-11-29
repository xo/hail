package interp

// This file follows dot.rs and exec.rs of brush-builtins, for . (source)
// and exec.

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"strings"

	"github.com/xo/hail/vfs"
)

// builtinSource is . and source. It runs the commands of a file in the
// shell itself. A name without a "/" is looked up in PATH, and then in the
// directory of the shell.
func builtinSource(s *Shell, args []string) (int, error) {
	name := args[0]
	if len(args) > 1 && args[1] == "--" {
		args = append([]string{name}, args[2:]...)
	}
	if len(args) < 2 {
		s.errorf("%s: filename argument required", name)
		_, _ = s.files.writer(2).Write([]byte(name + ": usage: " + name + " [-p path] filename [arguments]\n"))
		return 2, nil
	}
	file := args[1]
	path, err := s.findSource(file)
	var data []byte
	if fd, ok := devFd(path); ok && err == nil {
		// /dev/stdin and /dev/fd/N name the descriptors of the shell.
		var r io.Reader
		if r, err = s.files.reader(fd); err == nil {
			data, err = io.ReadAll(r)
		}
	} else if err == nil {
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
	if len(args) > 2 {
		saved := s.params
		s.params = append([]string(nil), args[2:]...)
		defer func() { s.params = saved }()
	}
	savedSource := s.source
	popFrame := s.pushFrame(frame{name: "source", source: file, line: s.line, args: args[1:], pushed: true})
	s.source = file
	s.sourceDepth++
	defer func() {
		s.sourceDepth--
		s.source = savedSource
		popFrame()
	}()
	status, err := s.runInput(bytes.NewReader(data), false)
	var ret *returnError
	if errors.As(err, &ret) {
		status, err = ret.status, nil
	}
	if err == nil {
		s.status = status
		err = s.runReturnTrap()
	}
	return status, err
}

// findSource finds the file of . and source.
func (s *Shell) findSource(file string) (string, error) {
	if s.hasSlash(file) || !s.opts.shopt["sourcepath"] {
		return file, nil
	}
	path, _ := s.vars.get("PATH")
	for _, dir := range strings.Split(path, s.listSep()) {
		if dir == "" {
			dir = "."
		}
		candidate := s.joinDir(dir, file)
		fsys, name, err := s.resolve(candidate)
		if err != nil {
			continue
		}
		if info, err := fs.Stat(fsys, name); err == nil && !info.IsDir() && vfs.Access(fsys, name, vfs.AccessRead) == nil {
			return candidate, nil
		}
	}
	return file, nil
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
	path, err := s.lookPath(rest[0])
	if err != nil {
		status := 127
		switch {
		case errors.Is(err, errNotFound):
			s.errorf("exec: %s: not found", rest[0])
		case errors.Is(err, errIsDir):
			s.errorf("%s: %s", rest[0], errText(err))
			status = 126
		default:
			s.errorf("%s: %s", rest[0], errText(err))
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
	status := s.startEnv(path, argv, env)
	return status, &exitError{status: status}
}
