package tar

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/bzip2"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// openInput opens the archive to read it, and finds its compression from
// its first bytes, as GNU tar does.
func (t *tarrer) openInput() (io.Reader, func(), applet.Result, bool) {
	o := t.o
	var r io.Reader = t.inv.Stdin
	closeIt := func() {}
	if o.file != "-" {
		f, err := t.inv.Open(o.file)
		if err != nil {
			return nil, nil, t.fatal("%s: Cannot open: %s", o.file, applet.ErrorText(err)), false
		}
		r, closeIt = f, func() { _ = f.Close() }
	}
	br := bufio.NewReaderSize(r, 64*1024)
	magic, _ := br.Peek(6)
	if o.file == "-" && !o.gzip && !o.bzip2 && !o.xz {
		// GNU tar cannot look ahead in a pipe, and asks for the flag.
		flag := ""
		switch {
		case bytes.HasPrefix(magic, []byte{0x1f, 0x8b}):
			flag = "-z"
		case bytes.HasPrefix(magic, []byte("BZh")):
			flag = "-j"
		case bytes.HasPrefix(magic, []byte{0xfd, '7', 'z', 'X', 'Z', 0}):
			flag = "-J"
		}
		if flag != "" {
			return nil, nil, t.fatal("Archive is compressed. Use %s option", flag), false
		}
	}
	isGzip := bytes.HasPrefix(magic, []byte{0x1f, 0x8b})
	isBzip2 := bytes.HasPrefix(magic, []byte("BZh"))
	// A flag of compression names the program that GNU tar runs, which
	// fails on another format.
	var child string
	switch {
	case o.gzip && !isGzip:
		child = "\ngzip: stdin: not in gzip format|1"
	case o.bzip2 && !isBzip2:
		child = "bzip2: (stdin) is not a bzip2 file.|2"
	case o.xz:
		closeIt()
		return nil, nil, t.fatal("xz: Cannot exec: %s", applet.ErrorText(errors.ErrUnsupported)), false
	}
	if child != "" {
		closeIt()
		_ = t.out.Flush()
		msg, status, _ := strings.Cut(child, "|")
		fmt.Fprintln(t.inv.Stderr, msg)
		t.inv.Errorf("Child returned status %s", status)
		t.inv.Errorf("Error is not recoverable: exiting now")
		return nil, nil, applet.Exit(statusFail), false
	}
	switch {
	case isGzip:
		zr, err := gzip.NewReader(br)
		if err != nil {
			closeIt()
			return nil, nil, t.fatal("%s: Cannot read: %s", o.file, applet.ErrorText(err)), false
		}
		return zr, closeIt, applet.Result{}, true
	case isBzip2:
		return bzip2.NewReader(br), closeIt, applet.Result{}, true
	case bytes.HasPrefix(magic, []byte{0xfd, '7', 'z', 'X', 'Z', 0}):
		closeIt()
		return nil, nil, t.fatal("xz: Cannot exec: %s", applet.ErrorText(errors.ErrUnsupported)), false
	}
	return br, closeIt, applet.Result{}, true
}

// symlink is a symbolic link that tar makes at the end of an extraction.
type symlink struct {
	name, target string
	mtime        time.Time
	// member is the clean name of the member, and id the key of the
	// placeholder that holds its place.
	member string
	id     [2]uint64
}

// dirTime is a folder whose mode and time tar sets at the end of an
// extraction, after it made the files in it.
type dirTime struct {
	name  string
	mode  fs.FileMode
	mtime time.Time
	id    [2]uint64
}

