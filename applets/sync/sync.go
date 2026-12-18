// Package sync is the applet sync, which follows sync of GNU coreutils
// (D47, D51). -d syncs the whole file, as fsync(2) does, because the files
// of vfs have no fdatasync. -f syncs every file system, as sync(2) does,
// because vfs has no syncfs. Both write at least what GNU writes.
package sync

import (
	"context"
	"errors"
	"io/fs"
	"runtime"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// Sync is the applet sync.
var Sync = &applet.Command{Name: "sync", Run: run}

// syncer is a file that writes what it holds to its storage.
type syncer interface {
	Sync() error
}

// run runs sync.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	var data, fileSystem bool
	files, res, ok := inv.Parse(applet.Spec{
		Usage:    "write what waits in memory to the storage, for each FILE or for the whole system",
		Operands: "[FILE]...",
		Flags: ox.Flags().
			Bool("data", "sync only the data of each file", ox.Short("d"), ox.Bind(&data)).
			Bool("file-system", "sync each file system that holds a FILE", ox.Short("f"), ox.Bind(&fileSystem)),
	})
	if !ok {
		return res
	}
	switch {
	case data && fileSystem:
		inv.Errorf("cannot specify both --data and --file-system")
		return applet.Exit(1)
	case data && len(files) == 0:
		inv.Errorf("--data needs at least one argument")
		return applet.Exit(1)
	case len(files) == 0:
		fsys, _, err := inv.Resolve(inv.Dir)
		if err == nil {
			_ = vfs.Sync(fsys)
		}
		return applet.Exit(0)
	}
	status := 0
	for _, p := range files {
		if ctx.Err() != nil {
			break
		}
		if !syncFile(inv, p, fileSystem) {
			status = 1
		}
	}
	return applet.Exit(status)
}

// syncFile syncs the file p, or its file system with fileSystem. It reports
// whether it passed.
func syncFile(inv *applet.Invocation, p string, fileSystem bool) bool {
	f, err := inv.OpenFile(p, vfs.O_RDONLY|vfs.O_NONBLOCK, 0)
	if errors.Is(err, fs.ErrPermission) {
		f, err = inv.OpenFile(p, vfs.O_WRONLY|vfs.O_NONBLOCK, 0)
	}
	if err != nil {
		inv.Errorf("error opening %s: %s", inv.QuoteAlways(p), applet.ErrorText(err))
		return false
	}
	ok := true
	if fileSystem {
		fsys, _, err := inv.Resolve(p)
		if err == nil {
			err = vfs.Sync(fsys)
		}
		if err != nil {
			inv.Errorf("error syncing %s: %s", inv.QuoteAlways(p), applet.ErrorText(err))
			ok = false
		}
	} else if s, has := f.(syncer); has {
		err := s.Sync()
		if errors.Is(err, fs.ErrPermission) && runtime.GOOS == "windows" {
			err = syncWindows(inv, p)
		}
		if err != nil {
			inv.Errorf("error syncing %s: %s", inv.QuoteAlways(p), applet.ErrorText(err))
			ok = false
		}
	}
	if err := f.Close(); err != nil && ok {
		inv.Errorf("failed to close %s: %s", inv.QuoteAlways(p), applet.ErrorText(err))
		ok = false
	}
	return ok
}

// syncWindows syncs the file p on Windows, where FlushFileBuffers needs a
// handle that can write, and fsync of sync opens the file to read. A
// directory cannot open to write there, and Cygwin, under which GNU sync
// runs on Windows, reports no error for it.
func syncWindows(inv *applet.Invocation, p string) error {
	f, err := inv.OpenFile(p, vfs.O_WRONLY, 0)
	if err != nil {
		if fi, serr := inv.Stat(p); serr == nil && fi.IsDir() {
			return nil
		}
		return err
	}
	defer f.Close()
	if s, ok := f.(syncer); ok {
		return s.Sync()
	}
	return nil
}
