package cpio

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/mode"
	"github.com/xo/hail/applets/internal/quotestyle"
	"github.com/xo/hail/pattern"
	"github.com/xo/hail/vfs"
)

// extraction holds the state of a run that reads an archive.
type extraction struct {
	*copier
	a   *archive
	out *bufio.Writer
	// waiting holds the names of files with more names whose data did not
	// come yet, in the formats newc and crc.
	waiting []*header
	// answers gives the new names of -r.
	answers *bufio.Reader
	now     time.Time
	zone    *time.Location
}

// read lists or extracts the files of the archive.
func (c *copier) read() applet.Result {
	in := c.inv.Stdin
	if c.o.fileSet {
		if c.remote(c.o.file) {
			return applet.Exit(statusFail)
		}
		f, err := c.inv.Open(c.o.file)
		if err != nil {
			return c.fatal("Cannot open %s: %s", c.o.file, applet.ErrorText(err))
		}
		defer f.Close()
		in = f
	}
	if res, ok := c.changeDir(c.o.makeDirs); !ok {
		return res
	}
	if !c.readPatterns() {
		return applet.Exit(statusFail)
	}
	x := &extraction{copier: c, a: c.newArchive(in), out: bufio.NewWriter(c.inv.Stdout), now: c.inv.Now(), zone: c.inv.Zone()}
	c.links, c.linkNames, c.linkIDs = map[fileKey]string{}, map[string]int{}, map[[2]uint64]int{}
	if c.o.rename {
		tty, err := c.inv.OpenFile("/dev/tty", vfs.O_RDWR, 0)
		if err != nil {
			return c.fatal("/dev/tty: %s", applet.ErrorText(err))
		}
		defer tty.Close()
		x.answers = bufio.NewReader(tty)
	}
	err := x.files()
	if werr := x.out.Flush(); werr != nil {
		return c.inv.WriteError(werr)
	}
	if err == nil {
		c.endDots()
		x.linkWaiting()
	}
	c.finishExtraction()
	if err != nil {
		var we *writeError
		if errors.As(err, &we) {
			return c.inv.WriteError(we.err)
		}
		return c.readResult(err)
	}
	n := x.a.n
	if !c.o.formatSet {
		// The reference reads a block of 512 bytes to find the format.
		n = max(n, 512)
	}
	return c.end(n)
}

// readPatterns reads the patterns of the files of -E.
func (c *copier) readPatterns() bool {
	for _, name := range c.o.patFiles {
		f, err := c.inv.Open(name)
		if err != nil {
			c.fatal("%s: Cannot open: %s", name, applet.ErrorText(err))
			return false
		}
		s := bufio.NewScanner(f)
		s.Buffer(nil, 1<<20)
		for s.Scan() {
			if s.Text() != "" {
				c.o.patterns = append(c.o.patterns, s.Text())
			}
		}
		err = s.Err()
		_ = f.Close()
		if err != nil {
			c.fatal("%s: Cannot read: %s", name, applet.ErrorText(err))
			return false
		}
	}
	return true
}

// writeError is an error of a write to the standard output.
type writeError struct {
	err error
}

func (e *writeError) Error() string { return e.err.Error() }

// files handles each file of the archive.
func (x *extraction) files() error {
	for {
		if err := x.ctx.Err(); err != nil {
			return err
		}
		h, err := x.a.next()
		if errors.Is(err, errEnd) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := x.file(h); err != nil {
			return err
		}
	}
}

// file handles the file h. It returns an error only when the archive cannot
// be read, or the standard output cannot be written.
func (x *extraction) file(h *header) error {
	data := x.a.data(h)
	matched := x.matches(h.name)
	switch {
	case !matched:
		if !x.o.list && !x.o.verify && !x.o.toStdout {
			if err := x.giveData(h, data); err != nil {
				return err
			}
		}
	case x.o.list:
		x.list(h)
	case x.o.verify:
		if h.kind() == typeLink {
			break
		}
		if x.a.format == formatCRC && h.kind() == typeFile {
			if err := x.copyData(io.Discard, h, data); err != nil {
				return err
			}
		}
		x.named(h.name)
	case x.o.toStdout:
		if h.kind() == typeFile {
			if err := x.copyData(x.out, h, data); err != nil {
				return err
			}
		} else if !h.special() && h.kind() != typeDir && h.kind() != typeLink {
			quotestyle.Errorf(x.inv, "%s: unknown file type", h.name)
		}
		x.named(h.name)
	default:
		if err := x.extract(h, data); err != nil {
			return err
		}
	}
	return data.drain()
}

