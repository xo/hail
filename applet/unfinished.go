package applet

import (
	"io/fs"
	"os"
	"os/signal"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"syscall"

	"github.com/xo/hail/internal/sigdie"
	"github.com/xo/hail/vfs"
)

// This file holds the files that an applet did not finish, which a signal
// removes when the applet is a process of its own (W318). In the shell, a
// signal ends the context of the applet, and the applet removes them itself.

// endSignals are the signals that remove the files that are not finished.
var endSignals = []syscall.Signal{SIGHUP, SIGINT, syscall.SIGTERM}

// unfinished is the list of the files that a process did not finish. A nil
// list keeps nothing, as for an applet in the shell.
//
// A signal takes mu and does not release it, so that the applet cannot go on
// past a call that changes the list while the process ends.
type unfinished struct {
	// dying is true after a signal that ends the process.
	dying atomic.Bool

	mu    sync.Mutex
	files map[*unfinishedFile]struct{}
	// watched counts the calls of WatchSignals that take each signal. The
	// applet acts on such a signal itself.
	watched map[syscall.Signal]int
	// watching is true after the first file, and caught then gets the
	// signals. It is nil when the process ignores all of them.
	watching bool
	caught   chan os.Signal
}

// mark goes through the channel of the signals after the signals that came
// before it. The watcher closes it.
type mark chan struct{}

func (mark) Signal() {}

func (mark) String() string { return "mark" }

// unfinishedFile is one file of the list.
type unfinishedFile struct {
	fsys fs.FS
	name string
	// sigs are the signals that remove the file.
	sigs []syscall.Signal
}

// newUnfinished returns the list of a whole process, or nil on a system that
// has no signals.
func newUnfinished() *unfinished {
	switch runtime.GOOS {
	case "js", "wasip1", "wasip2":
		return nil
	}
	return &unfinished{}
}

// OpenUnfinished opens the file at the path p as [Invocation.OpenFile] does,
// for an applet that removes the file unless its work ends well: a temporary
// file, or an output that is worth nothing in part. When the applet is a
// process of its own, SIGHUP, SIGINT and SIGTERM then remove the file before
// they end the process. sigs gives other signals in place of these three,
// for an applet whose reference removes the file after some of them only.
//
// The applet calls done when a signal must no longer remove the file. The
// first call counts, and a call after the applet removed the file is right
// too. The applet calls done:
//   - After the rename of a temporary file, and before the message about a
//     rename that failed.
//   - Before it removes the input of a file that is complete.
//   - Before it changes a file of the user that only this file can restore.
//
// done does not return when a signal is ending the process, so the applet
// never removes an input whose output is gone. A signal that the process
// ignores, or that the applet takes through [Invocation.WatchSignals],
// removes nothing. A file that is not a regular file stays.
func (inv *Invocation) OpenUnfinished(p string, flag int, perm fs.FileMode, sigs ...syscall.Signal) (f vfs.File, done func(), err error) {
	if inv.unfinished == nil {
		f, err := inv.OpenFile(p, flag, perm)
		return f, func() {}, err
	}
	fsys, name, err := inv.Resolve(p)
	if err != nil {
		return nil, func() {}, err
	}
	return inv.unfinished.open(fsys, name, sigs, func() (vfs.File, error) {
		return inv.OpenFile(p, flag|vfs.O_SHARE_DELETE, perm)
	})
}

// OpenUnfinishedIn does what [Invocation.OpenUnfinished] does for the file
// name of the file system fsys, which [Invocation.Resolve] gave. It does not
// take the umask from perm.
func (inv *Invocation) OpenUnfinishedIn(fsys fs.FS, name string, flag int, perm fs.FileMode) (f vfs.File, done func(), err error) {
	if inv.unfinished == nil {
		f, err := vfs.OpenFile(fsys, name, flag, perm)
		return f, func() {}, err
	}
	return inv.unfinished.open(fsys, name, nil, func() (vfs.File, error) {
		return vfs.OpenFile(fsys, name, flag|vfs.O_SHARE_DELETE, perm)
	})
}

