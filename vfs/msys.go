package vfs

import (
	"os"
	"strings"
	"sync"
)

// This file holds the rules by which the shell on Windows names a path as
// Git Bash names it (D36). The shell keeps a path in the form of MSYS2, as
// in /c/Users/me, and the os backend turns it into the path of Windows,
// as in C:/Users/me, when hail works on a file. The rules are text, with
// no build constraint, so that the tests run them on every system.
//
// Git Bash 5.3.15 in hail-win11 showed these rules on 2026-11-29:
//
//   - /c and /c/x name the drive C:, as C:/ and C:/x. A first element of
//     one letter is always a drive, as in /x/y for X:/y.
//   - /tmp names the temporary folder of the user, which Windows gives
//     from TMP, TEMP or USERPROFILE as the shell starts, and a path under
//     that folder shows under /tmp. A program of MSYS2 that the shell
//     starts finds the same folder in the same variables.
//   - Another path that starts with one "/", as in /x/y, names a path
//     under the folder of the install. "/" is that folder.
//   - //server/share/x is a path of UNC, as \\server\share\x.
//   - A path of Windows, as in C:\x or C:/x, shows as /c/x. The letter of
//     the drive is in lower case.
//
// Git Bash also mounts /usr/bin and /bin on a folder of its install. hail
// installs no programs there, and mounts only /tmp.

// installRoot is the folder of Windows that the root "/" of the shell names
// on Windows. The maintainer decided on 2026-12-06 that it is C:\hail
// (D36).
const installRoot = `C:\hail`

// InstallRoot returns the folder of Windows that the root "/" of the shell
// names on Windows (D36). A path of the shell with no drive and no mount,
// such as /x/y, names a path under this folder. It is C:\hail wherever the
// executable of hail is.
func InstallRoot() string {
	return installRoot
}

// MountsFor returns the mounts of the shell on Windows for the
// environment that getenv reads, one to a line, as Git Bash mounts them
// (D36). The maintainer decided on 2026-11-29 that hail mounts /tmp only.
// A mount whose folder is not known is left out.
func MountsFor(getenv func(string) string) []Mount {
	var mounts []Mount
	add := func(path, native string) {
		if native != "" {
			mounts = append(mounts, Mount{Path: path, Native: native})
		}
	}
	add("/tmp", UserTemp(getenv))
	return mounts
}

// UserTemp returns the temporary folder of the user for the environment
// that getenv reads, as GetTempPath of Windows finds it and Git Bash
// mounts it on /tmp: TMP, then TEMP, then USERPROFILE, then the folder of
// Windows.
func UserTemp(getenv func(string) string) string {
	for _, name := range []string{"TMP", "TEMP", "USERPROFILE", "SystemRoot"} {
		if v := getenv(name); v != "" {
			return v
		}
	}
	return ""
}

// hostMounts returns the mounts for the environment of the process.
var hostMounts = sync.OnceValue(func() []Mount {
	return MountsFor(os.Getenv)
})

// HostMSYS returns the rules of MSYS2 with the root of this install and
// the mounts for the environment of the process. A shell with an
// environment of its own makes its rules with [MountsFor].
func HostMSYS() MSYS {
	return MSYS{Root: InstallRoot(), Mounts: hostMounts()}
}

// MSYS turns the paths of the shell on Windows into paths of Windows, and
// back, as Git Bash does (D36).
type MSYS struct {
	// Root is the folder of Windows that "/" names, as in
	// C:\Program Files\Git.
	Root string
	// Mounts are the paths of the shell that name another folder than
	// the one under Root, as /tmp does.
	Mounts []Mount
}

// Mount is a path of the shell that names a folder of Windows, as Git Bash
// mounts /tmp on the temporary folder of the user.
type Mount struct {
	// Path is the path of the shell, as in /tmp.
	Path string
	// Native is the folder of Windows, as in C:\Users\me\AppData\Local\Temp.
	Native string
}

