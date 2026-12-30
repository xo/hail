package applet

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// hostWatcher returns the watcher of ReadDirectoryChangesW.
func hostWatcher() Watcher {
	return dirWatcher{}
}

// dirWatcher opens watches of ReadDirectoryChangesW.
type dirWatcher struct{}

// OpenWatch opens a completion port.
func (dirWatcher) OpenWatch() (FileWatch, error) {
	port, err := windows.CreateIoCompletionPort(windows.InvalidHandle, 0, 0, 1)
	if err != nil {
		return nil, fmt.Errorf("CreateIoCompletionPort: %w", err)
	}
	return &dirWatch{port: port, watches: map[int]*winWatched{}, dirs: map[string]*winDir{}, reads: map[uintptr]*winRead{}}, nil
}

// winBuffer is the size of the buffer of a read. A read of a directory on the
// network fails with a larger one.
const winBuffer = 64 * 1024

// The changes that the two reads of a directory ask for. The records do not
// say what changed in an entry, so the attributes have a read of their own.
const (
	winContent = windows.FILE_NOTIFY_CHANGE_FILE_NAME | windows.FILE_NOTIFY_CHANGE_DIR_NAME |
		windows.FILE_NOTIFY_CHANGE_SIZE | windows.FILE_NOTIFY_CHANGE_LAST_WRITE
	winAttributes = windows.FILE_NOTIFY_CHANGE_ATTRIBUTES | windows.FILE_NOTIFY_CHANGE_SECURITY
)

// dirWatch holds the watched files of one completion port. Windows tells the
// changes of the entries of a directory. So a watch of a file watches its
// directory, and takes the changes of its name.
type dirWatch struct {
	port windows.Handle

	// waiting is held by Wait, so that Close closes no port in use.
	waiting sync.Mutex

	mu      sync.Mutex
	last    int
	lastKey uintptr
	cookie  uint32
	watches map[int]*winWatched
	// dirs holds the open directories by their paths in lower case, so that
	// many watched files of one directory share its reads.
	dirs map[string]*winDir
	// reads holds the reads that the system still has, by their keys. The
	// system writes to their memory until they end.
	reads  map[uintptr]*winRead
	ready  []WatchEvent
	closed bool
}

// winWatched is one watched file.
type winWatched struct {
	id   int
	path string
	mask WatchMask
	// name is the name of a watched file in its directory, or "" for a watched
	// directory.
	name string
	dir  *winDir
}

// winDir is an open directory, whose changes go to each watch of it.
type winDir struct {
	key     string
	path    string
	reads   []*winRead
	watches []*winWatched
}

// winRead is a read of the changes of a directory.
type winRead struct {
	key uintptr
	// of is the directory of the read, or nil after the end of its watches.
	of     *winDir
	dir    windows.Handle
	filter uint32
	// attributes is true for the read of the attributes.
	attributes bool
	// tree is true for the changes of each directory below dir too. One read
	// of the tree leaves the directories in it free to move, which an open
	// directory does not.
	tree       bool
	overlapped windows.Overlapped
	// buf holds the records, which the system aligns to four bytes.
	buf [winBuffer / 4]uint32
}

func (w *dirWatch) Knows() WatchMask {
	return WatchTree | WatchModify | WatchAttrib | WatchMovedFrom | WatchMovedTo | WatchCreate | WatchDelete | WatchDeleteSelf | WatchMoveSelf
}

func (w *dirWatch) Add(path string, mask WatchMask) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return -1, errWatchGone
	}
	path = filepath.Clean(path)
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return -1, watchError(path, err)
	}
	attr, err := windows.GetFileAttributes(p)
	if err != nil {
		return -1, watchError(path, err)
	}
	if mask&WatchNoFollow != 0 && attr&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 && attr&windows.FILE_ATTRIBUTE_DIRECTORY != 0 {
		return -1, watchError(path, fmt.Errorf("a symbolic link itself: %w", unsupported))
	}
	for id, f := range w.watches {
		if strings.EqualFold(f.path, path) {
			f.mask = mask
			return id, nil
		}
	}
	w.last++
	f := &winWatched{id: w.last, path: path, mask: mask}
	dir := path
	if attr&windows.FILE_ATTRIBUTE_DIRECTORY == 0 {
		dir, f.name = filepath.Split(path)
	}
	tree := mask&WatchTree != 0 && f.name == ""
	key := strings.ToLower(filepath.Clean(dir))
	if tree {
		key += "|tree"
	}
	d := w.dirs[key]
	if d == nil {
		d = &winDir{key: key, path: dir}
		for _, r := range []*winRead{{filter: winContent}, {filter: winAttributes, attributes: true}} {
			r.of, r.tree = d, tree
			if err := w.open(dir, r); err != nil {
				w.closeDir(d)
				return -1, watchError(path, err)
			}
			d.reads = append(d.reads, r)
		}
		w.dirs[key] = d
	}
	f.dir = d
	d.watches = append(d.watches, f)
	w.watches[f.id] = f
	return f.id, nil
}

