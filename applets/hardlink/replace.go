package hardlink

import (
	"bytes"
	"crypto/sha1"
	"crypto/sha256"
	"errors"
	"hash"
	"hash/crc32"
	"io"
	"io/fs"
	"math/rand/v2"
	"path"
	"strconv"
	"syscall"

	"github.com/xo/hail/applets/internal/mode"
	"github.com/xo/hail/applets/internal/quotestyle"
	"github.com/xo/hail/vfs"
)

// This file compares the data of two files, and replaces one of them. The
// steps keep the data when another program changes the files at the same time:
//
//  1. Open both files, and check that they are the files of the walk.
//  2. Compare all of their data, and check that no time of them changed.
//  3. Give the file to keep a second name, in the folder of the other file.
//  4. Check both files again.
//  5. Swap the second name and the other file in one step.
//  6. Check the file that was swapped out. Remove it when it is the file of
//     step 1, and swap it back when it is not.
//
// Where the system cannot swap two files, a rename takes the place of the
// steps 5 and 6.

const (
	// defaultIO and maxIO are the default and the largest number of bytes
	// of one read.
	defaultIO = 64 << 10
	maxIO     = 1 << 20
	// headSize is the length of the first checksum.
	headSize = 4096
	// tempTries is the most names that hardlink tries for a temporary name.
	tempTries = 100
)

// methods holds the checksums of --method. memcmp has none.
var methods = map[string]func() hash.Hash{
	"sha256": sha256.New,
	"sha1":   sha1.New,
	"crc32c": func() hash.Hash { return crc32.New(crc32.MakeTable(crc32.Castagnoli)) },
	"memcmp": nil,
}

var (
	// errChanged is the error of a file that another program changed.
	errChanged = errors.New("file changed as hardlink read it")
	// errMoved is the error of a file that is not the file of the walk.
	errMoved = errors.New("file changed after hardlink found it")
)

// open opens the file f at the path p, and returns its information.
func (l *linker) open(f *file, p string) (vfs.File, fs.FileInfo, error) {
	h, err := l.inv.OpenFile(p, vfs.O_RDONLY|vfs.O_NOFOLLOW|vfs.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, err //nolint:wrapcheck // the message names the file
	}
	info, err := vfs.StatFile(h)
	if err == nil && !f.is(info) {
		err = errMoved
	}
	if err != nil {
		h.Close()
		return nil, nil, err //nolint:wrapcheck // as above
	}
	return h, info, nil
}

// is reports whether info describes the file f, as the walk found it.
func (f *file) is(info fs.FileInfo) bool {
	key, _, ok := vfs.FileID(info)
	if !ok || key != f.key || !info.Mode().IsRegular() || info.Size() != f.size ||
		!info.ModTime().Equal(f.mtime) || mode.FromFileMode(info.Mode()) != f.mode {
		return false
	}
	st, ok := vfs.StatOf(info)
	return !ok || !f.owned || st.UID == f.uid && st.GID == f.gid
}

// unchanged reports whether nothing changed the file between the information a
// and b.
func unchanged(a, b fs.FileInfo) bool {
	x, ok1 := vfs.StatOf(a)
	y, ok2 := vfs.StatOf(b)
	return a.Size() == b.Size() && a.ModTime().Equal(b.ModTime()) && a.Mode() == b.Mode() &&
		(!ok1 || !ok2 || x.Ctime.Equal(y.Ctime))
}

// equalSums reports whether the checksums of a and b are equal. It reads all of
// the data for memcmp.
func (l *linker) equalSums(a, b *file) bool {
	if a.size == 0 {
		return true
	}
	if !l.sum(a, &a.head, sha256.New, headSize) || !l.sum(b, &b.head, sha256.New, headSize) || !bytes.Equal(a.head, b.head) {
		return false
	}
	if a.size <= headSize {
		return true
	}
	if newHash := methods[l.o.method]; newHash != nil {
		return l.sum(a, &a.sum, newHash, a.size) && l.sum(b, &b.sum, newHash, b.size) && bytes.Equal(a.sum, b.sum)
	}
	err := l.equalFiles(a, b, a.names[0].path, b.names[0].path)
	if err != nil && err != errDiffer {
		l.fail(b, b.names[0].path, err)
	}
	return err == nil
}

