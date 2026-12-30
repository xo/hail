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
	"syscall"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/lzo"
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
			return nil, nil, t.fatal("%s: Cannot open: %s", t.esc(o.file), applet.ErrorText(err)), false
		}
		r, closeIt = f, func() { _ = f.Close() }
	}
	br := bufio.NewReaderSize(r, 64*1024)
	magic, _ := br.Peek(len(lzo.Magic))
	if o.file == "-" && !o.gzip && !o.bzip2 && !o.xz && !o.lzop {
		// GNU tar cannot look ahead in a pipe, and asks for the flag.
		flag := ""
		switch {
		case bytes.HasPrefix(magic, []byte{0x1f, 0x8b}):
			flag = "-z"
		case bytes.HasPrefix(magic, []byte("BZh")):
			flag = "-j"
		case bytes.HasPrefix(magic, []byte{0xfd, '7', 'z', 'X', 'Z', 0}):
			flag = "-J"
		case bytes.HasPrefix(magic, []byte(lzo.Magic)):
			flag = "--lzop"
		}
		if flag != "" {
			return nil, nil, t.fatal("Archive is compressed. Use %s option", flag), false
		}
	}
	isGzip := bytes.HasPrefix(magic, []byte{0x1f, 0x8b})
	isBzip2 := bytes.HasPrefix(magic, []byte("BZh"))
	isLzop := bytes.HasPrefix(magic, []byte(lzo.Magic))
	// A flag of compression names the program that GNU tar runs, which
	// fails on another format.
	var child string
	switch {
	case o.gzip && !isGzip:
		child = "\ngzip: stdin: not in gzip format|1"
	case o.bzip2 && !isBzip2:
		child = "bzip2: (stdin) is not a bzip2 file.|2"
	case o.lzop && !isLzop:
		child = "lzop: <stdin>: not a lzop file|1"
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
			return nil, nil, t.fatal("%s: Cannot read: %s", t.esc(o.file), applet.ErrorText(err)), false
		}
		return zr, closeIt, applet.Result{}, true
	case isBzip2:
		return bzip2.NewReader(br), closeIt, applet.Result{}, true
	case isLzop:
		zr, err := lzo.NewReader(br)
		if err != nil {
			closeIt()
			return nil, nil, t.fatal("%s: Cannot read: %s", t.esc(o.file), applet.ErrorText(err)), false
		}
		return zr, closeIt, applet.Result{}, true
	case bytes.HasPrefix(magic, []byte{0xfd, '7', 'z', 'X', 'Z', 0}):
		closeIt()
		return nil, nil, t.fatal("xz: Cannot exec: %s", applet.ErrorText(errors.ErrUnsupported)), false
	}
	return br, closeIt, applet.Result{}, true
}

// symlink is a symbolic link that tar makes at the end of an extraction.
type symlink struct {
	name, target string
	hdr          *tar.Header
	// member is the clean name of the member, and id the key of the
	// placeholder that holds its place.
	member string
	id     [2]uint64
	// outside is true for a target that can lead out of the folder of the
	// extraction: one that starts with / or holds "..".
	outside bool
}

