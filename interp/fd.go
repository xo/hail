package interp

// This file follows src/openfiles.rs of brush-core: the table of file
// descriptors of the shell (D7).

import (
	"cmp"
	"errors"
	"io"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/xo/hail/proc"
	"github.com/xo/hail/vfs"
)

// errBadFd is the error of a descriptor that is not open, or not open for
// the access that a command asks.
var errBadFd = syscall.EBADF

// openFile is a file that one or more descriptors of a table refer to. Two
// descriptors that a duplication made share one openFile, and so share its
// offset, as they do in bash.
type openFile struct {
	// r reads the file. It is nil when the file is not open to read.
	r io.Reader
	// w writes the file. It is nil when the file is not open to write.
	w io.Writer
	// f is the file as a real descriptor of the process, or nil. A child
	// gets f as it is. A file without f goes to a child through a pipe.
	f *os.File
	// screen is the screen of the terminal of Windows when the file is open to
	// read and to write, and nil otherwise. f is then the keys, because
	// Windows has one handle for each (W329). A child gets the keys as its
	// standard input, and the screen as any other descriptor.
	screen *os.File
	// c closes the file when the last descriptor that refers to it goes
	// away. It is nil for a file that the shell does not own, such as the
	// standard output that the caller of the shell gave.
	c io.Closer

	refs atomic.Int32
}

// newOpenFile returns an openFile with one reference. Each of r, w, f and c
// can be nil. A reader that is not a real descriptor takes a lock for each
// read, as the goroutines of subshells, and the copies to their children,
// can read one file at once.
func newOpenFile(r io.Reader, w io.Writer, f *os.File, c io.Closer) *openFile {
	switch rr := r.(type) {
	case nil, *docFile:
	case *os.File:
		r = fileReader{f: rr}
	default:
		r = &lockedReader{r: r}
	}
	if osf, ok := w.(*os.File); ok {
		w = fileWriter{f: osf}
	}
	of := &openFile{r: r, w: w, f: f, c: c}
	of.refs.Store(1)
	return of
}

// fileOf returns an openFile for f, which the shell owns and closes. read
// and write give the access of f.
func fileOf(f *os.File, read, write bool) *openFile {
	of := newOpenFile(nil, nil, f, f)
	if read {
		of.r = fileReader{f: f}
	}
	if write {
		of.w = fileWriter{f: f}
	}
	return of
}

// ttyFile returns an openFile for t, the terminal of Windows, which the
// shell owns and closes.
func ttyFile(t *vfs.TTY) *openFile {
	in, out := t.In(), t.Out()
	of := newOpenFile(nil, nil, cmp.Or(in, out), t)
	if in != nil {
		of.r = &lockedReader{r: t}
		of.screen = out
	}
	if out != nil {
		of.w = fileWriter{f: out}
	}
	return of
}

// childFile returns the file that a child gets for f as its descriptor fd,
// or nil when f is not a real descriptor.
func (f *openFile) childFile(fd int) *os.File {
	if fd != 0 && f.screen != nil {
		return f.screen
	}
	return f.f
}

// fileReader reads a file, and reads again after EINTR. Under TinyGo, a
// read can fail with EINTR when a signal comes, where the runtime of Go
// reads again.
type fileReader struct {
	f *os.File
}

// Read reads from the file.
func (r fileReader) Read(p []byte) (int, error) {
	for {
		n, err := r.f.Read(p)
		if n == 0 && errors.Is(err, syscall.EINTR) {
			continue
		}
		return n, err
	}
}

// fileWriter writes all of the data to a file. Under TinyGo, a write to a
// pipe can stop short with no error, or fail with EINTR, when a signal
// comes. The runtime of Go writes on in both cases, and so does
// fileWriter.
type fileWriter struct {
	f *os.File
}

// pipeWrites counts the writes of fileWriter that run now, and brokenPipeAt
// holds the time of the last one that failed with EPIPE, in nanoseconds
// from the start of hail, or 0. Such a write raises SIGPIPE in the process
// of hail, which then is no signal from another process (sigHub.ownPipe).
var (
	pipeWrites   atomic.Int32
	brokenPipeAt atomic.Int64
	procStart    = time.Now()
)

// recentBrokenPipe reports whether a write of fileWriter failed with EPIPE
// in the last second.
func recentBrokenPipe() bool {
	t := brokenPipeAt.Load()
	return t != 0 && time.Duration(int64(time.Since(procStart))-t) < time.Second
}