// read lists or extracts the members of the archive.
func (t *tarrer) read() applet.Result {
	r, closeIt, res, ok := t.openInput()
	if !ok {
		return res
	}
	defer closeIt()
	if t.o.op == 'x' && t.o.dir != "" && !t.o.toStdout {
		if fi, err := t.inv.Stat(t.o.dir); err != nil || !fi.IsDir() {
			if err == nil {
				err = &fs.PathError{Err: errNotDir}
			}
			return t.fatal("%s: Cannot open: %s", t.o.dir, applet.ErrorText(err))
		}
	}
	tr := tar.NewReader(r)
	var links []symlink
	var dirs []dirTime
	count := 0
	for {
		if t.ctx.Err() != nil {
			return applet.Canceled(t.ctx)
		}
		hdr, err := tr.Next()
		if err == io.EOF {
			if count == 0 {
				t.warn("This does not look like a tar archive")
			}
			break
		}
		if err != nil {
			_ = t.out.Flush()
			if count == 0 {
				t.inv.Errorf("This does not look like a tar archive")
			} else {
				t.inv.Errorf("Unexpected EOF in archive")
				t.inv.Errorf("Error is not recoverable: exiting now")
				return applet.Exit(statusFail)
			}
			t.failed = true
			break
		}
		count++
		if !t.selected(hdr.Name) {
			continue
		}
		if t.o.op == 't' {
			t.list(hdr)
			continue
		}
		if err := t.extract(tr, hdr, &links, &dirs); err != nil {
			return t.fatal("%s: %s", t.o.file, applet.ErrorText(err))
		}
	}
	for i, l := range links {
		if n, ok := t.waiting[l.member]; ok && n == i {
			t.makeLink(l)
		}
	}
	for i := len(dirs) - 1; i >= 0; i-- {
		d := dirs[i]
		fsys, rel, err := t.inv.Resolve(d.name)
		if err != nil {
			continue
		}
		// Only the folder that tar found or made gets the mode. Another file
		// can have its place by now, such as a symbolic link of the archive,
		// which leads out of the folder of the extraction.
		if fi, err := fs.Lstat(fsys, rel); err != nil || !fi.IsDir() || fileID(fi) != d.id {
			continue
		}
		if t.o.preserve {
			_ = vfs.Chmod(fsys, rel, d.mode)
		}
		if !t.o.touch {
			_ = vfs.Chtimes(fsys, rel, d.mtime, d.mtime, false)
		}
	}
	for i, name := range t.names {
		if !t.found[i] {
			t.warn("%s: Not found in archive", name)
		}
	}
	return t.end()
}

// errNotDir is the error of a folder of -C that is a file.
var errNotDir = errors.New("not a directory")

// selected reports whether the member name matches an operand, or every
// member when there is none, and is not excluded.
func (t *tarrer) selected(name string) bool {
	if t.excluded(name) {
		return false
	}
	if len(t.names) == 0 {
		return true
	}
	clean := strings.TrimSuffix(name, "/")
	ok := false
	for i, n := range t.names {
		n = strings.TrimSuffix(n, "/")
		if t.o.wildcards && matchLeading(n, clean) || clean == n || strings.HasPrefix(clean, n+"/") {
			t.found[i] = true
			ok = true
		}
	}
	return ok
}

// matchLeading reports whether the pattern p matches name, or a folder
// at the start of name, for --wildcards.
func matchLeading(p, name string) bool {
	for {
		if ok, _ := path.Match(p, name); ok {
			return true
		}
		i := strings.LastIndexByte(name, '/')
		if i < 0 {
			return false
		}
		name = name[:i]
	}
}

// list writes the member hdr for -t. As GNU tar does, it writes the
// parts that an extraction would remove from the name, and shows the
// target of a hard link without them.
func (t *tarrer) list(hdr *tar.Header) {
	t.memberName(hdr.Name, "member names")
	if hdr.Typeflag == tar.TypeLink {
		h := *hdr
		h.Linkname = t.memberName(hdr.Linkname, "hard link targets")
		hdr = &h
	}
	if t.o.verbose > 0 {
		t.longLine(hdr, hdr.Name)
		return
	}
	t.out.WriteString(hdr.Name + "\n")
}

// verboseHeader writes the member hdr for -v of an extraction.
func (t *tarrer) verboseHeader(hdr *tar.Header) {
	switch {
	case t.o.verbose > 1:
		t.longLine(hdr, hdr.Name)
	case t.o.verbose > 0:
		t.out.WriteString(hdr.Name + "\n")
	}
}

// verbose writes the member m that tar stores, with its name name as the
// user gave it. A long listing shows the time mtime of the file, and not
// the time of --mtime, as GNU tar does.
func (t *tarrer) verbose(m *member, name string, mtime time.Time) {
	switch {
	case t.o.verbose > 1:
		hdr := &tar.Header{
			Typeflag: m.typ, Name: m.name, Linkname: m.link, Mode: m.mode, Uid: int(m.uid), Gid: int(m.gid),
			Uname: m.uname, Gname: m.gname, Size: m.size, ModTime: mtime,
			Devmajor: m.devMajor, Devminor: m.devMinor,
		}
		t.longLine(hdr, name)
	case t.o.verbose > 0:
		t.out.WriteString(name + "\n")
	}
}