// sum puts the checksum of the first n bytes of f in sum, if it is not there.
// It returns false for a file that hardlink cannot read, after a message.
func (l *linker) sum(f *file, sum *[]byte, newHash func() hash.Hash, n int64) bool {
	if f.bad || *sum != nil {
		return !f.bad
	}
	p := f.names[0].path
	h, _, err := l.open(f, p)
	if err == nil {
		sha := newHash()
		var got int64
		got, err = l.copy(sha, io.LimitReader(h, n))
		if err == nil && got != min(n, f.size) {
			err = errChanged
		}
		h.Close()
		*sum = sha.Sum(nil)
	}
	if err != nil {
		l.fail(f, p, err)
		return false
	}
	return true
}

// fail says that the file f at the path p cannot be read, and takes it out of
// the run.
func (l *linker) fail(f *file, p string, err error) {
	f.bad = true
	if l.ctx.Err() == nil {
		l.inv.Errorf("cannot read %s: %s", l.showErr(p), errorText(err))
	}
}

// copy copies r to w, and stops when the run is canceled.
func (l *linker) copy(w io.Writer, r io.Reader) (n int64, err error) {
	l.buffers()
	for {
		if err := l.ctx.Err(); err != nil {
			return n, err //nolint:wrapcheck // the end of the context
		}
		k, err := r.Read(l.buf1)
		w.Write(l.buf1[:k])
		n += int64(k)
		if err == io.EOF {
			return n, nil
		}
		if err != nil {
			return n, err //nolint:wrapcheck // the message names the file
		}
	}
}

// buffers makes the memory of the reads.
func (l *linker) buffers() {
	if l.buf1 == nil {
		l.buf1, l.buf2 = make([]byte, l.o.ioSize), make([]byte, l.o.ioSize)
	}
}

// errDiffer is the error of two files with other data.
var errDiffer = errors.New("the data differ")

// equalFiles compares the data of the files a and b at the paths p and q. It
// returns nil when they are equal, errDiffer when they are not, and another
// error when it cannot tell.
func (l *linker) equalFiles(a, b *file, p, q string) error {
	_, _, err := l.equalData(a, b, p, q)
	return err
}

// equalData compares the data as equalFiles does, and returns the information
// of both files after it.
func (l *linker) equalData(a, b *file, p, q string) (x, y fs.FileInfo, err error) {
	f, before1, err := l.open(a, p)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	g, before2, err := l.open(b, q)
	if err != nil {
		return nil, nil, err
	}
	defer g.Close()
	l.buffers()
	for {
		if err := l.ctx.Err(); err != nil {
			return nil, nil, err //nolint:wrapcheck // the end of the context
		}
		n, err1 := io.ReadFull(f, l.buf1)
		m, err2 := io.ReadFull(g, l.buf2)
		if !bytes.Equal(l.buf1[:n], l.buf2[:m]) {
			return nil, nil, errDiffer
		}
		if err := cmpErr(err1, err2); err != nil {
			return nil, nil, err
		}
		if err1 != nil {
			break
		}
	}
	x, err1 := f.Stat()
	y, err2 := g.Stat()
	if err := errors.Join(err1, err2); err != nil {
		return nil, nil, err
	}
	if !unchanged(before1, x) || !unchanged(before2, y) {
		return nil, nil, errChanged
	}
	return x, y, nil
}

// cmpErr returns the error of a read of two files, whose errors are err1 and
// err2. The end of a file is no error.
func cmpErr(err1, err2 error) error {
	for _, err := range []error{err1, err2} {
		if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
			return err //nolint:wrapcheck // the message names the file
		}
	}
	return nil
}

// replace makes the path q of the file f a name of the file keep, whose path is
// p, or shares their blocks. It reports whether it shared the blocks.
func (l *linker) replace(keep, f *file, p, q string) (reflink bool, err error) {
	if l.o.reflink != "never" {
		done, err := l.dedupe(keep, f, p, q)
		if done || err != nil {
			return true, err
		}
	}
	x, y, err := l.equalData(keep, f, p, q)
	if err != nil {
		return false, err
	}
	fsys, from, err := l.inv.Resolve(p)
	if err != nil {
		return false, err //nolint:wrapcheck // the message names the file
	}
	_, to, err := l.inv.Resolve(q)
	if err != nil {
		return false, err //nolint:wrapcheck // as above
	}
	temp, done, err := l.link2(fsys, from, path.Dir(to))
	if err != nil {
		return false, err
	}
	defer done()
	// The link changes the time ctime of the file to keep, and nothing else.
	if info, err := fs.Lstat(fsys, temp); err != nil || !keep.is(info) || info.Size() != x.Size() {
		_ = vfs.Remove(fsys, temp)
		return false, errMoved
	}
	if info, err := fs.Lstat(fsys, to); err != nil || !f.is(info) || !unchanged(y, info) {
		_ = vfs.Remove(fsys, temp)
		return false, errChanged
	}
	// From here on, the temporary name can be the only name of data.
	done()
	if err := vfs.Exchange(fsys, temp, to); err != nil {
		if !noExchange(err) {
			_ = vfs.Remove(fsys, temp)
			return false, err //nolint:wrapcheck // as above
		}
		if err := vfs.Rename(fsys, temp, to); err != nil {
			_ = vfs.Remove(fsys, temp)
			return false, err //nolint:wrapcheck // as above
		}
		return false, nil
	}
	if info, err := fs.Lstat(fsys, temp); err != nil || !f.is(info) {
		// Another program changed or replaced the file at the last
		// moment. Its file goes back.
		if err := vfs.Exchange(fsys, temp, to); err != nil {
			// Nothing removes the name that has the data.
			return false, errors.New("the file changed, and its data is now in " + l.showErr(path.Join(path.Dir(q), path.Base(temp))))
		}
		_ = vfs.Remove(fsys, temp)
		return false, errChanged
	}
	return false, vfs.Remove(fsys, temp) //nolint:wrapcheck // as above
}

