package tail

import (
	"context"
	"errors"
	"io"
	"io/fs"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// watch is a file that tail -f follows. tail checks each file after each
// interval of -s, by polling: it reads the information of the open file,
// or of the name for --follow=name, and reads what the file got.
type watch struct {
	name string
	f    fs.File
	r    io.Reader
	fi   fs.FileInfo
	pos  int64
	// missing is true when no file is open, and tail tries to open the
	// name at each check.
	missing bool
	// odd is true for a name that is not a regular file, such as a
	// directory, which tail checks again with --retry.
	odd bool
	// ignore is true for a stream that tail does not follow, such as the
	// standard input on a pipe.
	ignore bool
	// gone is true when tail no longer follows the file.
	gone bool
}

// missing returns the watch of the file name that tail could not open.
func (t *tailer) missing(name string, _ error) *watch {
	if !t.o.retry {
		return nil
	}
	return &watch{name: name, missing: true}
}

// dir returns the watch of the directory name.
func (t *tailer) dir(name string, _ fs.FileInfo) *watch {
	if !t.o.retry {
		t.inv.Errorf("%s: cannot follow end of this type of file; giving up on this name", t.inv.QuoteFile(name))
		return nil
	}
	t.inv.Errorf("%s: cannot follow end of this type of file", t.inv.QuoteFile(name))
	return &watch{name: name, missing: true, odd: true}
}

// watching returns the watch of the file name, open as f, which tail read
// up to the offset pos.
func (t *tailer) watching(name string, f fs.File, r io.Reader, fi fs.FileInfo, pos int64) *watch {
	if fi == nil || !fi.Mode().IsRegular() {
		// POSIX leaves a pipe unfollowed.
		if f != nil && name != "-" {
			f.Close()
		}
		return &watch{name: name, ignore: true}
	}
	return &watch{name: name, f: f, r: r, fi: fi, pos: pos}
}

// followAll follows the files ws until ctx ends, or until no file is left,
// or until the process of --pid ends.
func (t *tailer) followAll(ctx context.Context, ws []*watch) (int, error) {
	var live []*watch
	for _, w := range ws {
		if !w.ignore {
			live = append(live, w)
		}
	}
	defer func() {
		for _, w := range live {
			t.closeWatch(w)
		}
	}()
	if len(live) == 0 {
		if len(ws) > 0 {
			return 0, nil
		}
		t.inv.Errorf("no files remaining")
		return 1, nil
	}
	var shown *watch
	for _, w := range live {
		if !w.missing {
			shown = w
		}
	}
	for {
		left := 0
		for _, w := range live {
			if ctx.Err() != nil {
				return 0, nil
			}
			if w.gone {
				continue
			}
			if err := t.check(ctx, w, &shown); err != nil {
				return 0, err
			}
			if !w.gone {
				left++
			}
		}
		if err := t.out.Flush(); err != nil {
			return 0, &writeError{err}
		}
		if left == 0 {
			t.inv.Errorf("no files remaining")
			return 1, nil
		}
		if t.o.pidSet && !t.alive(t.o.pid) {
			return 0, nil
		}
		if err := t.inv.Sleep(ctx, t.o.sleep); err != nil {
			return 0, nil
		}
	}
}

// alive reports whether the process pid is alive.
func (t *tailer) alive(pid int) bool {
	procs := t.inv.Host.Procs
	if procs == nil {
		return true
	}
	_, err := procs.ReadFile(pid, "stat")
	return err == nil || !errors.Is(err, fs.ErrNotExist)
}

// closeWatch closes the file of w.
func (t *tailer) closeWatch(w *watch) {
	if w.f != nil && w.name != "-" {
		w.f.Close()
	}
	w.f, w.r = nil, nil
}

// check looks at the file of w once, and writes what it got. shown is the
// file whose name tail wrote last.
func (t *tailer) check(ctx context.Context, w *watch, shown **watch) error {
	inv := t.inv
	if w.missing {
		f, err := inv.Open(w.name)
		if err != nil {
			return nil
		}
		fi, err := f.Stat()
		if err != nil || !fi.Mode().IsRegular() {
			f.Close()
			return nil
		}
		inv.Errorf("%s has appeared;  following new file", inv.QuoteAlways(w.name))
		w.f, w.r, w.fi, w.pos, w.missing, w.odd = f, f, fi, 0, false, false
		return t.grow(ctx, w, fi, shown)
	}
	var fi fs.FileInfo
	var err error
	if t.o.follow == followName {
		fi, err = inv.Stat(w.name)
		if err != nil {
			inv.Errorf("%s has become inaccessible: %s", inv.QuoteAlways(w.name), applet.ErrorText(err))
			t.closeWatch(w)
			if t.o.retry {
				w.missing = true
			} else {
				w.gone = true
			}
			return nil
		}
		if !sameFile(fi, w.fi) {
			f, err := inv.Open(w.name)
			if err != nil {
				return nil
			}
			inv.Errorf("%s has been replaced;  following new file", inv.QuoteAlways(w.name))
			t.closeWatch(w)
			w.f, w.r, w.pos = f, f, 0
			if nfi, err := f.Stat(); err == nil {
				fi = nfi
			}
			w.fi = fi
			return t.grow(ctx, w, fi, shown)
		}
	} else {
		fi, err = w.f.Stat()
		if err != nil {
			return nil
		}
	}
	return t.grow(ctx, w, fi, shown)
}

// grow writes what the file of w got since tail last read it. fi is its
// information now.
func (t *tailer) grow(ctx context.Context, w *watch, fi fs.FileInfo, shown **watch) error {
	size := fi.Size()
	w.fi = fi
	if size < w.pos {
		t.inv.Errorf("%s: file truncated", t.inv.QuoteFile(display(w.name)))
		w.pos = 0
	}
	if size == w.pos {
		return nil
	}
	if s, ok := w.r.(io.Seeker); ok {
		if _, err := s.Seek(w.pos, io.SeekStart); err != nil {
			return nil
		}
	}
	if *shown != w && t.o.headers > 0 {
		t.header(display(w.name))
	}
	*shown = w
	buf := make([]byte, 32*1024)
	for {
		if ctx.Err() != nil {
			return nil
		}
		n, err := w.r.Read(buf)
		if n > 0 {
			if werr := t.write(buf[:n]); werr != nil {
				return werr
			}
			w.pos += int64(n)
		}
		if err != nil {
			return nil
		}
	}
}

// sameFile reports whether the two infos name one file.
func sameFile(a, b fs.FileInfo) bool {
	if a == nil || b == nil {
		return false
	}
	sa, ok1 := vfs.StatOf(a)
	sb, ok2 := vfs.StatOf(b)
	if !ok1 || !ok2 {
		return true
	}
	return sa.Dev == sb.Dev && sa.Ino == sb.Ino
}
