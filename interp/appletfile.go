package interp

import (
	"io/fs"
	"os"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/proc"
	"github.com/xo/hail/vfs"
)

// This file decides whether a file that the search finds runs an applet in
// the process of the shell (D48, D56). The file must be the binary of hail,
// its name must be an applet of this build, and the kernel must run it with
// no change of rights or rules. Any other file runs as a program.

// hailBinary is the binary of hail, which the main function opens at
// start-up and the shell holds open, so that no other file can take its
// identity.
type hailBinary struct {
	// f is the open binary, and info its identity at start-up.
	f    fs.File
	info fs.FileInfo
	// held is true when the binary is a file in a file system that hail
	// holds in memory, and not a file of the system, such as /usr/bin/hail
	// of the browser build (W135). No kernel runs such a file, so no rule
	// of the system applies to it.
	held bool
}

// newHailBinary returns the binary f of hail, or nil when f is nil or its
// identity is not known.
func newHailBinary(f fs.File) *hailBinary {
	if f == nil {
		return nil
	}
	info, err := f.Stat()
	if err != nil {
		return nil
	}
	_, system := f.(*os.File)
	return &hailBinary{f: f, info: info, held: !system}
}

// is reports whether info describes the binary.
func (b *hailBinary) is(info fs.FileInfo) bool {
	if b.held {
		return vfs.SameFile(info, b.info)
	}
	return sameFile(info, b.info)
}

// appletFinder finds the applet that a file runs. A shell and a runner of
// wrappers hold one. It holds no state that the shell changes, so that a
// wrapper such as xargs -P can use it from many goroutines.
type appletFinder struct {
	// lookup returns the applet of this build that a name runs, or nil.
	lookup func(name string) *applet.Command
	// binary is the binary of hail, or nil.
	binary *hailBinary
	// win is true when the shell follows the rules of Windows.
	win bool
}

// forName returns the applet of this build that the name runs, or nil.
// hail, sh, bash and rbash are never the names of applets (D48). Where
// hail cannot start a process, the caller of the shell can give a command
// for each of them, which starts a new shell in the process of the shell,
// and lookup then returns it.
func (af *appletFinder) forName(name string) *applet.Command {
	if af.lookup == nil || name == "" || strings.ContainsRune(name, '/') || af.win && strings.ContainsRune(name, '\\') {
		return nil
	}
	return af.lookup(name)
}

// forFile returns the applet that the file at path, which is the file name
// of fsys, runs in the process of the shell, or nil when the file runs as a
// program. The file is the binary of hail and the last element of path is
// an applet of this build. The file is executable for the effective IDs
// and has no set-user-ID or set-group-ID bit. The checks of the system
// pass: on Linux, the file system is not mounted noexec and the binary has
// no file capabilities, unless hail holds the binary in memory. The stat
// of the file is the one stat that a hashed path gets before each run.
func (af *appletFinder) forFile(path string, fsys fs.FS, name string) *applet.Command {
	if af.binary == nil {
		return nil
	}
	cmd := af.forName(appletName(path, af.win))
	if cmd == nil {
		return nil
	}
	info, err := fs.Stat(fsys, name)
	if err != nil || info.IsDir() || !af.binary.is(info) {
		return nil
	}
	if info.Mode()&(fs.ModeSetuid|fs.ModeSetgid) != 0 {
		return nil
	}
	if !af.win && vfs.Access(fsys, name, vfs.AccessExec) != nil {
		return nil
	}
	if !af.binary.held && !af.binary.runsAsIs(fsys, name) {
		return nil
	}
	return cmd
}

// appletName returns the last element of path, without a suffix .exe on
// Windows, so that a link cp.exe runs cp.
func appletName(path string, win bool) string {
	if win {
		path = strings.ReplaceAll(path, `\`, "/")
	}
	if i := strings.LastIndexByte(path, '/'); i >= 0 {
		path = path[i+1:]
	}
	if win && len(path) > 4 && strings.EqualFold(path[len(path)-4:], ".exe") {
		path = path[:len(path)-4]
	}
	return path
}

// appletCopies reports whether every applet of the shell runs as a copy of
// hail, whatever applet_process says: in a shell whose effective user ID is
// 0, and in a shell that a security module confines, or when hail cannot
// tell (D48).
func appletCopies(ns vfs.Namespace) bool {
	return os.Geteuid() == 0 || confined(ns)
}

// finder returns the finder of applets of the shell.
func (s *Shell) finder() *appletFinder {
	return &appletFinder{lookup: s.applets, binary: s.binary, win: s.fam.win}
}

// appletFor returns the applet of this build that the name runs, or nil.
func (s *Shell) appletFor(name string) *applet.Command {
	if s.applets == nil {
		return nil
	}
	return s.finder().forName(name)
}

// appletOfFile returns the applet that the file at path, which the search
// found or which the command named, runs in the process of the shell, or
// nil when the file runs as a program.
func (s *Shell) appletOfFile(path string) *applet.Command {
	if s.applets == nil || s.binary == nil {
		return nil
	}
	fsys, name, err := s.resolve(s.exeFile(path))
	if err != nil {
		return nil
	}
	return s.finder().forFile(path, fsys, name)
}

// appletInShell reports whether an applet runs in the process of the
// shell, and not as a copy of hail started with the name of the applet. A
// build that cannot start a process, and a shell without the path of its
// binary, run it in the shell. A shell of root and a confined shell run a
// copy. Otherwise applet_process decides (D48).
func (s *Shell) appletInShell() bool {
	return s.appletInShellAs("")
}

// appletInShellAs reports whether the applet name runs in the shell. A
// guest (D52) runs as a copy of hail wherever the shell can start one.
func (s *Shell) appletInShellAs(name string) bool {
	if name != "" && applet.Known(name).Process && proc.CanStart && s.self != "" {
		return false
	}
	switch {
	case !proc.CanStart || s.self == "":
		return true
	case s.appletCopies:
		return false
	}
	return !s.opts.shopt["applet_process"]
}
