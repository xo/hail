package app

// This file starts a shell for a host page, in the browser build (D20,
// W19). main_js.go calls it from JavaScript. It has no build constraint, so
// that the tests run a hosted shell under Go and TinyGo on Linux.

import (
	"io/fs"
	"strings"
	"syscall"

	"github.com/xo/hail/console"
	"github.com/xo/hail/env"
	"github.com/xo/hail/interp"
	"github.com/xo/hail/vfs"
)

// hostConfig is how a host page starts a shell.
type hostConfig struct {
	// Args is the command line, with $0 first, as the command line of
	// hail is. An empty Args is "hail", an interactive shell.
	Args []string
	// Env is the environment, as "name=value" strings.
	Env []string
	// Dir is the working directory, an absolute path in Files. hail makes
	// it when it does not exist, and /tmp too. An empty Dir is $HOME, or
	// "/" without one.
	Dir string
	// Files holds the files of the shell. A nil Files is a new file system
	// in memory.
	Files vfs.Namespace
	// Console is the terminal. The shell reads descriptor 0 from it,
	// writes descriptors 1 and 2 to it, and edits lines on it.
	Console *console.Console
}

// runHosted runs a shell for a host page, and returns its exit status.
func runHosted(cfg hostConfig) int {
	if len(cfg.Args) == 0 {
		cfg.Args = []string{"hail"}
	}
	if cfg.Files == nil {
		cfg.Files = vfs.NewMem()
	}
	c := cfg.Console
	h := &host{
		args:   cfg.Args,
		env:    cfg.Env,
		stdin:  c.Stdin(),
		stdout: c,
		stderr: c,
		umask:  0o022,
		ns:     cfg.Files,
		term:   c,
		terms:  newConsoleTerms(c),
		// Ctrl-C abandons the command that runs, as SIGINT does. The
		// console echoes "^C". bash then writes a new line, so that the
		// next prompt starts at the left edge, where rline draws it.
		started: func(sh *interp.Shell) {
			c.SetInterrupt(func() {
				_, _ = c.Write([]byte("\n"))
				sh.Interrupt()
			})
		},
	}
	// The shell of a page reads config.yaml from the files of the page,
	// where hostedFiles writes one that turns on z (W143). The page looks
	// like Linux, so the directory is that of Linux on every system.
	h.configDir = func() (string, error) { return env.DirFor("linux", h.getenv) }
	h.configInNS = true
	h.dir = cfg.Dir
	if h.dir == "" {
		h.dir = h.getenv("HOME")
	}
	if h.dir == "" || !vfs.IsAbs(h.dir) {
		h.dir = "/"
	}
	// The files of a system of Linux make the page look like one, and the
	// shell runs the applet of each link in /usr/bin (W135). The shell
	// runs as the user of the page (W136). A page whose file system
	// refuses the files still gets a shell, with its applets.
	ns, users, err := hostedFiles(cfg.Files, hostedNames())
	h.ns, h.users = ns, users
	// The page has no kernel to ask, so it makes up a system (W140).
	h.system = pageSystem(h.ns)
	if err != nil {
		_, _ = c.Write([]byte(cfg.Args[0] + ": " + interp.ErrorText(err) + "\n"))
	} else {
		h.standIn = standInPath
	}
	// A script expects /tmp, as on every system of Unix.
	for _, d := range []string{"/tmp", h.dir} {
		if err := mkdirAll(h.ns, d); err != nil {
			_, _ = c.Write([]byte(cfg.Args[0] + ": " + d + ": " + interp.ErrorText(err) + "\n"))
			return 1
		}
	}
	return run(h)
}

// mkdirAll makes the directory at the absolute path dir in ns, with each
// parent that does not exist.
func mkdirAll(ns vfs.Namespace, dir string) error {
	p := ""
	for _, elem := range strings.Split(dir, "/") {
		if elem == "" {
			continue
		}
		p += "/" + elem
		fsys, name, err := ns.Resolve(p)
		if err != nil {
			return err
		}
		if info, err := fs.Stat(fsys, name); err == nil {
			if !info.IsDir() {
				return &fs.PathError{Op: "mkdir", Path: p, Err: syscall.ENOTDIR}
			}
			continue
		}
		if err := vfs.Mkdir(fsys, name, 0o755); err != nil {
			return err
		}
	}
	return nil
}

// writeFile writes data to the file at the absolute path p in ns, and
// makes its directories.
func writeFile(ns vfs.Namespace, p string, data []byte) error {
	if i := strings.LastIndexByte(p, '/'); i > 0 {
		if err := mkdirAll(ns, p[:i]); err != nil {
			return err
		}
	}
	fsys, name, err := ns.Resolve(p)
	if err != nil {
		return err
	}
	f, err := vfs.OpenFile(fsys, name, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}
