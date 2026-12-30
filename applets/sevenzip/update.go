package sevenzip

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/xo/hail/applets/sevenzip/internal/sz"
	"github.com/xo/hail/internal/ptrsort"
	"github.com/xo/hail/vfs"
)

// item is one member of the archive to write: a member of the old archive
// or a file.
type item struct {
	// old is the index of the member of the old archive, or -1.
	old int
	// renamed is true for a member of the old archive with a new name.
	renamed bool
	name    string
	// file is the file that holds the data, or nil for the standard input.
	file *diskFile
	// replaces is true for a file that takes the place of a member.
	replaces bool
}

// updater runs the commands a, u, d and rn.
type updater struct {
	z   *sevenZip
	o   *options
	typ format
	// path is the path of the archive.
	path  string
	old   *archive
	items []item
	set   *settings
	scan  *scanner
	// duplicate is the name that two files have, or "".
	duplicate string
	// size is the size of the new data, and known is false when hail does
	// not know it.
	size  uint64
	known bool
	// read counts the files that the update read.
	read     int
	warnings []warning
	buf      []byte
}

// writer writes a new archive of one type.
type writer interface {
	// write writes the items of u to w.
	write(u *updater, w io.Writer) error
}

// archiveName returns the path of the archive for the type f.
func (o *options) archiveName(f format) string {
	name := o.archive
	base := path.Base(name)
	switch {
	case o.sa == 'e':
	case o.sa == 'a':
		name += "." + f.exts[0]
	case strings.HasSuffix(base, ".") && base != "." && base != "..":
		name = name[:len(name)-1]
	case !strings.Contains(base, "."):
		name += "." + f.exts[0]
	}
	return name
}

// foreign reports whether the extension ext is that of a type that 7-Zip
// knows and cannot write.
func foreign(ext string) bool {
	return slices.Contains([]string{
		"apfs", "ar", "arj", "cab", "chm", "cpio", "cramfs", "deb", "dmg", "hfs", "iso", "lha", "lzh", "lzma",
		"nsis", "ntfs", "qcow2", "r00", "rar", "rpm", "squashfs", "udf", "vdi", "vhd", "vhdx", "vmdk", "xar", "z", "zst", "zstd",
	}, ext)
}

// newUpdater finds the type and the path of the archive.
func (z *sevenZip) newUpdater() (*updater, error) {
	o := z.o
	u := &updater{z: z, o: o, buf: make([]byte, 64<<10)}
	f, ok := formatOf(o.typ)
	if !ok {
		ext := extension(o.archive)
		if f, ok = formatOf(ext); !ok {
			if foreign(ext) {
				return nil, errNotImpl
			}
			f, _ = formatOf("7z")
		}
	}
	u.typ, u.path = f, o.archiveName(f)
	if !f.create {
		return nil, errNotImpl
	}
	return u, nil
}

// update runs the commands a, u, d and rn.
func (z *sevenZip) update() error {
	o := z.o
	if o.an && !o.so {
		return &usageError{"Cannot find archive name", ""}
	}
	if o.command == "rn" && len(o.names)%2 != 0 {
		return &usageError{"There is no second file name for rename pair:", o.names[len(o.names)-1].text}
	}
	u, err := z.newUpdater()
	if err != nil {
		return err
	}
	exists := false
	if !o.so {
		if _, err := z.inv.Stat(u.path); err == nil {
			exists = true
		} else if !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR) {
			return err
		}
	}
	if !exists && o.command == "rn" {
		return errNoArchive
	}
	if exists {
		if err := u.openOld(); err != nil {
			return err
		}
		defer u.old.close()
	}
	if err := u.plan(); err != nil {
		return err
	}
	verb := "Creating"
	if exists {
		verb = "Updating"
	}
	fmt.Fprintf(z.out, "%s archive: %s\n", verb, u.path)
	if u.duplicate != "" {
		fmt.Fprintln(z.out)
		z.writeErr("\n\nERROR:\nDuplicate filename on disk:\n%s\n%s\n", u.duplicate, u.duplicate)
		return errReported
	}
	if u.set, err = z.newSettings(o.props, u.typ.name); err != nil {
		if errors.As(err, new(*methodError)) {
			u.writeTallies()
		} else {
			fmt.Fprintln(z.out)
		}
		return err
	}
	u.writeTallies()
	if (o.askPass || z.hasPassword) && u.typ.name != "7z" && u.typ.name != "zip" {
		// 7-Zip writes the data without encryption here. hail never
		// leaves out a password in silence.
		return errNotImpl
	}
	if o.so && u.typ.name == "7z" {
		// A .7z starts with the place of its end.
		return errNotImpl
	}
	size, err := u.write()
	if err != nil {
		return err
	}
	return u.finish(size)
}

