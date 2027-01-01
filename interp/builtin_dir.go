package interp

// This file follows cd.rs, pwd.rs, dirs.rs, pushd.rs and popd.rs of
// brush-builtins. The directory is a field of the shell state, and cd never
// calls os.Chdir (D7). The directory stack of pushd is a field too, and
// ~N reads it through StackDir.

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strconv"
	"strings"
	"syscall"

	"github.com/xo/hail/vfs"
)

// errNotDir and errLoop are the errors of a path that names a file where
// a directory is needed, and of a path with too many symbolic links.
var (
	errNotDir = syscall.ENOTDIR
	errLoop   = syscall.ELOOP
)

// builtinCd is cd. -L, the default, reads ".." in the path as text, and
// -P follows each symbolic link. A relative directory is looked up in
// CDPATH first. -@ is taken and changes nothing, because hail reads no
// extended attributes.
func builtinCd(s *Shell, args []string) (int, error) {
	if s.refused("cd", "") {
		// bash checks this before the options.
		return 1, nil
	}
	physical := s.opts.on("physical")
	rest := args[1:]
	for len(rest) > 0 && len(rest[0]) > 1 && rest[0][0] == '-' {
		a := rest[0]
		if a == "--" {
			rest = rest[1:]
			break
		}
		for _, c := range a[1:] {
			switch c {
			case 'L':
				physical = false
			case 'P':
				physical = true
			case 'e', '@':
			default:
				return s.usageError("cd", "-"+string(c), "cd [-L|[-P [-e]]] [-@] [dir]"), nil
			}
		}
		rest = rest[1:]
	}
	var dir string
	show := false
	switch len(rest) {
	case 0:
		home, ok := s.vars.get("HOME")
		if !ok {
			s.errorf("cd: HOME not set")
			return 1, nil
		}
		dir = home
	case 1:
		dir = rest[0]
		if dir == "-" {
			old, ok := s.vars.get("OLDPWD")
			if !ok {
				s.errorf("cd: OLDPWD not set")
				return 1, nil
			}
			dir, show = old, true
		}
	default:
		s.errorf("cd: too many arguments")
		return 2, nil
	}
	if dir == "" {
		return 0, nil
	}
	if target, ok := s.cdPath(dir, physical); ok {
		if err := s.chdir(target); err != nil {
			return s.cdFailed("cd", dir, err)
		}
		return s.writeOut("cd", s.dir+"\n")
	}
	target, err := s.cdTarget(dir, physical)
	if err == nil {
		err = s.chdir(target)
	}
	if err != nil {
		return s.cdFailed("cd", dir, err)
	}
	if show {
		return s.writeOut("cd", s.dir+"\n")
	}
	return 0, nil
}

// cdPath looks up the relative directory dir in the directories of
// CDPATH, as cd does. It returns the directory that it found. A shell with the
// option privileged on does not use CDPATH, as in bash.
func (s *Shell) cdPath(dir string, physical bool) (string, bool) {
	cdpath, ok := s.vars.get("CDPATH")
	if !ok || cdpath == "" || s.opts.on("privileged") || vfs.IsAbs(dir) || dir == "." || dir == ".." ||
		strings.HasPrefix(dir, "./") || strings.HasPrefix(dir, "../") {
		return "", false
	}
	for _, base := range strings.Split(cdpath, ":") {
		if base == "" {
			// An empty entry is the working directory, and cd prints
			// nothing for it.
			continue
		}
		target, err := s.cdTarget(s.joinDir(base, dir), physical)
		if err == nil {
			return target, true
		}
	}
	return "", false
}

// cdTarget returns the absolute path of the directory dir, logical or
// physical, and an error when it is no directory that the user can enter.
func (s *Shell) cdTarget(dir string, physical bool) (string, error) {
	if s.fam.win {
		// cd C:\x goes to /c/x, as in Git Bash (D36).
		dir = s.fam.msys.Shell(dir)
	}
	abs := vfs.Abs(s.dir, dir)
	target := logicalPath(abs)
	if !physical && !s.dotDotDirs(abs) {
		// bash goes to the path as the kernel reads it when the path
		// before a ".." is no directory, as in BAD/.., which then fails.
		real, err := s.realPath(abs)
		if err != nil {
			if gone, ok := s.fromGoneDir(dir); ok {
				return gone, nil
			}
			return "", err
		}
		return real, s.checkDir(real)
	}
	if physical {
		real, err := s.realPath(abs)
		if err != nil {
			return "", err
		}
		target = real
	}
	err := s.checkDir(target)
	if err != nil && !physical {
		// bash tries the path as the kernel reads it when the logical one
		// fails, as for a ".." after a symbolic link.
		if real, rerr := s.realPath(abs); rerr == nil && s.checkDir(real) == nil {
			return real, nil
		}
	}
	return target, err
}