// open opens the directory dir for the read r, and starts it.
func (w *dirWatch) open(dir string, r *winRead) error {
	p, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return err
	}
	r.dir, err = windows.CreateFile(p, windows.FILE_LIST_DIRECTORY,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OVERLAPPED, 0)
	if err != nil {
		return err
	}
	w.lastKey++
	r.key = w.lastKey
	if _, err := windows.CreateIoCompletionPort(r.dir, w.port, r.key, 0); err != nil {
		_ = windows.CloseHandle(r.dir)
		return err
	}
	if err := w.start(r); err != nil {
		_ = windows.CloseHandle(r.dir)
		return err
	}
	return nil
}

// start asks for the next changes of the directory of r.
func (w *dirWatch) start(r *winRead) error {
	r.overlapped = windows.Overlapped{}
	err := windows.ReadDirectoryChanges(r.dir, (*byte)(unsafe.Pointer(&r.buf[0])), winBuffer, r.tree, r.filter, nil, &r.overlapped, 0)
	if err != nil && !errors.Is(err, windows.ERROR_IO_PENDING) {
		return err
	}
	w.reads[r.key] = r
	return nil
}

// drop ends the watch f, and the reads of its directory after its last watch.
func (w *dirWatch) drop(f *winWatched) {
	delete(w.watches, f.id)
	d := f.dir
	d.watches = slices.DeleteFunc(slices.Clone(d.watches), func(o *winWatched) bool { return o == f })
	if len(d.watches) == 0 {
		w.closeDir(d)
	}
}

// closeDir ends the reads of the directory d. They end when their handles
// close, and stay in w.reads until the port says so.
func (w *dirWatch) closeDir(d *winDir) {
	for _, r := range d.reads {
		r.of = nil
		_ = windows.CloseHandle(r.dir)
	}
	d.reads = nil
	delete(w.dirs, d.key)
}

func (w *dirWatch) Moved(id int, path string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if f, ok := w.watches[id]; ok {
		f.path = filepath.Clean(path)
		if f.name == "" {
			f.dir.path = f.path
		}
	}
}

func (w *dirWatch) Remove(id int) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	f, ok := w.watches[id]
	if !ok {
		return syscall.EINVAL
	}
	w.drop(f)
	w.ready = append(w.ready, WatchEvent{ID: id, Mask: WatchIgnored})
	w.wake()
	return nil
}

// wake ends a wait for the port. The key 0 names no read.
func (w *dirWatch) wake() {
	_ = windows.PostQueuedCompletionStatus(w.port, 0, 0, nil)
}

func (w *dirWatch) Wait(ctx context.Context) ([]WatchEvent, error) {
	stop := context.AfterFunc(ctx, func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		if !w.closed {
			w.wake()
		}
	})
	defer stop()
	w.waiting.Lock()
	defer w.waiting.Unlock()
	for {
		w.mu.Lock()
		ready, closed := w.ready, w.closed
		w.ready = nil
		w.mu.Unlock()
		if closed {
			return nil, errWatchGone
		}
		if len(ready) > 0 {
			return ready, nil
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var (
			n   uint32
			key uintptr
			o   *windows.Overlapped
		)
		err := windows.GetQueuedCompletionStatus(w.port, &n, &key, &o, math.MaxUint32)
		if err != nil && o == nil {
			return nil, fmt.Errorf("waiting for the changes of directories: %w", err)
		}
		if o != nil {
			w.take(key, n, err)
		}
	}
}

