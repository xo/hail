package parallel

import (
	"bytes"
	"fmt"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
)

// shell is the shell that runs the jobs.
type shell struct {
	// path is the program, and name its $0 when it is not path.
	path, name string
	quoter     quoter
}

// argv returns the command that runs line.
func (s *shell) argv(line string) []string {
	return []string{s.path, "-c", line}
}

// knownShells holds the names of the shells that parallel looks for among
// the processes above it.
const knownShells = "sh bash dash ash zsh ksh ksh93 mksh lksh pdksh yash posh sash static-sh rbash fish csh tcsh rc"

// maxParents is the most processes above parallel that findShell looks at.
const maxParents = 64

// findShell returns the shell that runs the jobs: the shell of the variable
// PARALLEL_SHELL, the nearest shell among the processes above parallel, the
// shell of the variable SHELL, and /bin/sh. When that shell is hail, the jobs
// run in this copy of hail.
func findShell(inv *applet.Invocation) (*shell, error) {
	if name := inv.Env.Get("PARALLEL_SHELL"); name != "" {
		if _, err := lookShell(inv, name); err != nil {
			return nil, fmt.Errorf("Shell '%s' not found.", name)
		}
		return newShell(name, ""), nil
	}
	hail := inv.Hail()
	if !inv.Whole && hail != "" {
		return newShell(hail, ""), nil
	}
	if s := parentShell(inv, hail); s != nil {
		return s, nil
	}
	if name := inv.Env.Get("SHELL"); name != "" {
		if _, err := lookShell(inv, name); err == nil {
			return newShell(name, ""), nil
		}
	}
	name := "/bin/sh"
	if runtime.GOOS == "windows" {
		name = "sh"
	}
	if _, err := lookShell(inv, name); err != nil && hail != "" {
		return newShell(hail, ""), nil
	}
	return newShell(name, ""), nil
}

// lookShell returns the path of the shell name.
func lookShell(inv *applet.Invocation, name string) (string, error) {
	path, err := inv.LookPath(name)
	if err == nil && strings.Contains(name, "/") && runtime.GOOS != "windows" {
		_, err = inv.Stat(path)
	}
	return path, err
}

// newShell returns the shell path with the $0 name.
func newShell(path, name string) *shell {
	s := &shell{path: path, name: name}
	switch shellName(path) {
	case "csh", "tcsh":
		s.quoter.style = quoteCsh
	case "rc":
		s.quoter.style = quoteRc
	case "fish":
		s.quoter.style = quoteFish
	}
	return s
}

// shellName returns the name of the shell in arg, the name that started a
// process, without its folder and the dash of a login shell.
func shellName(arg string) string {
	arg = strings.TrimPrefix(arg, "-")
	if runtime.GOOS == "windows" {
		arg = strings.TrimSuffix(strings.ToLower(strings.ReplaceAll(arg, `\`, "/")), ".exe")
	}
	return arg[strings.LastIndexByte(arg, '/')+1:]
}

// parentShell returns the nearest shell above parallel, or nil. hail is the
// path of this copy of hail, or "".
func parentShell(inv *applet.Invocation, hail string) *shell {
	procs := inv.Host.Procs
	if procs == nil {
		return nil
	}
	known := strings.Fields(knownShells)
	pid := inv.PID()
	var self string
	if hail != "" {
		self, _ = procs.ReadLink(pid, "exe")
	}
	for range maxParents {
		stat, err := procs.ReadFile(pid, "stat")
		if err != nil {
			return nil
		}
		// The name of the process in parentheses can hold blanks.
		f := bytes.Fields(stat[bytes.LastIndexByte(stat, ')')+1:])
		if len(f) < 2 {
			return nil
		}
		parent, _ := strconv.Atoi(string(f[1]))
		if parent <= 0 || parent == pid {
			return nil
		}
		pid = parent
		line, err := procs.ReadFile(pid, "cmdline")
		if err != nil {
			continue
		}
		args := strings.SplitN(string(line), "\x00", 3)
		name := shellName(args[0])
		shellOfHail := name == "hail" || slices.Contains(known, name)
		if shellOfHail && len(args) > 1 && strings.HasPrefix(args[1], "--applet=") {
			continue // an applet of hail, such as xargs
		}
		if exe, err := procs.ReadLink(pid, "exe"); err == nil && self != "" && exe == self {
			if !shellOfHail {
				continue
			}
			s := newShell(hail, "")
			if name != "hail" {
				s.name = name
			}
			return s
		}
		if name == "hail" && hail != "" {
			return newShell(hail, "")
		}
		if name != "hail" && !slices.Contains(known, name) {
			continue
		}
		path, err := lookShell(inv, name)
		if err != nil {
			return nil
		}
		return newShell(path, "")
	}
	return nil
}