// ownWrite runs write, a write of hail to a pipe that is not a builtin's,
// such as the pipe of a keeper. It records a failure with EPIPE as
// fileWriter does, so that the SIGPIPE that the write raised does not count
// as a signal from another process (sigHub.ownPipe).
func ownWrite(write func() error) error {
	pipeWrites.Add(1)
	defer pipeWrites.Add(-1)
	err := write()
	if errors.Is(err, syscall.EPIPE) {
		brokenPipeAt.Store(max(1, int64(time.Since(procStart))))
	}
	return err
}

// Write writes p to the file.
func (w fileWriter) Write(p []byte) (int, error) {
	pipeWrites.Add(1)
	defer pipeWrites.Add(-1)
	n := 0
	for n < len(p) {
		m, err := w.f.Write(p[n:])
		n += m
		switch {
		case err != nil && errors.Is(err, syscall.EINTR):
		case err != nil:
			if errors.Is(err, syscall.EPIPE) {
				brokenPipeAt.Store(max(1, int64(time.Since(procStart))))
			}
			return n, err
		case m == 0:
			return n, io.ErrShortWrite
		}
	}
	return n, nil
}

// lockedReader is a reader that takes a lock for each read.
type lockedReader struct {
	mu sync.Mutex
	r  io.Reader
}

// Read reads from the reader under the lock.
func (l *lockedReader) Read(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.r.Read(p)
}

// Len returns the number of bytes left to read, or -1 when the reader does
// not know it.
func (l *lockedReader) Len() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	if lr, ok := l.r.(interface{ Len() int }); ok {
		return lr.Len()
	}
	return -1
}

// docFile is the file of a here-document or a here-string. The shell reads
// it from memory until a child gets it. The bytes that are left then go into
// a pipe, and from then on the shell and each child read that pipe. So a
// child that reads part of the text leaves the rest for the next reader, as
// with the pipe that bash makes for a here-document.
type docFile struct {
	mu sync.Mutex
	r  *strings.Reader
	// pipe is the read end of the pipe, or nil before a child got the file.
	pipe *os.File
}

// docPipeSync is the most bytes that file writes to the pipe itself. A pipe
// of every system holds at least this many. A longer text goes into the pipe
// from a goroutine.
const docPipeSync = 4096

// Read reads from memory, or from the pipe once a child got the file.
func (d *docFile) Read(p []byte) (int, error) {
	d.mu.Lock()
	if d.pipe == nil {
		defer d.mu.Unlock()
		return d.r.Read(p)
	}
	pipe := d.pipe
	d.mu.Unlock()
	return fileReader{f: pipe}.Read(p)
}

// Len returns the number of bytes left to read, or -1 once the text is in
// the pipe.
func (d *docFile) Len() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.pipe != nil {
		return -1
	}
	return d.r.Len()
}

// file returns the read end of the pipe for a child. The first call makes
// the pipe and moves the bytes that are left into it.
func (d *docFile) file() (*os.File, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.pipe != nil {
		return d.pipe, nil
	}
	r, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	rest := make([]byte, d.r.Len())
	_, _ = io.ReadFull(d.r, rest)
	d.pipe = r
	if len(rest) <= docPipeSync {
		_, _ = fileWriter{f: w}.Write(rest)
		_ = w.Close()
		return r, nil
	}
	// The write ends when the readers took the text, or fails when Close
	// closed the read end.
	go func() {
		_, _ = fileWriter{f: w}.Write(rest)
		_ = w.Close()
	}()
	return r, nil
}

// Close closes the pipe, if a child got the file.
func (d *docFile) Close() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.pipe == nil {
		return nil
	}
	return d.pipe.Close()
}

// hold adds a reference to f.
func (f *openFile) hold() *openFile {
	f.refs.Add(1)
	return f
}

// release drops a reference to f, and closes the file when it was the last.
func (f *openFile) release() {
	if f.refs.Add(-1) == 0 && f.c != nil {
		_ = f.c.Close()
	}
}

// fdTable maps the descriptors of a shell to open files. A redirection
// changes the table and nothing else. hail never calls dup2 on its own
// descriptors (D7). The table makes real descriptors only for a child, in
// childFiles.
//
// A table belongs to one shell state, and so to one goroutine. A subshell
// gets a copy of the table, whose entries share the open files.
type fdTable struct {
	fds map[int]*openFile
	// private holds the descriptors that a child does not get, as the
	// flag close-on-exec gives in bash. The descriptors of a coprocess are
	// private. A descriptor that a duplication makes is not.
	private map[int]bool
	// closed holds the descriptors that close closed in this table, open
	// or not, for snapshot.
	closed map[int]bool
}