// fromGoneDir returns the directory dir, relative to a working directory
// that was removed, as chdir of the kernel finds it from there, and true.
// bash tries dir so after the other ways fail. Each ".." at the start of dir
// goes to the parent, which the kernel still knows. It reports false when
// the working directory exists, or dir does not start with "..".
func (s *Shell) fromGoneDir(dir string) (string, bool) {
	if vfs.IsAbs(dir) || s.checkDir(s.dir) == nil {
		return "", false
	}
	base := s.dir
	elems := splitPath(dir)
	i := 0
	for ; i < len(elems) && (elems[i] == ".." || elems[i] == "."); i++ {
		if elems[i] == ".." {
			base = logicalPath(s.joinDir(base, ".."))
		}
	}
	if base == s.dir {
		return "", false
	}
	real, err := s.realPath(s.joinDir(base, strings.Join(elems[i:], "/")))
	if err != nil || s.checkDir(real) != nil {
		return "", false
	}
	return real, true
}

// dotDotDirs reports whether the path before each ".." of the absolute
// path p is a directory, as sh_canonpath of bash checks for cd
// (PATH_CHECKDOTDOT). A ".." at the root needs no check.
func (s *Shell) dotDotDirs(p string) bool {
	root, rest, ok := splitRoot(p)
	if !ok || !strings.Contains(rest, "..") {
		return true
	}
	sep := root[len(root)-1:]
	var out []string
	for _, e := range splitPath(rest) {
		switch e {
		case ".":
		case "..":
			if len(out) == 0 {
				continue
			}
			fsys, name, err := s.ns.Resolve(root + strings.Join(out, sep))
			if err != nil {
				return false
			}
			if info, err := fs.Stat(fsys, name); err != nil || !info.IsDir() {
				return false
			}
			out = out[:len(out)-1]
		default:
			out = append(out, e)
		}
	}
	return true
}

// checkDir returns an error when path is no directory that the user can
// enter.
func (s *Shell) checkDir(path string) error {
	fsys, name, err := s.ns.Resolve(path)
	if err != nil {
		return err
	}
	info, err := fs.Stat(fsys, name)
	switch {
	case err != nil:
		return err
	case !info.IsDir():
		return errNotDir
	}
	return vfs.Access(fsys, name, vfs.AccessExec)
}

// errBound is the error of chdir when OLDPWD or PWD is readonly. chdir
// printed the error, and the directory changed, as in bash.
var errBound = errors.New("cannot set PWD or OLDPWD")

// chdir makes target the working directory of the shell, and sets PWD and
// OLDPWD, as bindpwd of bash does.
func (s *Shell) chdir(target string) error {
	old := s.dir
	s.dir = target
	var failed error
	for _, kv := range [][2]string{{"OLDPWD", old}, {"PWD", target}} {
		if err := s.assignVar(kv[0], kv[1], false); err != nil {
			s.errorf("%s", err.Error())
			failed = errBound
		}
	}
	s.updateDirStack()
	return failed
}

// cdFailed reports the error err of the builtin name on the directory dir,
// and returns status 1. chdir printed errBound already.
func (s *Shell) cdFailed(name, dir string, err error) (int, error) {
	if !errors.Is(err, errBound) {
		s.errorf("%s: %s: %s", name, printableName(dir), errText(err))
	}
	return 1, nil
}

// logicalPath cleans the absolute path p as text: it drops each "." and
// empty element, and each ".." with the element before it. On Windows, "\"
// is a separator too, and the path keeps its volume and the separator
// before each element that stays.
func logicalPath(p string) string {
	root, rest, ok := splitRoot(p)
	if !ok {
		return p
	}
	type elem struct {
		sep  byte
		name string
	}
	var out []elem
	sep, start := root[len(root)-1], 0
	for i := 0; i <= len(rest); i++ {
		if i < len(rest) && !isPathSep(rest[i]) {
			continue
		}
		switch name := rest[start:i]; name {
		case "", ".":
		case "..":
			if len(out) > 0 {
				out = out[:len(out)-1]
			}
		default:
			out = append(out, elem{sep, name})
		}
		if i < len(rest) {
			sep = rest[i]
		}
		start = i + 1
	}
	var b strings.Builder
	b.WriteString(root)
	for i, e := range out {
		if i > 0 {
			b.WriteByte(e.sep)
		}
		b.WriteString(e.name)
	}
	return b.String()
}

