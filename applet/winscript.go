package applet

import (
	"fmt"
	"io"
	"strings"
	"syscall"

	"github.com/xo/hail/vfs"
)

// errNoInterp is the error of a script whose interpreter is not there.
var errNoInterp = fmt.Errorf("finding the interpreter: %w", syscall.ENOENT)

// winPrograms are the extensions of the files that Windows runs itself.
var winPrograms = []string{".EXE", ".COM", ".BAT", ".CMD"}

// winScript returns the program and the arguments that run the file at path
// with the arguments argv on Windows, which starts only programs and batch
// files. The shell has the same rules in winCommand of interp, as Git for
// Windows has them in compat/mingw.c:
//
//   - A program or a batch file runs as it is.
//   - A file with a #! line runs through its interpreter: the last element
//     of the path in the line, or the name after /usr/bin/env, which is
//     searched in PATH.
//   - Any other file is a script of sh, as execvp of Unix runs it.
//   - Where PATH has no sh or bash, hail itself is the shell. A standalone
//     binary of an applet has no shell, and gives an error.
func (inv *Invocation) winScript(path string, argv []string) (string, []string, error) {
	if vfs.HasExt(path, winPrograms) {
		return path, argv, nil
	}
	f, err := inv.Open(path)
	if err != nil {
		return "", nil, err
	}
	head, err := io.ReadAll(io.LimitReader(f, 4096))
	_ = f.Close()
	if err != nil {
		return "", nil, err
	}
	if strings.HasPrefix(string(head), "MZ") {
		return path, argv, nil
	}
	interp, arg, ok := vfs.Shebang(head, true)
	if !ok {
		interp = "sh"
	}
	var extra []string
	if arg != "" {
		extra = []string{arg}
	}
	name := interp[strings.LastIndexAny(interp, `/\`)+1:]
	if short(name) == "env" {
		words := strings.Fields(arg)
		if len(words) > 0 && words[0] == "-S" {
			words = words[1:]
		}
		if len(words) == 0 {
			return "", nil, errNoInterp
		}
		interp, name, extra = words[0], words[0], words[1:]
	}
	prog := ""
	if isNative(interp) {
		// a file of Windows, such as C:/Python/python.exe
		prog, _ = inv.LookPath(interp)
	}
	if prog == "" {
		prog, _ = inv.LookPath(name)
	}
	if prog == "" {
		name = short(name)
		if prog = inv.Hail(); prog == "" || name != "sh" && name != "bash" {
			return "", nil, errNoInterp
		}
	}
	args := append([]string{name}, extra...)
	args = append(args, vfs.HostMSYS().Native(path))
	return inv.Abs(prog), append(args, argv[1:]...), nil
}

// short returns the name of a program in lower case, without .exe.
func short(name string) string { return strings.TrimSuffix(strings.ToLower(name), ".exe") }