// newFdTable returns an empty table.
func newFdTable() *fdTable {
	return &fdTable{fds: make(map[int]*openFile)}
}

// get returns the open file of fd, or nil.
func (t *fdTable) get(fd int) *openFile {
	return t.fds[fd]
}

// set makes fd refer to f, and takes over the reference that the caller
// holds on f. It drops the file that fd referred to before.
func (t *fdTable) set(fd int, f *openFile) {
	if old := t.fds[fd]; old != nil {
		old.release()
	}
	t.fds[fd] = f
	delete(t.private, fd)
}

// setPrivate sets fd as set does, and keeps it from a child.
func (t *fdTable) setPrivate(fd int, f *openFile) {
	t.set(fd, f)
	if t.private == nil {
		t.private = make(map[int]bool)
	}
	t.private[fd] = true
}

// free returns the highest descriptor from 63 down that is not open, as
// bash gives one to a process substitution or a coprocess, or -1.
func (t *fdTable) free() int {
	for fd := 63; fd > 9; fd-- {
		if t.fds[fd] == nil {
			return fd
		}
	}
	return -1
}

// freeBelow returns the highest descriptor below fd, and above 9, that is
// not open, or -1.
func (t *fdTable) freeBelow(fd int) int {
	for fd--; fd > 9; fd-- {
		if t.fds[fd] == nil {
			return fd
		}
	}
	return -1
}

// lowFree returns the lowest descriptor from base up that is not open, as
// fcntl F_DUPFD gives.
func (t *fdTable) lowFree(base int) int {
	fd := base
	for t.fds[fd] != nil {
		fd++
	}
	return fd
}

// dup makes fd refer to the file of from, as fd>&from does. It fails when
// from is not open.
func (t *fdTable) dup(fd, from int) error {
	f := t.fds[from]
	if f == nil {
		return errBadFd
	}
	if fd == from {
		return nil
	}
	t.set(fd, f.hold())
	return nil
}

// close closes fd. Closing a descriptor that is not open is not an error.
func (t *fdTable) close(fd int) {
	if f := t.fds[fd]; f != nil {
		f.release()
		delete(t.fds, fd)
	}
	delete(t.private, fd)
	if t.closed == nil {
		t.closed = make(map[int]bool)
	}
	t.closed[fd] = true
}

// clone returns a copy of the table, whose entries share the open files of
// t.
func (t *fdTable) clone() *fdTable {
	c := &fdTable{fds: make(map[int]*openFile, len(t.fds))}
	for fd, f := range t.fds {
		c.fds[fd] = f.hold()
	}
	if len(t.private) > 0 {
		c.private = maps.Clone(t.private)
	}
	return c
}

// snapshot returns the entries of the table, for keepChanges. A
// descriptor that a redirection closed has the entry nil, as it was not
// open before or as the redirection closed it.
func (t *fdTable) snapshot() map[int]*openFile {
	m := maps.Clone(t.fds)
	for fd := range t.closed {
		if _, ok := m[fd]; !ok {
			m[fd] = nil
		}
	}
	return m
}

// keepChanges gives t the changes that the body of a command made to c, the
// copy of t that the command ran with. before is the snapshot of c after
// the redirections of the command. A descriptor that the redirections
// changed goes back to its entry in t, as bash undoes a redirection. Any
// other change stays, as from exec 3>file or a coprocess in a function.
// A descriptor that a redirection closed is closed again after the
// command, as in bash, even when it was not open before: exec 8<file in
// { exec 8<file; } 8<&- does not stay.
func (t *fdTable) keepChanges(c *fdTable, before map[int]*openFile) {
	redirected := make(map[int]bool)
	for fd, f := range before {
		if f == nil || t.fds[fd] != f {
			redirected[fd] = true
		}
	}
	for fd := range t.fds {
		if _, ok := before[fd]; !ok {
			redirected[fd] = true
		}
	}
	for fd, f := range c.fds {
		if before[fd] == f || redirected[fd] {
			continue
		}
		if c.private[fd] {
			t.setPrivate(fd, f.hold())
		} else {
			t.set(fd, f.hold())
		}
	}
	for fd := range before {
		if _, ok := c.fds[fd]; !ok && !redirected[fd] {
			t.close(fd)
		}
	}
}

