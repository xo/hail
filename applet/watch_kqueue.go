//go:build darwin || freebsd || netbsd || openbsd || dragonfly

package applet

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// hostWatcher returns the watcher of kqueue.
func hostWatcher() Watcher {
	return kqueueWatcher{}
}

// kqueueWatcher opens watches of kqueue.
type kqueueWatcher struct{}

// watchNotes holds the notes of a file that every system with kqueue has.
const watchNotes = unix.NOTE_WRITE | unix.NOTE_EXTEND | unix.NOTE_ATTRIB | unix.NOTE_LINK |
	unix.NOTE_DELETE | unix.NOTE_RENAME | unix.NOTE_REVOKE

// watchSettle is how long a wait collects more notes after a directory
// changed, so that a move between two directories comes as one.
const watchSettle = 2 * time.Millisecond

// OpenWatch opens a kqueue.
func (kqueueWatcher) OpenWatch() (FileWatch, error) {
	// The lock keeps the kqueue out of a child that starts before the flag is
	// set.
	syscall.ForkLock.RLock()
	kq, err := unix.Kqueue()
	if err == nil {
		unix.CloseOnExec(kq)
	}
	syscall.ForkLock.RUnlock()
	if err != nil {
		return nil, fmt.Errorf("kqueue: %w", err)
	}
	w, err := newWatchWaker()
	if err != nil {
		_ = unix.Close(kq)
		return nil, err
	}
	k := &kqueueWatch{kq: kq, waker: w, watches: map[int]*kqueueFile{}, nodes: map[int]*kqueueNode{}}
	var ev [1]unix.Kevent_t
	unix.SetKevent(&ev[0], w.r, unix.EVFILT_READ, unix.EV_ADD)
	if _, err := unix.Kevent(kq, ev[:], nil, nil); err != nil {
		_ = k.Close()
		return nil, fmt.Errorf("kevent: %w", err)
	}
	return k, nil
}

// kqueueWatch holds the watched files of one kqueue. kqueue watches open
// files, and says of a directory only that it changed. So a watch of a
// directory opens each entry, and compares the lists of the entries.
type kqueueWatch struct {
	kq    int
	waker *watchWaker

	// waiting is held by Wait, so that Close closes no descriptor in use.
	waiting sync.Mutex

	mu      sync.Mutex
	last    int
	cookie  uint32
	watches map[int]*kqueueFile
	// nodes holds the open files, by their descriptors.
	nodes map[int]*kqueueNode
	// ready holds the events that no Wait took yet.
	ready  []WatchEvent
	closed bool
}

// kqueueFile is one watched file.
type kqueueFile struct {
	id int
	// path is the name of the file, which a scan reads.
	path string
	mask WatchMask
	self *kqueueNode
	// gone is WatchDeleteSelf or WatchUnmount when the file is gone.
	gone WatchMask
	// entries holds the entries of a directory by their names. An entry that
	// hail cannot open has a node without a descriptor.
	entries map[string]*kqueueNode
}

// kqueueNode is an open file: a watched one, or an entry of a watched
// directory.
type kqueueNode struct {
	watch *kqueueFile
	name  string
	fd    int
	dirEntry
}

func (w *kqueueWatch) Knows() WatchMask {
	return WatchAll&^(WatchAccess|WatchOpen|WatchCloseWrite|WatchCloseNoWrite) | watchMoreKnown
}

// openNode opens the file path, and asks for its notes. With WatchNoFollow in
// mask it opens a symbolic link and not its target.
func (w *kqueueWatch) openNode(path string, n *kqueueNode, mask WatchMask, entry bool) error {
	flags := watchOpenFlags | unix.O_CLOEXEC
	if mask&WatchNoFollow != 0 {
		flags |= watchOpenLink
	}
	fd, err := unix.Open(path, flags, 0)
	if err != nil {
		return err
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		_ = unix.Close(fd)
		return err
	}
	n.fd, n.key, n.dir = fd, statKey(&st), st.Mode&unix.S_IFMT == unix.S_IFDIR
	w.nodes[fd] = n
	if err := w.notes(n, mask, entry); err != nil {
		w.closeNode(n)
		return err
	}
	return nil
}

