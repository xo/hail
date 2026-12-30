package vfs

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"strings"
	"sync"
	"syscall"
	"time"
)

// This file gives the os backend the name /dev/tty on Windows, where the
// terminal of a process is its console (W329). A console has two files: one
// for the keys, CONIN$, and one for the screen, CONOUT$. tty_windows.go opens
// them. The rest has no build constraint, so that its tests run on every
// system. It is part of the os backend. See os.go.

// IsWindowsDevice reports whether the absolute path of the shell p names a
// device that the os backend gives on Windows under its name of Unix:
// /dev/null or /dev/tty. Such a path does not name a file under the root of
// the shell.
func IsWindowsDevice(p string) bool {
	return p == devNull || p == devTTY
}

// The names of the devices of [IsWindowsDevice].
const (
	devNull = "/dev/null"
	devTTY  = "/dev/tty"
)

// isMSYSTerminalName reports whether name is the name of the pipe of a pseudo
// terminal of MSYS2 or Cygwin, as in msys-dd50a72ab4668b33-pty0-to-master. A
// newer Cygwin adds "-nat" to the pipe of a program of Windows.
func isMSYSTerminalName(name string) bool {
	parts := strings.Split(name, "-")
	if len(parts) < 5 || parts[0] != "msys" && parts[0] != "cygwin" {
		return false
	}
	return strings.HasPrefix(parts[2], "pty") && (parts[3] == "from" || parts[3] == "to") && parts[4] == "master"
}

// ttyFS is the file system of /dev/tty on Windows. Its root "." is the
// terminal, and it has no other file. The methods that it does not have
// itself are those of a device of [osFS].
type ttyFS struct {
	*osFS
	// open opens the keys of the terminal, or its screen when screen is true.
	// It fails with ENXIO when the process has no terminal.
	open func(screen bool) (*os.File, error)
	// pairs reports whether the terminal ends a line with CR LF now, and not
	// with CR alone.
	pairs func(keys *os.File) bool
}

// newTTYFS returns the file system of the terminal of the process.
func newTTYFS() *ttyFS {
	return &ttyFS{osFS: &osFS{root: ttyRoot, device: true}, open: openConsole, pairs: consolePairs}
}

// check returns an error for a name other than the root.
func (f *ttyFS) check(op, name string) error {
	if !ValidPath(name) {
		return &fs.PathError{Op: op, Path: name, Err: fs.ErrInvalid}
	}
	if name != "." {
		return &fs.PathError{Op: op, Path: name, Err: syscall.ENOTDIR}
	}
	return nil
}

// Open opens the terminal to read.
func (f *ttyFS) Open(name string) (fs.File, error) {
	return f.OpenFile(name, O_RDONLY, 0)
}

// OpenFile opens the terminal as a [*TTY]: the keys to read, the screen to
// write, and both with O_RDWR. It fails with ENXIO when the process has no
// terminal, as on Unix.
func (f *ttyFS) OpenFile(name string, flag int, _ fs.FileMode) (File, error) {
	if err := f.check("open", name); err != nil {
		return nil, err
	}
	switch {
	case flag&(O_CREATE|O_EXCL) == O_CREATE|O_EXCL:
		return nil, f.refuse("open", name, syscall.EEXIST)
	case flag&O_DIRECTORY != 0:
		return nil, f.refuse("open", name, syscall.ENOTDIR)
	}
	var in, out *os.File
	var err error
	if flag&accessModes != O_WRONLY {
		if in, err = f.open(false); err != nil {
			return nil, &fs.PathError{Op: "open", Path: name, Err: err}
		}
	}
	if flag&accessModes != O_RDONLY {
		if out, err = f.open(true); err != nil {
			if in != nil {
				_ = in.Close()
			}
			return nil, &fs.PathError{Op: "open", Path: name, Err: err}
		}
	}
	t := NewTTY(in, out)
	t.pairs = f.pairs
	return t, nil
}

// Stat returns the information of the terminal. It does not fail without a
// terminal, because the name exists on Unix then too.
func (f *ttyFS) Stat(name string) (fs.FileInfo, error) {
	if err := f.check("stat", name); err != nil {
		return nil, err
	}
	return ttyInfo{now: time.Now()}, nil
}

// Lstat returns the information of the terminal.
func (f *ttyFS) Lstat(name string) (fs.FileInfo, error) {
	return f.Stat(name)
}

// ReadLink fails, because the terminal is not a symbolic link.
func (f *ttyFS) ReadLink(name string) (string, error) {
	if err := f.check("readlink", name); err != nil {
		return "", err
	}
	return "", f.refuse("readlink", name, syscall.EINVAL)
}

// ReadDir fails, because the terminal is not a directory.
func (f *ttyFS) ReadDir(name string) ([]fs.DirEntry, error) {
	if err := f.check("readdir", name); err != nil {
		return nil, err
	}
	return nil, f.refuse("readdir", name, syscall.ENOTDIR)
}