// longLine writes the line of a long listing of hdr, with the name name.
func (t *tarrer) longLine(hdr *tar.Header, name string) {
	owner, group := hdr.Uname, hdr.Gname
	if owner == "" || t.o.numericOwner {
		owner = strconv.Itoa(hdr.Uid)
	}
	if group == "" || t.o.numericOwner {
		group = strconv.Itoa(hdr.Gid)
	}
	ug := owner + "/" + group
	size := strconv.FormatInt(hdr.Size, 10)
	switch hdr.Typeflag {
	case tar.TypeChar, tar.TypeBlock:
		size = strconv.FormatInt(hdr.Devmajor, 10) + "," + strconv.FormatInt(hdr.Devminor, 10)
	case tar.TypeLink, tar.TypeSymlink, tar.TypeDir:
		size = "0"
	}
	if n := len(ug) + 1 + len(size); n > t.width {
		t.width = n
	}
	fmt.Fprintf(t.out, "%s %s %*s %s %s", modeString(hdr), ug, t.width-len(ug)-1, size,
		hdr.ModTime.In(t.loc).Format("2006-01-02 15:04"), name)
	switch hdr.Typeflag {
	case tar.TypeSymlink:
		t.out.WriteString(" -> " + hdr.Linkname)
	case tar.TypeLink:
		t.out.WriteString(" link to " + hdr.Linkname)
	}
	t.out.WriteString("\n")
}

// modeString returns the type and the permissions of hdr, as ls -l shows
// them, with h for a hard link.
func modeString(hdr *tar.Header) string {
	b := []byte("----------")
	switch hdr.Typeflag {
	case tar.TypeDir:
		b[0] = 'd'
	case tar.TypeSymlink:
		b[0] = 'l'
	case tar.TypeLink:
		b[0] = 'h'
	case tar.TypeChar:
		b[0] = 'c'
	case tar.TypeBlock:
		b[0] = 'b'
	case tar.TypeFifo:
		b[0] = 'p'
	}
	m := hdr.Mode
	for i, c := range "rwxrwxrwx" {
		if m&(1<<(8-i)) != 0 {
			b[i+1] = byte(c)
		}
	}
	special := func(bit int64, i int, set, unset byte) {
		if m&bit == 0 {
			return
		}
		if b[i] == 'x' {
			b[i] = set
		} else {
			b[i] = unset
		}
	}
	special(0o4000, 3, 's', 'S')
	special(0o2000, 6, 's', 'S')
	special(0o1000, 9, 't', 'T')
	return string(b)
}

// strip returns name without its first n parts, and false when it has no
// more parts.
func strip(name string, n int) (string, bool) {
	for range n {
		i := strings.IndexByte(name, '/')
		if i < 0 {
			return "", false
		}
		name = name[i+1:]
		for strings.HasPrefix(name, "/") {
			name = name[1:]
		}
	}
	return name, name != ""
}

// safeName returns the name of a member, or of the target of a hard link,
// as tar extracts it: without the parts that GNU tar removes. It returns
// false, after it writes why, for a name that holds "..".
func (t *tarrer) safeName(name, kind string) (string, bool) {
	if !t.o.absolute {
		rest := t.memberName(name, kind)
		if hasDotDot(name) {
			if kind == "member names" {
				t.warn("%s: Member name contains '..'", name)
				return "", false
			}
		}
		name = rest
	}
	if t.o.strip > 0 {
		var ok bool
		if name, ok = strip(name, t.o.strip); !ok {
			return "", false
		}
	}
	return name, true
}