// notes asks for the notes of the open file n. Those that only FreeBSD has come
// for a file that is not a directory, because a scan of hail itself opens and
// reads each directory.
func (w *kqueueWatch) notes(n *kqueueNode, mask WatchMask, entry bool) error {
	var ev [1]unix.Kevent_t
	unix.SetKevent(&ev[0], n.fd, unix.EVFILT_VNODE, unix.EV_ADD|unix.EV_CLEAR)
	ev[0].Fflags = watchNotes | watchMoreNotes(mask)
	if n.dir {
		ev[0].Fflags = watchNotes
		if entry {
			// A change inside a directory in a watched one is no event.
			ev[0].Fflags &^= unix.NOTE_WRITE | unix.NOTE_EXTEND | unix.NOTE_LINK
		}
	}
	_, err := unix.Kevent(w.kq, ev[:], nil, nil)
	return err
}

// closeNode closes the file of n.
func (w *kqueueWatch) closeNode(n *kqueueNode) {
	if n.fd >= 0 {
		delete(w.nodes, n.fd)
		_ = unix.Close(n.fd)
		n.fd = -1
	}
}

func (w *kqueueWatch) Add(path string, mask WatchMask) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return -1, errWatchGone
	}
	if mask&WatchNoFollow != 0 {
		var st unix.Stat_t
		if err := unix.Lstat(path, &st); err != nil {
			return -1, watchError(path, err)
		}
		if st.Mode&unix.S_IFMT == unix.S_IFLNK && watchOpenLink == 0 {
			return -1, watchError(path, fmt.Errorf("a symbolic link itself: %w", unsupported))
		}
	}
	f := &kqueueFile{path: path, mask: mask, self: &kqueueNode{fd: -1}}
	f.self.watch = f
	if err := w.openNode(path, f.self, mask, false); err != nil {
		return -1, watchError(path, err, syscall.EMFILE, syscall.ENFILE, syscall.ENOMEM)
	}
	for id, o := range w.watches {
		if o.self.key == f.self.key {
			w.closeNode(f.self)
			o.mask = mask
			_ = w.notes(o.self, mask, false)
			for _, e := range o.entries {
				if e.fd >= 0 {
					_ = w.notes(e, mask, true)
				}
			}
			return id, nil
		}
	}
	w.last++
	f.id = w.last
	w.watches[f.id] = f
	if f.self.dir {
		f.entries = map[string]*kqueueNode{}
		now, err := w.list(f)
		if err == nil {
			for _, name := range slices.Sorted(maps.Keys(now)) {
				if _, err = w.enter(f, name, now[name]); err != nil {
					break
				}
			}
		}
		if err != nil {
			w.drop(f)
			return -1, watchError(path, err, syscall.EMFILE, syscall.ENFILE, syscall.ENOMEM)
		}
	}
	return f.id, nil
}

// list reads the entries of the watched directory f. It fails with
// fs.ErrNotExist when another file has the path of f now.
func (w *kqueueWatch) list(f *kqueueFile) (map[string]dirEntry, error) {
	d, err := os.Open(f.path)
	if err != nil {
		return nil, err
	}
	var st unix.Stat_t
	if err := unix.Fstat(int(d.Fd()), &st); err != nil || statKey(&st) != f.self.key {
		_ = d.Close()
		return nil, fs.ErrNotExist
	}
	names, err := d.Readdirnames(-1)
	_ = d.Close()
	if err != nil {
		return nil, err
	}
	now := make(map[string]dirEntry, len(names))
	for _, name := range names {
		var st unix.Stat_t
		if unix.Lstat(filepath.Join(f.path, name), &st) != nil {
			// The entry is gone again.
			continue
		}
		now[name] = dirEntry{key: statKey(&st), dir: st.Mode&unix.S_IFMT == unix.S_IFDIR}
	}
	return now, nil
}

