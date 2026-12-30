package inotifywait

import (
	"context"
	"errors"
	"io/fs"
	"syscall"
	"time"

	"github.com/xo/hail/applet"
)

// fileTypes holds the types of --type.
var fileTypes = map[string]func(fs.FileMode) bool{
	"file":    fs.FileMode.IsRegular,
	"dir":     fs.FileMode.IsDir,
	"symlink": func(m fs.FileMode) bool { return m&fs.ModeSymlink != 0 },
	"socket":  func(m fs.FileMode) bool { return m&fs.ModeSocket != 0 },
	"fifo":    func(m fs.FileMode) bool { return m&fs.ModeNamedPipe != 0 },
	"block":   func(m fs.FileMode) bool { return m&fs.ModeDevice != 0 && m&fs.ModeCharDevice == 0 },
	"char":    func(m fs.FileMode) bool { return m&fs.ModeCharDevice != 0 },
}

// existsPause is the longest time between two looks at the path of --exists.
// A new mount makes no event, and a link can lead to a directory that the
// applet does not watch, so events alone are not enough.
const existsPause = time.Second

// isGone reports whether err says that a file is not there.
func isGone(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}

// fsError reports whether err is about one file, and not about the limit of
// the watches.
func fsError(err error) bool {
	return isGone(err) || errors.Is(err, fs.ErrPermission)
}

// holds reports whether the path p is as --exists wants it.
func (w *waiter) holds(p string) (bool, error) {
	stat := w.inv.Stat
	if w.o.noFollow || w.o.typ == "symlink" {
		stat = w.inv.Lstat
	}
	fi, err := stat(p)
	if err != nil && !isGone(err) {
		return false, err
	}
	there := err == nil && (w.o.typ == "" || fileTypes[w.o.typ](fi.Mode()))
	return there == (w.o.exists == "true"), nil
}

// waitExists waits until the path p exists, or does not.
func (w *waiter) waitExists(ctx context.Context, p string) applet.Result {
	if w.o.timeout < 0 {
		return w.fail("Negative timeout specified - abort!")
	}
	if ok, err := w.holds(p); err != nil {
		return w.watchFailed(p, err)
	} else if ok {
		return applet.Exit(0)
	}
	fw, err := w.inv.OpenWatch()
	if err != nil {
		return w.fail("Couldn't watch files on this system: %s", applet.ErrorText(err))
	}
	defer fw.Close()
	if w.o.quiet == 0 {
		w.say("Setting up watches.")
	}
	end := w.inv.Now().Add(w.limit())
	first := true
	for {
		// The watch comes before the look, so that no change falls between
		// them.
		if err := w.watchExists(fw, p); err != nil {
			return w.watchFailed(p, err)
		}
		if first && w.o.quiet == 0 {
			w.say("Watches established.")
		}
		first = false
		if ok, err := w.holds(p); err != nil {
			return w.watchFailed(p, err)
		} else if ok {
			return applet.Exit(0)
		}
		pause := existsPause
		if w.o.timeout > 0 {
			left := end.Sub(w.inv.Now())
			if left <= 0 {
				return applet.Exit(statusTimeout)
			}
			pause = min(pause, left)
		}
		if _, timedOut, err := w.wait(ctx, fw, pause); err != nil && !timedOut {
			if ctx.Err() != nil {
				return applet.Canceled(ctx)
			}
			return w.fail("%s", applet.ErrorText(err))
		}
	}
}

// watchExists watches the path p when it exists, and the nearest directory
// above it that exists.
func (w *waiter) watchExists(fw applet.FileWatch, p string) error {
	const mask = applet.WatchCreate | applet.WatchDelete | applet.WatchMovedFrom | applet.WatchMovedTo |
		applet.WatchDeleteSelf | applet.WatchMoveSelf | applet.WatchAttrib
	add := func(p string) error {
		real, err := w.inv.WatchPath(p)
		if err != nil {
			return err
		}
		_, err = fw.Add(real, mask&fw.Knows())
		return err
	}
	if err := add(p); err != nil && !fsError(err) {
		return err
	}
	for {
		p = parent(p)
		err := add(p)
		if err == nil || !isGone(err) || p == "." || p == "/" {
			return err
		}
	}
}