// extract extracts the member hdr. It returns an error only when the
// archive cannot be read.
func (t *tarrer) extract(tr *tar.Reader, hdr *tar.Header, links *[]symlink, dirs *[]dirTime) error {
	name, ok := t.safeName(hdr.Name, "member names")
	if !ok {
		return nil
	}
	t.verboseHeader(hdr)
	if t.o.toStdout {
		if hdr.Typeflag == tar.TypeReg || hdr.Typeflag == tar.TypeRegA {
			_ = t.out.Flush()
			if _, err := io.Copy(t.inv.Stdout, tr); err != nil {
				return err
			}
		}
		return nil
	}
	target := t.osPath(name)
	fsys, rel, err := t.inv.Resolve(target)
	if err != nil {
		t.warn("%s: Cannot open: %s", name, applet.ErrorText(err))
		return nil
	}
	mode := fs.FileMode(hdr.Mode).Perm()
	if !t.o.preserve {
		mode &^= t.inv.Umask
	}
	t.parents(name)
	switch hdr.Typeflag {
	case tar.TypeDir:
		// A symbolic link in the place of the folder is not that folder,
		// even when it leads to one. The folder replaces it, as for GNU tar.
		fi, err := fs.Lstat(fsys, rel)
		made := err != nil || !fi.IsDir()
		if made && err == nil && t.o.keepOld {
			// GNU tar keeps the old file without a word.
			return nil
		}
		if made {
			if !t.removeOld(fsys, rel, name) {
				return nil
			}
			if err = vfs.Mkdir(fsys, rel, mode|0o700); err == nil {
				fi, err = fs.Lstat(fsys, rel)
			}
			if err != nil {
				t.warn("%s: Cannot mkdir: %s", name, applet.ErrorText(err))
				return nil
			}
		}
		*dirs = append(*dirs, dirTime{target, mode, hdr.ModTime, fileID(fi)})
		if made && mode&0o700 != 0o700 || t.o.preserve {
			_ = vfs.Chmod(fsys, rel, mode)
		}
	case tar.TypeReg, tar.TypeRegA, 7:
		f, ok := t.createFile(fsys, rel, name, mode)
		if !ok {
			return nil
		}
		_, err := io.Copy(f, tr)
		cerr := f.Close()
		if err != nil {
			return err
		}
		if cerr != nil {
			t.warn("%s: Cannot close: %s", name, applet.ErrorText(cerr))
		}
		t.finishFile(fsys, rel, hdr, mode)
	case tar.TypeSymlink:
		if _, err := fs.Lstat(fsys, rel); err == nil && t.o.keepOld {
			t.warn("%s: Cannot create symlink to %s: %s", name, t.inv.Quote(hdr.Linkname), applet.ErrorText(fs.ErrExist))
			return nil
		}
		// A placeholder holds the place of the link until the end, so
		// that no member goes through the link.
		f, ok := t.createFile(fsys, rel, name, 0)
		if !ok {
			return nil
		}
		_ = f.Close()
		l := symlink{name: target, target: hdr.Linkname, mtime: hdr.ModTime, member: path.Clean(name)}
		if fi, err := fs.Lstat(fsys, rel); err == nil {
			l.id = fileID(fi)
		}
		t.waiting[l.member] = len(*links)
		*links = append(*links, l)
	case tar.TypeLink:
		old, ok := t.safeName(hdr.Linkname, "hard link targets")
		if !ok {
			return nil
		}
		if _, err := fs.Lstat(fsys, rel); err == nil && t.o.keepOld {
			// GNU tar keeps an old file in the place of a hard link
			// without a word.
			return nil
		}
		if !t.removeOld(fsys, rel, name) {
			return nil
		}
		ofs, orel, err := t.inv.Resolve(t.osPath(old))
		if err == nil {
			if ofs != fsys {
				err = errors.New("invalid cross-device link")
			} else {
				err = vfs.Link(fsys, orel, rel)
			}
		}
		if err != nil {
			t.warn("%s: Cannot hard link to %s: %s", name, t.inv.Quote(old), applet.ErrorText(err))
		}
	case tar.TypeFifo:
		if !t.removeOld(fsys, rel, name) {
			return nil
		}
		if err := vfs.Mkfifo(fsys, rel, mode); err != nil {
			t.warn("%s: Cannot mkfifo: %s", name, applet.ErrorText(err))
			return nil
		}
		t.finishFile(fsys, rel, hdr, mode)
	case tar.TypeChar, tar.TypeBlock:
		if !t.removeOld(fsys, rel, name) {
			return nil
		}
		m := mode | fs.ModeDevice
		if hdr.Typeflag == tar.TypeChar {
			m |= fs.ModeCharDevice
		}
		dev := uint64(hdr.Devminor&0xff) | uint64(hdr.Devmajor&0xfff)<<8 | uint64(hdr.Devminor&^0xff)<<12 | uint64(hdr.Devmajor&^0xfff)<<32
		if err := vfs.Mknod(fsys, rel, m, dev); err != nil {
			t.warn("%s: Cannot mknod: %s", name, applet.ErrorText(err))
		}
	default:
		t.warn("%s: Unknown file type '%c', extracted as normal file", name, hdr.Typeflag)
		f, ok := t.createFile(fsys, rel, name, mode)
		if ok {
			_, _ = io.Copy(f, tr)
			_ = f.Close()
		}
	}
	return nil
}