// splitRoot splits the absolute path p into its root and the rest. The
// root is "/", or on Windows the volume and one separator, as in C:\ or
// \\server\share\, for a path of Windows. ok is false when p is not
// absolute.
func splitRoot(p string) (root, rest string, ok bool) {
	if !hostWindows {
		if !strings.HasPrefix(p, "/") {
			return "", "", false
		}
		return "/", p[1:], true
	}
	if strings.HasPrefix(p, "/") && !strings.HasPrefix(p, "//") {
		// A path of the shell, as in /c/x (D36).
		return "/", p[1:], true
	}
	n := 0
	switch {
	case len(p) >= 2 && p[1] == ':':
		n = 2
	case len(p) >= 2 && isPathSep(p[0]) && isPathSep(p[1]):
		// A UNC path: the server and the share are the volume.
		n = 2
		for elems := 0; elems < 2 && n < len(p); n++ {
			if isPathSep(p[n]) {
				elems++
				if elems == 2 {
					break
				}
			}
		}
	}
	if n == 0 || n >= len(p) || !isPathSep(p[n]) {
		return "", "", false
	}
	return p[:n+1], p[n+1:], true
}

// isPathSep reports whether c separates the elements of a path: "/", or on
// Windows "/" or "\".
func isPathSep(c byte) bool {
	return c == '/' || hostWindows && c == '\\'
}

// splitPath returns the elements of the path p, with no empty element.
func splitPath(p string) []string {
	return strings.FieldsFunc(p, func(c rune) bool {
		return c < 0x80 && isPathSep(byte(c))
	})
}

// realPath returns the absolute path p with every symbolic link followed,
// as the kernel reads it. On Windows, the path keeps the separator of its
// root, and a link to another volume moves the root there.
func (s *Shell) realPath(p string) (string, error) {
	root, rest, ok := splitRoot(p)
	if !ok {
		return logicalPath(p), nil
	}
	sep := root[len(root)-1:]
	elems := splitPath(rest)
	var out []string
	links := 0
	for len(elems) > 0 {
		e := elems[0]
		elems = elems[1:]
		switch e {
		case ".":
			continue
		case "..":
			if len(out) > 0 {
				out = out[:len(out)-1]
			}
			continue
		}
		cur := root + strings.Join(append(out, e), sep)
		fsys, name, err := s.ns.Resolve(cur)
		if err != nil {
			return "", err
		}
		info, err := fs.Lstat(fsys, name)
		if err != nil {
			return "", err
		}
		if info.Mode()&fs.ModeSymlink == 0 {
			if !info.IsDir() && len(elems) > 0 {
				// The kernel goes on only through a directory.
				return "", errNotDir
			}
			out = append(out, e)
			continue
		}
		if links++; links > vfs.MaxLinks {
			return "", errLoop
		}
		target, err := fs.ReadLink(fsys, name)
		if err != nil {
			return "", err
		}
		if s.fam.win {
			// A link of Windows names a path of Windows, which the shell
			// shows in its own form (D36).
			target = s.fam.msys.Shell(target)
		}
		if troot, trest, ok := splitRoot(target); ok {
			// An absolute link starts again at its root, in the
			// separator of the path.
			out, target = nil, trest
			root = troot[:len(troot)-1] + sep
		} else if target != "" && isPathSep(target[0]) {
			out = nil
		}
		elems = append(splitPath(target), elems...)
	}
	return root + strings.Join(out, sep), nil
}

