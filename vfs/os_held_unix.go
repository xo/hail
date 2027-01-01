//go:build unix && !wasip2

package vfs

import (
	"errors"
	"strings"
	"syscall"
)

// heldDir is the working directory of the process as a name of the file system,
// when the process is in it and cannot enter it again. It is "" otherwise. Only
// HoldDir sets it.
var heldDir string

// HoldDir looks whether the process can reach its working directory by its path.
// A process that another user starts through sudo or su can be in a directory
// that it cannot enter. The kernel still lets it use that directory as ".", so
// the os backend then reaches the files below it from there, as a program that
// uses relative paths does. Call it at start-up, and after a change of the IDs of
// the process, while no other goroutine uses the files.
func HoldDir() {
	heldDir = ""
	wd, err := syscall.Getwd()
	if err != nil || len(wd) < 2 || wd[0] != '/' {
		return
	}
	var st syscall.Stat_t
	if err := syscall.Stat(wd+"/.", &st); errors.Is(err, syscall.EACCES) {
		heldDir = wd[1:]
	}
}

// fromHeldDir returns the path of name relative to the working directory, when
// name is in heldDir.
func fromHeldDir(name string) (string, bool) {
	if heldDir == "" {
		return "", false
	}
	if name == heldDir {
		return ".", true
	}
	rest, ok := strings.CutPrefix(name, heldDir+"/")
	return "./" + rest, ok
}