// take turns the end of the read key, with n bytes and the error err, into
// events.
func (w *dirWatch) take(key uintptr, n uint32, err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	r := w.reads[key]
	if r == nil {
		return
	}
	delete(w.reads, key)
	d := r.of
	if d == nil {
		// The watches of the directory ended.
		return
	}
	if err != nil && !errors.Is(err, windows.ERROR_NOTIFY_ENUM_DIR) {
		// The directory is gone, or its volume is.
		mask := WatchDeleteSelf
		if !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			mask = WatchUnmount
		}
		w.endDir(d, mask)
		return
	}
	if n == 0 {
		// The buffer was too small for the changes, which are lost.
		w.ready = append(w.ready, WatchEvent{ID: -1, Mask: WatchOverflow})
	} else {
		b := unsafe.Slice((*byte)(unsafe.Pointer(&r.buf[0])), min(int(n), winBuffer))
		list, err := decodeDirChanges(b)
		w.changes(d, r, list)
		if err != nil {
			w.ready = append(w.ready, WatchEvent{ID: -1, Mask: WatchOverflow})
		}
	}
	if r.of == nil {
		return
	}
	if err := w.start(r); err != nil {
		mask := WatchDeleteSelf
		if !errors.Is(err, windows.ERROR_ACCESS_DENIED) && !errors.Is(err, fs.ErrNotExist) {
			mask = WatchUnmount
		}
		w.endDir(d, mask)
	}
}

// endDir ends each watch of the directory d, which is gone.
func (w *dirWatch) endDir(d *winDir, mask WatchMask) {
	for _, f := range slices.Clone(d.watches) {
		w.end(f, mask)
	}
}

// end ends the watch f, whose file is gone.
func (w *dirWatch) end(f *winWatched, mask WatchMask) {
	if mask&(f.mask|WatchUnmount) != 0 {
		w.ready = append(w.ready, WatchEvent{ID: f.id, Mask: mask})
	}
	w.ready = append(w.ready, WatchEvent{ID: f.id, Mask: WatchIgnored})
	w.drop(f)
}

// changes adds the events of the records list of the read r of d.
func (w *dirWatch) changes(d *winDir, r *winRead, list []dirChange) {
	for _, c := range list {
		var mask WatchMask
		switch c.action {
		case fileActionAdded:
			mask = WatchCreate
		case fileActionRemoved:
			mask = WatchDelete
		case fileActionModified:
			mask = WatchModify
			if r.attributes {
				mask = WatchAttrib
			}
		case fileActionRenamedOld:
			// The new name is the next record.
			w.cookie++
			mask = WatchMovedFrom
		case fileActionRenamedNew:
			mask = WatchMovedTo
		default:
			continue
		}
		isDir := mask != WatchDelete && mask != WatchMovedFrom && isWinDir(filepath.Join(d.path, c.name))
		for _, f := range slices.Clone(d.watches) {
			w.change(f, c.name, mask, isDir)
		}
	}
}

// change gives the watch f the event mask of the entry name of its directory.
func (w *dirWatch) change(f *winWatched, name string, mask WatchMask, isDir bool) {
	if f.name != "" {
		if !strings.EqualFold(name, f.name) {
			return
		}
		switch mask {
		case WatchDelete:
			w.end(f, WatchDeleteSelf)
		case WatchMovedFrom:
			// Windows tells the changes of a name, so the watch does not
			// follow the file to its new name.
			w.end(f, WatchMoveSelf)
		case WatchModify, WatchAttrib:
			w.push(f, WatchEvent{ID: f.id, Mask: mask})
		}
		return
	}
	ev := WatchEvent{ID: f.id, Mask: mask, Name: filepath.ToSlash(name)}
	if mask&(WatchMovedFrom|WatchMovedTo) != 0 {
		ev.Cookie = w.cookie
	}
	if isDir {
		if mask == WatchModify {
			// A change inside a directory in a watched one is no event.
			return
		}
		ev.Mask |= WatchIsDir
	}
	w.push(f, ev)
}

// push adds the event ev of f when the mask of f asks for it.
func (w *dirWatch) push(f *winWatched, ev WatchEvent) {
	if ev.Mask&f.mask&WatchAll != 0 {
		w.ready = append(w.ready, ev)
	}
}

// isWinDir reports whether path is a directory.
func isWinDir(path string) bool {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return false
	}
	attr, err := windows.GetFileAttributes(p)
	return err == nil && attr&windows.FILE_ATTRIBUTE_DIRECTORY != 0
}

func (w *dirWatch) Close() error {
	w.mu.Lock()
	closed := w.closed
	w.closed = true
	w.mu.Unlock()
	if closed {
		return nil
	}
	w.wake()
	w.waiting.Lock()
	defer w.waiting.Unlock()
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, f := range w.watches {
		w.drop(f)
	}
	// The system writes to the memory of a read until the read ends. The bound
	// holds even when an end never comes.
	for range 1000 {
		if len(w.reads) == 0 {
			break
		}
		var (
			n   uint32
			key uintptr
			o   *windows.Overlapped
		)
		if err := windows.GetQueuedCompletionStatus(w.port, &n, &key, &o, 1000); err != nil && o == nil {
			break
		}
		delete(w.reads, key)
	}
	return windows.CloseHandle(w.port)
}