// builtinPwd is pwd. -P prints the directory with each symbolic link
// followed. On Windows, -W prints it as a path of Windows, as in
// C:/Users, as Git Bash does (D36).
func builtinPwd(s *Shell, args []string) (int, error) {
	physical := s.opts.on("physical")
	windows := false
	usage := "pwd [-LP]"
	if s.fam.win {
		usage = "pwd [-LPW]"
	}
	rest := args[1:]
	for len(rest) > 0 && len(rest[0]) > 1 && rest[0][0] == '-' {
		a := rest[0]
		rest = rest[1:]
		if a == "--" {
			break
		}
		for _, c := range a[1:] {
			switch c {
			case 'L':
				physical = false
			case 'P':
				physical = true
			case 'W':
				if !s.fam.win {
					return s.usageError("pwd", "-W", usage), nil
				}
				physical, windows = true, true
			default:
				return s.usageError("pwd", "-"+string(c), usage), nil
			}
		}
	}
	dir := s.dir
	if physical {
		real, err := s.realPath(s.dir)
		if err != nil {
			// bash tries getcwd, which fails too, and prints the message
			// of get_working_directory, with no line number.
			_, _ = io.WriteString(s.files.writer(2), "pwd: error retrieving current directory: getcwd: cannot access parent directories: "+errText(err)+"\n")
			return 1, nil
		}
		dir = real
	}
	if windows {
		dir = winDir(s.fam.msys, dir)
	}
	return s.writeOut("pwd", dir+"\n")
}

// winDir returns the directory of the shell dir as a path of Windows with
// "/", as pwd -W of Git Bash prints it: C:/Users, C:/ for /c, and the root
// with no "/" at its end for /.
func winDir(m vfs.MSYS, dir string) string {
	p := m.Native(dir)
	if len(p) > 1 && strings.HasSuffix(p, "/") && !(len(p) == 3 && vfs.HasDrive(p)) {
		p = p[:len(p)-1]
	}
	return p
}

// StackDir returns the directory n of the directory stack, from the top,
// or from the bottom with fromBottom. The top is the working directory. It
// implements [expand.DirStack].
func (s *Shell) StackDir(n int, fromBottom bool) (string, bool) {
	stack := s.fullStack()
	if fromBottom {
		n = len(stack) - 1 - n
	}
	if n < 0 || n >= len(stack) {
		return "", false
	}
	return stack[n], true
}

// fullStack returns the directory stack with the working directory on
// top.
func (s *Shell) fullStack() []string {
	return append([]string{s.dir}, s.dirStack...)
}

// updateDirStack sets DIRSTACK to the directory stack.
func (s *Shell) updateDirStack() {
	if v := s.vars.scopes[0].vars["DIRSTACK"]; v != nil && v.readonly {
		return
	}
	if s.vars.lookupRaw("DIRSTACK") == nil {
		// An unset DIRSTACK stays unset.
		return
	}
	s.setSpecialArray("DIRSTACK", s.fullStack(), true)
}

// stackIndex reads +N or -N of dirs, pushd and popd into an index of the
// full stack, from the top.
func (s *Shell) stackIndex(arg string) (int, bool, bool) {
	if len(arg) < 2 || arg[0] != '+' && arg[0] != '-' || !digits(arg[1:]) {
		return 0, false, false
	}
	n, err := strconv.Atoi(arg[1:])
	if err != nil {
		// A number that does not fit in 64 bits is no number to bash.
		return 0, false, false
	}
	size := len(s.dirStack) + 1
	if arg[0] == '-' {
		n = size - 1 - n
	}
	return n, true, n >= 0 && n < size
}

// tildeDir returns dir with $HOME at its start written as ~, as dirs
// prints it without -l.
func (s *Shell) tildeDir(dir string) string {
	home, ok := s.vars.get("HOME")
	if !ok || home == "" || home == "/" {
		return dir
	}
	if dir == home {
		return "~"
	}
	if strings.HasPrefix(dir, home+"/") {
		return "~" + dir[len(home):]
	}
	return dir
}

// dirsUsage holds the usage of dirs, pushd and popd.
var dirsUsage = map[string]string{
	"dirs":  "dirs [-clpv] [+N] [-N]",
	"pushd": "pushd [-n] [+N | -N | dir]",
	"popd":  "popd [-n] [+N | -N]",
}

// invalidStackNumber reports an argument of dirs, pushd or popd that
// starts with + or - and is neither an option nor a number, as bash does,
// and returns the status 2.
func (s *Shell) invalidStackNumber(name, arg string) int {
	s.errorf("%s: %s: invalid number", name, arg)
	_, _ = s.files.writer(2).Write([]byte(name + ": usage: " + dirsUsage[name] + "\n"))
	return 2
}

