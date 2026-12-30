package interp

// This file converts the arguments and the environment of a program of
// Windows as the runtime of MSYS2 converts them in Git Bash (D36). A path
// of the shell, as in /c/x, becomes a path of Windows, as in C:/x, so that
// the program can open it. A program of MSYS2 or Cygwin reads the form of
// the shell itself, and gets its arguments as they are.
//
// The rules follow msys2_path_conv.cc of the runtime of MSYS2, and Git Bash
// 5.3.15 in hail-win11 showed each one on 2026-11-29. They are text, with
// no build constraint, so that the tests run them on every system.

import (
	"io/fs"
	"path"
	"slices"
	"strings"

	"github.com/xo/hail/vfs"
)

// msysNamespace resolves a path of the shell on Windows with the rules of
// the shell, whose mount of /tmp comes from the environment of the shell,
// and not from that of the process (D36).
type msysNamespace struct {
	ns vfs.Namespace
	m  vfs.MSYS
}

// Resolve returns the file system and the name of the path of the shell p.
func (n msysNamespace) Resolve(p string) (fs.FS, string, error) {
	if vfs.IsWindowsDevice(p) {
		// The namespace of the system names the device.
		return n.ns.Resolve(p)
	}
	return n.ns.Resolve(n.m.Native(p))
}

// envLookup returns a function that reads the variable name of env, whose
// entries are name=value. Names compare without case, as Windows compares
// them.
func envLookup(env []string) func(string) string {
	return func(name string) string {
		for _, kv := range env {
			if k, v, ok := strings.Cut(kv, "="); ok && strings.EqualFold(k, name) {
				return v
			}
		}
		return ""
	}
}

// msysKind is the kind of the text that msysClassify finds in an argument.
type msysKind int

// The kinds of text in an argument.
const (
	// msysNone is text that stays as it is.
	msysNone msysKind = iota
	// msysSimple is a path of Windows, or a word that is no path. It stays.
	msysSimple
	// msysEscapeWin is a path of Windows after a "/", as in /C:/x, which
	// loses the "/".
	msysEscapeWin
	// msysWinList is a list of Windows, joined by ";". It stays.
	msysWinList
	// msysUNC is //server/share, which stays.
	msysUNC
	// msysEscaped is a path after "//", as in //foo, which loses one "/".
	msysEscaped
	// msysRooted is a path of the shell, as in /c/x, which becomes a path
	// of Windows.
	msysRooted
	// msysPosixList is a list of paths of the shell joined by ":", which
	// becomes a list of Windows joined by ";".
	msysPosixList
	// msysURL is a URL, as in http://x/y, which stays.
	msysURL
	// msysRelative is a relative path, as in ./x or ../x, which stays.
	msysRelative
)

// msysConv converts the text of arguments and of variables for a program
// of Windows.
type msysConv struct {
	m vfs.MSYS
	// off is true when MSYS_NO_PATHCONV is set, with any value: no
	// argument and no variable outside the list of vfs.EnvPath converts.
	off bool
}

