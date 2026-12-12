package app

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"

	"github.com/xo/hail/env"
	"github.com/xo/hail/vfs"
)

// createConfigDir makes the configuration directory dir in ns when it does
// not exist, with a config.yaml whose keys are commented out, as usql does
// (W143). It writes nothing when dir exists, so a user who deletes the file
// does not get it back. The directory and the file are for the user alone,
// as in usql.
func createConfigDir(ns vfs.Namespace, dir string) error {
	switch _, err := statPath(ns, dir); {
	case err == nil:
		return nil
	case !errors.Is(err, fs.ErrNotExist):
		return err
	}
	if err := mkdirParents(ns, filepath.Dir(dir)); err != nil {
		return err
	}
	fsys, name, err := ns.Resolve(dir)
	if err != nil {
		return err
	}
	// Mkdir fails when dir exists, so that a directory that another hail
	// made at the same time is left alone.
	switch err := vfs.Mkdir(fsys, name, 0o700); {
	case errors.Is(err, fs.ErrExist):
		return nil
	case err != nil:
		return err
	}
	return writeNew(ns, filepath.Join(dir, env.FileName), env.DefaultConfig())
}

// mkdirParents makes the directory dir in ns, and each directory above it
// that does not exist, with the mode 0o755.
func mkdirParents(ns vfs.Namespace, dir string) error {
	if _, err := statPath(ns, dir); err == nil {
		return nil
	}
	if parent := filepath.Dir(dir); parent != dir {
		if err := mkdirParents(ns, parent); err != nil {
			return err
		}
	}
	fsys, name, err := ns.Resolve(dir)
	if err != nil {
		return err
	}
	if err := vfs.Mkdir(fsys, name, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	return nil
}

// writeNew writes data to the file p in ns, which must not exist, with the
// mode 0o600.
func writeNew(ns vfs.Namespace, p string, data []byte) error {
	fsys, name, err := ns.Resolve(p)
	if err != nil {
		return err
	}
	f, err := vfs.OpenFile(fsys, name, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return fmt.Errorf("writing %s: %w", p, err)
	}
	return f.Close()
}

// nsFS is the namespace ns as an fs.FS, whose name for the absolute path
// /a/b is a/b. ox reads config.yaml of a page through it (W143).
type nsFS struct {
	ns vfs.Namespace
}

// Open opens the file of the absolute path "/" + name.
func (f nsFS) Open(name string) (fs.File, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrInvalid}
	}
	fsys, n, err := f.ns.Resolve("/" + name)
	if err != nil {
		return nil, err
	}
	return fsys.Open(n)
}