// openOld opens the archive to change.
func (u *updater) openOld() error {
	z := u.z
	fmt.Fprintf(z.out, "Open archive: %s\n", u.path)
	props := z.o.props
	z.o.props = nil
	typ := z.o.typ
	z.o.typ = u.typ.name
	a, err := z.openArchive(u.path)
	z.o.props, z.o.typ = props, typ
	if err != nil {
		var oe *openError
		if !errors.As(err, &oe) {
			return err
		}
		z.writeOpenError(u.path, oe, false)
		return syscall.EPERM
	}
	if a.tail > 0 {
		fmt.Fprintf(z.out, "\nWARNINGS:\n%s\n\n", dataAfterEnd)
	}
	z.writeProps(a)
	if a.tail > 0 || a.broken {
		a.close()
		fmt.Fprint(z.out, "\n\nError:\nThere is some data block after the end of the archive\n")
		return errNotImpl
	}
	fmt.Fprintln(z.out)
	u.old = a
	return nil
}

// plan makes the list of items of the new archive.
func (u *updater) plan() error {
	z, o := u.z, u.o
	switch o.command {
	case "d":
		match := o.newMatcher(o.names, true)
		u.keep(func(m *member) bool { return !match.match(m.name) })
		return nil
	case "rn":
		return u.rename()
	}
	var files []diskFile
	stdin := ""
	if o.si {
		if stdin = o.stdinName; stdin == "" {
			stdin = strings.TrimSuffix(path.Base(u.path), path.Ext(u.path))
		}
	} else {
		fmt.Fprintln(z.out, "Scanning the drive:")
		s, err := z.scan(o.names, true)
		if err != nil {
			return err
		}
		u.duplicate = s.unique()
		u.scan, files = s, s.files
		fmt.Fprintf(z.out, "%s\n\n", count(files))
	}
	byName := make(map[string]int, len(files))
	for i := range files {
		byName[files[i].name] = i
	}
	replaced := map[string]bool{}
	u.keep(func(m *member) bool {
		i, ok := byName[m.name]
		if !ok {
			return stdin == "" || m.name != stdin
		}
		if o.command == "u" && m.hasTime && !newer(files[i].info.ModTime(), m.mtime, u.typ.name) {
			delete(byName, m.name)
			return true
		}
		replaced[m.name] = true
		return false
	})
	if o.si {
		u.items = append(u.items, item{old: -1, name: stdin})
	}
	for i := range files {
		if k, ok := byName[files[i].name]; ok && k == i {
			u.items = append(u.items, item{old: -1, name: files[i].name, file: &files[i], replaces: replaced[files[i].name]})
		}
	}
	ptrsort.StableFunc(u.items, func(a, b *item) int { return comparePaths(a.name, b.name) })
	return nil
}

// newer reports whether the time a is after b, in the units that the type
// typ stores.
func newer(a, b time.Time, typ string) bool {
	unit := 100 * time.Nanosecond
	if typ == "tar" {
		unit = time.Second
	}
	return a.Truncate(unit).After(b.Truncate(unit))
}

// keep adds the members of the old archive that take keeps.
func (u *updater) keep(take func(m *member) bool) {
	if u.old == nil {
		return
	}
	for i := range u.old.members {
		if m := &u.old.members[i]; take(m) {
			u.items = append(u.items, item{old: i, name: m.name})
		}
	}
}

// rename keeps every member and changes the names that the command line
// gives in pairs. A name also stands for the files in a folder.
func (u *updater) rename() error {
	u.keep(func(*member) bool { return true })
	for i := range u.items {
		it := &u.items[i]
		for k := 0; k+1 < len(u.o.names); k += 2 {
			from, to := u.o.names[k].text, u.o.names[k+1].text
			if rest, ok := strings.CutPrefix(it.name, from); ok && (rest == "" || rest[0] == '/') {
				it.name, it.renamed = to+rest, true
				break
			}
		}
	}
	return nil
}