// dirTime is a folder whose mode and time tar sets at the end of an
// extraction, after it made the files in it.
type dirTime struct {
	name string
	mode fs.FileMode
	hdr  *tar.Header
	// setMode is true when tar gives the folder its mode.
	setMode bool
	id      [2]uint64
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
			return t.fatal("%s: Cannot open: %s", t.esc(t.o.dir), applet.ErrorText(err))
		}
	}
	head := make([]byte, blockSize)
	n, _ := io.ReadFull(r, head)
	// An archive that starts with a block of zeros is whole, and empty.
	empty := n == blockSize && len(bytes.Trim(head, "\x00")) == 0
	if empty {
		m, _ := io.ReadFull(r, head)
		if m == 0 {
			t.inv.Errorf("A lone zero block at 1")
		}
		r = io.MultiReader(bytes.NewReader(make([]byte, blockSize)), bytes.NewReader(head[:m]), r)
	} else {
		r = io.MultiReader(bytes.NewReader(head[:n]), r)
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
			if count == 0 && !empty {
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
			return t.fatal("%s: %s", t.esc(t.o.file), applet.ErrorText(err))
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
		// Only the folder that tar made gets the mode. Another file can
		// have its place by now, such as a symbolic link of the archive,
		// which leads out of the folder of the extraction.
		if fi, err := fs.Lstat(fsys, rel); err != nil || !fi.IsDir() || fileID(fi) != d.id {
			continue
		}
		t.setOwner(fsys, rel, d.name, d.hdr)
		if d.setMode {
			_ = vfs.Chmod(fsys, rel, d.mode)
		}
		if !t.o.touch {
			_ = vfs.Chtimes(fsys, rel, d.hdr.ModTime, d.hdr.ModTime, false)
		}
	}
	for i, name := range t.names {
		if !t.found[i] {
			t.warn("%s: Not found in archive", t.esc(name))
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
	t.out.WriteString(t.esc(hdr.Name) + "\n")
}

// verboseHeader writes the member hdr for -v of an extraction.
func (t *tarrer) verboseHeader(hdr *tar.Header) {
	switch {
	case t.o.verbose > 1:
		t.longLine(hdr, hdr.Name)
	case t.o.verbose > 0:
		t.out.WriteString(t.esc(hdr.Name) + "\n")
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
		t.out.WriteString(t.esc(name) + "\n")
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
		hdr.ModTime.In(t.loc).Format("2006-01-02 15:04"), t.esc(name))
	switch hdr.Typeflag {
	case tar.TypeSymlink:
		t.out.WriteString(" -> " + t.esc(hdr.Linkname))
	case tar.TypeLink:
		t.out.WriteString(" link to " + t.esc(hdr.Linkname))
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
				t.warn("%s: Member name contains '..'", t.esc(name))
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
	if !t.confirm("extract", strings.TrimSuffix(name, "/")) {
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
		t.warn("%s: Cannot open: %s", t.esc(name), applet.ErrorText(err))
		return nil
	}
	// The bits setuid, setgid and sticky come only with the modes of the
	// archive.
	mode := fileMode(hdr.Mode)
	if !t.o.preserve {
		mode = mode.Perm() &^ t.inv.Umask
	}
	if t.o.old == oldUnlink && !t.unlinkFirst(fsys, rel, name) {
		return nil
	}
	t.parents(name)
	switch hdr.Typeflag {
	case tar.TypeDir:
		fi, err := fs.Lstat(fsys, rel)
		if err == nil && t.keeps() {
			// GNU tar keeps the old file or folder as it is, and -k gives no
			// error.
			t.skipped(name)
			return nil
		}
		made := err != nil || !fi.IsDir()
		if made {
			if !t.removeOld(fsys, rel, name) {
				return nil
			}
			if err = vfs.Mkdir(fsys, rel, mode.Perm()|0o700); err == nil {
				fi, err = fs.Lstat(fsys, rel)
			}
			if err != nil {
				t.warn("%s: Cannot mkdir: %s", t.esc(name), applet.ErrorText(err))
				return nil
			}
		}
		*dirs = append(*dirs, dirTime{target, mode, hdr, t.o.preserve || made && mode&0o700 != 0o700, fileID(fi)})
	case tar.TypeReg, tar.TypeRegA, 7:
		perm := mode.Perm()
		if t.o.sameOwner {
			// Only the user who runs tar reads the file until it has its
			// owner and its mode.
			perm &= 0o700
		}
		f, made, ok := t.writeFile(fsys, rel, name, perm, *links)
		if !ok {
			return nil
		}
		_, err := io.Copy(f, tr)
		cerr := f.Close()
		if err != nil {
			return err
		}
		if cerr != nil {
			t.warn("%s: Cannot close: %s", t.esc(name), applet.ErrorText(cerr))
		}
		if !made && !t.o.preserve && !t.o.sameOwner {
			// An old file has another mode. finishFile sets it in the other
			// cases.
			_ = vfs.Chmod(fsys, rel, mode)
		}
		t.finishFile(fsys, rel, name, hdr, mode)
	case tar.TypeSymlink:
		l := symlink{name: target, target: hdr.Linkname, hdr: hdr, member: path.Clean(name)}
		l.outside = !t.o.absolute && (strings.HasPrefix(l.target, "/") || hasDotDot(l.target))
		if old, ok := t.waitingLink(fsys, rel, l.member, *links); ok && old.outside && l.outside {
			// GNU tar waits with these links alone, and keeps the first one
			// that waits for a place. It makes the other links at once, so that
			// the last one stays.
			return nil
		}
		what := "open"
		if !l.outside {
			what = "create symlink to " + t.inv.Quote(l.target)
		}
		if !t.makeRoom(fsys, rel, name, what) {
			return nil
		}
		// A placeholder holds the place of the link until the end, so
		// that no member goes through the link.
		f, err := vfs.OpenFile(fsys, rel, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_EXCL, 0)
		if err != nil {
			t.warn("%s: Cannot %s: %s", t.esc(name), what, applet.ErrorText(err))
			return nil
		}
		_ = f.Close()
		t.wait(fsys, rel, links, l)
	case tar.TypeLink:
		old, ok := t.safeName(hdr.Linkname, "hard link targets")
		if !ok {
			return nil
		}
		ofs, orel, err := t.inv.Resolve(t.osPath(old))
		if err == nil && ofs == fsys && sameFile(fsys, orel, rel) {
			// The archive holds the file twice, as "tar -cf a.tar f f" writes
			// a file with more than one link. The link is there already.
			return nil
		}
		if err == nil {
			// An old file stays when there is nothing to link to.
			_, err = fs.Lstat(ofs, orel)
		}
		if err == nil {
			if !t.makeRoom(fsys, rel, name, "hard link to "+t.inv.Quote(old)) {
				return nil
			}
			if ofs != fsys {
				err = errors.New("invalid cross-device link")
			} else {
				err = vfs.Link(fsys, orel, rel)
			}
		}
		if err != nil {
			t.warn("%s: Cannot hard link to %s: %s", t.esc(name), t.inv.Quote(old), applet.ErrorText(err))
			return nil
		}
		if i, ok := t.waiting[path.Clean(old)]; ok {
			// A hard link to a symbolic link is that link too.
			l := (*links)[i]
			l.name, l.member = target, path.Clean(name)
			t.wait(fsys, rel, links, l)
		}
	case tar.TypeFifo:
		if !t.removeOld(fsys, rel, name) {
			return nil
		}
		if err := vfs.Mkfifo(fsys, rel, mode.Perm()); err != nil {
			t.warn("%s: Cannot mkfifo: %s", t.esc(name), applet.ErrorText(err))
			return nil
		}
		t.finishFile(fsys, rel, name, hdr, mode)
	case tar.TypeChar, tar.TypeBlock:
		if !t.removeOld(fsys, rel, name) {
			return nil
		}
		m := mode.Perm() | fs.ModeDevice
		if hdr.Typeflag == tar.TypeChar {
			m |= fs.ModeCharDevice
		}
		dev := uint64(hdr.Devminor&0xff) | uint64(hdr.Devmajor&0xfff)<<8 | uint64(hdr.Devminor&^0xff)<<12 | uint64(hdr.Devmajor&^0xfff)<<32
		if err := vfs.Mknod(fsys, rel, m, dev); err != nil {
			t.warn("%s: Cannot mknod: %s", t.esc(name), applet.ErrorText(err))
			return nil
		}
		t.finishFile(fsys, rel, name, hdr, mode)
	default:
		t.warn("%s: Unknown file type '%c', extracted as normal file", t.esc(name), hdr.Typeflag)
		f, ok := t.createFile(fsys, rel, name, mode.Perm())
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
			t.warn("%s: Cannot mkdir: %s", t.esc(missing[i]), applet.ErrorText(err))
			return
		}
	}
}

// keeps reports whether tar keeps a file in the place of a member.
func (t *tarrer) keeps() bool { return t.o.old == oldKeep || t.o.old == oldSkip }

// skipped tells with -v that --skip-old-files kept the file in the place of
// the member name.
func (t *tarrer) skipped(name string) {
	if t.o.old == oldSkip && t.o.verbose > 0 {
		_ = t.out.Flush()
		t.inv.Errorf("%s: skipping existing file", t.esc(strings.TrimSuffix(name, "/")))
	}
}

// waitingLink returns the symbolic link that waits for the place of the member
// clean, whose file is rel, and false when no placeholder is there.
func (t *tarrer) waitingLink(fsys fs.FS, rel, clean string, links []symlink) (symlink, bool) {
	i, ok := t.waiting[clean]
	if !ok {
		return symlink{}, false
	}
	l := links[i]
	fi, err := fs.Lstat(fsys, rel)
	return l, err == nil && fi.Mode().IsRegular() && fi.Size() == 0 && fileID(fi) == l.id
}

// unlinkFirst removes a file or an empty folder in the place of the member
// name, for --unlink-first. It writes the error and returns false when it
// cannot.
func (t *tarrer) unlinkFirst(fsys fs.FS, rel, name string) bool {
	clean := path.Clean(name)
	if clean == "." || clean == "/" {
		return true
	}
	if _, err := fs.Lstat(fsys, rel); err != nil {
		return true
	}
	delete(t.waiting, clean)
	if err := vfs.Remove(fsys, rel); err != nil {
		t.warn("%s: Cannot unlink: %s", t.esc(strings.TrimSuffix(name, "/")), applet.ErrorText(err))
		return false
	}
	return true
}

// removeOld is makeRoom for a member that tar opens.
func (t *tarrer) removeOld(fsys fs.FS, rel, name string) bool {
	return t.makeRoom(fsys, rel, name, "open")
}

// makeRoom removes a file that is in the place of the member name, unless an
// option keeps it. It writes the error and returns false when the member cannot
// take the place. what is the text after "Cannot" in the error of -k.
func (t *tarrer) makeRoom(fsys fs.FS, rel, name, what string) bool {
	fi, err := fs.Lstat(fsys, rel)
	if err != nil {
		return true
	}
	switch t.o.old {
	case oldKeep:
		t.warn("%s: Cannot %s: %s", t.esc(name), what, applet.ErrorText(fs.ErrExist))
		return false
	case oldSkip:
		t.skipped(name)
		return false
	}
	clean := path.Clean(name)
	if fi.IsDir() {
		// An empty folder makes room, as for GNU tar. The caller reports
		// a folder that stays.
		if clean != "." && clean != "/" {
			_ = vfs.Remove(fsys, rel)
		}
		return true
	}
	delete(t.waiting, clean)
	if err := vfs.Remove(fsys, rel); err != nil {
		t.warn("%s: Cannot unlink: %s", t.esc(name), applet.ErrorText(err))
		return false
	}
	return true
}

// writeFile opens the file of the member name to write its data. With
// --overwrite, that is the old file in its place, and made is false. links
// holds the symbolic links that wait.
func (t *tarrer) writeFile(fsys fs.FS, rel, name string, mode fs.FileMode, links []symlink) (f vfs.File, made, ok bool) {
	if t.o.old != oldOverwrite {
		f, ok = t.createFile(fsys, rel, name, mode)
		return f, true, ok
	}
	fi, err := fs.Lstat(fsys, rel)
	link, waits := t.waitingLink(fsys, rel, path.Clean(name), links)
	if err != nil || !fi.IsDir() && !fi.Mode().IsRegular() || waits && !link.outside {
		// Nothing is there, or a link, which tar replaces and never follows. A
		// device or a FIFO is replaced too.
		f, ok = t.createFile(fsys, rel, name, mode)
		return f, true, ok
	}
	if fi.IsDir() {
		t.warn("%s: Cannot open: %s", t.esc(name), applet.ErrorText(syscall.EISDIR))
		return nil, false, false
	}
	if waits {
		// The placeholder has no permissions, so that only root can open it.
		// The link then replaces the data at the end, as for GNU tar. No data
		// goes into the placeholder.
		if f, err = vfs.OpenFile(fsys, rel, vfs.O_WRONLY|vfs.O_NOFOLLOW, 0); err == nil {
			_ = f.Close()
			return nil, false, false
		}
	} else if f, err = vfs.OpenFile(fsys, rel, vfs.O_WRONLY|vfs.O_TRUNC|vfs.O_NOFOLLOW, 0); err == nil {
		return f, false, true
	}
	t.warn("%s: Cannot open: %s", t.esc(name), applet.ErrorText(err))
	return nil, false, false
}

// createFile makes the file of the member name, in the place of an old
// one.
func (t *tarrer) createFile(fsys fs.FS, rel, name string, mode fs.FileMode) (vfs.File, bool) {
	if !t.removeOld(fsys, rel, name) {
		return nil, false
	}
	f, err := vfs.OpenFile(fsys, rel, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_EXCL, mode)
	if err != nil {
		t.warn("%s: Cannot open: %s", t.esc(name), applet.ErrorText(err))
		return nil, false
	}
	return f, true
}

// fileMode returns the mode of a header with its bits setuid, setgid and
// sticky.
func fileMode(mode int64) fs.FileMode {
	m := fs.FileMode(mode).Perm()
	if mode&0o4000 != 0 {
		m |= fs.ModeSetuid
	}
	if mode&0o2000 != 0 {
		m |= fs.ModeSetgid
	}
	if mode&0o1000 != 0 {
		m |= fs.ModeSticky
	}
	return m
}

// setOwner gives the file rel, which the messages call name, the owner of
// hdr. As GNU tar does, it takes the ID of a name that the system knows,
// and else the number in the archive. It does not follow a link.
func (t *tarrer) setOwner(fsys fs.FS, rel, name string, hdr *tar.Header) {
	if !t.o.sameOwner {
		return
	}
	uid, gid := hdr.Uid, hdr.Gid
	if !t.o.numericOwner {
		if id, ok := t.userID(hdr.Uname); ok && hdr.Uname != "" {
			uid = id
		}
		if id, ok := t.groupID(hdr.Gname); ok && hdr.Gname != "" {
			gid = id
		}
	}
	if err := vfs.Lchown(fsys, rel, uid, gid); err != nil {
		t.warn("%s: Cannot change ownership to uid %d, gid %d: %s", t.esc(name), uid, gid, applet.ErrorText(err))
	}
}

// finishFile sets the owner, the mode and the time of a file that tar
// made. The owner comes first, because a change of the owner clears the
// bits setuid and setgid, and because a file must not get them while it
// still belongs to the user who runs tar.
func (t *tarrer) finishFile(fsys fs.FS, rel, name string, hdr *tar.Header, mode fs.FileMode) {
	t.setOwner(fsys, rel, name, hdr)
	if t.o.preserve || t.o.sameOwner {
		_ = vfs.Chmod(fsys, rel, mode)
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

// sameFile says whether the names a and b hold one file that is not a folder.
func sameFile(fsys fs.FS, a, b string) bool {
	fa, err := fs.Lstat(fsys, a)
	if err != nil || fa.IsDir() {
		return false
	}
	if a == b {
		return true
	}
	fb, err := fs.Lstat(fsys, b)
	if err != nil {
		return false
	}
	ida, _, oka := vfs.FileID(fa)
	idb, _, okb := vfs.FileID(fb)
	return oka && okb && ida == idb
}

// wait keeps the symbolic link l, whose placeholder is the file rel, until
// the end of the extraction.
func (t *tarrer) wait(fsys fs.FS, rel string, links *[]symlink, l symlink) {
	if fi, err := fs.Lstat(fsys, rel); err == nil {
		l.id = fileID(fi)
	}
	t.waiting[l.member] = len(*links)
	*links = append(*links, l)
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
		t.warn("%s: Cannot create symlink to %s: %s", t.esc(l.name), t.inv.Quote(l.target), applet.ErrorText(err))
		return
	}
	t.setOwner(fsys, rel, l.name, l.hdr)
	if !t.o.touch {
		_ = vfs.Chtimes(fsys, rel, l.hdr.ModTime, l.hdr.ModTime, false)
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
		if size < 0 || size > int64(len(b)-off) {
			// The member does not end in b, as in a file that is no
			// archive. A size near the limit of its type wraps below.
			return b
		}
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
		return nil, t.fatal("%s: Cannot open: %s", t.esc(name), applet.ErrorText(err)), false
	}
	defer f.Close()
	b, err := io.ReadAll(f)
	if err != nil {
		return nil, t.fatal("%s: Cannot read: %s", t.esc(name), applet.ErrorText(err)), false
	}
	if bytes.HasPrefix(b, []byte{0x1f, 0x8b}) || bytes.HasPrefix(b, []byte("BZh")) || bytes.HasPrefix(b, []byte(lzo.Magic)) {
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
	if t.o.gzip || t.o.bzip2 || t.o.xz || t.o.lzop {
		return t.inv.Usage(statusFail, "Cannot update compressed archives")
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
		return t.fatal("%s: Cannot write: %s", t.esc(t.o.file), applet.ErrorText(err))
	}
	return t.end()
}