// ReadFile reads the terminal to the end of its input.
func (f *ttyFS) ReadFile(name string) ([]byte, error) {
	file, err := f.Open(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return io.ReadAll(file)
}

// Mkdir fails, because the name exists.
func (f *ttyFS) Mkdir(name string, _ fs.FileMode) error {
	if err := f.check("mkdir", name); err != nil {
		return err
	}
	return f.refuse("mkdir", name, syscall.EEXIST)
}

// Access checks mode against the mode of the terminal, which every user can
// read and write.
func (f *ttyFS) Access(name string, mode AccessMode) error {
	if err := f.check("access", name); err != nil {
		return err
	}
	return checkMode(ttyInfo{}.Mode(), name, mode)
}

// Statfs fails, because no volume holds the terminal.
func (f *ttyFS) Statfs(name string) (Statfs, error) {
	if err := f.check("statfs", name); err != nil {
		return Statfs{}, err
	}
	return Statfs{}, unsupported("statfs", name)
}

// ttyInfo is the information of the terminal.
type ttyInfo struct {
	now time.Time
}

// Name returns the last element of /dev/tty.
func (ttyInfo) Name() string { return "tty" }

// Size returns 0.
func (ttyInfo) Size() int64 { return 0 }

// Mode returns the mode of a character device that everyone can use.
func (ttyInfo) Mode() fs.FileMode { return fs.ModeDevice | fs.ModeCharDevice | 0o666 }

// ModTime returns the time of the call of Stat, as Cygwin gives it.
func (i ttyInfo) ModTime() time.Time { return i.now }

// IsDir returns false.
func (ttyInfo) IsDir() bool { return false }

// Sys returns nil.
func (ttyInfo) Sys() any { return nil }

// fileID returns a key that no file of a volume has, so that two names of the
// terminal are one file.
func (ttyInfo) fileID() ([2]uint64, uint64, bool) {
	return [2]uint64{1<<64 - 1, 1<<64 - 1}, 1, true
}

// TTY is the terminal of the process on Windows, as the os backend opens it
// for /dev/tty. It is not an [*os.File], because Windows has one handle for the
// keys and another for the screen. Read gives a line with a newline at its
// end, as a terminal of Unix does, where the console gives CR LF.
type TTY struct {
	// in and out are the keys and the screen. One of them is nil when the
	// terminal is open for one direction only.
	in, out *os.File
	// pairs is that of [ttyFS].
	pairs func(*os.File) bool

	mu sync.Mutex
	// held is a byte that came after a CR and is not a newline.
	held    byte
	hasHeld bool
	// ended is true after a CR that ended a line, so that a newline that comes
	// next belongs to it.
	ended bool
}

// NewTTY returns the terminal with the keys in and the screen out. One of them
// can be nil. The os backend makes the terminal of the process. The shell makes
// one of a standard input that is a console, and a test makes one of files.
func NewTTY(in, out *os.File) *TTY {
	return &TTY{in: in, out: out, pairs: consolePairs}
}

// In returns the file of the keys, or nil when the terminal is open only to
// write. A program gets it as its standard input.
func (t *TTY) In() *os.File { return t.in }

// Out returns the file of the screen, or nil when the terminal is open only
// to read. A program gets it as its standard output.
func (t *TTY) Out() *os.File { return t.out }

// first returns the file of the keys, or that of the screen without it.
func (t *TTY) first() *os.File {
	if t.in != nil {
		return t.in
	}
	return t.out
}

// Fd returns the handle of the keys, or that of the screen when the terminal
// is open only to write.
func (t *TTY) Fd() uintptr { return t.first().Fd() }

// OutFd returns the handle of the screen, or that of the keys when the
// terminal is open only to read. A caller that wants the size of the window
// or the mode of the output uses it in place of Fd.
func (t *TTY) OutFd() uintptr {
	if t.out != nil {
		return t.out.Fd()
	}
	return t.in.Fd()
}

// ProgramFile returns the file that a program gets for the terminal: the
// keys, or the screen when the terminal is open only to write.
func (t *TTY) ProgramFile() (*os.File, bool) { return t.first(), true }

// Stat returns the information of the terminal.
func (t *TTY) Stat() (fs.FileInfo, error) { return ttyInfo{now: time.Now()}, nil }

// Read reads the keys. The console gives a line when the user types Enter.
// It ends the line with CR LF, or with CR alone in some modes, and Read gives
// one newline for both.
func (t *TTY) Read(p []byte) (int, error) {
	if t.in == nil {
		return 0, &fs.PathError{Op: "read", Path: devTTY, Err: syscall.EBADF}
	}
	if len(p) == 0 {
		return 0, nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.hasHeld {
		p[0], t.hasHeld = t.held, false
		return 1, nil
	}
	for {
		n, err := t.in.Read(p)
		out := t.newlines(p[:n])
		if out > 0 || err != nil {
			return out, err
		}
		if n == 0 {
			return 0, io.EOF
		}
		// The read gave only the newline of a line that ended.
	}
}

// newlines makes one newline of each CR LF and of each CR in p, and returns
// the length of the result. When p ends with the CR of a CR LF, it reads the
// newline too, so that a program that reads the terminal next does not find
// it.
func (t *TTY) newlines(p []byte) int {
	n := 0
	for _, c := range p {
		ended := t.ended
		t.ended = c == '\r'
		switch {
		case c == '\n' && ended:
			continue
		case c == '\r':
			c = '\n'
		}
		p[n] = c
		n++
	}
	if t.ended && t.pairs(t.in) {
		var next [1]byte
		if m, _ := t.in.Read(next[:]); m == 1 {
			t.ended = false
			if next[0] != '\n' {
				t.held, t.hasHeld = next[0], true
			}
		}
	}
	return n
}

// Write writes to the screen. The text is UTF-8, and it can hold the escape
// sequences of a terminal.
func (t *TTY) Write(p []byte) (int, error) {
	if t.out == nil {
		return 0, &fs.PathError{Op: "write", Path: devTTY, Err: syscall.EBADF}
	}
	return t.out.Write(p)
}

// Close closes the files of the terminal.
func (t *TTY) Close() error {
	var errs []error
	for _, f := range []*os.File{t.in, t.out} {
		if f != nil {
			errs = append(errs, f.Close())
		}
	}
	return errors.Join(errs...)
}
