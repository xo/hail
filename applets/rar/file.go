package rar

import (
	"errors"
	"io"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"sync"

	"github.com/xo/hail/vfs"
	"github.com/xo/magic/compress/rar"
)

// memoryLimit is the size of the largest archive that hail reads from a
// file system that cannot read at a place.
const memoryLimit = 1 << 30

// maxComment is the size of the largest comment that hail writes, which is
// the limit of RAR.
const maxComment = 256 << 10

// diskFile is a file that the program writes and reads back.
type diskFile struct {
	vfs.File
	p *program
	// spool is true for a temporary file of the library, which -limd does not
	// count.
	spool bool
	mu    sync.Mutex
}

// Write writes at the current offset, until the context of the program ends.
func (d *diskFile) Write(b []byte) (int, error) {
	if err := d.check(len(b)); err != nil {
		return 0, err
	}
	return d.File.Write(b)
}

// check returns an error when the program must stop before it writes n bytes.
func (d *diskFile) check(n int) error {
	if err := d.p.ctx.Err(); err != nil {
		return err
	}
	if d.spool {
		return nil
	}
	return d.p.countWrite(n)
}

// WriteAt writes at the offset off.
func (d *diskFile) WriteAt(b []byte, off int64) (int, error) {
	if err := d.check(len(b)); err != nil {
		return 0, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if w, ok := d.File.(io.WriterAt); ok {
		return w.WriteAt(b, off)
	}
	s, ok := d.File.(io.Seeker)
	if !ok {
		return 0, errors.ErrUnsupported
	}
	if _, err := s.Seek(off, io.SeekStart); err != nil {
		return 0, err
	}
	return d.File.Write(b)
}

// ReadAt reads from the offset off.
func (d *diskFile) ReadAt(b []byte, off int64) (int, error) {
	if err := d.p.ctx.Err(); err != nil {
		return 0, err
	}
	r, ok := d.File.(io.ReaderAt)
	if !ok {
		return 0, errors.ErrUnsupported
	}
	return r.ReadAt(b, off)
}

// size returns the size of the file.
func (d *diskFile) size() (int64, error) {
	fi, err := d.Stat()
	if err != nil {
		return 0, err
	}
	return fi.Size(), nil
}

// tempFile is a temporary file that the program did not remove or rename.
type tempFile struct {
	name string
	// done is that of [applet.Invocation.OpenUnfinished].
	done func()
}

// openTemp makes a temporary file beside the path base, and returns its
// path. The program removes it at its end, unless rename moves it.
func (p *program) openTemp(base string, perm fs.FileMode) (*diskFile, string, error) {
	for i := 0; ; i++ {
		name := base + ".tmp" + strconv.Itoa(i)
		f, done, err := p.create(name, perm)
		if err == nil {
			p.temps = append(p.temps, tempFile{name, done})
			return f, name, nil
		}
		if !errors.Is(err, fs.ErrExist) || i == 100000 {
			return nil, "", err
		}
	}
}

// create makes the new file name. It fails when the file exists, and so
// never follows a link. done is that of [applet.Invocation.OpenUnfinished].
func (p *program) create(name string, perm fs.FileMode) (df *diskFile, done func(), err error) {
	fsys, rel, err := p.inv.Resolve(name)
	if err != nil {
		return nil, nil, err
	}
	f, done, err := p.inv.OpenUnfinishedIn(fsys, rel, vfs.O_RDWR|vfs.O_CREATE|vfs.O_EXCL, perm)
	if err != nil {
		return nil, nil, err
	}
	return &diskFile{File: f, p: p}, done, nil
}

// tempBase returns the start of the path of a temporary file for the file
// name: beside it, or in the folder of -w.
func (p *program) tempBase(name string) string {
	if p.o.workDir == "" {
		return name
	}
	return path.Join(p.o.workDir, path.Base(name))
}

// spool returns the function that makes the temporary files of the library.
func (p *program) spool(name string) func() (rar.TempFile, error) {
	base := p.tempBase(name)
	return func() (rar.TempFile, error) {
		f, _, err := p.openTemp(base, 0o600)
		if err != nil {
			return nil, err
		}
		f.spool = true
		return f, nil
	}
}

// removeTemps removes the temporary files that are left.
func (p *program) removeTemps() {
	for _, t := range p.temps {
		_ = p.unlink(t.name)
		t.done()
	}
	p.temps = nil
}

// unlink removes the file or the empty folder name.
func (p *program) unlink(name string) error {
	fsys, rel, err := p.inv.Resolve(name)
	if err != nil {
		return err
	}
	return vfs.Remove(fsys, rel)
}

// rename moves the file from to the path to, which it replaces.
func (p *program) rename(from, to string) error {
	fsys, rel, err := p.inv.Resolve(from)
	if err != nil {
		return err
	}
	_, relTo, err := p.inv.Resolve(to)
	if err != nil {
		return err
	}
	if err := vfs.Rename(fsys, rel, relTo); err != nil {
		return err
	}
	p.temps = slices.DeleteFunc(p.temps, func(t tempFile) bool {
		if t.name != from {
			return false
		}
		t.done()
		return true
	})
	return nil
}

// lstat returns the information of the file name, and does not follow a
// link.
func (p *program) lstat(name string) (fs.FileInfo, error) {
	return p.inv.Lstat(name)
}

// exists reports whether a file or a link has the name name.
func (p *program) exists(name string) bool {
	_, err := p.lstat(name)
	return err == nil
}

// newMode returns the mode of a new archive, which replaces the file old
// when it is not "".
func (p *program) newMode(old string) fs.FileMode {
	if old != "" {
		if fi, err := p.inv.Stat(old); err == nil {
			return fi.Mode().Perm()
		}
	}
	return 0o666 &^ p.inv.Umask
}

// extent is a header that the library read, and where it ends.
type extent struct {
	start, end int64
}

// headerStep is the size of the parts in which the library reads a long
// header.
const headerStep = 1 << 20

// volume is a file of an archive that is open. It keeps the places that the
// library reads, for the percentages.
type volume struct {
	path string
	size int64
	r    io.ReaderAt
	f    io.Closer
	// arc gives the headers of this volume alone.
	arc *rar.Reader

	mu sync.Mutex
	// headers holds the headers, in their order. The library reads each
	// one from its start, more than once, and then goes to the next.
	headers []extent
	// scanned is true after the library read the headers.
	scanned bool
	// at is the end of the highest read after that.
	at int64
}

// ReadAt implements io.ReaderAt.
func (v *volume) ReadAt(b []byte, off int64) (int, error) {
	n, err := v.r.ReadAt(b, off)
	v.mu.Lock()
	defer v.mu.Unlock()
	end := off + int64(n)
	if v.scanned {
		v.at = max(v.at, end)
		return n, err
	}
	if k := len(v.headers); k > 0 {
		if h := &v.headers[k-1]; off >= h.start && off <= h.end && (off-h.start)%headerStep == 0 {
			h.end = max(h.end, end)
			return n, err
		}
	}
	v.headers = append(v.headers, extent{off, end})
	return n, err
}

// position returns the end of the highest read of data.
func (v *volume) position() int64 {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.at
}

// layout returns the end of the data of each file of the volume. An end is 0
// when it is not known.
func (v *volume) layout() []int64 {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.scanned = true
	var skip int64
	if v.arc.Format >= rar.RAR15 {
		skip = 7
	}
	// The first reads look for the start of the archive.
	h := v.headers
	for len(h) > 0 && (h[0].start < v.arc.SFXSize+skip || len(h) > 1 && h[1].start <= h[0].start) {
		h = h[1:]
	}
	if v.arc.Format >= rar.RAR50 && v.arc.Encrypted && len(h) > 0 {
		h = h[1:]
	}
	next := func(i int) int64 {
		if i+1 < len(h) {
			return h[i+1].start
		}
		return v.size
	}
	if v.arc.Format >= rar.RAR15 && len(h) > 0 {
		// The main header holds no file.
		h = h[1:]
	}
	var ends []int64
	for _, f := range v.arc.Files {
		end := int64(0)
		for i := range h {
			if next(i)-h[i].end == f.PackedSize {
				end = next(i)
				h = h[i+1:]
				break
			}
		}
		ends = append(ends, end)
	}
	return ends
}