// writeTallies writes what the update deletes, keeps and adds.
func (u *updater) writeTallies() {
	w := u.z.out
	var kept, added, deleted tally
	names := map[string]bool{}
	inNew := map[int]bool{}
	for i := range u.items {
		it := &u.items[i]
		switch {
		case it.old >= 0:
			m := &u.old.members[it.old]
			kept.add(m.dir, m.size)
			inNew[it.old] = true
		case it.file != nil:
			added.add(it.file.info.IsDir(), it.file.size())
		default:
			size, ok := u.stdinSize()
			added.add(false, size)
			added.unknown = !ok
		}
		names[it.name] = true
	}
	if u.old != nil && u.o.command == "d" {
		for i := range u.old.members {
			if m := &u.old.members[i]; !inNew[i] {
				deleted.add(m.dir, m.size)
			}
		}
	}
	u.size, u.known = added.size, !added.unknown
	fmt.Fprintln(w)
	if deleted.files+deleted.folders > 0 {
		fmt.Fprintf(w, "\nDelete data from archive: %s\n", deleted)
	}
	if kept.files+kept.folders > 0 {
		fmt.Fprintf(w, "Keep old data in archive: %s\n", kept)
	}
	fmt.Fprintf(w, "Add new data to archive: %s\n\n", added)
}

// stdinSize returns the size of the standard input when it is a file.
func (u *updater) stdinSize() (uint64, bool) {
	if fi := u.stdinInfo(); fi != nil && fi.Mode().IsRegular() {
		return uint64(fi.Size()), true
	}
	return 0, false
}

// stdinInfo returns the information of the standard input, or nil.
func (u *updater) stdinInfo() fs.FileInfo {
	f, ok := u.z.inv.Stdin.(interface{ Stat() (fs.FileInfo, error) })
	if !ok {
		return nil
	}
	fi, err := f.Stat()
	if err != nil {
		return nil
	}
	return fi
}

// open opens the data of the item it. A file that it cannot open gives a
// warning and nil.
func (u *updater) open(it *item) io.ReadCloser {
	switch {
	case it.file == nil:
		return io.NopCloser(u.z.in)
	case !it.file.info.Mode().IsRegular() && it.file.target == "":
		// The data of a pipe or of a device can have no end. 7-Zip also
		// stores an empty file for it.
		return io.NopCloser(strings.NewReader(""))
	case it.file.target != "":
		return io.NopCloser(strings.NewReader(it.file.target))
	}
	f, err := u.z.inv.Open(it.file.path)
	if err != nil {
		u.warn(it.file.path, err)
		return nil
	}
	return f
}

// warn writes the warning of a file that the update cannot read.
func (u *updater) warn(p string, err error) {
	u.warnings = append(u.warnings, warning{p, err})
	u.z.warnFile(p, err)
}

// report writes the line of an item for -bb, after the mark mark.
func (u *updater) report(level int, mark, name string) {
	if u.o.level >= level {
		fmt.Fprintf(u.z.out, "%s %s\n", mark, shownName(name))
	}
}

// reportNew writes the line of a new item.
func (u *updater) reportNew(it *item) {
	mark, name := "+", it.name
	if it.replaces {
		mark = "U"
	}
	if it.file != nil && it.file.info.IsDir() {
		name += "/"
	}
	u.report(1, mark, name)
}

// reportOld writes the line of an item of the old archive, with its old
// name.
func (u *updater) reportOld(mark string, it *item) {
	m := &u.old.members[it.old]
	name := m.name
	if m.dir {
		name += "/"
	}
	u.report(3, mark, name)
}

// writers returns the writer of the type of the archive.
func (u *updater) writer() writer {
	switch u.typ.name {
	case "zip":
		return zipWriter{}
	case "tar":
		return tarWriter{}
	case "gzip":
		return streamWriter{gzipStream}
	case "xz":
		return streamWriter{xzStream}
	}
	return writer7z{}
}