// matches reports whether the name name matches a pattern, or whether it
// matches none with -f. "*" matches a "/".
func (x *extraction) matches(name string) bool {
	if len(x.o.patterns) == 0 {
		return true
	}
	var m pattern.Mode
	if x.inv.UTF8() {
		m = pattern.UTF8
	}
	for _, p := range x.o.patterns {
		if pattern.Match(p, name, m) {
			return !x.o.nonmatch
		}
	}
	return x.o.nonmatch
}

// list writes the line of h for -t.
func (x *extraction) list(h *header) {
	if x.o.verbose {
		x.longLine(h)
	} else {
		name, end := x.shown(h.name), "\n"
		if x.o.null {
			name, end = h.name, "\x00"
		}
		_, _ = x.out.WriteString(name + end)
	}
}

// shown returns the name s of the archive as -t writes it: as GNU cpio does,
// but on a terminal with no control character.
func (x *extraction) shown(s string) string {
	return quotestyle.Terminal(x.inv, 1, s)
}

// halfYear is the age in seconds from which a listing shows the year of a
// file in place of the time, as ls does.
const halfYear = 31556952 / 2

// longLine writes the line of h for -tv.
func (x *extraction) longLine(h *header) {
	letter := "?"
	switch h.kind() {
	case typeFile:
		letter = "-"
	case typeDir:
		letter = "d"
	case typeLink:
		letter = "l"
	case typeChar:
		letter = "c"
	case typeBlock:
		letter = "b"
	case typeFifo:
		letter = "p"
	case typeSocket:
		letter = "s"
	}
	size := fmt.Sprintf("%8d", h.size)
	if letter == "c" || letter == "b" {
		size = fmt.Sprintf("%3d, %3d", h.rdevMajor, h.rdevMinor)
	}
	mtime := time.Unix(h.mtime, 0).In(x.zone)
	layout := "Jan _2  2006"
	if age := x.now.Unix() - h.mtime; age >= 0 && age < halfYear {
		layout = "Jan _2 15:04"
	}
	_, _ = fmt.Fprintf(x.out, "%s%s %3d %-8.8s %-8.8s %s %s %s", letter, mode.String(h.mode&mode.All), h.nlink,
		x.userName(int(h.uid)), x.groupName(int(h.gid)), size, mtime.Format(layout), x.shown(h.name))
	if h.kind() == typeLink {
		_, _ = x.out.WriteString(" -> " + x.shown(h.link))
	}
	_ = x.out.WriteByte('\n')
}

// rename asks for a new name for h. It returns false for an empty answer,
// which leaves the file out.
func (x *extraction) rename(h *header) bool {
	_, _ = fmt.Fprintf(x.inv.Stderr, "rename %s -> ", quotestyle.Terminal(x.inv, 2, h.name))
	line, _ := x.answers.ReadString('\n')
	h.name = strings.TrimSuffix(line, "\n")
	return h.name != ""
}

// safeName returns the name of a file, or the name that a hard link links to,
// as cpio extracts it. It returns false, after a message, for a name that
// leads out of the folder.
func (x *extraction) safeName(name string) (string, bool) {
	if x.o.absolute {
		return name, true
	}
	if escapes(name) {
		x.warn("%s: Member name contains '..'", name)
		return "", false
	}
	return x.stripPrefix(name), true
}

