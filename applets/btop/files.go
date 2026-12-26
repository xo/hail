package btop

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// readFile returns the file p, of at most maxConfig bytes. A path that is
// no plain file, such as a pipe, fails, because a read of it can wait for
// ever.
func readFile(inv *applet.Invocation, p string) ([]byte, error) {
	fi, err := inv.Stat(p)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, &fs.PathError{Op: "read", Path: p, Err: syscall.EINVAL}
	}
	f, err := inv.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxConfig+1))
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", p, err)
	}
	if len(b) > maxConfig {
		return nil, &fs.PathError{Op: "read", Path: p, Err: syscall.EFBIG}
	}
	return b, nil
}

// isDir reports whether p is a folder.
func isDir(inv *applet.Invocation, p string) bool {
	fi, err := inv.Stat(p)
	return err == nil && fi.IsDir()
}

// configDir returns the folder of btop.conf: btop under XDG_CONFIG_HOME or
// under .config of the home folder. It returns "" when neither is a folder.
func configDir(inv *applet.Invocation) string {
	if d := inv.Env.Get("XDG_CONFIG_HOME"); d != "" && isDir(inv, d) {
		return path.Join(d, "btop")
	}
	if d := inv.Env.Get("HOME"); d != "" && isDir(inv, d) {
		return path.Join(d, ".config/btop")
	}
	return ""
}

// makeDir makes the folder p when it is not there.
func makeDir(inv *applet.Invocation, p string) error {
	fsys, name, err := inv.Resolve(p)
	if err != nil {
		return err
	}
	if _, err := fs.Stat(fsys, name); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return vfs.Mkdir(fsys, name, 0o777&^inv.Umask)
}