// open runs create, which opens the file name of fsys, and puts the file on
// the list. A signal waits until both are done.
func (u *unfinished) open(fsys fs.FS, name string, sigs []syscall.Signal, create func() (vfs.File, error)) (vfs.File, func(), error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.watch()
	f, err := create()
	if err != nil {
		return nil, func() {}, err
	}
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
		return f, func() {}, nil
	}
	if len(sigs) == 0 {
		sigs = endSignals
	}
	return f, u.add(&unfinishedFile{fsys: fsys, name: name, sigs: sigs}), nil
}

// add puts f on the list, and returns the function that takes it off. The
// caller holds mu.
func (u *unfinished) add(f *unfinishedFile) (done func()) {
	if u.files == nil {
		u.files = map[*unfinishedFile]struct{}{}
	}
	u.files[f] = struct{}{}
	return func() {
		u.mu.Lock()
		defer u.mu.Unlock()
		delete(u.files, f)
	}
}

// LinkUnfinishedIn makes newname a new name of the file oldname of fsys, as
// [vfs.Link] does, for an applet that renames newname over another file. A
// signal removes the new name until the applet calls done, as
// [Invocation.OpenUnfinished] says.
func (inv *Invocation) LinkUnfinishedIn(fsys fs.FS, oldname, newname string) (done func(), err error) {
	u := inv.unfinished
	if u == nil {
		return func() {}, vfs.Link(fsys, oldname, newname) //nolint:wrapcheck // as vfs.Link
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	u.watch()
	if err := vfs.Link(fsys, oldname, newname); err != nil {
		return func() {}, err //nolint:wrapcheck // as above
	}
	return u.add(&unfinishedFile{fsys: fsys, name: newname, sigs: endSignals}), nil
}

// watch starts to catch the signals at the first file, so that an applet
// without such a file keeps the default action and starts no goroutine. The
// caller holds mu.
//
// With SIGPIPE caught, a write to a pipe with no reader fails, and the
// applet removes its files and ends by SIGPIPE, as it does in the shell.
// Without that, the runtime ends the process in the write.
func (u *unfinished) watch() {
	if u.watching {
		return
	}
	u.watching = true
	var sigs []os.Signal
	for _, sig := range append([]syscall.Signal{SIGPIPE}, endSignals...) {
		if !sigdie.Ignored(sig) {
			sigs = append(sigs, sig)
		}
	}
	if len(sigs) == 0 {
		// Notify without a signal catches all of them.
		return
	}
	ch := make(chan os.Signal, 8)
	u.caught = ch
	signal.Notify(ch, sigs...)
	Go(func() {
		for s := range ch {
			switch sig := s.(type) {
			case mark:
				close(sig)
			case syscall.Signal:
				if sig != SIGPIPE {
					u.end(sig)
				}
			}
		}
	})
}

// end removes the files that the signal sig removes, and ends the process by
// sig. It returns only when the applet takes sig itself. A second signal
// waits in the channel, and changes nothing.
func (u *unfinished) end(sig syscall.Signal) {
	u.mu.Lock()
	if u.watched[sig] > 0 {
		u.mu.Unlock()
		return
	}
	u.dying.Store(true)
	for f := range u.files {
		if slices.Contains(f.sigs, sig) {
			_ = vfs.Remove(f.fsys, f.name)
		}
	}
	sigdie.Reraise(int(sig))
}

// take notes that the applet takes the signals sigs itself, until it calls
// release.
func (u *unfinished) take(sigs []syscall.Signal) (release func()) {
	if u == nil {
		return func() {}
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.watched == nil {
		u.watched = map[syscall.Signal]int{}
	}
	for _, sig := range sigs {
		u.watched[sig]++
	}
	return func() { u.release(sigs) }
}

// release ends take. The applet got the signals that came before, so the
// watcher sees them first, while they still belong to the applet.
func (u *unfinished) release(sigs []syscall.Signal) {
	u.mu.Lock()
	ch := u.caught
	u.mu.Unlock()
	if ch != nil {
		m := make(mark)
		ch <- m
		<-m
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	for _, sig := range sigs {
		u.watched[sig]--
	}
}

// settle does not return when a signal is ending the process. An applet that
// goes on while the signal removes its files can fail to open one of them,
// and must not report that.
func (u *unfinished) settle() {
	if u != nil && u.dying.Load() {
		select {}
	}
}