// parents makes the folders above the member name that do not exist.
func (t *tarrer) parents(name string) {
	dir := path.Dir(strings.TrimSuffix(name, "/"))
	if dir == "." || dir == "/" {
		return
	}
	var missing []string
	for d := dir; d != "." && d != "/"; d = path.Dir(d) {
		if _, err := t.inv.Lstat(t.osPath(d)); err == nil {
			break
		}
		missing = append(missing, d)
	}
	for i := len(missing) - 1; i >= 0; i-- {
		fsys, rel, err := t.inv.Resolve(t.osPath(missing[i]))
		if err == nil {
			err = vfs.Mkdir(fsys, rel, 0o777&^t.inv.Umask)
		}
		if err != nil && !errors.Is(err, fs.ErrExist) {
			t.warn("%s: Cannot mkdir: %s", missing[i], applet.ErrorText(err))
			return
		}
	}
}

// removeOld removes a file that is in the place of the member name,
// unless -k is given. It writes the error and returns false when the
// member cannot take the place.
func (t *tarrer) removeOld(fsys fs.FS, rel, name string) bool {
	fi, err := fs.Lstat(fsys, rel)
	if err != nil {
		return true
	}
	if t.o.keepOld {
		t.warn("%s: Cannot open: %s", name, applet.ErrorText(fs.ErrExist))
		return false
	}
	if fi.IsDir() {
		return true
	}
	delete(t.waiting, path.Clean(name))
	if err := vfs.Remove(fsys, rel); err != nil {
		t.warn("%s: Cannot unlink: %s", name, applet.ErrorText(err))
		return false
	}
	return true
}

// createFile makes the file of the member name, in the place of an old
// one.
func (t *tarrer) createFile(fsys fs.FS, rel, name string, mode fs.FileMode) (vfs.File, bool) {
	if !t.removeOld(fsys, rel, name) {
		return nil, false
	}
	f, err := vfs.OpenFile(fsys, rel, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_EXCL, mode)
	if err != nil {
		t.warn("%s: Cannot open: %s", name, applet.ErrorText(err))
		return nil, false
	}
	return f, true
}

// finishFile sets the mode and the time of a file that tar made.
func (t *tarrer) finishFile(fsys fs.FS, rel string, hdr *tar.Header, mode fs.FileMode) {
	if t.o.preserve {
		m := mode
		if hdr.Mode&0o4000 != 0 {
			m |= fs.ModeSetuid
		}
		if hdr.Mode&0o2000 != 0 {
			m |= fs.ModeSetgid
		}
		if hdr.Mode&0o1000 != 0 {
			m |= fs.ModeSticky
		}
		_ = vfs.Chmod(fsys, rel, m)
	}
	if !t.o.touch {
		_ = vfs.Chtimes(fsys, rel, hdr.ModTime, hdr.ModTime, false)
	}
}

// fileID returns the key of the file fi, or zeros when the system has none.
func fileID(fi fs.FileInfo) [2]uint64 {
	id, _, _ := vfs.FileID(fi)
	return id
}

// makeLink replaces the placeholder of the symbolic link l with the link. It
// does nothing when another file has the place.
func (t *tarrer) makeLink(l symlink) {
	fsys, rel, err := t.inv.Resolve(l.name)
	if err != nil {
		return
	}
	if fi, err := fs.Lstat(fsys, rel); err != nil || !fi.Mode().IsRegular() || fi.Size() != 0 || fileID(fi) != l.id {
		return
	}
	_ = vfs.Remove(fsys, rel)
	if err := vfs.Symlink(fsys, l.target, rel); err != nil {
		t.warn("%s: Cannot create symlink to %s: %s", l.name, t.inv.Quote(l.target), applet.ErrorText(err))
		return
	}
	if !t.o.touch {
		_ = vfs.Chtimes(fsys, rel, l.mtime, l.mtime, false)
	}
}

