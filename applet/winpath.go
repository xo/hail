package applet

import (
	"runtime"
	"strings"

	"github.com/xo/hail/vfs"
)

// On Windows an applet names a path as the shell names it, as in /c/x, as
// Git Bash does (D36). An applet that runs in the shell gets its directory
// and its environment in that form from the shell. A whole process gets
// them from Windows, and takes that form as it starts, as a program of
// MSYS2 does. A program that an applet starts gets the paths of Windows.

// hostWindows is true when hail runs on Windows.
var hostWindows = runtime.GOOS == "windows"

// shellForm returns the working directory dir and the environment env of a
// whole process in the form of the shell. On Windows, Path becomes PATH,
// and the variables of [vfs.EnvPath] take the form of the shell. On other
// systems it returns dir and env.
func shellForm(dir string, env Environ) (string, Environ) {
	if !hostWindows {
		return dir, env
	}
	m := vfs.HostMSYS()
	dir = m.Shell(dir)
	out := make(Environ, len(env))
	for i, kv := range env {
		name, value, ok := strings.Cut(kv, "=")
		if ok && name != "PATH" && strings.EqualFold(name, "PATH") {
			name = "PATH"
		}
		if list, path := vfs.EnvPath(name); ok && path && (list || isNative(value)) {
			// A path of the shell, or a relative path, stays as it is.
			kv = name + "=" + m.ShellVar(dir, name, value)
		} else if ok {
			kv = name + "=" + value
		}
		out[i] = kv
	}
	return dir, out
}

// isNative reports whether p is a path of Windows: it has a drive, or a
// "\".
func isNative(p string) bool {
	return vfs.HasDrive(p) || strings.Contains(p, `\`)
}

// nativeForm returns the path of the program file, the working directory
// dir and the environment env of a child in the form of Windows. On other
// systems it returns them as they are.
func nativeForm(file, dir string, env []string) (string, string, []string) {
	if !hostWindows {
		return file, dir, env
	}
	m := vfs.HostMSYS()
	out := make([]string, len(env))
	for i, kv := range env {
		if name, value, ok := strings.Cut(kv, "="); ok {
			kv = name + "=" + m.NativeVar(dir, name, value)
		}
		out[i] = kv
	}
	return m.NativeBackslash(file), m.NativeBackslash(dir), out
}

// hasSlash reports whether the program name is a path, and not a name to
// look up in PATH: it holds a "/", or on Windows a "\" or a drive, as in
// C:prog.
func hasSlash(name string) bool {
	if strings.Contains(name, "/") {
		return true
	}
	return hostWindows && (strings.Contains(name, `\`) || len(name) >= 2 && name[1] == ':')
}

// candidates returns the names under which the program name is looked up.
// On Windows, the name as written comes first, and then the name with each
// extension of exts, as Cygwin tries them.
func candidates(name string, exts []string) []string {
	out := []string{name}
	for _, e := range exts {
		out = append(out, name+strings.ToLower(e))
	}
	return out
}