// noExchange reports whether err says that the file system cannot swap two
// files.
func noExchange(err error) bool {
	return errors.Is(err, errors.ErrUnsupported) || errors.Is(err, syscall.EINVAL) || errors.Is(err, syscall.ENOSYS)
}

// link2 gives the file from a second name in the folder dir. A signal removes
// the name until done is called.
func (l *linker) link2(fsys fs.FS, from, dir string) (temp string, done func(), err error) {
	for range tempTries {
		temp = path.Join(dir, ".hardlink-"+strconv.FormatUint(rand.Uint64(), 36))
		done, err = l.inv.LinkUnfinishedIn(fsys, from, temp)
		if !errors.Is(err, fs.ErrExist) {
			break
		}
	}
	return temp, done, err //nolint:wrapcheck // the message names the file
}

// dedupe shares the blocks of the files keep and f at the paths p and q. done is
// false when the file system cannot do it and hardlink links the files.
func (l *linker) dedupe(keep, f *file, p, q string) (done bool, err error) {
	src, _, err := l.open(keep, p)
	if err != nil {
		return false, err
	}
	defer src.Close()
	dst, _, err := l.open(f, q)
	if err != nil {
		return false, err
	}
	defer dst.Close()
	same, err := vfs.Dedupe(dst, src, f.size)
	switch {
	case err != nil && l.o.reflink == "auto" && !errors.Is(err, fs.ErrPermission):
		return false, nil
	case err != nil:
		return false, err //nolint:wrapcheck // the message names the file
	case !same:
		return false, errChanged
	}
	return true, nil
}

// shared reports whether the files at the paths p and q share their blocks.
func (l *linker) shared(p, q string) bool {
	flags := vfs.O_RDONLY | vfs.O_NOFOLLOW | vfs.O_NONBLOCK
	a, err := l.inv.OpenFile(p, flags, 0)
	if err != nil {
		return false
	}
	defer a.Close()
	b, err := l.inv.OpenFile(q, flags, 0)
	if err != nil {
		return false
	}
	defer b.Close()
	same, err := vfs.SharesBlocks(a, b)
	return same && err == nil
}

// equalXattrs reports whether the files at the paths p and q have the same
// extended attributes. A system or a file system without them gives none.
func (l *linker) equalXattrs(p, q string) bool {
	a, err1 := l.xattrsOf(p)
	b, err2 := l.xattrsOf(q)
	if err1 != nil || err2 != nil || len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if w, ok := b[k]; !ok || w != v {
			return false
		}
	}
	return true
}

// xattrsOf returns the extended attributes of the file at the path p.
func (l *linker) xattrsOf(p string) (map[string]string, error) {
	fsys, rel, err := l.inv.Resolve(p)
	if err != nil {
		return nil, err //nolint:wrapcheck // only the answer counts
	}
	x, ok := vfs.XattrsOf(fsys)
	if !ok {
		return nil, nil
	}
	names, err := x.Listxattr(rel, false)
	if errors.Is(err, errors.ErrUnsupported) || errors.Is(err, syscall.ENOTSUP) {
		return nil, nil
	}
	if err != nil {
		return nil, err //nolint:wrapcheck // as above
	}
	m := make(map[string]string, len(names))
	for _, n := range names {
		v, err := x.Getxattr(rel, n, false)
		if err != nil {
			return nil, err //nolint:wrapcheck // as above
		}
		m[n] = string(v)
	}
	return m, nil
}

// showErr returns the path p for the standard error.
func (l *linker) showErr(p string) string { return quotestyle.Terminal(l.inv, 2, p) }