// extract extracts the file h, whose data is data.
func (x *extraction) extract(h *header, data *fileData) error {
	if x.o.rename && !x.rename(h) {
		return nil
	}
	var ok bool
	if h.name, ok = x.safeName(h.name); !ok {
		return nil
	}
	if h.kind() == typeDir {
		if t := strings.TrimRight(h.name, "/"); t != "" {
			h.name = t
		}
	}
	if exists, ok := x.makeRoom(h.name, h.mtime, h.kind() == typeDir); ok {
		x.dropLink(h.name)
		if err := x.place(h, data, exists); err != nil {
			return err
		}
	}
	if err := data.drain(); err != nil {
		return err
	}
	x.named(h.name)
	return nil
}

// place puts the file h in its place, where exists is true for a folder that
// is there already.
func (x *extraction) place(h *header, data *fileData, exists bool) error {
	switch h.kind() {
	case typeFile:
		return x.regular(h, data)
	case typeDir:
		x.folder(h, exists)
	case typeLink:
		x.placeholder(h)
	case typeChar, typeBlock, typeFifo, typeSocket:
		x.device(h)
	default:
		quotestyle.Errorf(x.inv, "%s: unknown file type", h.name)
	}
	return nil
}

// regular extracts the regular file h.
func (x *extraction) regular(h *header, data *fileData) error {
	if h.hard {
		if target, ok := x.safeName(h.link); ok {
			if !x.hardLink(target, h.name) {
				quotestyle.Errorf(x.inv, "cannot link %s to %s: %s", target, h.name, applet.ErrorText(x.linkErr))
			}
		}
		return nil
	}
	more := h.nlink > 1 && !x.a.format.isTar()
	if more && x.a.format.isNew() && h.size == 0 {
		x.waiting = append(x.waiting, h)
		return nil
	}
	if more && x.linkTo(h) {
		return nil
	}
	made, err := x.create(h, data)
	if err == nil && made && more && x.a.format.isNew() {
		x.linkSame(h)
	}
	return err
}

// linkSame makes each name that waits for the data of the new file h a hard
// link to it, the last name first.
func (x *extraction) linkSame(h *header) {
	x.links[h.key()] = h.name
	for i := len(x.waiting) - 1; i >= 0; i-- {
		if w := x.waiting[i]; w.key() == h.key() {
			x.waiting = append(x.waiting[:i], x.waiting[i+1:]...)
			if w.name != h.name && !x.hardLink(h.name, w.name) {
				quotestyle.Errorf(x.inv, "cannot link %s to %s: %s", w.name, h.name, applet.ErrorText(x.linkErr))
			}
		}
	}
}

// linkTo makes h a hard link to the file that cpio extracted before for the
// same inode. It returns false when h needs a file of its own, whose name it
// remembers.
func (c *copier) linkTo(h *header) bool {
	old, ok := c.links[h.key()]
	if ok && old != h.name && c.hardLink(old, h.name) {
		return true
	}
	if !ok {
		c.links[h.key()] = h.name
	}
	return false
}

// giveData gives the data of the file h, which cpio leaves out, to the last
// name of the file that waits for it.
func (x *extraction) giveData(h *header, data *fileData) error {
	if h.kind() != typeFile || h.size == 0 || h.nlink < 2 {
		return nil
	}
	for i, w := range slices.Backward(x.waiting) {
		if w.key() != h.key() {
			continue
		}
		x.waiting = append(x.waiting[:i], x.waiting[i+1:]...)
		w.size, w.check = h.size, h.check
		made, err := x.create(w, data)
		if err == nil && made {
			x.linkSame(w)
		}
		return err
	}
	return nil
}

// linkWaiting makes the files that still wait for their data at the end of the
// archive. A file with more names and no data is empty.
func (x *extraction) linkWaiting() {
	for i := len(x.waiting) - 1; i >= 0; i-- {
		if w := x.waiting[i]; !x.linkTo(w) {
			_, _ = x.create(w, x.a.data(w))
		}
	}
	x.waiting = nil
}

