package nano

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strconv"
	"syscall"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// This file reads and writes files (EDITOR.md, "The save"). The editor
// writes a file in place, as GNU nano does: it opens the file without
// truncating it, writes from the start, truncates to the new length, syncs
// and closes, and checks the error of each step. The file keeps its inode,
// its mode, its owner and its hard links, and a save follows a symbolic
// link to its target.

// stamp is what the editor knows of the file on the disk, to see that
// another program changed it.
type stamp struct {
	ok   bool
	size int64
	mod  time.Time
}

// stampOf returns the stamp of the information fi.
func stampOf(fi fs.FileInfo) stamp {
	return stamp{ok: true, size: fi.Size(), mod: fi.ModTime()}
}

// errTooLarge is the error of a file larger than the limit of the editor.
var errTooLarge = errors.New("the file is larger than the limit of the editor in the shell")

// readFile reads the file name. It refuses a directory and a file that is
// not regular, and a file that passes the limit with the text that the
// editor holds.
func (e *editor) readFile(name string, held int) ([]byte, fs.FileInfo, error) {
	fi, err := e.inv.Stat(name)
	if err != nil {
		return nil, nil, err
	}
	switch {
	case fi.IsDir():
		return nil, nil, fmt.Errorf("%s is a directory", name)
	case !fi.Mode().IsRegular():
		return nil, nil, fmt.Errorf("%s is not a regular file", name)
	case e.o.limit > 0 && fi.Size() > int64(e.o.limit-held):
		return nil, nil, fmt.Errorf("%s: %w (%s)", name, errTooLarge, sizeText(e.o.limit))
	}
	f, err := e.inv.Open(name)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	var r io.Reader = f
	if e.o.limit > 0 {
		r = io.LimitReader(f, int64(e.o.limit-held)+1)
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, nil, &fs.PathError{Op: "read", Path: name, Err: err}
	}
	if e.o.limit > 0 && len(data) > e.o.limit-held {
		return nil, nil, fmt.Errorf("%s: %w (%s)", name, errTooLarge, sizeText(e.o.limit))
	}
	return data, fi, nil
}

// lineEnd returns the byte that ends a line of the text data and the line
// end that Enter types: those of the first line end of data, LF when it
// has none, and the name of a format that is not that of Unix.
func lineEnd(data []byte) (sep byte, eol []byte, format string) {
	for i, c := range data {
		switch {
		case c == '\n':
			return '\n', []byte{'\n'}, ""
		case c == '\r' && i+1 < len(data) && data[i+1] == '\n':
			return '\n', []byte("\r\n"), "DOS"
		case c == '\r':
			return '\r', []byte{'\r'}, "Mac"
		}
	}
	return '\n', []byte{'\n'}, ""
}

// load reads the file of the options, or starts an empty buffer, and says
// what it read on the status line.
func (e *editor) load() error {
	name := e.o.file
	e.name = name
	if name == "" {
		e.start(nil)
		return nil
	}
	data, fi, err := e.readFile(name, 0)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		e.start(nil)
		e.msg = "New File"
		return nil
	case err != nil:
		var pe *fs.PathError
		if errors.As(err, &pe) {
			return fmt.Errorf("%s: %s", name, applet.ErrorText(err))
		}
		return err
	}
	format := e.start(data)
	e.stamp = stampOf(fi)
	e.msg = "Read " + linesText(lineCount(data, e.t.sep))
	if format != "" {
		e.msg += " (" + format + " format)"
	}
	if !e.o.view {
		if fsys, rel, err := e.inv.Resolve(name); err == nil && vfs.Access(fsys, rel, vfs.AccessWrite) != nil {
			e.msg += " (Warning: No write permission)"
		}
	}
	return nil
}

// start starts the text with the bytes data, and returns the name of its
// format of line ends when it is not that of Unix.
func (e *editor) start(data []byte) string {
	sep, eol, format := lineEnd(data)
	e.t = newText(data, sep)
	e.t.budget = e.o.budget
	e.eol = eol
	return format
}