// releaseAll drops every entry of the table.
func (t *fdTable) releaseAll() {
	for fd, f := range t.fds {
		f.release()
		delete(t.fds, fd)
	}
	clear(t.private)
}

// releaseFiles drops each descriptor of the table that is a real
// descriptor of the process, as a job does once its one program got its
// own copies, so that the reader of a pipe sees its end when the program
// closes its copy.
func (t *fdTable) releaseFiles() {
	for fd, f := range t.fds {
		if f.f != nil {
			f.release()
			delete(t.fds, fd)
		}
	}
}

// reader returns the reader of fd.
func (t *fdTable) reader(fd int) (io.Reader, error) {
	f := t.fds[fd]
	if f == nil || f.r == nil {
		return nil, errBadFd
	}
	return f.r, nil
}

// writer returns a writer for fd. A write to a descriptor that is not open
// for writing fails with EBADF.
func (t *fdTable) writer(fd int) io.Writer {
	f := t.fds[fd]
	if f == nil || f.w == nil {
		return badWriter{}
	}
	return f.w
}

// badWriter is the writer of a descriptor that is not open to write.
type badWriter struct {
	closedFile
}

// Write fails with EBADF.
func (badWriter) Write([]byte) (int, error) {
	return 0, errBadFd
}

// childFiles returns the descriptors of the table as files for a child, as
// [proc.Attr.Files] takes them. A file that is not a real descriptor goes
// through a new pipe, with a goroutine that copies the data. The child
// gets the end of the pipe that it needs.
//
// The caller calls done after the child started, or failed to start, and
// then wait after the child ended. done closes the ends of the pipes that
// the child holds now. wait waits until the goroutines have copied all of
// the output of the child.
func (t *fdTable) childFiles() (files []*os.File, done, wait func(), err error) {
	return t.childFilesFrom(0)
}

// childFilesFrom is childFiles for the descriptors from first up alone.
// files[0] is the file of the descriptor first.
func (t *fdTable) childFilesFrom(first int) (files []*os.File, done, wait func(), err error) {
	n := first
	for fd := range t.fds {
		if !t.private[fd] {
			n = max(n, fd+1)
		}
	}
	if n == first {
		return nil, func() {}, func() {}, nil
	}
	files = make([]*os.File, n-first)
	var closeAfterStart, closeAfterWait []io.Closer
	var wg sync.WaitGroup
	cleanup := func() {
		for _, c := range closeAfterStart {
			_ = c.Close()
		}
		for _, c := range closeAfterWait {
			_ = c.Close()
		}
	}
	fds := make([]int, 0, len(t.fds))
	for fd := range t.fds {
		if fd >= first && !t.private[fd] {
			fds = append(fds, fd)
		}
	}
	slices.Sort(fds)
	// Descriptors that share an open file share one pipe, as they share
	// one file in the child.
	made := make(map[*openFile]*os.File)
	for _, fd := range fds {
		f := t.fds[fd]
		if p, ok := made[f]; ok {
			files[fd-first] = p
			continue
		}
		doc, isDoc := f.r.(*docFile)
		switch {
		case f.f != nil:
			files[fd-first] = f.childFile(fd)
		case isDoc:
			p, err := doc.file()
			if err != nil {
				cleanup()
				return nil, nil, nil, err
			}
			files[fd-first] = p
			made[f] = p
		case f.w != nil:
			r, w, err := proc.Pipe()
			if err != nil {
				cleanup()
				return nil, nil, nil, err
			}
			files[fd-first] = w
			made[f] = w
			closeAfterStart = append(closeAfterStart, w)
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, _ = io.Copy(f.w, r)
				_ = r.Close()
			}()
		case f.r != nil:
			r, w, err := os.Pipe()
			if err != nil {
				cleanup()
				return nil, nil, nil, err
			}
			files[fd-first] = r
			made[f] = r
			closeAfterStart = append(closeAfterStart, r)
			closeAfterWait = append(closeAfterWait, w)
			go func() {
				// The copy ends when the data ends, or when wait closes
				// w after the child ended.
				_, _ = io.Copy(w, f.r)
				_ = w.Close()
			}()
		}
	}
	done = func() {
		for _, c := range closeAfterStart {
			_ = c.Close()
		}
	}
	wait = func() {
		for _, c := range closeAfterWait {
			_ = c.Close()
		}
		wg.Wait()
	}
	return files, done, wait, nil
}