// create makes the regular file h with the data data. An error of the file
// gives a message, and made is then false. Only an error of the archive is
// returned.
func (x *extraction) create(h *header, data *fileData) (made bool, err error) {
	f, ok := x.createFile(h.name)
	if !ok {
		return false, nil
	}
	var w io.Writer = f
	var holes *sparseWriter
	if s, ok := f.(seekTruncater); ok && x.o.sparse {
		holes = &sparseWriter{f: s, w: f}
		w = holes
	}
	err = x.copyData(w, h, data)
	if err == nil && holes != nil {
		if werr := holes.end(); werr != nil {
			err = &writeError{werr}
		}
	}
	if cerr := f.Close(); err == nil && cerr != nil {
		err = &writeError{cerr}
	}
	var we *writeError
	if errors.As(err, &we) {
		x.warn("%s: Cannot write: %s", h.name, applet.ErrorText(we.err))
		return false, nil
	}
	if err != nil {
		return false, err
	}
	x.setAttributes(h)
	return true, nil
}

// copyData copies the data of h to w, with the changes of -b, -s and -S, and
// checks its sum.
func (x *extraction) copyData(w io.Writer, h *header, data io.Reader) error {
	swapHalf, swapBytes := x.o.swapHalf, x.o.swapBytes
	if swapHalf && h.size%4 != 0 {
		quotestyle.Errorf(x.inv, "cannot swap halfwords of %s: odd number of halfwords", h.name)
		swapHalf = false
	}
	if swapBytes && h.size%2 != 0 {
		quotestyle.Errorf(x.inv, "cannot swap bytes of %s: odd number of bytes", h.name)
		swapBytes = false
	}
	var sum uint32
	buf := make([]byte, min(h.size, 32*1024))
	for left := h.size; left > 0; {
		b := buf[:min(left, int64(len(buf)))]
		n, err := io.ReadFull(data, b)
		if err != nil {
			if _, werr := w.Write(b[:n]); werr != nil {
				return &writeError{werr}
			}
			return readError(err)
		}
		left -= int64(n)
		for _, c := range b {
			sum += uint32(c)
		}
		swap(b, swapHalf, swapBytes)
		if _, err := w.Write(b); err != nil {
			return &writeError{err}
		}
	}
	if x.a.format == formatCRC && sum != h.check {
		quotestyle.Errorf(x.inv, "%s: checksum error (0x%x, should be 0x%x)", h.name, sum, h.check)
	}
	return nil
}

// swap swaps the halfwords of each word of b and the bytes of each halfword.
func swap(b []byte, half, bytes bool) {
	if half {
		for ; len(b) >= 4; b = b[4:] {
			if bytes {
				b[0], b[1], b[2], b[3] = b[3], b[2], b[1], b[0]
			} else {
				b[0], b[1], b[2], b[3] = b[2], b[3], b[0], b[1]
			}
		}
		return
	}
	for ; bytes && len(b) >= 2; b = b[2:] {
		b[0], b[1] = b[1], b[0]
	}
}

// seekTruncater is a file that can hold holes.
type seekTruncater interface {
	io.Seeker
	Truncate(size int64) error
}

// sparseWriter writes a file, and leaves a hole for each block of zeros.
type sparseWriter struct {
	f    seekTruncater
	w    io.Writer
	size int64
	// hole is the length of the hole before the next block.
	hole int64
}

// Write writes the blocks of b that are not zeros.
func (s *sparseWriter) Write(b []byte) (int, error) {
	for p := b; len(p) > 0; {
		n := min(len(p), 512)
		block := p[:n]
		p = p[n:]
		s.size += int64(n)
		if bytes.Count(block, []byte{0}) == n {
			s.hole += int64(n)
			continue
		}
		if s.hole > 0 {
			if _, err := s.f.Seek(s.hole, io.SeekCurrent); err != nil {
				return 0, err
			}
			s.hole = 0
		}
		if _, err := s.w.Write(block); err != nil {
			return 0, err
		}
	}
	return len(b), nil
}

// end gives the file its size when it ends with a hole.
func (s *sparseWriter) end() error {
	if s.hole == 0 {
		return nil
	}
	return s.f.Truncate(s.size)
}

