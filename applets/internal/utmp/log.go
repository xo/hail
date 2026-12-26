package utmp

import (
	"bufio"
	"encoding/binary"
	"errors"
	"io"
	"io/fs"
	"syscall"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// The files of the logs of logins.
const (
	// WtmpPath is the log of the logins, the boots and the shutdowns of
	// Linux, OpenBSD, and older releases of NetBSD.
	WtmpPath = "/var/log/wtmp"
	// WtmpxPath is that log on NetBSD.
	WtmpxPath = "/var/log/wtmpx"
	// UtxPath is that log on FreeBSD.
	UtxPath = "/var/log/utx.log"
	// BtmpPath is the log of the logins that failed, on Linux.
	BtmpPath = "/var/log/btmp"
)

const (
	// blockSize is about how much of a log is in memory at a time.
	blockSize = 64 << 10
	// stride is the number of records of utx.log of FreeBSD between two of
	// the places that a Log keeps.
	stride = 256
)

// errChanged is the error of a log that another program cut while hail read
// it.
var errChanged = errors.New("the file changed")

// Native returns the form of the log of the system goos, as runtime.GOOS
// names it. It is that of Linux for a system that has none.
func Native(goos string) *Form {
	switch goos {
	case "freebsd", "dragonfly":
		return FreeBSD
	case "netbsd":
		return NetBSD520
	case "openbsd":
		return OpenBSD
	case "darwin":
		return MacOS
	}
	return Linux384
}

// Log is a log of logins. It gives the records from the newest to the
// oldest, and reads the file in blocks from its end, because a log can be
// large.
type Log struct {
	f    fs.File
	r    io.ReaderAt
	form *Form
	// n is the number of records that Prev has not given.
	n int64
	// marks holds the place of one record in stride, for a form whose
	// records differ in size. end is the end of the last whole record.
	marks []int64
	end   int64
	// block holds the records before the one that Prev gave last.
	block [][]byte
	// first is the oldest record.
	first    Record
	hasFirst bool
	changed  time.Time
}

// OpenLog opens the log at the path name. native is the form of the logs of
// the system, and the file says itself when it has another form. A part of a
// record at the end of the file is left out.
func OpenLog(inv *applet.Invocation, name string, native *Form) (*Log, error) {
	f, err := inv.Open(name)
	if err != nil {
		return nil, err
	}
	l := &Log{f: f}
	if err := l.start(native); err != nil {
		f.Close()
		return nil, err
	}
	return l, nil
}

// start finds the form of the log and the number of its records.
func (l *Log) start(native *Form) error {
	fi, err := l.f.Stat()
	if err != nil {
		return err
	}
	if fi.IsDir() {
		return syscall.EISDIR
	}
	var ok bool
	if l.r, ok = l.f.(io.ReaderAt); !ok || !fi.Mode().IsRegular() {
		// The records come from the end, which a pipe does not have.
		return syscall.ESPIPE
	}
	l.changed = changed(fi)
	size := fi.Size()
	head := make([]byte, min(size, blockSize))
	n, err := l.r.ReadAt(head, 0)
	if err != nil && err != io.EOF {
		return err
	}
	head = head[:n]
	l.form = detect(head, size, native, forms)
	if l.form.size != 0 {
		l.n = size / int64(l.form.size)
	} else if err := l.scan(size); err != nil {
		return err
	}
	for range min(l.n, 2) {
		rec, rest, whole := l.form.cut(head)
		if !whole {
			break
		}
		l.first, l.hasFirst = l.form.parse(rec), true
		if l.form != MacOS || l.first.Sec != 0 {
			break
		}
		// The first record of macOS names the version, and has no time.
		head = rest
	}
	return nil
}

// scan reads the lengths of the records of a log whose records differ in
// size, and keeps the places of some of them.
func (l *Log) scan(size int64) error {
	br := bufio.NewReaderSize(io.NewSectionReader(l.r, 0, size), blockSize)
	for {
		var buf [2]byte
		if _, err := io.ReadFull(br, buf[:]); err != nil {
			return ended(err)
		}
		n := int(binary.BigEndian.Uint16(buf[:]))
		if _, err := br.Discard(n); err != nil {
			return ended(err)
		}
		if l.n%stride == 0 {
			l.marks = append(l.marks, l.end)
		}
		l.n++
		l.end += int64(n) + 2
	}
}

// ended returns nil for the error of a read at the end of a file, and err
// otherwise.
func ended(err error) error {
	if err == io.EOF || err == io.ErrUnexpectedEOF {
		return nil
	}
	return err
}

// Close closes the log.
func (l *Log) Close() error { return l.f.Close() }

// First returns the time of the oldest record, or the time of the last change
// of the file when it has no record.
func (l *Log) First() time.Time {
	if l.hasFirst {
		return l.first.Time()
	}
	return l.changed
}

// Prev returns the record before the one that it returned last, and first the
// newest one. ok is false when there is none.
func (l *Log) Prev() (r Record, ok bool, err error) {
	if l.n == 0 {
		return Record{}, false, nil
	}
	if len(l.block) == 0 {
		if err := l.load(); err != nil {
			return Record{}, false, err
		}
	}
	l.n--
	rec := l.block[len(l.block)-1]
	l.block = l.block[:len(l.block)-1]
	return l.form.parse(rec), true, nil
}

// load reads the block that ends with the record l.n-1.
func (l *Log) load() error {
	var from, to int64
	if size := int64(l.form.size); size != 0 {
		from, to = max(l.n*size-blockSize/size*size, 0), l.n*size
	} else {
		mark := (l.n - 1) / stride
		from, to = l.marks[mark], l.end
		if mark+1 < int64(len(l.marks)) {
			to = l.marks[mark+1]
		}
	}
	// A record of FreeBSD is longer than it should be only in a file that
	// is not a log. Its length has 16 bits, so the block has a limit.
	buf := make([]byte, to-from)
	n, err := l.r.ReadAt(buf, from)
	if n < len(buf) {
		if err == nil || errors.Is(err, io.EOF) {
			err = errChanged
		}
		return err
	}
	for len(buf) > 0 {
		rec, rest, whole := l.form.cut(buf)
		if !whole {
			break
		}
		l.block = append(l.block, rec)
		buf = rest
	}
	if l.form.size == 0 && int64(len(l.block)) != (l.n-1)%stride+1 {
		return errChanged
	}
	return nil
}

// changed returns the time of the last change of the file that fi describes.
func changed(fi fs.FileInfo) time.Time {
	if st, ok := vfs.StatOf(fi); ok && !st.Ctime.IsZero() {
		return st.Ctime
	}
	return fi.ModTime()
}