// stackIndexError reports an index of dirs, pushd or popd that the directory
// stack does not have, as bash does, and returns the status 1.
func (s *Shell) stackIndexError(name, index string) int {
	if len(s.dirStack) == 0 {
		s.errorf("%s: directory stack empty", name)
	} else {
		s.errorf("%s: %s: directory stack index out of range", name, index)
	}
	return 1
}

// isStackSign reports whether arg starts with + or -, as an index of the
// directory stack does.
func isStackSign(arg string) bool {
	return arg != "" && (arg[0] == '+' || arg[0] == '-')
}

// builtinDirs is dirs. As in bash, each option is a word of its own, and
// any other word that starts with + or - must be an index. The last index
// is the one that counts, and dirs looks for it in the stack only after it
// read every word. So -c ignores an index that is out of range.
func builtinDirs(s *Shell, args []string) (int, error) {
	long, perLine, verbose, clearIt := false, false, false, false
	last := ""
	for _, a := range args[1:] {
		switch a {
		case "-l":
			long = true
			continue
		case "-p":
			perLine = true
			continue
		case "-v":
			perLine, verbose = true, true
			continue
		case "-c":
			clearIt = true
			continue
		}
		if a == "--" {
			break
		}
		if !isStackSign(a) {
			return s.usageError("dirs", a, dirsUsage["dirs"]), nil
		}
		if _, isIndex, _ := s.stackIndex(a); !isIndex {
			return s.invalidStackNumber("dirs", a), nil
		}
		last = a
	}
	if clearIt {
		s.dirStack = nil
		s.updateDirStack()
		return 0, nil
	}
	stack := s.fullStack()
	show := func(d string) string {
		if long {
			return d
		}
		return s.tildeDir(d)
	}
	if last != "" {
		index, _, ok := s.stackIndex(last)
		if !ok {
			// dirs names the index without its sign, as bash does. pushd
			// and popd keep the sign.
			return s.stackIndexError("dirs", last[1:]), nil
		}
		if verbose {
			// -v numbers the one entry too, as in bash.
			return s.writeOut("dirs", fmt.Sprintf("%2d  %s\n", index, show(stack[index])))
		}
		return s.writeOut("dirs", show(stack[index])+"\n")
	}
	var b strings.Builder
	for i, d := range stack {
		switch {
		case verbose:
			n := strconv.Itoa(i)
			if len(n) < 2 {
				n = " " + n
			}
			b.WriteString(n + "  " + show(d) + "\n")
		case perLine:
			b.WriteString(show(d) + "\n")
		default:
			if i > 0 {
				b.WriteByte(' ')
			}
			b.WriteString(show(d))
		}
	}
	if !perLine {
		b.WriteByte('\n')
	}
	return s.writeOut("dirs", b.String())
}

// printStack prints the directory stack as dirs does, after pushd and
// popd. A write error does not change their status, as in bash.
func (s *Shell) printStack() (int, error) {
	_, err := builtinDirs(s, []string{"dirs"})
	return 0, err
}