// enter adds the entry name of the directory f. It opens only a regular file
// and a directory, because to open a device or a FIFO can act on it. It fails
// only when the process or the system has no more descriptors.
func (w *kqueueWatch) enter(f *kqueueFile, name string, e dirEntry) (*kqueueNode, error) {
	n := &kqueueNode{watch: f, name: name, fd: -1, dirEntry: e}
	f.entries[name] = n
	path := filepath.Join(f.path, name)
	var st unix.Stat_t
	if unix.Lstat(path, &st) != nil {
		return n, nil
	}
	if t := st.Mode & unix.S_IFMT; t != unix.S_IFREG && t != unix.S_IFDIR {
		return n, nil
	}
	err := w.openNode(path, n, f.mask&^WatchNoFollow, true)
	if errors.Is(err, syscall.EMFILE) || errors.Is(err, syscall.ENFILE) || errors.Is(err, syscall.ENOMEM) {
		return n, err
	}
	if n.key != e.key {
		// Another file took the name. The next scan finds it.
		w.closeNode(n)
		n.dirEntry = e
	}
	return n, nil
}

// drop ends the watch f and closes its files.
func (w *kqueueWatch) drop(f *kqueueFile) {
	w.closeNode(f.self)
	for _, n := range f.entries {
		w.closeNode(n)
	}
	delete(w.watches, f.id)
}

func (w *kqueueWatch) Moved(id int, path string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if f, ok := w.watches[id]; ok {
		f.path = path
	}
}

func (w *kqueueWatch) Remove(id int) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	f, ok := w.watches[id]
	if !ok {
		return syscall.EINVAL
	}
	w.drop(f)
	w.ready = append(w.ready, WatchEvent{ID: id, Mask: WatchIgnored})
	w.waker.wake()
	return nil
}

func (w *kqueueWatch) Wait(ctx context.Context) ([]WatchEvent, error) {
	stop := context.AfterFunc(ctx, w.waker.wake)
	defer stop()
	w.waiting.Lock()
	defer w.waiting.Unlock()
	buf := make([]unix.Kevent_t, 64)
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
		n, err := unix.Kevent(w.kq, nil, buf, nil)
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("waiting for the events of kqueue: %w", err)
		}
		w.act(buf[:n])
	}
}

// act turns the notes of kqueue into events.
func (w *kqueueWatch) act(evs []unix.Kevent_t) {
	w.mu.Lock()
	defer w.mu.Unlock()
	changed := map[int]bool{}
	w.take(evs, changed)
	if len(changed) > 0 {
		more := make([]unix.Kevent_t, 64)
		ts := unix.NsecToTimespec(int64(watchSettle))
		if n, err := unix.Kevent(w.kq, nil, more, &ts); err == nil {
			w.take(more[:n], changed)
		}
		w.scan(changed)
	}
	// A watched file that is gone ends its watch after the events of its
	// entries.
	for _, id := range slices.Sorted(maps.Keys(w.watches)) {
		f := w.watches[id]
		if f.gone != 0 {
			w.push(f, f.gone, "", f.self.dir)
			w.ready = append(w.ready, WatchEvent{ID: id, Mask: WatchIgnored})
			w.drop(f)
		}
	}
}

// take reads the notes evs, and adds the directories that changed to changed.
func (w *kqueueWatch) take(evs []unix.Kevent_t, changed map[int]bool) {
	for i := range evs {
		fd, notes := int(evs[i].Ident), uint32(evs[i].Fflags)
		if fd == w.waker.r {
			w.waker.drain()
			continue
		}
		n, ok := w.nodes[fd]
		if !ok {
			continue
		}
		f := n.watch
		self := n == f.self
		if notes&unix.NOTE_ATTRIB != 0 || notes&unix.NOTE_LINK != 0 && !n.dir {
			w.push(f, WatchAttrib, n.name, n.dir)
		}
		if n.dir {
			if self && notes&(unix.NOTE_WRITE|unix.NOTE_EXTEND|unix.NOTE_LINK) != 0 {
				changed[f.id] = true
			}
		} else {
			for _, m := range watchMoreEvents(notes, true) {
				w.push(f, m, n.name, false)
			}
			if notes&(unix.NOTE_WRITE|unix.NOTE_EXTEND|watchTruncate) != 0 {
				w.push(f, WatchModify, n.name, false)
			}
			for _, m := range watchMoreEvents(notes, false) {
				w.push(f, m, n.name, false)
			}
		}
		switch {
		case !self:
			// The scan of the directory finds a delete and a rename. The
			// directory gives a note of its own for them.
			n.renamed = n.renamed || notes&unix.NOTE_RENAME != 0
		case notes&unix.NOTE_REVOKE != 0:
			f.gone = WatchUnmount
			w.closeNode(n)
		case notes&unix.NOTE_DELETE != 0:
			var st unix.Stat_t
			if !n.dir && unix.Fstat(n.fd, &st) == nil && st.Nlink > 0 {
				// The file has other names, and only one of them is gone.
				w.push(f, WatchAttrib, "", false)
				break
			}
			if n.dir {
				changed[f.id] = true
			}
			f.gone = WatchDeleteSelf
			w.closeNode(n)
		case notes&unix.NOTE_RENAME != 0:
			w.push(f, WatchMoveSelf, "", n.dir)
		}
	}
}