// archiveEnd returns the bytes of the archive b before the blocks of
// zeros that end it.
func archiveEnd(b []byte) []byte {
	off := 0
	for off+blockSize <= len(b) {
		h := b[off : off+blockSize]
		if bytes.Count(h, []byte{0}) == blockSize {
			break
		}
		size := parseNumber(h[124:136])
		off += blockSize + int((size+blockSize-1)/blockSize)*blockSize
	}
	return b[:min(off, len(b))]
}

// parseNumber reads a number of a header: octal, or base 256 when its
// first byte has the high bit.
func parseNumber(f []byte) int64 {
	if len(f) > 0 && f[0]&0x80 != 0 {
		var n int64
		for i, c := range f {
			if i == 0 {
				c &= 0x7f
			}
			n = n<<8 | int64(c)
		}
		return n
	}
	s := strings.Trim(string(f), " \x00")
	n, _ := strconv.ParseInt(s, 8, 64)
	return n
}

// readArchive reads the whole archive file name, which -r, -u and -A
// change. A missing archive is empty.
func (t *tarrer) readArchive(name string) ([]byte, applet.Result, bool) {
	f, err := t.inv.Open(name)
	if errors.Is(err, fs.ErrNotExist) && name == t.o.file {
		return nil, applet.Result{}, true
	}
	if err != nil {
		return nil, t.fatal("%s: Cannot open: %s", name, applet.ErrorText(err)), false
	}
	defer f.Close()
	b, err := io.ReadAll(f)
	if err != nil {
		return nil, t.fatal("%s: Cannot read: %s", name, applet.ErrorText(err)), false
	}
	if bytes.HasPrefix(b, []byte{0x1f, 0x8b}) || bytes.HasPrefix(b, []byte("BZh")) {
		return nil, t.fatal("Cannot update compressed archives"), false
	}
	return b, applet.Result{}, true
}

// appendTo appends the files of the operands to the archive, for -r, or
// only the files that are newer than their copy, for -u.
func (t *tarrer) appendTo() applet.Result {
	if t.o.file == "-" {
		return t.inv.Usage(statusFail, "Options '-Aru' are incompatible with '-f -'")
	}
	if t.o.gzip || t.o.bzip2 || t.o.xz {
		return t.fatal("Cannot update compressed archives")
	}
	b, res, ok := t.readArchive(t.o.file)
	if !ok {
		return res
	}
	head := archiveEnd(b)
	var newer func(string, int64) bool
	if t.o.op == 'u' {
		times := map[string]int64{}
		tr := tar.NewReader(bytes.NewReader(head))
		for {
			hdr, err := tr.Next()
			if err != nil {
				break
			}
			if m := hdr.ModTime.Unix(); m > times[hdr.Name] {
				times[hdr.Name] = m
			} else if _, ok := times[hdr.Name]; !ok {
				times[hdr.Name] = m
			}
		}
		newer = func(name string, mtime int64) bool {
			old, ok := times[name]
			return !ok || mtime > old
		}
	}
	a, res, ok := t.openOutput(head)
	if !ok {
		return res
	}
	return t.store(a, newer)
}

// catenate appends the members of the archives of the operands to the
// archive.
func (t *tarrer) catenate() applet.Result {
	if t.o.file == "-" {
		return t.inv.Usage(statusFail, "Options '-Aru' are incompatible with '-f -'")
	}
	b, res, ok := t.readArchive(t.o.file)
	if !ok {
		return res
	}
	head := append([]byte(nil), archiveEnd(b)...)
	for _, name := range t.names {
		other, res, ok := t.readArchive(name)
		if !ok {
			return res
		}
		head = append(head, archiveEnd(other)...)
	}
	a, res, ok := t.openOutput(head)
	if !ok {
		return res
	}
	if err := a.finish(); err != nil {
		return t.fatal("%s: Cannot write: %s", t.o.file, applet.ErrorText(err))
	}
	return t.end()
}
