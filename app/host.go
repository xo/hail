package app

import (
	"io"
	"io/fs"
	"os"
	"runtime"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/env"
	"github.com/xo/hail/internal/ownexe"
	"github.com/xo/hail/interp"
	"github.com/xo/hail/proc"
	"github.com/xo/hail/vfs"
	"github.com/xo/rline"
)

// host is what hail takes from the program that runs it. A build for a
// system takes each part from its process, through osHost. The browser
// build takes them from the host page (main_js.go).
type host struct {
	// args is the command line, with the name of hail first.
	args []string
	// env holds the environment, as "name=value" strings.
	env []string
	// stdin, stdout and stderr are descriptors 0, 1 and 2.
	stdin          io.Reader
	stdout, stderr io.Writer
	// files are the descriptors above 2 that hail got from its parent.
	files map[int]*interp.InheritedFile
	// umask is the umask of the process.
	umask fs.FileMode
	// exe is the path of the hail binary, or "" when there is none.
	exe string
	// standIn is the path of a file in ns that stands for the binary
	// where there is none, such as /usr/bin/hail of a host page (W135).
	// The shell runs the applet of a link to it, as it does for a link to
	// the binary.
	standIn string
	// dir is the working directory, or "" to take it from the system.
	dir string
	// ns gives the files.
	ns vfs.Namespace
	// configDir returns the directory of config.yaml. A nil configDir
	// reads no config.yaml.
	configDir func() (string, error)
	// configInNS reads config.yaml through ns, and not through the file
	// system of the OS, as for a page (W143).
	configInNS bool
	// term is the terminal of an interactive shell, when the host gives
	// one, such as xterm.js in a web page. A nil term is the terminal of
	// descriptors 0 and 2, if they are one.
	term rline.Terminal
	// terms is the part Terms that the applets get, such as the console of
	// a web page, or nil for the terminals of the system.
	terms applet.Terminals
	// users is the part Users that the applets get, and the IDs of the
	// shell, such as the user of a host page (W136), or nil for the users
	// of the system.
	users applet.Users
	// system is the part System that the applets get, and the name of the
	// host of the shell, such as the system of a host page (W140), or nil
	// for the system of the process.
	system applet.System
	// signals is true when hail receives the signals of the system. A
	// host page has none, and gives Ctrl-C through its console.
	signals bool
	// setID is true when the real and effective IDs of the process differ
	// (D56).
	setID bool
	// started, when it is set, gets the shell after hail makes it, before
	// the startup files run.
	started func(*interp.Shell)
}

// osHost returns the host of a build for a system: the command line, the
// environment, the files and the descriptors of the process.
func osHost() *host {
	h := &host{
		args:      os.Args,
		env:       os.Environ(),
		stdin:     os.Stdin,
		stdout:    os.Stdout,
		stderr:    os.Stderr,
		files:     inheritedFiles(),
		umask:     startUmask(),
		ns:        vfs.OS(),
		configDir: env.Dir,
		signals:   true,
		setID:     proc.SetID(),
	}
	if exe, err := ownexe.Path(); err == nil {
		h.exe = exe
	}
	return h
}

// openBinary opens the binary of hail, which the shell holds open from
// start-up so that no other file takes its identity (D48, D56). On Linux it
// opens /proc/self/exe, the running binary, and elsewhere the path of the
// executable. Without a binary, it opens the file standIn. It returns nil
// when it cannot, as on Linux without /proc, where every file then runs as
// a program.
func (h *host) openBinary() fs.File {
	p := h.exe
	switch {
	case p == "":
		p = h.standIn
	case runtime.GOOS == "linux":
		p = "/proc/self/exe"
	}
	if p == "" || h.ns == nil {
		return nil
	}
	fsys, name, err := h.ns.Resolve(p)
	if err != nil {
		return nil
	}
	f, err := fsys.Open(name)
	if err != nil {
		return nil
	}
	return f
}

// getenv returns the value of the variable name in the environment of h.
func (h *host) getenv(name string) string {
	for _, kv := range h.env {
		if k, v, ok := strings.Cut(kv, "="); ok && k == name {
			return v
		}
	}
	return ""
}

// isTerminal reports whether the descriptor w is a terminal.
func isTerminal(w any) bool {
	f, ok := w.(*os.File)
	return ok && interp.IsTerminal(f)
}