// write writes the archive and returns its size. It writes a temporary
// file beside the archive and renames it at the end.
func (u *updater) write() (int64, error) {
	z := u.z
	if u.o.so {
		return 0, u.writer().write(u, &stdoutWriter{z.inv.Stdout})
	}
	f, tmp, done, err := u.temp()
	if err != nil {
		fmt.Fprintf(z.out, "\nError:\ncannot open file\n%s\n%s\n", u.path, errText(err))
		return 0, err
	}
	defer done()
	fsys, rel, err := z.inv.Resolve(tmp)
	if err != nil {
		_ = f.Close()
		return 0, err
	}
	err = u.writer().write(u, f)
	size := int64(0)
	if err == nil {
		var fi fs.FileInfo
		if fi, err = f.Stat(); err == nil {
			size = fi.Size()
		}
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		var to string
		if _, to, err = z.inv.Resolve(u.path); err == nil {
			err = vfs.Rename(fsys, rel, to)
		}
	}
	if err != nil {
		_ = vfs.Remove(fsys, rel)
		return 0, err
	}
	return size, nil
}

// temp makes a new file beside the archive, and the folders above it. done is
// that of [applet.Invocation.OpenUnfinished].
func (u *updater) temp() (f vfs.File, name string, done func(), err error) {
	inv := u.z.inv
	dir := path.Dir(u.path)
	if err := u.z.makeFolder(dir); err != nil {
		return nil, "", nil, err
	}
	perm := 0o666 &^ inv.Umask
	if u.old != nil {
		if fi, err := inv.Stat(u.path); err == nil {
			perm = fi.Mode().Perm()
		}
	}
	for i := 0; ; i++ {
		name = u.path + ".tmp"
		if i > 0 {
			name += strconv.Itoa(i)
		}
		fsys, rel, err := inv.Resolve(name)
		if err != nil {
			return nil, "", nil, err
		}
		f, done, err := inv.OpenUnfinishedIn(fsys, rel, vfs.O_RDWR|vfs.O_CREATE|vfs.O_EXCL, perm)
		if err == nil {
			return f, name, done, nil
		}
		if !errors.Is(err, fs.ErrExist) || i == 1000 {
			return nil, "", nil, err
		}
	}
}

// finish writes the last lines, and does the work of -sdel and -stl.
func (u *updater) finish(size int64) error {
	z, o := u.z, u.o
	if !o.so {
		fmt.Fprintf(z.out, "\nFiles read from disk: %d\nArchive size: %s\n", u.read, sizeText(uint64(size)))
	}
	if o.stl && !o.so {
		u.setTime()
	}
	if o.sdel {
		u.removeFiles()
	}
	z.scanSummary(u.scan)
	z.fileSummary(u.warnings)
	if !z.warned {
		if o.sdel {
			fmt.Fprintln(z.out)
		}
		fmt.Fprintln(z.out, "Everything is Ok")
	}
	return nil
}

// setTime gives the archive the time of its newest member, for -stl.
func (u *updater) setTime() {
	var newest time.Time
	for i := range u.items {
		it := &u.items[i]
		t := time.Time{}
		switch {
		case it.old >= 0:
			t = u.old.members[it.old].mtime
		case it.file != nil:
			t = it.file.info.ModTime()
		}
		if t.After(newest) {
			newest = t
		}
	}
	if newest.IsZero() {
		return
	}
	if fsys, rel, err := u.z.inv.Resolve(u.path); err == nil {
		_ = vfs.Chtimes(fsys, rel, newest, newest, false)
	}
}

// removeFiles removes the files that are now in the archive, for -sdel: the
// files first and then the folders, the deepest first. It keeps a file that
// the update could not read, and the folders above it.
func (u *updater) removeFiles() {
	kept := map[string]bool{}
	for _, w := range u.warnings {
		kept[w.path] = true
	}
	var dirs []string
	remove := func(p string) {
		fsys, rel, err := u.z.inv.Resolve(p)
		if err == nil {
			err = vfs.Remove(fsys, rel)
		}
		if err != nil {
			u.warn(p, err)
		}
	}
	for i := range u.items {
		f := u.items[i].file
		switch {
		case f == nil || kept[f.path]:
		case f.info.IsDir():
			dirs = append(dirs, f.path)
		default:
			remove(f.path)
		}
	}
	slices.SortFunc(dirs, func(a, b string) int { return strings.Count(b, "/") - strings.Count(a, "/") })
	for _, d := range dirs {
		if len(kept) > 0 && slices.ContainsFunc(u.warnings, func(w warning) bool { return strings.HasPrefix(w.path, d+"/") }) {
			continue
		}
		remove(d)
	}
}