// msysArg returns the argument arg as Git Bash gives it to a program of
// Windows. An argument whose first "/" or "\" comes after a blank, or that
// has neither, stays as it is.
func (c msysConv) msysArg(arg string) string {
	if c.off {
		return arg
	}
	slash := strings.IndexAny(arg, `/\`)
	if slash < 0 {
		return arg
	}
	if blank := strings.IndexAny(arg, " \t\n\r\v\f"); blank >= 0 && blank < slash {
		return arg
	}
	return c.convert(arg)
}

// convert classifies arg and converts the path that it finds.
func (c msysConv) convert(arg string) string {
	start, kind := msysClassify(arg, 0)
	head, path := arg[:start], arg[start:]
	switch kind {
	case msysEscapeWin, msysEscaped:
		return head + strings.ReplaceAll(path[1:], `\`, "/")
	case msysUNC:
		return head + strings.ReplaceAll(path, `\`, "/")
	case msysURL:
		return strings.ReplaceAll(arg, `\`, "/")
	case msysRooted:
		return head + c.rooted(path)
	case msysPosixList:
		return head + c.posixList(path)
	}
	return arg
}

// rooted converts a path of the shell that runs to the end of the
// argument. The path ends before a "/" that comes before "..", and the
// rest stays, as in /c/x/../y for C:/x/../y. A quote at the end stays
// after the path, /dev/null is nul, and /dev/tty stays.
func (c msysConv) rooted(p string) string {
	tail := ""
	if i := strings.Index(p[1:], "/.."); i >= 0 {
		p, tail = p[:i+1], p[i+1:]
	}
	if strings.HasSuffix(p, `"`) {
		p, tail = p[:len(p)-1], `"`+tail
	}
	if p == "/dev/null" {
		return "nul" + tail
	}
	if p == "/dev/tty" {
		return p + tail
	}
	return strings.ReplaceAll(c.m.Native(p), `\`, "/") + tail
}

// posixList converts a list of paths of the shell joined by ":" into a list
// of Windows joined by ";", in which each path has "\" as its separator.
func (c msysConv) posixList(v string) string {
	var out []string
	for e := range strings.SplitSeq(v, ":") {
		if e == "" {
			continue
		}
		start, kind := msysClassify(e, 0)
		conv := c.convert(e)
		if kind != msysNone {
			conv = e[:start] + strings.ReplaceAll(conv[start:], "/", `\`)
		}
		out = append(out, conv)
	}
	return strings.Join(out, ";")
}

// isAlnum reports whether b is an ASCII letter or digit.
func isAlnum(b byte) bool {
	return 'a' <= b && b <= 'z' || 'A' <= b && b <= 'Z' || '0' <= b && b <= '9'
}

// byteAt returns s[i], or 0 past the end of s.
func byteAt(s string, i int) byte {
	if i < len(s) {
		return s[i]
	}
	return 0
}

// msysClassify finds the path in s from index it, as
// find_path_start_and_type of the runtime of MSYS2 does. It returns the
// index where the path starts and its kind. The text before that index
// stays as it is.
func msysClassify(s string, it int) (int, msysKind) {
	if it >= len(s) {
		return it, msysNone
	}
	switch s[it] {
	case '~', ':':
		return it, msysNone
	}
	rest := s[it:]
	if strings.ContainsAny(rest, "`'*?[]") {
		return it, msysNone
	}
	for _, bad := range []string{"/~", "::", ":./", ":../", "@@"} {
		if strings.Contains(rest, bad) {
			return it, msysNone
		}
	}
	// Text before the path, such as @ or a quote, stays.
	for it < len(s) && !isAlnum(s[it]) && !strings.ContainsRune(`/\:-.`, rune(s[it])) && s[it] < 0x80 {
		it++
	}
	if it >= len(s) {
		return it, msysNone
	}
	if len(s)-it == 1 {
		if s[it] == '/' {
			return it, msysRooted
		}
		return it, msysSimple
	}
	switch {
	case isAlpha(s[it]) && s[it+1] == ':' && (byteAt(s, it+2) == '\\' || byteAt(s, it+2) == '/'):
		// A drive, as in C:\x or C:/x. A list of Windows stays too.
		return it, msysSimple
	case s[it] == '.' && (s[it+1] == '.' || s[it+1] == '/') && !strings.Contains(s[it+2:], ":"):
		return it, msysRelative
	case s[it] == '/':
		return msysRootedKind(s, it)
	}
	dash, flag := false, false
	if s[it] == '-' {
		dash = true
		it++
		if it < len(s) && isAlpha(s[it]) {
			it++
			flag = true
		}
		if strings.Contains(s[it:], ";") {
			return it, msysWinList
		}
	}
	first := it
	for i := it; i < len(s); i++ {
		b := s[i]
		if flag && i == first {
			// Just after a flag, as in -I/x: the path starts at the "/".
			if isAlpha(b) && byteAt(s, i+1) == ':' && byteAt(s, i+2) == '/' {
				return i, msysSimple
			}
			if b == '/' && !strings.Contains(s[i+1:], ",") {
				return msysClassify(s, i)
			}
		}
		switch {
		case b == '=':
			return msysClassify(s, i+1)
		case b == '"' || dash && (b == ':' || b == ','):
			return msysClassify(s, i+1)
		case b == ':' && i+1 < len(s):
			next := s[i+1]
			if strings.HasPrefix(s[i+1:], "//") && isScheme(s[first:i]) {
				return 0, msysURL
			}
			if next == '/' || next == ':' || next == '.' {
				prefix := s[first:i]
				if strings.ContainsAny(prefix, `/\`) && strings.Trim(prefix, ".") != "" {
					return first, msysPosixList
				}
				return it, msysNone
			}
			if !strings.Contains(s[i+1:], "=") {
				return it, msysSimple
			}
		}
	}
	return it, msysSimple
}

// msysRootedKind classifies the text at index it of s, which starts with
// "/".
func msysRootedKind(s string, it int) (int, msysKind) {
	switch {
	case isAlpha(byteAt(s, it+1)) && byteAt(s, it+2) == ':':
		return it, msysEscapeWin
	case byteAt(s, it+1) == '.' && byteAt(s, it+2) == '.':
		return it, msysSimple
	case byteAt(s, it+1) == '/':
		switch {
		case byteAt(s, it+2) == ':':
			return it, msysURL
		case byteAt(s, it+2) == '/':
			return it, msysEscaped
		case strings.Contains(s[it+2:], "/"):
			return it, msysUNC
		}
		return it, msysEscaped
	}
	for i := it + 1; i < len(s); i++ {
		switch s[i] {
		case ':':
			if n := byteAt(s, i+1); n == '/' || n == ':' || n == '.' {
				return it, msysPosixList
			}
			return it, msysWinList
		case ';':
			return it, msysWinList
		}
	}
	return it, msysRooted
}

// isScheme reports whether s is the scheme of a URL: letters and "+".
func isScheme(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !isAlpha(s[i]) && s[i] != '+' {
			return false
		}
	}
	return true
}

// msysExcluded reports whether s starts with one of the prefixes of the
// list excl, joined by ";", as MSYS2_ARG_CONV_EXCL and MSYS2_ENV_CONV_EXCL
// name them. A prefix "*" excludes every argument.
func msysExcluded(s, excl string) bool {
	for p := range strings.SplitSeq(excl, ";") {
		if p == "*" || p != "" && strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

// msysName returns the name in the shell of the variable name of the
// environment of Windows. Git Bash gives PATH and these names in upper case,
// and leaves the others, such as ProgramData, as they are.
func msysName(name string) string {
	switch upper := strings.ToUpper(name); upper {
	case "PATH", "COMMONPROGRAMFILES", "COMSPEC", "PROGRAMFILES", "SYSTEMDRIVE", "SYSTEMROOT", "WINDIR":
		return upper
	}
	return name
}

// msysImport returns the value of the shell of the variable name of the
// environment of Windows, as Git Bash converts it as it starts. dir is
// the working directory of the shell.
func msysImport(m vfs.MSYS, dir, name, value string) string {
	return m.ShellVar(dir, name, value)
}

// msysEnviron returns the environment env of the shell as Git Bash gives
// it to a program. The variables of vfs.EnvPath take the form of Windows
// for every program, and a program of MSYS2 converts them back as it
// starts. For a program of Windows, native is true, and each other
// variable converts as an argument does, unless MSYS2_ENV_CONV_EXCL
// excludes it. dir is the working directory of the shell.
func msysEnviron(m vfs.MSYS, dir string, env []string, native bool) []string {
	conv := msysConv{m: m}
	excl := ""
	for _, kv := range env {
		switch {
		case strings.HasPrefix(kv, "MSYS_NO_PATHCONV="):
			conv.off = true
		case strings.HasPrefix(kv, "MSYS2_ENV_CONV_EXCL="):
			excl = kv[len("MSYS2_ENV_CONV_EXCL="):]
		}
	}
	out := make([]string, len(env))
	for i, kv := range env {
		name, value, _ := strings.Cut(kv, "=")
		_, ok := vfs.EnvPath(name)
		switch {
		case value == "":
		case ok:
			kv = name + "=" + m.NativeVar(dir, name, value)
		case native && !msysExcluded(kv, excl):
			kv = conv.msysArg(kv)
		}
		out[i] = kv
	}
	return out
}

// msysArgs returns the arguments args of a program of Windows as Git Bash
// gives them: args[0] as a path of Windows when it is a path of the
// shell, and each other argument converted, unless MSYS_NO_PATHCONV is in
// env or MSYS2_ARG_CONV_EXCL in env excludes it.
func msysArgs(m vfs.MSYS, args, env []string) []string {
	conv := msysConv{m: m}
	excl := ""
	for _, kv := range env {
		switch {
		case strings.HasPrefix(kv, "MSYS_NO_PATHCONV="):
			conv.off = true
		case strings.HasPrefix(kv, "MSYS2_ARG_CONV_EXCL="):
			excl = kv[len("MSYS2_ARG_CONV_EXCL="):]
		}
	}
	out := make([]string, len(args))
	for i, a := range args {
		switch {
		case i == 0:
			if strings.HasPrefix(a, "/") {
				a = m.NativeBackslash(a)
			}
		case !msysExcluded(a, excl):
			a = conv.msysArg(a)
		}
		out[i] = a
	}
	return out
}

// msysProgram returns the name that the program of Windows at file gets as
// its first argument, for the name that the shell has for it. Git Bash gives
// the whole path in the form of Windows. cmd.exe needs this, because it takes
// a "/" in its own name for an option. A name that is not that of the file
// stays: exec -a gave it, or a script asked for sh and hail runs as sh. dir is
// the working directory of the shell.
func msysProgram(m vfs.MSYS, dir, file, name string) string {
	base := func(p string) string {
		p = p[strings.LastIndexAny(p, `/\`)+1:]
		if n := len(p) - len(".exe"); n > 0 && strings.EqualFold(p[n:], ".exe") {
			p = p[:n]
		}
		return p
	}
	if !strings.EqualFold(base(file), base(name)) {
		return name
	}
	if !strings.HasPrefix(file, "/") && !strings.HasPrefix(file, `\`) && !vfs.HasDrive(file) {
		dir = strings.ReplaceAll(dir, `\`, "/")
		file = path.Join(dir, strings.ReplaceAll(file, `\`, "/"))
		if strings.HasPrefix(dir, "//") {
			// path.Join drops one "/" of //server/share.
			file = "/" + file
		}
	}
	return m.NativeBackslash(file)
}

// msysMountArgs returns the arguments args of a program of MSYS2 with
// each path under a mount, as in /tmp/x, as a path of Windows, when the
// program would mount that path elsewhere. A program of MSYS2 that the
// shell starts finds the folder of /tmp in TMP, TEMP or USERPROFILE of
// env, which are in the form of Windows, while in Git Bash it takes the
// mounts of its parent. So when env names another folder, as after
// exec -c, the program gets the folder that the shell mounts.
func msysMountArgs(m vfs.MSYS, args, env []string) []string {
	child := vfs.MSYS{Mounts: vfs.MountsFor(envLookup(env))}
	out := args
	for i := 1; i < len(args); i++ {
		native, ok := m.Mounted(args[i])
		if !ok {
			continue
		}
		if c, ok := child.Mounted(args[i]); ok && strings.EqualFold(c, native) {
			continue
		}
		if &out[0] == &args[0] {
			out = slices.Clone(args)
		}
		out[i] = native
	}
	return out
}
