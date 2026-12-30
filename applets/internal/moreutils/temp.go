package moreutils

import (
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"runtime"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// tempTries is the most names that TempFile tries.
const tempTries = 100

// TempFile makes an empty file for the user alone, whose name is ten random
// letters between before and after. It is in the folder of TMPDIR, or in
// /tmp when TMPDIR names no folder. The caller closes the file and removes
// it with [Remove]. A signal that ends the process removes the file too,
// until the caller calls done, as [applet.Invocation.OpenUnfinished] says.
func TempFile(inv *applet.Invocation, before, after string) (name string, f vfs.File, done func(), err error) {
	dir := strings.TrimRight(inv.Env.Get("TMPDIR"), "/")
	if fi, err := inv.Stat(dir); dir == "" || err != nil || !fi.IsDir() {
		dir = "/tmp"
	}
	for range tempTries {
		name := dir + "/" + before + randomName(10) + after
		f, done, err := inv.OpenUnfinished(name, vfs.O_RDWR|vfs.O_CREATE|vfs.O_EXCL, 0o600)
		if err == nil {
			return name, f, done, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return "", nil, nil, fmt.Errorf("making a temporary file: %w", err)
		}
	}
	return "", nil, nil, fmt.Errorf("making a temporary file: %w", fs.ErrExist)
}

// randomName returns n random letters and digits.
func randomName(n int) string {
	const letters = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	b := make([]byte, n)
	for i := range b {
		b[i] = letters[rand.IntN(len(letters))]
	}
	return string(b)
}

// Remove removes the file name, or the empty folder name.
func Remove(inv *applet.Invocation, name string) error {
	fsys, rel, err := inv.Resolve(name)
	if err != nil {
		return err
	}
	return vfs.Remove(fsys, rel)
}

// Argument returns the file name in the form that a program gets as an
// argument. A program of Windows does not know a path of the shell, such as
// /tmp/x, and hail reads C:/tmp/x too.
func Argument(inv *applet.Invocation, name string) string {
	if fsys, _, err := inv.Resolve(name); runtime.GOOS != "windows" || err != nil || !vfs.IsOS(fsys) {
		return name
	}
	return vfs.HostMSYS().Native(inv.Abs(name))
}