// writer7z writes a .7z.
type writer7z struct{}

// group is the new items of one folder of a .7z.
type group struct {
	items  []*item
	filter uint64
	size   uint64
}

// write implements writer.
func (writer7z) write(u *updater, w io.Writer) error {
	out, ok := w.(io.WriteSeeker)
	if !ok {
		return errNotImpl
	}
	zw, err := sz.NewWriter(out)
	if err != nil {
		return err
	}
	if u.o.askPass || u.z.hasPassword {
		if zw.Password, err = u.z.askPassword(); err != nil {
			return err
		}
		zw.Encrypt = true
	}
	zw.PlainHeader = u.set.plainHeader
	if u.old != nil && !u.set.hasEncrypt {
		u.set.encryptHeader = u.old.container.(*container7z).a.HeaderEncrypted
	}
	zw.EncryptHeader = u.set.encryptHeader
	var empty []sz.File
	var data []*item
	for i := range u.items {
		it := &u.items[i]
		switch {
		case it.old >= 0:
			f := u.oldFile(it)
			if f.Folder < 0 {
				empty = append(empty, f)
			}
		case it.file != nil && (it.file.info.IsDir() || it.file.size() == 0):
			empty = append(empty, u.newFile(it))
		default:
			data = append(data, it)
		}
	}
	// The folders without encryption come first, then the filters in the
	// order of their numbers, and the old folders before the new ones.
	old, groups := u.oldFolders(), u.groups(data)
	for len(old)+len(groups) > 0 {
		if len(old) > 0 && (len(groups) == 0 || !groups[0].before(&old[0], zw.Encrypt)) {
			if err := u.copyFolder(zw, &old[0]); err != nil {
				return err
			}
			old = old[1:]
			continue
		}
		more, err := u.pack(zw, groups[0])
		if err != nil {
			return err
		}
		groups = groups[1:]
		empty = append(empty, more...)
	}
	ptrsort.StableFunc(empty, func(a, b *sz.File) int {
		if a.Dir != b.Dir {
			if a.Dir {
				return -1
			}
			return 1
		}
		return comparePaths(a.Name, b.Name)
	})
	return zw.Close(empty)
}

// oldFile returns the entry of a member of the old archive, with its new
// name.
func (u *updater) oldFile(it *item) sz.File {
	f := u.old.container.(*container7z).a.Files[it.old]
	if it.renamed {
		f.Name = it.name
	}
	return f
}

// oldFolder is a folder of the old archive that keeps files.
type oldFolder struct {
	index     int
	kept      []*item
	filter    uint64
	encrypted bool
}

// before reports whether the new folder g comes before the old folder f.
// encrypted is true when 7z encrypts the new folders.
func (g *group) before(f *oldFolder, encrypted bool) bool {
	if encrypted != f.encrypted {
		return f.encrypted
	}
	return g.filter < f.filter
}

// oldFolders returns the folders of the old archive that keep files, in
// their order in the new archive.
func (u *updater) oldFolders() []oldFolder {
	if u.old == nil {
		return nil
	}
	a := u.old.container.(*container7z).a
	all := make([]oldFolder, len(a.Folders))
	for i := range all {
		f := &all[i]
		f.index, f.encrypted = i, a.Folders[i].Encrypted()
		for _, c := range a.Folders[i].Coders {
			if isFilter(c.Method) && c.Method != sz.MethodDelta && c.Method != sz.MethodAES {
				f.filter = c.Method
			}
		}
	}
	for i := range u.items {
		if it := &u.items[i]; it.old >= 0 {
			if f := a.Files[it.old].Folder; f >= 0 {
				all[f].kept = append(all[f].kept, it)
			}
		}
	}
	all = slices.DeleteFunc(all, func(f oldFolder) bool { return len(f.kept) == 0 })
	for i := range all {
		slices.SortFunc(all[i].kept, func(a, b *item) int { return a.old - b.old })
	}
	ptrsort.StableFunc(all, func(a, b *oldFolder) int {
		if a.encrypted != b.encrypted {
			if b.encrypted {
				return -1
			}
			return 1
		}
		return cmp.Compare(a.filter, b.filter)
	})
	return all
}

