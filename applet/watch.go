package applet

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"syscall"

	"github.com/xo/hail/vfs"
)

// Watcher tells what happens to files, for entr and inotifywait (D134).
type Watcher interface {
	// OpenWatch starts a watch of files, which holds none yet.
	OpenWatch() (FileWatch, error)
}

// FileWatch is a set of files whose changes the system tells. Its methods can
// run at the same time, except that only one Wait runs at a time.
type FileWatch interface {
	// Add watches the file path for the events of mask, and returns the
	// number of the watch. A directory also gives the events of its entries.
	// A second Add of one file returns the same number with the new mask.
	Add(path string, mask WatchMask) (int, error)
	// Moved tells the watch id that its file has the name path now, after
	// WatchMovedFrom and WatchMovedTo of a watched directory above it.
	Moved(id int, path string)
	// Remove ends the watch id.
	Remove(id int) error
	// Wait waits for events until ctx ends, and returns them in the order in
	// which they happened. It returns the error of ctx when ctx ends first.
	Wait(ctx context.Context) ([]WatchEvent, error)
	// Knows returns the events that this system tells. The others never
	// come.
	Knows() WatchMask
	// Close ends every watch. The ctx of a Wait that runs must end first,
	// because Close waits for it.
	Close() error
}

// WatchEvent is one event of a [FileWatch].
type WatchEvent struct {
	// ID is the number of the watch, or -1 for WatchOverflow.
	ID int
	// Mask holds the events, and WatchIsDir for a directory.
	Mask WatchMask
	// Cookie joins the WatchMovedFrom and the WatchMovedTo of one rename. It
	// is 0 for another event.
	Cookie uint32
	// Name is the name of the entry of a watched directory, or "" for an
	// event of the watched file itself.
	Name string
}

// WatchMask is a set of events of files. The values are those of inotify.
type WatchMask uint32

// The events of files.
const (
	WatchAccess       WatchMask = 0x1
	WatchModify       WatchMask = 0x2
	WatchAttrib       WatchMask = 0x4
	WatchCloseWrite   WatchMask = 0x8
	WatchCloseNoWrite WatchMask = 0x10
	WatchOpen         WatchMask = 0x20
	WatchMovedFrom    WatchMask = 0x40
	WatchMovedTo      WatchMask = 0x80
	WatchCreate       WatchMask = 0x100
	WatchDelete       WatchMask = 0x200
	WatchDeleteSelf   WatchMask = 0x400
	WatchMoveSelf     WatchMask = 0x800

	// WatchAll holds each event that Add takes.
	WatchAll WatchMask = 0xfff

	// WatchUnmount, WatchOverflow and WatchIgnored come without a request:
	// the file system is gone, events were lost, and the watch ended.
	WatchUnmount  WatchMask = 0x2000
	WatchOverflow WatchMask = 0x4000
	WatchIgnored  WatchMask = 0x8000

	// WatchNoFollow in the mask of Add watches a symbolic link itself.
	WatchNoFollow WatchMask = 0x02000000
	// WatchTree in the mask of Add watches every directory below path too. The
	// name of an event is then a path below it, with slashes. Only a system
	// whose Knows has WatchTree takes it.
	WatchTree WatchMask = 0x04000000
	// WatchIsDir says that the event is one of a directory.
	WatchIsDir WatchMask = 0x40000000
)

// ErrWatchLimit is the error of Add when the user or the process has no more
// watches.
var ErrWatchLimit = errors.New("the limit of watches is reached")

// errWatchGone is the error of a watch that is closed.
var errWatchGone = fmt.Errorf("the watch of files: %w", fs.ErrClosed)

// WatchPath returns the path p in the form that [FileWatch.Add] takes. It
// fails when the file is not one of the system, such as a file in memory.
func (inv *Invocation) WatchPath(p string) (string, error) {
	fsys, _, err := inv.Resolve(p)
	if err != nil {
		return "", err
	}
	if !vfs.IsOS(fsys) {
		return "", &fs.PathError{Op: "watch", Path: p, Err: unsupported}
	}
	abs := inv.Abs(p)
	if hostWindows {
		return vfs.HostMSYS().NativeBackslash(abs), nil
	}
	if strings.HasSuffix(p, "/") && !strings.HasSuffix(abs, "/") {
		// The slash makes the system follow a link to a directory.
		abs += "/"
	}
	return abs, nil
}

// OpenWatch starts a watch of files. It fails with an error that wraps
// errors.ErrUnsupported on a system that tells no changes of files.
func (inv *Invocation) OpenWatch() (FileWatch, error) {
	if inv.Host.Watcher == nil {
		return nil, fmt.Errorf("watching files: %w", unsupported)
	}
	return inv.Host.Watcher.OpenWatch()
}

// watchError returns the error err of the watch of path, with ErrWatchLimit
// for the errors of a limit.
func watchError(path string, err error, limits ...syscall.Errno) error {
	for _, l := range limits {
		if errors.Is(err, l) {
			err = fmt.Errorf("%w: %w", ErrWatchLimit, l)
			break
		}
	}
	return &fs.PathError{Op: "watch", Path: path, Err: err}
}