// push adds an event of the watched file f when its mask asks for it.
func (w *kqueueWatch) push(f *kqueueFile, mask WatchMask, name string, dir bool) {
	if mask&(f.mask|WatchUnmount) == 0 {
		return
	}
	if dir {
		mask |= WatchIsDir
	}
	w.ready = append(w.ready, WatchEvent{ID: f.id, Mask: mask, Name: name})
}

// scan compares the directories changed with their last lists.
func (w *kqueueWatch) scan(changed map[int]bool) {
	var lists []dirLists
	for _, id := range slices.Sorted(maps.Keys(changed)) {
		f, ok := w.watches[id]
		if !ok {
			continue
		}
		now, err := w.list(f)
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				// The entries are not known any more.
				w.ready = append(w.ready, WatchEvent{ID: -1, Mask: WatchOverflow})
				continue
			}
			if f.gone == 0 {
				// The directory has another path now, and keeps its entries.
				continue
			}
			now = nil
		}
		old := make(map[string]dirEntry, len(f.entries))
		for name, n := range f.entries {
			e := n.dirEntry
			var st unix.Stat_t
			if e.renamed && unix.Fstat(n.fd, &st) == nil && st.Nlink == 0 {
				// The note of an earlier rename came late, as on OpenBSD. A
				// file without a name is deleted, and not moved away.
				e.renamed = false
			}
			old[name] = e
		}
		lists = append(lists, dirLists{id: id, old: old, now: now})
	}
	open := map[dirPlace]*kqueueNode{}
	events := diffDirs(lists, &w.cookie, func(from, to dirPlace) {
		// The open file of an entry that moved goes with it, so that no event
		// of the file is lost.
		f := w.watches[lists[from.list].id]
		open[to] = f.entries[from.name]
		delete(f.entries, from.name)
	})
	lost := false
	for i, l := range lists {
		f := w.watches[l.id]
		for name, n := range f.entries {
			if e, ok := l.now[name]; !ok || e.key != n.key || open[dirPlace{i, name}] != nil {
				w.closeNode(n)
				delete(f.entries, name)
			}
		}
		for _, name := range slices.Sorted(maps.Keys(l.now)) {
			if n := open[dirPlace{i, name}]; n != nil {
				n.watch, n.name, n.renamed = f, name, false
				f.entries[name] = n
			} else if f.entries[name] == nil {
				if _, err := w.enter(f, name, l.now[name]); err != nil {
					lost = true
				}
			}
		}
	}
	for _, ev := range events {
		if f := w.watches[ev.ID]; ev.Mask&f.mask&WatchAll != 0 {
			w.ready = append(w.ready, ev)
		}
	}
	if lost {
		// The process has no descriptor for a new entry, so its changes are
		// lost.
		w.ready = append(w.ready, WatchEvent{ID: -1, Mask: WatchOverflow})
	}
}

func (w *kqueueWatch) Close() error {
	w.mu.Lock()
	closed := w.closed
	w.closed = true
	w.mu.Unlock()
	if closed {
		return nil
	}
	w.waker.wake()
	w.waiting.Lock()
	defer w.waiting.Unlock()
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, f := range w.watches {
		w.drop(f)
	}
	w.waker.close()
	return unix.Close(w.kq)
}