// copyFolder copies the folder f of the old archive when it keeps every
// file, and otherwise packs the rest of it again.
func (u *updater) copyFolder(zw *sz.Writer, f *oldFolder) error {
	if u.z.ctx.Err() != nil {
		return u.z.ctx.Err()
	}
	a := u.old.container.(*container7z).a
	number := "#" + strconv.Itoa(f.index)
	if len(f.kept) != a.Folders[f.index].Files {
		u.report(3, "R", number)
		return u.repack(zw, f)
	}
	files := make([]sz.File, len(f.kept))
	u.report(3, "=", number)
	for k, it := range f.kept {
		files[k] = u.oldFile(it)
		u.reportOld("=", it)
	}
	return zw.CopyFolder(a, f.index, files)
}

// repack packs the files that the folder f of the old archive keeps again.
func (u *updater) repack(zw *sz.Writer, f *oldFolder) error {
	i, kept := f.index, f.kept
	c := u.old.container.(*container7z)
	a := c.a
	encrypt, password := zw.Encrypt, zw.Password
	if a.Folders[i].Encrypted() {
		p, err := u.z.askPassword()
		if err != nil {
			return err
		}
		zw.Encrypt, zw.Password = true, p
	}
	defer func() { zw.Encrypt, zw.Password = encrypt, password }()
	size := uint64(0)
	byIndex := make(map[int]*item, len(kept))
	last := 0
	for _, it := range kept {
		size += a.Files[it.old].Size
		byIndex[it.old] = it
		last = max(last, it.old)
	}
	filter := f.filter
	if !sz.CanEncode(filter) {
		filter = 0
	}
	fw, err := zw.NewFolder(u.set.chain(filter, size, true))
	if err != nil {
		return err
	}
	defer fw.Stop()
	var files []sz.File
	first := slices.IndexFunc(a.Files, func(f sz.File) bool { return f.Folder == i })
	err = c.folder(i, first, last, func(n int) bool { return byIndex[n] != nil }, func(n int, wanted bool, r io.Reader) error {
		w := io.Discard
		if it := byIndex[n]; it != nil {
			u.reportOld("R", it)
			w = fw
			files = append(files, u.oldFile(it))
		} else {
			u.report(2, ".", u.old.members[n].name)
		}
		m := u.old.members[n]
		x := &extractor{z: u.z, buf: u.buf}
		if _, err := x.copyData(&m, w, r); err != nil {
			if u.z.ctx.Err() != nil {
				return u.z.ctx.Err()
			}
			u.z.writeErr("ERROR: %s : \n%s\n\n", dataText(err, m.encrypted), shownName(m.name))
			return errFail
		}
		return nil
	})
	if err != nil {
		return err
	}
	return fw.Close(files)
}

// newFile returns the entry of a new item, without its data.
func (u *updater) newFile(it *item) sz.File {
	f := sz.File{Name: it.name, Folder: -1}
	mode := uint32(0o100600)
	mtime := u.z.inv.Now()
	fi := u.stdinInfo()
	if it.file != nil {
		fi = it.file.info
		f.Dir = fi.IsDir()
	}
	if fi != nil {
		mode, mtime = unixMode(fi), fi.ModTime()
	}
	if !u.set.noMTime {
		f.MTime = sz.FileTimeOf(mtime)
	}
	if u.set.ctime || u.set.atime {
		c, a := mtime, mtime
		if fi != nil {
			if st, ok := vfs.StatOf(fi); ok {
				c, a = st.Ctime, st.Atime
			}
		}
		if u.set.ctime {
			f.CTime = sz.FileTimeOf(c)
		}
		if u.set.atime {
			f.ATime = sz.FileTimeOf(a)
		}
	}
	if !u.set.noAttr {
		f.HasAttr = true
		f.Attr = mode<<16 | sz.AttrUnix
		if f.Dir {
			f.Attr |= sz.AttrDirectory
		} else {
			f.Attr |= sz.AttrArchive
		}
		if mode&0o222 == 0 {
			f.Attr |= sz.AttrReadOnly
		}
	}
	return f
}

