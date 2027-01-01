//go:build !js

package app

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/xo/hail/internal/ownexe"
	"github.com/xo/hail/vfs"
)

// The options that list the applets of this build and that make and remove
// the links to hail with their names. Each counts only as the first
// argument, as appletOption does. bash has no option of these names.
const (
	listAppletsOption = "--list-applets"
	installOption     = "--install-links="
	removeOption      = "--remove-links="
)

// runLinks lists the applets, or makes or removes their links, and ends the
// process, when the arguments args of the process ask for that. It returns
// when they do not, and under the name of another shell.
func runLinks(args []string) {
	if len(args) < 2 || shellName(args[0]) != "" {
		return
	}
	switch dir, install := strings.CutPrefix(args[1], installOption); {
	case args[1] == listAppletsOption:
		for _, name := range appletNames() {
			fmt.Println(name)
		}
		os.Exit(0)
	case install:
		dropIDs("hail")
		os.Exit(linkCommand(args, dir, installLinks))
	}
	if dir, ok := strings.CutPrefix(args[1], removeOption); ok {
		dropIDs("hail")
		os.Exit(linkCommand(args, dir, removeLinks))
	}
}

// linkCommand runs the change change of the links in the folder dir, and
// returns the exit status.
func linkCommand(args []string, dir string, change func(l *linker, names []string) error) int {
	usage := func(text string) int {
		fmt.Fprintf(os.Stderr, "hail: %s: %s\n", args[1], text)
		return 2
	}
	switch {
	case len(args) > 2:
		return usage("too many arguments")
	case dir == "":
		return usage("option requires a folder")
	}
	target, err := ownPath(args[0])
	if err != nil {
		fmt.Fprintf(os.Stderr, "hail: %v\n", err)
		return 1
	}
	if dir, err = filepath.Abs(dir); err != nil {
		fmt.Fprintf(os.Stderr, "hail: %v\n", err)
		return 1
	}
	l := &linker{ns: vfs.OS(), target: target, dir: dir, hard: runtime.GOOS == "windows", errs: os.Stderr}
	if err := change(l, appletNames()); err != nil {
		if !errors.Is(err, errLinks) {
			fmt.Fprintf(os.Stderr, "hail: %v\n", err)
		}
		return 1
	}
	return 0
}

// ownPath returns the absolute path of hail that a link names. It is the
// path that started hail, from arg0 or from PATH, when that is this
// program, because a package manager such as Homebrew keeps that path when
// it replaces the program. Otherwise it is the path that the system gives.
func ownPath(arg0 string) (string, error) {
	exe, err := ownexe.Path()
	if err != nil {
		return "", err
	}
	self, err := os.Stat(exe)
	if err != nil {
		return "", err
	}
	dirs := []string{""}
	if filepath.Base(arg0) == arg0 {
		dirs = filepath.SplitList(os.Getenv("PATH"))
	}
	for _, dir := range dirs {
		p, err := filepath.Abs(filepath.Join(dir, arg0))
		if err != nil {
			continue
		}
		if fi, err := os.Stat(p); err == nil && sameFile(self, fi) {
			return p, nil
		}
	}
	return exe, nil
}

// errLinks says that a name of an applet could not become a link. The
// message of each name is already written.
var errLinks = errors.New("not every applet has a link")

// linker makes and removes the links of the applets.
type linker struct {
	ns vfs.Namespace
	// target is the absolute path of hail, and dir that of the folder of
	// the links.
	target, dir string
	// hard makes hard links, for Windows, where a symbolic link needs a
	// privilege.
	hard bool
	// errs takes a message for each name that the linker leaves.
	errs io.Writer
}

// installLinks makes a link to hail for each of the names names. It leaves a
// link to hail as it is, and never replaces another file.
func installLinks(l *linker, names []string) error {
	fsys, target, err := l.ns.Resolve(l.target)
	if err != nil {
		return err
	}
	self, err := fs.Stat(fsys, target)
	if err != nil {
		return err
	}
	failed := false
	for _, name := range names {
		p := l.path(name)
		fsys, file, err := l.ns.Resolve(p)
		if err != nil {
			return err
		}
		if _, err := fs.Lstat(fsys, file); err == nil {
			if fi, err := fs.Stat(fsys, file); err != nil || !sameFile(self, fi) {
				fmt.Fprintf(l.errs, "hail: %s: another file has this name\n", p)
				failed = true
			}
			continue
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if l.hard {
			err = vfs.Link(fsys, target, file)
		} else {
			err = vfs.Symlink(fsys, l.target, file)
		}
		if err != nil {
			return err
		}
	}
	if failed {
		return errLinks
	}
	return nil
}

// removeLinks removes each file of the names names that is a link to hail,
// and leaves every other file. It never removes hail itself.
func removeLinks(l *linker, names []string) error {
	fsys, target, err := l.ns.Resolve(l.target)
	if err != nil {
		return err
	}
	self, err := fs.Stat(fsys, target)
	if err != nil {
		return err
	}
	for _, name := range names {
		p := l.path(name)
		fsys, file, err := l.ns.Resolve(p)
		if err != nil {
			return err
		}
		fi, err := fs.Stat(fsys, file)
		if errors.Is(err, fs.ErrNotExist) || err == nil && (!sameFile(self, fi) || p == l.target) {
			continue
		}
		if err != nil {
			return err
		}
		if err := vfs.Remove(fsys, file); err != nil {
			return err
		}
	}
	return nil
}

// path returns the path of the link of the applet name.
func (l *linker) path(name string) string {
	if l.hard {
		name += ".exe"
	}
	return filepath.Join(l.dir, name)
}