// under returns the rest of the path p after the folder dir, with its
// separator, and whether p is dir or a path under it. fold compares the
// two without case, as Windows compares names.
func under(p, dir string, fold bool) (string, bool) {
	dir = strings.TrimRight(dir, `/\`)
	if len(p) < len(dir) {
		return "", false
	}
	head, rest := p[:len(dir)], p[len(dir):]
	if fold {
		// "/" and "\" separate the names of Windows alike.
		head, dir = strings.ReplaceAll(head, `\`, "/"), strings.ReplaceAll(dir, `\`, "/")
	}
	if fold && !strings.EqualFold(head, dir) || !fold && head != dir {
		return "", false
	}
	if rest != "" && !isSlash(rest[0]) {
		return "", false
	}
	return rest, true
}

// isLetter reports whether c is an ASCII letter.
func isLetter(c byte) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z'
}

// isSlash reports whether c is "/" or "\".
func isSlash(c byte) bool {
	return c == '/' || c == '\\'
}

// upper returns the letter c in upper case.
func upper(c byte) byte {
	if 'a' <= c && c <= 'z' {
		return c - 'a' + 'A'
	}
	return c
}

// lower returns the letter c in lower case.
func lower(c byte) byte {
	if 'A' <= c && c <= 'Z' {
		return c - 'A' + 'a'
	}
	return c
}

// HasDrive reports whether p starts with the drive of Windows, as in C: or
// c:\x.
func HasDrive(p string) bool {
	return len(p) >= 2 && isLetter(p[0]) && p[1] == ':'
}

// ShellDrive returns the letter of the drive of the path of the shell p,
// in lower case, when p is /c or starts with /c/, and 0 otherwise.
func ShellDrive(p string) byte {
	if len(p) >= 2 && p[0] == '/' && isLetter(p[1]) && (len(p) == 2 || isSlash(p[2])) {
		return lower(p[1])
	}
	return 0
}

// Native returns the path of Windows of the path of the shell p, with "/"
// as the separator, as Git Bash gives it to a program of Windows:
//
//   - /c gives C:/, and /c/x gives C:/x.
//   - //server/share/x stays as it is.
//   - A mount, as in /tmp/x, gives its folder and the rest, as in
//     C:/Users/me/AppData/Local/Temp/x.
//   - /x/y, where x has more than one letter, gives the root and /x/y,
//     and / gives the root and "/".
//
// Any other path, such as C:\x or a relative path, stays as it is.
func (m MSYS) Native(p string) string {
	switch {
	case p == "" || p[0] != '/':
		return p
	case len(p) > 1 && isSlash(p[1]):
		return p
	}
	if d := ShellDrive(p); d != 0 {
		rest := ""
		if len(p) > 3 {
			rest = p[3:]
		}
		return string(upper(d)) + ":/" + rest
	}
	if native, ok := m.Mounted(p); ok {
		return native
	}
	root := strings.ReplaceAll(m.Root, `\`, "/")
	return strings.TrimSuffix(root, "/") + p
}

// Mounted returns the path of Windows, with "/", of the path of the shell
// p when p is a mount or a path under one, as in /tmp/x.
func (m MSYS) Mounted(p string) (string, bool) {
	for _, mt := range m.Mounts {
		if rest, ok := under(p, mt.Path, false); ok {
			return strings.ReplaceAll(strings.TrimRight(mt.Native, `/\`), `\`, "/") + rest, true
		}
	}
	return "", false
}

// NativeBackslash returns the path of Windows of the path of the shell p,
// as [MSYS.Native] does, with "\" as the separator, as Git Bash gives the
// variables HOME, TMP and TEMP to a program of Windows.
func (m MSYS) NativeBackslash(p string) string {
	return strings.ReplaceAll(m.Native(p), "/", `\`)
}

// Shell returns the path of the shell of the path of Windows p:
//
//   - C:\x or C:/x gives /c/x, and C:\ or C: gives /c.
//   - The folder of a mount, or a path under it, shows under the mount,
//     as in /tmp/x. The names compare without case.
//   - \\server\share\x gives //server/share/x, and \\?\C:\x gives /c/x.
//   - A relative path takes "/" in place of each "\".
//
// A path that starts with "/" is a path of the shell already, and stays as
// it is. A path under the root keeps its drive: hail does not show it as a
// path under "/", as Git Bash does.
func (m MSYS) Shell(p string) string {
	switch {
	case p == "" || p[0] == '/':
		return p
	case strings.HasPrefix(p, `\\?\`) || strings.HasPrefix(p, `\??\`):
		rest := p[4:]
		if HasDrive(rest) {
			return m.Shell(rest)
		}
		if len(rest) >= 4 && strings.EqualFold(rest[:4], `UNC\`) {
			return "//" + strings.ReplaceAll(rest[4:], `\`, "/")
		}
	case HasDrive(p):
		for _, mt := range m.Mounts {
			if rest, ok := under(p, mt.Native, true); ok {
				return mt.Path + strings.ReplaceAll(rest, `\`, "/")
			}
		}
		rest := strings.ReplaceAll(p[2:], `\`, "/")
		if rest == "/" {
			rest = ""
		}
		if rest != "" && rest[0] != '/' {
			// C:x is relative to the folder of C:, which hail does not
			// keep. It reads as C:/x.
			rest = "/" + rest
		}
		return "/" + string(lower(p[0])) + rest
	}
	return strings.ReplaceAll(p, `\`, "/")
}

// volumeNames returns the drive and the folder of the shell of the volume
// that is mounted at the path of Windows root, as in "C:" and "/c" for C:\,
// as df of Git Bash shows them. A volume on a folder or on a share has its
// path with "/" as its source.
func volumeNames(m MSYS, root string) (source, target string) {
	root = strings.TrimRight(root, `\/`)
	source = strings.ReplaceAll(root, `\`, "/")
	// A drive shows as /c, also when a mount such as /tmp names it.
	return source, MSYS{Root: m.Root}.Shell(root)
}

// ShellList returns the list of the shell, joined by ":", of the list of
// Windows v, joined by ";", as Git Bash reads PATH as it starts. An empty
// element is dropped. A value that holds no ";", no "\" and no drive is a
// list of the shell already, and stays as it is.
func (m MSYS) ShellList(v string) string {
	if !strings.Contains(v, ";") && !strings.Contains(v, `\`) && !HasDrive(v) {
		return v
	}
	var out []string
	for e := range strings.SplitSeq(v, ";") {
		if e != "" {
			out = append(out, m.Shell(e))
		}
	}
	return strings.Join(out, ":")
}

// NativeList returns the list of Windows, joined by ";", of the list of
// the shell v, joined by ":", as Git Bash gives PATH to a program of
// Windows. An empty element is ".", and each path has "\" as its
// separator. A value that holds a ";" or starts with a drive is a list of
// Windows already, and stays as it is.
func (m MSYS) NativeList(v string) string {
	if v == "" || strings.Contains(v, ";") || HasDrive(v) {
		return v
	}
	elems := strings.Split(v, ":")
	for i, e := range elems {
		if e == "" {
			e = "."
		}
		elems[i] = strings.ReplaceAll(m.Native(e), "/", `\`)
	}
	return strings.Join(elems, ";")
}

// envPaths are the variables that Git Bash converts as it starts, and
// converts back for a program of Windows, whatever MSYS_NO_PATHCONV says.
// A list is true.
var envPaths = map[string]bool{
	"PATH":            true,
	"ORIGINAL_PATH":   true,
	"LD_LIBRARY_PATH": true,
	"HOME":            false,
	"SHELL":           false,
	"TMPDIR":          false,
	"TMP":             false,
	"TEMP":            false,
}

// EnvPath reports whether Git Bash converts the variable name of the
// environment, and whether its value is a list, as PATH is.
func EnvPath(name string) (list, ok bool) {
	list, ok = envPaths[name]
	return list, ok
}

// ShellVar returns the value of the shell of the variable name of the
// environment of Windows, as Git Bash converts it as it starts. dir is
// the working directory of the shell, against which a relative path of one
// of these variables is made absolute. Another variable stays as it is.
func (m MSYS) ShellVar(dir, name, value string) string {
	list, ok := envPaths[name]
	switch {
	case !ok || value == "":
		return value
	case list:
		return m.ShellList(value)
	}
	v := m.Shell(value)
	if strings.HasPrefix(v, "/") {
		return v
	}
	// A relative path is made absolute, without its leading ".", as in
	// /c/x/ for "." and /c/x/rel for "./rel".
	for strings.HasPrefix(v, "./") {
		v = v[2:]
	}
	if v == "." {
		v = ""
	}
	return strings.TrimSuffix(dir, "/") + "/" + v
}

// NativeVar returns the value of Windows of the variable name of the
// environment of the shell, as Git Bash gives it to a program of Windows.
// dir is the working directory of the shell, against which a relative path
// is made absolute. Another variable stays as it is.
func (m MSYS) NativeVar(dir, name, value string) string {
	list, ok := envPaths[name]
	switch {
	case !ok || value == "":
		return value
	case list:
		return m.NativeList(value)
	}
	if !strings.HasPrefix(value, "/") && !strings.HasPrefix(value, `\`) && !HasDrive(value) {
		value = strings.TrimSuffix(dir, "/") + "/" + value
	}
	return m.NativeBackslash(value)
}