// groups divides the new items into folders.
func (u *updater) groups(items []*item) []group {
	filters := make(map[*item]uint64, len(items))
	for _, it := range items {
		filters[it] = u.filterOf(it)
	}
	ext := func(it *item) string { return extension(it.name) }
	slices.SortStableFunc(items, func(a, b *item) int {
		if c := int64(filters[a]) - int64(filters[b]); c != 0 {
			if c < 0 {
				return -1
			}
			return 1
		}
		if u.set.byType || u.set.solidExt {
			if c := strings.Compare(ext(a), ext(b)); c != 0 {
				return c
			}
		}
		return comparePaths(a.name, b.name)
	})
	var out []group
	for _, it := range items {
		size := uint64(0)
		if it.file != nil {
			size = it.file.size()
		}
		if n := len(out); n > 0 {
			g := &out[n-1]
			if g.filter == filters[it] && len(g.items) < u.set.solidFiles && g.size+size <= u.set.solidBytes &&
				!(u.set.solidExt && ext(g.items[0]) != ext(it)) {
				g.items = append(g.items, it)
				g.size += size
				continue
			}
		}
		out = append(out, group{items: []*item{it}, filter: filters[it], size: size})
	}
	return out
}

// headSize is the size of the start of a file that shows its type.
const headSize = 4 << 10

// filterOf returns the filter for the data of the item it, or 0. Like
// 7-Zip, it looks only at a file that can run or that has an extension of
// a program.
func (u *updater) filterOf(it *item) uint64 {
	if !u.set.autoFilter || it.file == nil || it.file.target != "" {
		return 0
	}
	programs := []string{"dll", "exe", "ocx", "sfx", "sys", "drv", "so", "dylib", "ko", "o", "elf"}
	if it.file.info.Mode()&0o111 == 0 && !slices.Contains(programs, extension(it.name)) {
		return 0
	}
	f, err := u.z.inv.Open(it.file.path)
	if err != nil {
		return 0
	}
	defer f.Close()
	head := make([]byte, headSize)
	n, _ := io.ReadFull(f, head)
	return filterFor(head[:n])
}

// pack packs a group into a new folder. It returns the entries of files
// that hold no data after all.
func (u *updater) pack(zw *sz.Writer, g group) ([]sz.File, error) {
	var empty, files []sz.File
	var fw *sz.FolderWriter
	defer func() {
		if fw != nil {
			fw.Stop()
		}
	}()
	for _, it := range g.items {
		u.reportNew(it)
		r := u.open(it)
		if r == nil {
			continue
		}
		crc := crcWriter{}
		n, err := u.copyItem(it, r, func(p []byte) error {
			if fw == nil {
				var err error
				if fw, err = zw.NewFolder(u.set.chain(g.filter, u.size, u.known)); err != nil {
					return err
				}
			}
			crc.add(p)
			_, err := fw.Write(p)
			return err
		})
		_ = r.Close()
		if err != nil {
			return nil, err
		}
		u.read++
		f := u.newFile(it)
		if n == 0 {
			empty = append(empty, f)
			continue
		}
		f.Size, f.CRC, f.HasCRC = n, crc.sum, true
		files = append(files, f)
	}
	if fw == nil {
		return empty, nil
	}
	return empty, fw.Close(files)
}

// copyItem passes the data r of the item it to put. An error of the read
// gives a warning, and the archive keeps the data before it.
func (u *updater) copyItem(it *item, r io.Reader, put func(p []byte) error) (uint64, error) {
	var n uint64
	for {
		if u.z.ctx.Err() != nil {
			return n, u.z.ctx.Err()
		}
		k, err := r.Read(u.buf)
		if k > 0 {
			n += uint64(k)
			if perr := put(u.buf[:k]); perr != nil {
				return n, perr
			}
		}
		if err == io.EOF {
			return n, nil
		}
		if err != nil {
			name := it.name
			if it.file != nil {
				name = it.file.path
			}
			u.warn(name, err)
			return n, nil
		}
	}
}
