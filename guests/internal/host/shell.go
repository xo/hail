//go:build !tinygo && !js && !wasip1

package host

import (
	"os"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// RunScript is the script of the shell that starts a program for a guest on
// Windows, as in hail -c RunScript hail DIR ARGV0 PROGRAM ARG... The
// interpreters start a program with the path and the directory as the program
// names them, and Windows does not know those of the shell, such as /c/x. So a
// guest starts hail, which changes the directory and executes the program. The
// program /bin/sh is hail under its own name, because it runs the applets under
// that name only.
const RunScript = `cd "$1" || exit 126; n=$2 p=$3; shift 3; ` +
	`case $p in /bin/sh|/usr/bin/sh) p=$BASH n=hail;; ` +
	`sh|bash|/bin/bash|/usr/bin/bash) p=$BASH;; esac; ` +
	`exec -a "$n" "$p" "$@"`

// Shell returns the program file of hail as a path of Windows: the one that runs
// the guest, or the one on PATH for a standalone binary (D95). It returns "" when
// there is none.
func Shell(inv *applet.Invocation) string {
	if hail := inv.Hail(); hail != "" {
		return hail
	}
	path, err := inv.LookPath("hail")
	if err != nil {
		return ""
	}
	return vfs.HostMSYS().NativeBackslash(inv.Abs(path))
}

// NativeVar is a variable of the environment that hail changed at its start on
// Windows, such as PATH.
type NativeVar struct {
	// Name is the name, Shell the value that the guest has, and Native the
	// value that Windows gave.
	Name, Shell, Native string
}

// NativeEnv returns the variables of inv that hail changed. hail reads the
// folder of /tmp and other paths from the environment in the form of Windows,
// so a guest gives the program that it starts the native value back.
func NativeEnv(inv *applet.Invocation) []NativeVar {
	var vars []NativeVar
	for _, kv := range inv.Env {
		name, value, _ := strings.Cut(kv, "=")
		if native := os.Getenv(name); native != "" && native != value {
			vars = append(vars, NativeVar{name, value, native})
		}
	}
	return vars
}

// Dir returns the directory dir of an interpreter as a path that hail knows.
// After a chdir to C:/y, the interpreters give /c/x/C:/y.
func Dir(dir string) string {
	if p := drivePath(strings.TrimPrefix(dir, "/")); p != "" {
		return p
	}
	return dir
}
