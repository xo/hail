package cpio

import (
	"bufio"
	"errors"
	"io"
	"io/fs"
	"slices"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/quotestyle"
	"github.com/xo/hail/internal/ptrsort"
	"github.com/xo/hail/vfs"
)

// creation holds the state of a run that writes an archive.
type creation struct {
	*copier
	out *bufio.Writer
	// n is the number of bytes that were written, and the number of bytes
	// of the first block that an old archive holds already.
	n int64
	// waiting holds the names of the files with more names, in the formats
	// newc and crc, until cpio saw each name of the file. count is the
	// number of names that waited so far.
	waiting map[fileKey][]*input
	count   int
	// inodes holds the new numbers of the inodes for --renumber-inodes, and
	// inode is the next one.
	inodes map[fileKey]uint64
	inode  uint64
}

// input is a file that cpio stores.
type input struct {
	h *header
	// path is the name of the file as the user gave it.
	path string
	fi   fs.FileInfo
	// place is the place of a name among the names that waited.
	place int
}

// eachName calls do for each name of the standard input.
func (c *copier) eachName(do func(name string) error) error {
	r := bufio.NewReader(c.inv.Stdin)
	end := byte('\n')
	if c.o.null {
		end = 0
	}
	for {
		if err := c.ctx.Err(); err != nil {
			return err
		}
		name, err := r.ReadString(end)
		if n := len(name); n > 0 && name[n-1] == end {
			name = name[:n-1]
		} else if err != nil && name == "" {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		if name == "" {
			quotestyle.Errorf(c.inv, "blank line ignored")
			continue
		}
		if err := do(name); err != nil {
			return err
		}
	}
}

// stat returns the information of the file name, and follows a symbolic link
// with -L. It returns false after a message.
func (c *copier) stat(name string) (fs.FileInfo, bool) {
	stat := c.files.Lstat
	if c.o.deref {
		stat = c.files.Stat
	}
	fi, err := stat(name)
	if err != nil {
		c.warn("%s: Cannot stat: %s", name, applet.ErrorText(err))
		return nil, false
	}
	return fi, true
}

// headerOf returns the header of the file that fi describes.
func headerOf(name string, fi fs.FileInfo) *header {
	h := &header{name: name, mode: modeOf(fi.Mode()), nlink: 1, mtime: fi.ModTime().Unix()}
	if h.kind() == typeFile {
		h.size = fi.Size()
	}
	if st, ok := vfs.StatOf(fi); ok {
		h.ino, h.nlink = st.Ino, uint32(st.Nlink)
		h.uid, h.gid = uint32(st.UID), uint32(st.GID)
		h.devMajor, h.devMinor = devParts(st.Dev)
		if h.kind() == typeChar || h.kind() == typeBlock {
			h.rdevMajor, h.rdevMinor = devParts(st.Rdev)
		}
	} else if id, nlink, ok := vfs.FileID(fi); ok {
		h.devMinor, h.ino, h.nlink = uint32(id[0]), id[1], uint32(nlink)
	}
	return h
}

// create creates an archive, or appends to one.
func (c *copier) create() applet.Result {
	if c.o.format == formatNone {
		c.o.format = formatBin
	}
	w := &creation{copier: c, waiting: map[fileKey][]*input{}, inodes: map[fileKey]uint64{}}
	c.links = map[fileKey]string{}
	out := c.inv.Stdout
	var f vfs.File
	if c.o.fileSet {
		if c.remote(c.o.file) {
			return applet.Exit(statusFail)
		}
		var res applet.Result
		var ok bool
		if f, res, ok = w.open(); !ok {
			return res
		}
		defer f.Close()
		out = f
	}
	if res, ok := c.changeDir(false); !ok {
		return res
	}
	first := w.n
	w.out = bufio.NewWriterSize(out, 64*1024)
	err := c.eachName(w.add)
	if err == nil {
		err = w.finish()
	}
	if err == nil {
		err = w.out.Flush()
	}
	if f != nil && err == nil {
		err = f.Close()
	}
	switch {
	case c.ctx.Err() != nil:
		return applet.Canceled(c.ctx)
	case err != nil && f == nil:
		return c.inv.WriteError(err)
	case err != nil:
		return c.fatal("%s: Cannot write: %s", c.o.file, applet.ErrorText(err))
	}
	c.endDots()
	return c.end(w.n - first + first%c.o.blockSize)
}

// open opens the archive of -F or -O. With -A, it goes to the trailer of the
// archive, so that the new files take its place.
func (w *creation) open() (vfs.File, applet.Result, bool) {
	name := w.o.file
	flag := vfs.O_WRONLY | vfs.O_CREATE | vfs.O_TRUNC
	if w.o.appendTo {
		flag = vfs.O_RDWR
	}
	f, err := w.inv.OpenFile(name, flag, 0o666)
	if err != nil {
		return nil, w.fatal("Cannot open %s: %s", name, applet.ErrorText(err)), false
	}
	if !w.o.appendTo {
		return f, applet.Result{}, true
	}
	end, err := w.archiveEnd(f)
	if err != nil {
		_ = f.Close()
		return nil, w.readResult(err), false
	}
	s, ok := f.(io.Seeker)
	if !ok {
		err = errors.ErrUnsupported
	} else {
		_, err = s.Seek(end, io.SeekStart)
	}
	if err != nil {
		_ = f.Close()
		return nil, w.fatal("Cannot seek in %s: %s", name, applet.ErrorText(err)), false
	}
	w.n = end
	return f, applet.Result{}, true
}

// archiveEnd returns the offset of the end of the last file of the archive r.
// The archive has the format of -H.
func (w *creation) archiveEnd(r io.Reader) (int64, error) {
	a := w.newArchive(r)
	var end int64
	for {
		h, err := a.next()
		if errors.Is(err, errEnd) {
			return end, nil
		}
		if err != nil {
			return 0, err
		}
		if err := a.data(h).drain(); err != nil {
			return 0, err
		}
		end = a.n
	}
}

// add stores the file name.
func (w *creation) add(name string) error {
	fi, ok := w.stat(name)
	if !ok {
		return nil
	}
	path := name
	tar := w.o.format.isTar()
	if m := modeOf(fi.Mode()) & typeMask; tar && (m == typeDir || m == typeSocket) && !strings.HasSuffix(name, "/") {
		name += "/"
	}
	h := headerOf(trimName(name), fi)
	in := &input{h: h, path: path, fi: fi}
	key := h.key()
	w.changeNumbers(h)
	if w.o.relative {
		h.name = w.stripPrefix(h.name)
	}
	if w.o.truncate {
		for _, s := range h.truncated(w.o.format) {
			quotestyle.Errorf(w.inv, "%s: truncating %s", h.name, s)
		}
	}
	var stored bool
	var err error
	switch h.kind() {
	case typeFile:
		stored, err = w.addFile(in, key)
	case typeLink:
		fsys, rel, err := w.files.Resolve(in.path)
		if err == nil {
			h.link, err = fs.ReadLink(fsys, rel)
		}
		if err != nil {
			w.warn("%s: Cannot readlink: %s", in.path, applet.ErrorText(err))
			return nil
		}
		stored, err = w.write(in, nil)
	default:
		if h.special() && w.o.format == formatTar {
			quotestyle.Errorf(w.inv, "%s not dumped: not a regular file", name)
			return nil
		}
		if h.special() && tar && w.oldName(in, key) {
			h.hard = true
		}
		stored, err = w.write(in, nil)
	}
	if stored {
		w.named(name)
	}
	return err
}

// changeNumbers changes the numbers of h as --reproducible asks, and gives it
// the owner of -R.
func (w *creation) changeNumbers(h *header) {
	if w.o.renumber {
		// Only a file with more names keeps its number, as in the reference.
		n, ok := w.inodes[h.key()]
		if !ok {
			n = w.inode
			w.inode++
			if h.nlink > 1 {
				w.inodes[h.key()] = n
			}
		}
		h.ino = n
	}
	if w.o.ignoreDev {
		h.devMajor, h.devMinor = 0, 0
	}
	if w.o.ignoreLink && h.kind() == typeDir {
		h.nlink = 2
	}
	if w.o.uid != -1 {
		h.uid = uint32(w.o.uid)
	}
	if w.o.gid != -1 {
		h.gid = uint32(w.o.gid)
	}
	if w.o.format == formatUstar {
		h.uname, h.gname = w.userName(int(h.uid)), w.groupName(int(h.gid))
	}
}

// oldName sets the link of the file in to the name under which a tar archive
// holds the file already. It returns false for a new file.
func (w *creation) oldName(in *input, key fileKey) bool {
	old, ok := w.links[key]
	if !ok {
		w.links[key] = in.path
		return false
	}
	in.h.link = old
	return true
}

// addFile stores the regular file in. It returns false when the file cannot
// be read. In the formats newc and crc, a file with more names waits until
// cpio saw them all.
func (w *creation) addFile(in *input, key fileKey) (bool, error) {
	if w.o.format.isTar() && w.oldName(in, key) {
		in.h.hard, in.h.size = true, 0
		return w.write(in, nil)
	}
	if !w.o.format.isNew() || in.h.nlink < 2 {
		return w.writeFile(in)
	}
	if group := w.waiting[key]; len(group)+1 >= int(in.h.nlink) {
		delete(w.waiting, key)
		for _, old := range slices.Backward(group) {
			if err := w.writeEmpty(old); err != nil {
				return false, err
			}
		}
		return w.writeFile(in)
	}
	w.count++
	in.place = w.count
	w.waiting[key] = append(w.waiting[key], in)
	return true, nil
}

// writeEmpty stores the name in of a file whose data comes with a later name.
func (w *creation) writeEmpty(in *input) error {
	h := *in.h
	h.size = 0
	_, err := w.write(&input{h: &h, path: in.path}, nil)
	return err
}

// writeWaiting stores the names of the files whose other names cpio did not
// see, the last one first. The last name that it stores of each file holds the
// data.
func (w *creation) writeWaiting() error {
	type name struct {
		in   *input
		data bool
	}
	var names []name
	for _, group := range w.waiting {
		for i, in := range group {
			names = append(names, name{in, i == 0})
		}
	}
	ptrsort.Func(names, func(a, b *name) int { return b.in.place - a.in.place })
	for _, n := range names {
		var err error
		if n.data {
			_, err = w.writeFile(n.in)
		} else {
			err = w.writeEmpty(n.in)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// writeFile stores the regular file in with its data. It returns false, after
// a message, when the file cannot be read.
func (w *creation) writeFile(in *input) (bool, error) {
	f, err := w.files.Open(in.path)
	if err != nil {
		w.warn("%s: Cannot open: %s", in.path, applet.ErrorText(err))
		return false, nil
	}
	defer func() { _ = f.Close() }()
	if w.o.format == formatCRC {
		if in.h.check, err = sumOf(io.LimitReader(f, in.h.size)); err == nil {
			_ = f.Close()
			f, err = w.files.Open(in.path)
		}
		if err != nil {
			w.warn("%s: Cannot read: %s", in.path, applet.ErrorText(err))
			return false, nil
		}
	}
	stored, err := w.write(in, f)
	if stored && w.o.resetAtime {
		w.resetTime(in.path, in.fi)
	}
	return stored, err
}

// sumOf returns the sum of the bytes of r.
func sumOf(r io.Reader) (uint32, error) {
	var sum uint32
	buf := make([]byte, 32*1024)
	for {
		n, err := r.Read(buf)
		for _, c := range buf[:n] {
			sum += uint32(c)
		}
		if errors.Is(err, io.EOF) {
			return sum, nil
		}
		if err != nil {
			return 0, err
		}
	}
}

// resetTime gives the file name the times of fi, which cpio read before it
// read the file.
func (c *copier) resetTime(name string, fi fs.FileInfo) {
	st, ok := vfs.StatOf(fi)
	if !ok {
		return
	}
	_ = c.at(name, func(fsys fs.FS, rel string) error {
		return vfs.Chtimes(fsys, rel, st.Atime, st.Mtime, true)
	})
}

// write writes the header of in, and then its data from data. A file that the
// format cannot hold gives a message only, and stored is then false. An error
// comes from the output.
func (w *creation) write(in *input, data io.Reader) (stored bool, err error) {
	h := in.h
	tar := w.o.format.isTar()
	text := ""
	if h.kind() == typeLink && !tar {
		text, h.size = h.link, int64(len(h.link))
	}
	b, err := h.encode(w.o.format)
	if err != nil {
		quotestyle.Errorf(w.inv, "%s: %v", h.name, err)
		// The reference names a link that it leaves out, and not a file.
		return errors.Is(err, errLinkLong), nil
	}
	if err := w.put(b); err != nil {
		return false, err
	}
	if err := w.put([]byte(text)); err != nil {
		return false, err
	}
	if data != nil {
		n, err := io.Copy(ioWriter(w.put), &contextReader{w.copier, io.LimitReader(data, h.size), in.path})
		if err != nil {
			return false, err
		}
		if n < h.size {
			quotestyle.Errorf(w.inv, "File %s shrunk by %d bytes, padding with zeros", in.path, h.size-n)
			if err := w.zeros(h.size - n); err != nil {
				return false, err
			}
		}
	}
	return true, w.zeros(pad(h.size, w.o.format.align()))
}

// ioWriter is a function that writes.
type ioWriter func([]byte) error

// Write writes b.
func (f ioWriter) Write(b []byte) (int, error) {
	if err := f(b); err != nil {
		return 0, err
	}
	return len(b), nil
}

// contextReader reads the file path. It ends when the run is canceled, and
// turns an error of the file into a message and the end of the file.
type contextReader struct {
	c    *copier
	r    io.Reader
	path string
}

// Read reads the file.
func (r *contextReader) Read(b []byte) (int, error) {
	if err := r.c.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := r.r.Read(b)
	if err != nil && !errors.Is(err, io.EOF) {
		r.c.warn("%s: Cannot read: %s", r.path, applet.ErrorText(err))
		err = io.EOF
	}
	return n, err
}

// put writes b to the archive.
func (w *creation) put(b []byte) error {
	n, err := w.out.Write(b)
	w.n += int64(n)
	return err
}

// zeros writes n zeros to the archive.
func (w *creation) zeros(n int64) error {
	buf := make([]byte, min(n, 32*1024))
	for n > 0 {
		b := buf[:min(n, int64(len(buf)))]
		if err := w.put(b); err != nil {
			return err
		}
		n -= int64(len(b))
	}
	return nil
}

// finish stores the files that still wait, and writes the end of the archive.
func (w *creation) finish() error {
	if err := w.writeWaiting(); err != nil {
		return err
	}
	if w.o.format.isTar() {
		if err := w.zeros(2 * tarBlock); err != nil {
			return err
		}
	} else {
		b, err := (&header{name: trailer, nlink: 1}).encode(w.o.format)
		if err != nil {
			return err
		}
		if err := w.put(b); err != nil {
			return err
		}
	}
	return w.zeros(pad(w.n, w.o.blockSize))
}
