// Package ownexe finds the file of the program that runs.
package ownexe

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Path returns the path of the program that runs, as os.Executable does.
//
// OpenBSD does not tell a program its path, so os.Executable derives it from
// the name that started the program. The name of a login shell starts with a
// dash, such as -hail, and leads to no file. Path then takes the program that
// SHELL names, which login and su set, or the one that PATH finds. Call it at
// the start of the program only, because it changes os.Args for a moment.
func Path() (string, error) {
	exe, err := os.Executable()
	if err == nil || runtime.GOOS != "openbsd" || len(os.Args) == 0 {
		return exe, err //nolint:wrapcheck // stands for os.Executable
	}
	arg0 := os.Args[0]
	defer func() { os.Args[0] = arg0 }()
	for _, name := range loginNames(arg0, os.Getenv("SHELL")) {
		os.Args[0] = name
		if exe, err := os.Executable(); err == nil {
			return exe, nil
		}
	}
	return "", err //nolint:wrapcheck // stands for os.Executable
}

// Target returns the path of the program that runs, after every symbolic
// link. The path of the kernel of Linux is like that, and macOS gives the link
// that started the program. A copy of hail that starts through a link runs
// the applet of that name, and not the shell.
func Target() (string, error) {
	exe, err := Path()
	if err != nil {
		return "", err
	}
	if to, err := filepath.EvalSymlinks(exe); err == nil {
		return to, nil
	}
	return exe, nil
}

// loginNames returns the names that can stand for the name arg0 of a login
// shell, the best one first. It returns nothing for any other name.
func loginNames(arg0, shell string) []string {
	name, ok := strings.CutPrefix(arg0, "-")
	if !ok || name == "" {
		return nil
	}
	if filepath.IsAbs(shell) && filepath.Base(shell) == filepath.Base(name) {
		return []string{shell, name}
	}
	return []string{name}
}