// builtinPushd is pushd. As in bash, a word that starts with + or -, other
// than -n, --, and - for the previous directory, must be an index.
func builtinPushd(s *Shell, args []string) (int, error) {
	rest := args[1:]
	// A first -- ends the options, as in bash. Any later word that starts
	// with + or - is an index, until a directory, - or --.
	skipOpts := len(rest) > 0 && rest[0] == "--"
	if skipOpts {
		rest = rest[1:]
	}
	noCd := false
	var operand string
	if !skipOpts {
	opts:
		for len(rest) > 0 {
			switch a := rest[0]; {
			case a == "-n":
				noCd = true
			case a == "--":
				rest = rest[1:]
				break opts
			case a != "-" && isStackSign(a):
				// pushd looks for each index in the stack as it reads it,
				// unlike dirs and popd.
				_, isIndex, ok := s.stackIndex(a)
				if !isIndex {
					return s.invalidStackNumber("pushd", a), nil
				}
				if !ok {
					return s.stackIndexError("pushd", a), nil
				}
				operand = a
			default:
				break opts
			}
			rest = rest[1:]
		}
	}
	dir := operand == "" && len(rest) > 0
	if dir {
		// bash hands the directory and the words after it to cd, which
		// takes one. With -n, it puts the directory on the stack as it
		// is.
		operand = rest[0]
		if len(rest) > 1 && !noCd {
			s.errorf("pushd: too many arguments")
			return 1, nil
		}
	}
	if operand == "" && len(args) > 1 && !(len(args) == 2 && args[1] == "--") {
		// Options with no operand, as in pushd -n, do nothing, as in
		// bash. A lone -- is no option, and pushd swaps the top two
		// directories.
		return 0, nil
	}
	if operand == "" {
		if len(s.dirStack) == 0 {
			s.errorf("pushd: no other directory")
			return 1, nil
		}
		top := s.dirStack[0]
		if err := s.chdirStack(top); err != nil {
			// bash puts the working directory in place of the top before
			// it changes to the top, and keeps it there when that fails.
			s.dirStack[0] = s.dir
			s.updateDirStack()
			return s.cdFailed("pushd", top, err)
		}
		s.dirStack[0] = s.oldDir()
		s.updateDirStack()
		return s.printStack()
	}
	if n, isIndex, _ := s.stackIndex(operand); isIndex && !dir {
		if s.refused("pushd", "") {
			return 1, nil
		}
		stack := s.fullStack()
		rotated := append(stack[n:], stack[:n]...)
		if noCd {
			// With -n, bash rotates the stack and keeps the working
			// directory. The directory that would come to the top is
			// dropped, and pushd prints nothing.
			if n > 0 {
				s.dirStack = rotated[1:]
				s.updateDirStack()
			}
			return 0, nil
		}
		// bash rotates the stack before it changes to the new top, and
		// keeps it rotated when that fails.
		err := s.chdirStack(rotated[0])
		s.dirStack = rotated[1:]
		s.updateDirStack()
		if err != nil {
			return s.cdFailed("pushd", rotated[0], err)
		}
		return s.printStack()
	}
	if noCd {
		s.dirStack = append([]string{operand}, s.dirStack...)
		s.updateDirStack()
		return s.printStack()
	}
	if s.refused("pushd", "") {
		// pushd changes the directory through cd, which refuses it.
		return 1, nil
	}
	old := s.dir
	target, err := s.cdTarget(operand, s.opts.on("physical"))
	if err != nil {
		s.errorf("pushd: %s: %s", operand, errText(err))
		return 1, nil
	}
	s.dirStack = append([]string{old}, s.dirStack...)
	_ = s.chdir(target)
	return s.printStack()
}

// oldDir returns $OLDPWD, the directory before the last cd.
func (s *Shell) oldDir() string {
	v, _ := s.vars.get("OLDPWD")
	return v
}

// chdirStack changes to the directory dir of the stack, as cd does, since
// pushd -n can put a relative directory there.
func (s *Shell) chdirStack(dir string) error {
	target, err := s.cdTarget(dir, s.opts.on("physical"))
	if err != nil {
		return err
	}
	return s.chdir(target)
}

// builtinPopd is popd. The last index is the one that counts, and popd looks
// for it in the stack only after it read every word, as bash does.
func builtinPopd(s *Shell, args []string) (int, error) {
	noCd := false
	last := ""
	for _, a := range args[1:] {
		if a == "-n" {
			noCd = true
			continue
		}
		if a == "--" || a == "" {
			// bash reads no argument after "--" or an empty word.
			break
		}
		_, isIndex, _ := s.stackIndex(a)
		if !isIndex && isStackSign(a) {
			return s.invalidStackNumber("popd", a), nil
		}
		if !isIndex {
			s.errorf("popd: %s: invalid argument", a)
			_, _ = s.files.writer(2).Write([]byte("popd: usage: popd [-n] [+N | -N]\n"))
			return 2, nil
		}
		last = a
	}
	index := 0
	if last != "" {
		n, _, ok := s.stackIndex(last)
		if !ok {
			return s.stackIndexError("popd", last), nil
		}
		index = n
	}
	if len(s.dirStack) == 0 {
		s.errorf("popd: directory stack empty")
		return 1, nil
	}
	if index > 0 {
		s.dirStack = append(s.dirStack[:index-1], s.dirStack[index:]...)
		s.updateDirStack()
		return s.printStack()
	}
	if noCd {
		s.dirStack = s.dirStack[1:]
		s.updateDirStack()
		return s.printStack()
	}
	if s.refused("popd", "") {
		return 1, nil
	}
	top := s.dirStack[0]
	if err := s.chdirStack(top); err != nil {
		return s.cdFailed("popd", top, err)
	}
	s.dirStack = s.dirStack[1:]
	s.updateDirStack()
	return s.printStack()
}
