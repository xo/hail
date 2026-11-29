package interp

// This file holds the rules that hail follows on Windows (W12): how it
// finds a program by its extension, which files it can run, how it runs a
// script with a #! line, and how it reads a script whose lines end with
// CRLF. The rules apply when family.win is set, which New sets on Windows.
// They have no build constraint, so that a test can turn them on and run
// them on every system.

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"runtime"
	"strings"
	"syscall"

	"github.com/xo/hail/vfs"
)

// hostWindows is true when hail runs on Windows.
var hostWindows = runtime.GOOS == "windows"

// defaultPathExt is the value of PATHEXT that Windows 11 sets, for a shell
// without PATHEXT.
const defaultPathExt = ".COM;.EXE;.BAT;.CMD;.VBS;.VBE;.JS;.JSE;.WSF;.WSH;.MSC"

// winNull is the path of the null device of Windows, which hail opens for
// /dev/null there.
const winNull = `\\.\NUL`

// joinDir joins the directory dir of a list such as PATH and the name
// file, with "/", unless dir ends with a separator. On Windows, the
// directories of PATH are paths of the shell, as in /c/x, as in Git Bash
// (D36).
func (s *Shell) joinDir(dir, file string) string {
	if strings.HasSuffix(dir, "/") || hostWindows && strings.HasSuffix(dir, `\`) {
		return dir + file
	}
	return dir + "/" + file
}

// hasSlash reports whether the command name is a path, and not a name to
// look up in PATH: it holds a "/", or on Windows a "\" or a drive, as in
// C:prog.
func (s *Shell) hasSlash(name string) bool {
	if strings.Contains(name, "/") {
		return true
	}
	return s.fam.win && (strings.Contains(name, `\`) || len(name) >= 2 && name[1] == ':')
}

// pathExts returns the extensions of PATHEXT, in their order, with a dot
// and in upper case.
func (s *Shell) pathExts() []string {
	v, ok := s.vars.get("PATHEXT")
	if !ok || v == "" {
		v = defaultPathExt
	}
	var exts []string
	for _, e := range strings.Split(v, ";") {
		if e = strings.TrimSpace(e); e == "" {
			continue
		}
		if !strings.HasPrefix(e, ".") {
			e = "." + e
		}
		exts = append(exts, strings.ToUpper(e))
	}
	return exts
}

// extOf returns the extension of the last element of path, with its dot,
// or "".
func extOf(path string) string {
	for i := len(path) - 1; i >= 0; i-- {
		switch path[i] {
		case '.':
			return path[i:]
		case '/', '\\':
			return ""
		}
	}
	return ""
}

// hasExt reports whether the extension of path is one of exts, in any
// case.
func hasExt(path string, exts []string) bool {
	ext := extOf(path)
	if ext == "" {
		return false
	}
	for _, e := range exts {
		if strings.EqualFold(ext, e) {
			return true
		}
	}
	return false
}

// winExecutable reports whether a file of Windows can run, as Cygwin
// decides on a file system without permissions, which Git for Windows and
// MSYS2 use: its extension is in PATHEXT, or it starts with "#!", a
// script, or with "MZ", a program. head holds the first bytes of the file.
func winExecutable(name string, head []byte, exts []string) bool {
	return hasExt(name, exts) || bytes.HasPrefix(head, []byte("#!")) || bytes.HasPrefix(head, []byte("MZ"))
}

// canExec reports whether the user can run the file name of fsys, which is
// not a directory. On Windows, Access reads only the mode bits, which
// never allow a file to run (W21), so canExec decides by winExecutable.
func (s *Shell) canExec(fsys fs.FS, name string) bool {
	if !s.fam.win {
		return vfs.Access(fsys, name, vfs.AccessExec) == nil
	}
	if hasExt(name, s.pathExts()) {
		return true
	}
	return winExecutable(name, readHead(fsys, name, 2), nil)
}

// readHead returns the first n bytes of the file name of fsys, or fewer.
func readHead(fsys fs.FS, name string, n int) []byte {
	f, err := fsys.Open(name)
	if err != nil {
		return nil
	}
	defer f.Close()
	buf := make([]byte, n)
	m, _ := io.ReadFull(f, buf)
	return buf[:m]
}

// candidates returns the names under which the command name is looked up
// in one directory. On Windows, the name as written comes first, and then
// the name with each extension of PATHEXT, as Cygwin tries them.
func (s *Shell) candidates(name string) []string {
	if !s.fam.win {
		return []string{name}
	}
	out := []string{name}
	for _, e := range s.pathExts() {
		out = append(out, name+strings.ToLower(e))
	}
	return out
}

// hideExe returns the path of a program as Git Bash shows it in type -P,
// command -v and hash: without the extension .exe that the lookup added to
// the name, as Cygwin shows it (D36). i is the index of the candidate
// among those of s.candidates, where 0 is the name as typed. A name typed
// with .exe keeps it, and so does a program found as .com, .bat or .cmd,
// which Git Bash does not find.
func (s *Shell) hideExe(candidate string, i int) string {
	if !s.fam.win || i == 0 || !strings.EqualFold(extOf(candidate), ".exe") {
		return candidate
	}
	return candidate[:len(candidate)-len(".exe")]
}

// exeFile returns the file of the program at path. On Windows, a path that
// names no file names the program with .exe when that file exists, as
// Cygwin reads it, so that a path that hideExe gave still runs.
func (s *Shell) exeFile(path string) string {
	if !s.fam.win || path == "" || s.isFile(path) || !s.isFile(path+".exe") {
		return path
	}
	return path + ".exe"
}

// shebang reads the #! line at the start of data. It returns the
// interpreter and the one argument after it, as Linux reads the line: the
// rest of the line, with the blanks at its ends removed. A CR at the end of
// the line is dropped on Windows.
func shebang(data []byte, win bool) (string, string, bool) {
	if !bytes.HasPrefix(data, []byte("#!")) {
		return "", "", false
	}
	line, _, _ := bytes.Cut(data[2:], []byte("\n"))
	if win {
		line = bytes.TrimSuffix(line, []byte("\r"))
	}
	text := strings.Trim(string(line), " \t")
	if text == "" {
		return "", "", false
	}
	interp, arg := text, ""
	if i := strings.IndexAny(text, " \t"); i >= 0 {
		interp, arg = text[:i], strings.Trim(text[i+1:], " \t")
	}
	return interp, arg, true
}

// lastElem returns the last element of path, with "/" and "\" as
// separators.
func lastElem(path string) string {
	if i := strings.LastIndexAny(path, `/\`); i >= 0 {
		return path[i+1:]
	}
	return path
}

// errNoInterp is the error of a #! line whose interpreter hail cannot find.
var errNoInterp = fmt.Errorf("finding the interpreter: %w", syscall.ENOENT)

// nativeExts are the extensions of the files that Windows runs itself.
var nativeExts = []string{".EXE", ".COM", ".BAT", ".CMD"}

// winCommand returns the file and the arguments that run the file at path
// with the arguments args on Windows, where the system runs only programs
// and batch files:
//
//   - A file whose extension is .exe, .com, .bat or .cmd, or that starts
//     with "MZ", runs as it is.
//   - A file with a #! line runs through its interpreter, as Git for
//     Windows does in compat/mingw.c. The interpreter of /usr/bin/env name
//     is name. Any other interpreter is the last element of its path. hail
//     finds it as it finds a command, in PATH and with PATHEXT, unless the
//     line names a file of Windows that exists. Where no sh or bash is in
//     PATH, hail itself runs a script of sh or bash. The interpreter gets
//     the argument of the line, the path of the script, and args after
//     $0, as on Linux.
//   - Any other file is a script of the shell. winCommand returns ENOEXEC,
//     and the shell runs it in a new shell, as bash does.
func (s *Shell) winCommand(path string, args []string) (string, []string, error) {
	if hasExt(path, nativeExts) {
		return path, args, nil
	}
	fsys, name, err := s.resolve(path)
	if err != nil {
		return "", nil, err
	}
	head := readHead(fsys, name, 4096)
	if bytes.HasPrefix(head, []byte("MZ")) {
		return path, args, nil
	}
	interp, arg, ok := shebang(head, true)
	if !ok {
		return "", nil, syscall.ENOEXEC
	}
	prog := interp
	var extra []string
	if arg != "" {
		extra = []string{arg}
	}
	base := lastElem(interp)
	if strings.TrimSuffix(strings.ToLower(base), ".exe") == "env" {
		// /usr/bin/env name args: the arguments of env are the fields of
		// the argument of the line, as env -S splits them.
		fields := strings.Fields(arg)
		if len(fields) > 0 && fields[0] == "-S" {
			fields = fields[1:]
		}
		if len(fields) == 0 {
			return "", nil, errNoInterp
		}
		prog, base, extra = fields[0], fields[0], fields[1:]
	}
	found := ""
	if len(prog) >= 2 && prog[1] == ':' || strings.Contains(prog, `\`) {
		// A file of Windows, such as C:/Python/python.exe. A path of
		// Unix, such as /usr/bin/perl, names no file there.
		for _, c := range s.candidates(prog) {
			if s.isFile(c) {
				found = c
				break
			}
		}
	}
	if found == "" {
		if p, err := s.searchPath(base, ""); err == nil {
			found = s.exeFile(p)
		}
	}
	argv0 := base
	if found == "" {
		short := strings.TrimSuffix(strings.ToLower(base), ".exe")
		if (short != "sh" && short != "bash") || s.self == "" {
			return "", nil, errNoInterp
		}
		// No sh or bash in PATH: hail is the shell, under the name of
		// the line, so that sh means POSIX mode (D19).
		found, argv0 = s.self, short
	}
	argv := append([]string{argv0}, extra...)
	argv = append(argv, path)
	return found, append(argv, args[1:]...), nil
}

// crReader drops each CR that comes just before a new line, as bash on
// Windows reads a script: Git for Windows and MSYS2 read the text of a
// script file, of a file of source and of standard input that way, though
// their option igncr is off. It reads no byte past the one after a CR, so
// a command that reads the same input after the shell finds the rest.
type crReader struct {
	r io.Reader
	// held is a byte that came after a CR and was not a new line.
	held    byte
	hasHeld bool
}

// Read reads one byte from the input, as the reader of the shell asks
// for one at a time. A CR before a new line is dropped.
func (c *crReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	b, err := c.next()
	if err != nil {
		return 0, err
	}
	if b == '\r' {
		switch nb, err := c.next(); {
		case err == nil && nb == '\n':
			b = '\n'
		case err == nil:
			c.held, c.hasHeld = nb, true
		}
	}
	p[0] = b
	return 1, nil
}

// next returns the next byte of the input.
func (c *crReader) next() (byte, error) {
	if c.hasHeld {
		c.hasHeld = false
		return c.held, nil
	}
	var one [1]byte
	for {
		n, err := c.r.Read(one[:])
		if n == 1 {
			return one[0], nil
		}
		if err != nil {
			return 0, err
		}
	}
}

// brokenPipe reports whether err is the error of a write to a pipe that
// has no reader: EPIPE, or on Windows ERROR_BROKEN_PIPE or ERROR_NO_DATA,
// which Windows gives where Unix raises SIGPIPE.
func brokenPipe(err error) bool {
	if errors.Is(err, syscall.EPIPE) || errors.Is(err, io.ErrClosedPipe) {
		return true
	}
	var errno syscall.Errno
	return hostWindows && errors.As(err, &errno) && (errno == errBrokenPipe || errno == errNoData)
}

// The errors of Windows for a write to a pipe with no reader.
const (
	errBrokenPipe syscall.Errno = 109
	errNoData     syscall.Errno = 232
)

// trimSubst drops the new lines at the end of the output of a command
// substitution. On Windows it drops the CRs among them too, as Git for
// Windows does, so that $(cmd /c echo hi) is "hi".
func (s *Shell) trimSubst(out string) string {
	if s.fam.win {
		return strings.TrimRight(out, "\r\n")
	}
	return strings.TrimRight(out, "\n")
}