// writeOut saves the text, and asks for the name of the file first when
// ask is true. It reports whether the text was saved.
func (e *editor) writeOut(ask bool) bool {
	if e.o.view {
		e.msg = "Key is invalid in view mode"
		return false
	}
	name := e.name
	if e.o.restricted && name != "" {
		// The restricted mode saves only under the name that the
		// command line gave.
		ask = false
	}
	if ask {
		s, ok := e.ask("File Name to Write: ", name, cancelKeys, nil)
		if !ok {
			return false
		}
		name = s
	}
	if name == "" {
		e.msg = "Cancelled"
		return false
	}
	fi, statErr := e.inv.Stat(name)
	switch {
	case name != e.name && statErr == nil:
		if e.askYesNo(fmt.Sprintf("File %q exists; OVERWRITE? ", name), false) != 'y' {
			e.msg = "Cancelled"
			return false
		}
	case name == e.name && e.stamp.ok && statErr == nil && !e.stamp.same(stampOf(fi)):
		if e.askYesNo("File on disk has changed. Save anyway? ", false) != 'y' {
			e.msg = "Cancelled"
			return false
		}
	}
	if e.o.finalNL && e.t.Len() > 0 {
		if last := e.t.Slice(e.t.Len()-1, e.t.Len()); last[0] != e.t.sep {
			off := e.offset()
			e.change(e.t.Len(), 0, e.eol, false, off)
		}
	}
	data := e.t.Bytes()
	if err := e.save(name, data); err != nil {
		e.msg = fmt.Sprintf("Error writing %s: %s", name, applet.ErrorText(err))
		return false
	}
	e.name = name
	e.saved = e.t.State()
	e.stamp = stamp{}
	if fi, err := e.inv.Stat(name); err == nil {
		e.stamp = stampOf(fi)
	}
	e.msg = "Wrote " + linesText(lineCount(data, e.t.sep))
	return true
}

// truncater is a file that can be truncated, and syncer a file that can
// be synced.
type (
	truncater interface{ Truncate(size int64) error }
	syncer    interface{ Sync() error }
)

// save writes data to the file name in place, and checks each step.
func (e *editor) save(name string, data []byte) error {
	if fi, err := e.inv.Stat(name); err == nil && !fi.Mode().IsRegular() {
		return &fs.PathError{Op: "open", Path: name, Err: errNotRegular}
	}
	f, err := e.inv.OpenFile(name, vfs.O_WRONLY|vfs.O_CREATE, 0o666)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	t, ok := f.(truncater)
	if !ok {
		f.Close()
		return &fs.PathError{Op: "truncate", Path: name, Err: errors.ErrUnsupported}
	}
	if err := t.Truncate(int64(len(data))); err != nil {
		f.Close()
		return err
	}
	if s, ok := f.(syncer); ok {
		if err := s.Sync(); err != nil && !errors.Is(err, errors.ErrUnsupported) && !errors.Is(err, syscall.EINVAL) {
			f.Close()
			return err
		}
	}
	return f.Close()
}

// errNotRegular is the error of a save to a file that is not regular.
var errNotRegular = errors.New("not a regular file")

// maxSaves is how many names NAME.save, NAME.save.1 and on the editor tries
// before it gives up.
const maxSaves = 100

// emergency writes the text to NAME.save next to the file, or to
// nano.save in the working directory for a buffer with no name, and never
// over a file that exists (D58). When NAME.save exists, it tries
// NAME.save.1 and on. It returns the name that it wrote.
func (e *editor) emergency() (string, error) {
	base := e.name
	if base == "" {
		base = "nano"
	}
	data := e.t.Bytes()
	for i := range maxSaves {
		p := base + ".save"
		if i > 0 {
			p += "." + strconv.Itoa(i)
		}
		f, err := e.inv.OpenFile(p, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_EXCL, 0o600)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		_, err = f.Write(data)
		if s, ok := f.(syncer); ok && err == nil {
			if serr := s.Sync(); serr != nil && !errors.Is(serr, errors.ErrUnsupported) && !errors.Is(serr, syscall.EINVAL) {
				err = serr
			}
		}
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		return p, err
	}
	return "", &fs.PathError{Op: "open", Path: base + ".save", Err: fs.ErrExist}
}

// insertFile asks for the name of a file, and types its text at the
// cursor.
func (e *editor) insertFile() {
	if e.o.restricted {
		e.msg = "This function is disabled in restricted mode"
		return
	}
	if !e.canEdit() {
		return
	}
	name, ok := e.ask("File to insert [from ./]: ", "", cancelKeys, nil)
	if !ok {
		return
	}
	if name == "" {
		e.msg = "Cancelled"
		return
	}
	data, _, err := e.readFile(name, len(e.t.orig)+len(e.t.add))
	if err != nil {
		var pe *fs.PathError
		if errors.As(err, &pe) {
			e.msg = fmt.Sprintf("Error reading %s: %s", name, applet.ErrorText(err))
		} else {
			e.msg = err.Error()
		}
		return
	}
	off := e.offset()
	if e.change(off, 0, data, false, off+len(data)) {
		e.msg = "Read " + linesText(lineCount(data, e.t.sep))
	}
}

// same reports whether the stamps s and o are the same.
func (s stamp) same(o stamp) bool {
	return s.ok == o.ok && s.size == o.size && s.mod.Equal(o.mod)
}