// symlink is a symbolic link that cpio makes at the end of an extraction. id
// is the key of the empty file that holds its place until then. h is nil when
// another file took the place.
type symlink struct {
	h  *header
	id [2]uint64
}

// delayedDir is a folder whose mode and time cpio sets at the end, because its
// mode does not let cpio write in it.
type delayedDir struct {
	h  *header
	id [2]uint64
}

// placeholder makes an empty file in the place of the symbolic link h, so that
// no other file of the archive goes through the link.
func (c *copier) placeholder(h *header) {
	if h.link == "" {
		c.warn("%s: Cannot create symlink to '': %s", h.name, applet.ErrorText(fs.ErrNotExist))
		return
	}
	err := c.retry(h.name, func(fsys fs.FS, rel string) error {
		f, err := vfs.OpenFile(fsys, rel, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_EXCL, 0)
		if err != nil {
			return err
		}
		return f.Close()
	})
	if err == nil && !c.waitLink(h) {
		err = errors.ErrUnsupported
	}
	if err != nil {
		c.warn("%s: Cannot create symlink to '%s': %s", h.name, h.link, applet.ErrorText(err))
	}
}

// waitLink keeps the symbolic link h, whose placeholder is on the disk, until
// the end. It returns false when the placeholder has no key.
func (c *copier) waitLink(h *header) bool {
	id, ok := c.fileID(h.name)
	if !ok {
		return false
	}
	c.linkNames[path.Clean(h.name)] = len(c.symlinks)
	c.linkIDs[id] = len(c.symlinks)
	c.symlinks = append(c.symlinks, symlink{h, id})
	return true
}

// dropLink forgets the symbolic link that waits for the place name, which
// another file of the archive takes.
func (c *copier) dropLink(name string) {
	name = path.Clean(name)
	i, ok := c.linkNames[name]
	if !ok {
		return
	}
	delete(c.linkNames, name)
	if c.linkIDs[c.symlinks[i].id] == i {
		delete(c.linkIDs, c.symlinks[i].id)
	}
	c.symlinks[i].h = nil
}

// newName keeps the symbolic link whose placeholder got the new name name, so
// that a hard link to a symbolic link is that symbolic link too.
func (c *copier) newName(name string) {
	if len(c.linkIDs) == 0 {
		return
	}
	id, ok := c.fileID(name)
	if !ok {
		return
	}
	if i, ok := c.linkIDs[id]; ok && c.symlinks[i].h != nil {
		h := *c.symlinks[i].h
		h.name = name
		c.waitLink(&h)
	}
}

// fileID returns the key of the file name on the disk.
func (c *copier) fileID(name string) ([2]uint64, bool) {
	fi, err := c.files.Lstat(name)
	if err != nil {
		return [2]uint64{}, false
	}
	id, _, ok := vfs.FileID(fi)
	return id, ok
}

// finishExtraction makes the symbolic links, and then sets the modes and the
// times of the folders that wait. It leaves out a place that no longer holds
// what cpio put there, so that no link leads it out of the folder.
func (c *copier) finishExtraction() {
	for _, l := range c.symlinks {
		if l.h == nil {
			continue
		}
		if id, ok := c.fileID(l.h.name); !ok || id != l.id {
			continue
		}
		dir := path.Dir(l.h.name)
		old, dirErr := c.files.Lstat(dir)
		err := c.at(l.h.name, func(fsys fs.FS, rel string) error {
			if err := vfs.Remove(fsys, rel); err != nil {
				return err
			}
			return vfs.Symlink(fsys, l.h.link, rel)
		})
		if err != nil {
			c.warn("%s: Cannot create symlink to '%s': %s", l.h.name, l.h.link, applet.ErrorText(err))
			continue
		}
		c.setAttributes(l.h)
		if c.o.keepTime && dirErr == nil {
			// The folder can have its time from the archive already.
			_ = c.at(dir, func(fsys fs.FS, rel string) error {
				return vfs.Chtimes(fsys, rel, time.Time{}, old.ModTime(), false)
			})
		}
	}
	c.finishDirs()
}
