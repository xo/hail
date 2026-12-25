package sevenzip

import (
	"bytes"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"io/fs"
	"path"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/xo/hail/internal/ptrsort"
	"github.com/xo/hail/vfs"
)

// link is a symbolic link that 7z makes at the end.
type link struct {
	// path is the path of the link, whose place an empty file holds.
	path, target string
	// name is the name in the archive.
	name    string
	mtime   time.Time
	hasTime bool
	// id is the identity of the empty file, when hasID is true.
	id    [2]uint64
	hasID bool
}

// folderEnd is a folder whose mode and time 7z sets at the end, after it
// made the files in it.
type folderEnd struct {
	path string
	// id is the identity of the folder that the run made.
	id      [2]uint64
	mode    fs.FileMode
	hasMode bool
	mtime   time.Time
	hasTime bool
}

// extractor extracts or tests one archive.
type extractor struct {
	z *sevenZip
	a *archive
	// dir is the folder of the extraction, with "/" at its end or "".
	dir string
	// root is the name of the first folder that -spe leaves out, or "".
	root string
	// matched is true after the first member that the names take.
	matched bool
	// errors counts the members with an error.
	errors int
	tally
	folders []folderEnd
	sums    *summer
	buf     []byte
}

// maxTarget is the longest target of a symbolic link.
const maxTarget = 1 << 16

// extract runs the commands x, e and t.
func (z *sevenZip) extract() error {
	files, err := z.archiveFiles()
	if err != nil {
		return err
	}
	var sums *summer
	if len(z.o.hashes) > 0 {
		if sums, err = newSummer(z.o.hashes); err != nil {
			return err
		}
	}
	match := z.o.newMatcher(z.o.names, true)
	var all tally
	var packed uint64
	notOpen, bad, good, subErrors, warned, openErrors, tails := 0, 0, 0, 0, 0, 0, 0
	for i, f := range files {
		if z.ctx.Err() != nil {
			return z.ctx.Err()
		}
		verb := "Extracting"
		if z.o.command == "t" {
			verb = "Testing"
		}
		fmt.Fprintf(z.out, "\n%s archive: %s\n", verb, f.path)
		a, err := z.openInput(f.path)
		if err != nil {
			var oe *openError
			if !errors.As(err, &oe) {
				if errors.Is(err, errBreak) {
					fmt.Fprintln(z.out)
					return err
				}
				oe = &openError{extra: err}
			}
			notOpen++
			z.failed = true
			z.writeOpenError(f.path, oe, false)
			continue
		}
		if a.wrongType != "" {
			fmt.Fprintf(z.out, "WARNING:\n%s\nCannot open the file as [%s] archive\nThe file is open as [%s] archive\n\n", f.path, a.wrongType, a.typ)
		}
		if a.tail > 0 {
			fmt.Fprintf(z.out, "\nWARNINGS:\n%s\n\n", dataAfterEnd)
			tails++
		}
		if a.wrongType != "" || a.tail > 0 {
			warned++
		}
		z.writeProps(a)
		if a.broken {
			z.writeErr("\nERRORS:\n%s\n\n", truncated)
			openErrors++
			z.failed = true
		}
		fmt.Fprintln(z.out)
		x := &extractor{z: z, a: a, sums: sums, buf: make([]byte, 64<<10)}
		err = x.run(match)
		a.close()
		if err != nil {
			return err
		}
		if i == len(files)-1 {
			x.errors += z.makeLinks()
		}
		all.folders += x.tally.folders
		all.files += x.files
		all.size += x.size
		packed += uint64(max(a.size, 0))
		if x.errors > 0 {
			z.failed = true
			bad++
			subErrors += x.errors
			fmt.Fprintf(z.out, "\nSub items Errors: %d\n", x.errors)
		} else {
			if !x.matched {
				fmt.Fprintln(z.out, "\nNo files to process")
			}
			if a.broken {
				bad++
				continue
			}
			good++
			fmt.Fprintln(z.out, "Everything is Ok")
		}
	}
	if z.makeLinks() > 0 {
		z.failed = true
	}
	z.extractSummary(len(files), notOpen, good, bad, warned, openErrors, tails, subErrors, all, packed)
	if sums != nil && notOpen < len(files) {
		sums.write(z.out, all.files+all.folders > 1)
		fmt.Fprintln(z.out)
	}
	return nil
}

// extractSummary writes the last lines of x, e and t.
func (z *sevenZip) extractSummary(total, notOpen, good, bad, warned, openErrors, tails, subErrors int, all tally, packed uint64) {
	fmt.Fprintln(z.out)
	if total > 1 {
		fmt.Fprintf(z.out, "Archives: %d\nOK archives: %d\n", total, good)
	}
	if notOpen > 0 {
		fmt.Fprintf(z.out, "Can't open as archive: %d\n", notOpen)
	}
	if bad > 0 {
		fmt.Fprintf(z.out, "Archives with Errors: %d\n", bad)
	}
	if warned > 0 {
		fmt.Fprintf(z.out, "Archives with Warnings: %d\n", warned)
	}
	if tails > 0 {
		fmt.Fprintf(z.out, "\nWarnings: %d\n", tails)
	}
	if openErrors > 0 {
		fmt.Fprintf(z.out, "\nOpen Errors: %d\n", openErrors)
	}
	if subErrors > 0 {
		fmt.Fprintf(z.out, "\nSub items Errors: %d\n", subErrors)
	}
	if bad > 0 {
		return
	}
	if all.folders > 0 {
		fmt.Fprintf(z.out, "Folders: %d\n", all.folders)
	}
	if all.files != 1 || all.folders > 0 || total > 1 {
		fmt.Fprintf(z.out, "Files: %d\n", all.files)
	}
	fmt.Fprintf(z.out, "Size:       %d\nCompressed: %d\n", all.size, packed)
}

// run extracts or tests the members that match takes.
func (x *extractor) run(match *matcher) error {
	z, o := x.z, x.z.o
	if o.hasOut && o.command != "t" && !o.so {
		base := path.Base(x.a.path)
		if ext := path.Ext(base); ext != "" && len(ext) < len(base) {
			base = strings.TrimSuffix(base, ext)
		}
		x.dir = strings.ReplaceAll(o.out, "*", base)
		if !strings.HasSuffix(x.dir, "/") {
			x.dir += "/"
		}
		if o.spe && o.command == "x" && path.Base(x.dir) == x.commonRoot() {
			x.root = path.Base(x.dir)
		}
		if err := z.makeFolder(x.dir); err != nil {
			fmt.Fprintln(z.out)
			z.writeErr("\nERROR:\nCannot create output directory : %s : %s\n", errText(err), x.dir)
			return err
		}
	}
	want := func(i int) bool { return !x.a.members[i].skip && match.match(x.a.members[i].name) }
	err := x.a.read(z.ctx, want, x.member)
	x.finishFolders()
	return err
}

// commonRoot returns the first part that all names of the archive have in
// common, or "".
func (x *extractor) commonRoot() string {
	root := ""
	for i := range x.a.members {
		first, _, _ := strings.Cut(x.a.members[i].name, "/")
		if i > 0 && first != root {
			return ""
		}
		root = first
	}
	return root
}

// makeFolder makes the folder dir and the folders above it.
func (z *sevenZip) makeFolder(dir string) error {
	clean := path.Clean(dir)
	fi, err := z.inv.Stat(clean)
	if err == nil {
		if fi.IsDir() {
			return nil
		}
		return fs.ErrExist
	}
	if up := path.Dir(clean); up != clean {
		if err := z.makeFolder(up); err != nil {
			return err
		}
	}
	fsys, rel, err := z.inv.Resolve(clean)
	if err == nil {
		err = vfs.Mkdir(fsys, rel, 0o777&^z.inv.Umask)
	}
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	return err
}

// fail writes the error text of a file and counts it.
func (x *extractor) fail(text, name string) {
	x.errors++
	x.z.writeErr("ERROR: %s : %s\n", text, name)
}

// report writes the line of a member for -bb.
func (x *extractor) report(mark byte, m *member) {
	least := 1
	if mark == '.' {
		least = 2
	}
	if x.z.o.level < least {
		return
	}
	name := shownName(m.name)
	if m.dir {
		name += "/"
	}
	fmt.Fprintf(x.z.out, "%c %s\n", mark, name)
}

// member is the visitor of the archive: it extracts, writes or tests one
// member.
func (x *extractor) member(i int, wanted bool, r io.Reader) error {
	z, o := x.z, x.z.o
	if z.ctx.Err() != nil {
		return z.ctx.Err()
	}
	m := &x.a.members[i]
	var w io.WriteCloser
	x.matched = x.matched || wanted
	mark := byte('.')
	var out *outFile
	switch {
	case !wanted:
	case o.command == "t" || o.so:
		mark = 'T'
		if o.so && o.command != "t" {
			mark = '-'
			if r != nil {
				w = nopCloser{&stdoutWriter{z.inv.Stdout}}
			}
		}
	default:
		mark = '-'
		var skip bool
		var err error
		if out, skip, err = x.output(m, r != nil); err != nil {
			return err
		}
		if out != nil && out.failed {
			return nil
		}
		if skip && x.a.typ != "7z" {
			// 7-Zip does not read the data, and counts nothing.
			return nil
		}
		if skip {
			mark = '.'
		}
	}
	if linked := o.command != "t" && !o.so && (m.hard != "" || m.target != ""); linked {
		// 7-Zip makes the links of a tar at the end, and does not count
		// them.
		if out == nil {
			return nil
		}
		_, err := x.copyData(m, out, r)
		out.finish(err)
		return nil
	}
	x.report(mark, m)
	if out != nil {
		w = out
	}
	n, err := x.copyData(m, w, r)
	var we *writeError
	if errors.As(err, &we) {
		if o.so {
			return we.err
		}
		x.fail(fmt.Sprintf("%s : %s", we.text, errText(we.err)), we.path)
		err = nil
	}
	if out != nil {
		out.finish(err)
	}
	if err != nil {
		x.fail(dataText(err, m.encrypted), shownName(m.name))
	}
	x.tally.add(m.dir, n)
	if x.sums != nil && err == nil && wanted {
		x.sums.end(m.name, m.dir)
	}
	return nil
}

// copyData copies the data r of the member m to w, which can be nil, and
// checks its CRC. It returns the size of the data.
func (x *extractor) copyData(m *member, w io.Writer, r io.Reader) (uint64, error) {
	if x.sums != nil {
		x.sums.start()
	}
	if r == nil {
		return 0, nil
	}
	crc := crc32.NewIEEE()
	var n uint64
	var failure error
	for {
		if x.z.ctx.Err() != nil {
			return n, x.z.ctx.Err()
		}
		k, err := r.Read(x.buf)
		if k > 0 {
			crc.Write(x.buf[:k])
			if x.sums != nil {
				x.sums.Write(x.buf[:k])
			}
			n += uint64(k)
			if w != nil && failure == nil {
				if _, werr := w.Write(x.buf[:k]); werr != nil {
					failure = werr
					if errors.As(werr, new(*writeError)) && x.z.o.so {
						return n, werr
					}
				}
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return n, err
		}
	}
	if m.hasCRC && crc.Sum32() != m.crc {
		return n, errCRC
	}
	return n, failure
}

// writeError is an error of the output, and not of the archive.
type writeError struct {
	text, path string
	err        error
}

func (e *writeError) Error() string { return e.text + ": " + e.err.Error() }

func (e *writeError) Unwrap() error { return e.err }

// stdoutWriter marks the errors of the standard output.
type stdoutWriter struct {
	w io.Writer
}

func (s *stdoutWriter) Write(p []byte) (int, error) {
	n, err := s.w.Write(p)
	if err != nil {
		err = &writeError{"Cannot write", "", err}
	}
	return n, err
}

// nopCloser is a writer whose Close does nothing.
type nopCloser struct {
	io.Writer
}

func (nopCloser) Close() error { return nil }

// diskParts returns the parts of the path of the member m below the folder
// of the extraction. It leaves out each part that is empty, "." or "..",
// so that the path never leaves the folder. On Windows it replaces the
// characters that divide a path or name a drive or a stream.
func diskParts(name string) []string {
	var parts []string
	for _, p := range strings.Split(name, "/") {
		if p == "" || p == "." || p == ".." {
			continue
		}
		if runtime.GOOS == "windows" {
			p = strings.Map(func(r rune) rune {
				if r < ' ' || strings.ContainsRune(`\:*?"<>|`, r) {
					return '_'
				}
				return r
			}, p)
			p = strings.TrimRight(p, ". ")
			if p == "" {
				p = "_"
			}
		}
		parts = append(parts, p)
	}
	return parts
}

// output prepares the place of the member m on the disk. It returns nil
// for a folder, for a member that it could not make, which it reports, and
// for a file that stays as it is, for which skip is true.
func (x *extractor) output(m *member, data bool) (out *outFile, skip bool, err error) {
	parts := diskParts(m.name)
	if x.z.o.command == "e" && len(parts) > 0 {
		if last := path.Base(m.name); m.dir && (last == "." || last == "..") {
			return nil, false, nil
		}
		parts = parts[len(parts)-1:]
	}
	if x.root != "" && len(parts) > 0 && parts[0] == x.root {
		parts = parts[1:]
	}
	if len(parts) == 0 {
		if m.dir {
			return nil, false, nil
		}
		parts = []string{"[]"}
	}
	dir := x.dir
	if dir == "" {
		dir = "./"
	}
	target := dir + strings.Join(parts, "/")
	if m.dir {
		x.folder(m, dir, parts, target)
		return nil, false, nil
	}
	if err := x.parents(dir, parts); err != nil {
		x.fail("Cannot open output file : "+errText(err), target)
		return &outFile{failed: true}, false, nil
	}
	if target, skip, err = x.replace(m, target); err != nil || skip || target == "" {
		return nil, skip, err
	}
	f := &outFile{x: x, m: m, path: target}
	if m.hard != "" {
		x.hardLink(m, dir, target)
		return nil, false, nil
	}
	if !data {
		// A file without data has no write that opens it.
		if werr := f.open(); werr != nil {
			var we *writeError
			errors.As(werr, &we)
			x.fail(we.text+" : "+errText(we.err), we.path)
			return nil, false, nil
		}
	}
	return f, false, nil
}

// folder makes the folder of the member m.
func (x *extractor) folder(m *member, dir string, parts []string, target string) {
	err := x.parents(dir, parts)
	if err == nil {
		if fi, serr := x.z.inv.Stat(target); serr != nil || !fi.IsDir() {
			err = x.z.mkdir(target)
		}
	}
	if err != nil {
		x.fail("Cannot create folder : "+errText(err), target)
		return
	}
	// A folder that was there before, or a link to one, keeps its mode and
	// its time.
	if id, ok := x.z.made[target]; ok {
		x.folders = append(x.folders, folderEnd{target, id, x.mode(m), m.hasMode, m.mtime, m.hasTime})
	}
}

// mkdir makes the folder p, and keeps its identity in z.made.
func (z *sevenZip) mkdir(p string) error {
	fsys, rel, err := z.inv.Resolve(p)
	if err != nil {
		return err
	}
	if err := vfs.Mkdir(fsys, rel, 0o777&^z.inv.Umask); err != nil {
		return err
	}
	if id, ok := z.fileID(p, fs.ModeDir); ok {
		if z.made == nil {
			z.made = map[string][2]uint64{}
		}
		z.made[p] = id
	}
	return nil
}

// fileID returns the identity of the file p, and does not follow a link. ok
// is false when p does not have the type kind, or when the system gives no
// identity.
func (z *sevenZip) fileID(p string, kind fs.FileMode) (id [2]uint64, ok bool) {
	fsys, rel, err := z.inv.Resolve(p)
	if err != nil {
		return id, false
	}
	fi, err := fs.Lstat(fsys, rel)
	if err != nil || fi.Mode().Type() != kind {
		return id, false
	}
	id, _, ok = vfs.FileID(fi)
	return id, ok
}

// parents makes the folders above the last of parts. A part that is a file
// is an error: this includes the empty file in the place of a link of the
// archive.
func (x *extractor) parents(dir string, parts []string) error {
	for i := 1; i < len(parts); i++ {
		p := dir + strings.Join(parts[:i], "/")
		if fi, err := x.z.inv.Stat(p); err == nil {
			if !fi.IsDir() {
				return syscall.ENOTDIR
			}
			continue
		}
		if err := x.z.mkdir(p); err != nil {
			return err
		}
	}
	return nil
}

// mode returns the mode of the member m on the disk, less the umask and
// without the bits of set-user-ID, set-group-ID and sticky.
func (x *extractor) mode(m *member) fs.FileMode {
	mode := fs.FileMode(0o666)
	switch {
	case m.hasMode:
		mode = m.mode
	case m.dir:
		mode = 0o777
	}
	if m.readOnly && !m.dir {
		mode &^= 0o222
	}
	return mode &^ x.z.inv.Umask & 0o777
}

// finishFolders sets the modes and the times of the folders, the deepest
// first. A later member can put a file or a link in the place of a folder,
// so it checks just before that the place still holds the same folder.
func (x *extractor) finishFolders() {
	depth := func(f *folderEnd) int { return strings.Count(f.path, "/") }
	ptrsort.StableFunc(x.folders, func(a, b *folderEnd) int { return depth(b) - depth(a) })
	for _, f := range x.folders {
		if id, ok := x.z.fileID(f.path, fs.ModeDir); !ok || id != f.id {
			continue
		}
		fsys, rel, err := x.z.inv.Resolve(f.path)
		if err != nil {
			continue
		}
		if f.hasMode {
			_ = vfs.Chmod(fsys, rel, f.mode)
		}
		if f.hasTime {
			_ = vfs.Chtimes(fsys, rel, f.mtime, f.mtime, false)
		}
	}
	x.folders = nil
}

// replace decides what happens to a file at the path target. It returns
// the path to write, which is "" after an error that it reported.
func (x *extractor) replace(m *member, target string) (to string, skip bool, err error) {
	fsys, rel, err := x.z.inv.Resolve(target)
	if err != nil {
		return target, false, nil
	}
	fi, err := fs.Lstat(fsys, rel)
	if err != nil {
		return target, false, nil
	}
	mode, err := x.ask(m, target, fi)
	if err != nil {
		return "", false, err
	}
	switch mode {
	case overwriteSkip:
		return target, true, nil
	case overwriteRenameNew:
		return x.freeName(target), false, nil
	case overwriteRenameOld:
		free := x.freeName(target)
		_, freeRel, err := x.z.inv.Resolve(free)
		if err == nil {
			err = vfs.Rename(fsys, rel, freeRel)
		}
		if err != nil {
			x.fail("Cannot rename existing file : "+errText(err), target)
			return "", false, nil
		}
		return target, false, nil
	}
	if err := vfs.Remove(fsys, rel); err != nil {
		what := "file"
		if fi.IsDir() {
			what = "folder"
		}
		x.fail("Cannot delete output "+what+" : "+errText(err), target)
		return "", false, nil
	}
	return target, false, nil
}

// freeName returns the path p with a number before its extension that no
// file has.
func (x *extractor) freeName(p string) string {
	ext := path.Ext(path.Base(p))
	base := strings.TrimSuffix(p, ext)
	for i := 1; ; i++ {
		name := base + "_" + strconv.Itoa(i) + ext
		fsys, rel, err := x.z.inv.Resolve(name)
		if err != nil {
			return name
		}
		if _, err := fs.Lstat(fsys, rel); err != nil {
			return name
		}
	}
}

// question is the line of the answers to a file that exists.
const question = "? (Y)es / (N)o / (A)lways / (S)kip all / A(u)to rename all / (Q)uit? "

// ask returns what to do with the file target, which exists: the mode of
// -ao, or the answer of the user.
func (x *extractor) ask(m *member, target string, fi fs.FileInfo) (byte, error) {
	z, o := x.z, x.z.o
	if o.overwrite != overwriteAsk {
		return o.overwrite, nil
	}
	if o.yes {
		return overwriteAll, nil
	}
	fmt.Fprintf(z.out, "\nWould you like to replace the existing file:\n  Path:     %s\n  Size:     %s\n  Modified: %s\n",
		target, sizeText(uint64(max(fi.Size(), 0))), z.timeText(fi.ModTime(), 0))
	fmt.Fprintf(z.out, "with the file from archive:\n  Path:     %s\n", shownName(m.name))
	if m.hasSize {
		fmt.Fprintf(z.out, "  Size:     %s\n", sizeText(m.size))
	}
	if m.hasTime {
		fmt.Fprintf(z.out, "  Modified: %s\n", z.timeText(m.mtime, 0))
	}
	prompt := question
	// The bound holds when the input never ends.
	for range 1000 {
		fmt.Fprint(z.out, prompt)
		_ = z.out.Flush()
		line, err := z.readLine()
		if err != nil {
			fmt.Fprintln(z.out)
			return 0, err
		}
		switch strings.ToLower(strings.TrimSpace(line)) {
		case "y":
			fmt.Fprintln(z.out)
			return overwriteAll, nil
		case "n":
			fmt.Fprintln(z.out)
			return overwriteSkip, nil
		case "a":
			o.overwrite = overwriteAll
			fmt.Fprintln(z.out)
			return overwriteAll, nil
		case "s":
			o.overwrite = overwriteSkip
			fmt.Fprintln(z.out)
			return overwriteSkip, nil
		case "u":
			o.overwrite = overwriteRenameNew
			fmt.Fprintln(z.out)
			return overwriteRenameNew, nil
		case "q":
			fmt.Fprintln(z.out)
			return 0, errBreak
		}
		prompt = strings.TrimPrefix(question, "? ")
	}
	return 0, errBreak
}

// outFile writes one file. It makes the file at the first write, so that
// data that nothing can read leaves no file.
type outFile struct {
	x    *extractor
	m    *member
	path string
	f    vfs.File
	// target holds the data of a symbolic link.
	target bytes.Buffer
	failed bool
}

// open makes the file. O_EXCL never follows a link.
func (o *outFile) open() error {
	fsys, rel, err := o.x.z.inv.Resolve(o.path)
	if err == nil {
		o.f, err = vfs.OpenFile(fsys, rel, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_EXCL, 0o600)
	}
	if err != nil {
		o.failed = true
		return &writeError{"Cannot open output file", o.path, err}
	}
	return nil
}

func (o *outFile) Write(p []byte) (int, error) {
	if o.f == nil {
		if err := o.open(); err != nil {
			return 0, err
		}
	}
	if o.m.link {
		if o.target.Len()+len(p) > maxTarget {
			return 0, &writeError{"Cannot create symbolic link", o.path, errInvalid}
		}
		return o.target.Write(p)
	}
	n, err := o.f.Write(p)
	if err != nil {
		err = &writeError{"Cannot write output file", o.path, err}
	}
	return n, err
}

func (o *outFile) Close() error { return nil }

// finish closes the file and sets its mode and its time. err is the error
// of the data, after which the file keeps what came before it.
func (o *outFile) finish(err error) {
	x := o.x
	if o.f == nil {
		if o.failed || err != nil && !errors.Is(err, errCRC) && !errors.Is(err, errPassword) {
			return
		}
		if oerr := o.open(); oerr != nil {
			var we *writeError
			errors.As(oerr, &we)
			x.fail(we.text+" : "+errText(we.err), we.path)
			return
		}
	}
	if cerr := o.f.Close(); cerr != nil {
		x.fail("Cannot close output file : "+errText(cerr), o.path)
	}
	fsys, rel, rerr := x.z.inv.Resolve(o.path)
	if rerr != nil {
		return
	}
	if o.m.link {
		_ = vfs.Chmod(fsys, rel, 0o666&^x.z.inv.Umask)
		if err == nil {
			x.symbolic(o.m, o.path, o.target.String())
		}
		return
	}
	_ = vfs.Chmod(fsys, rel, x.mode(o.m))
	if o.m.hasTime {
		_ = vfs.Chtimes(fsys, rel, o.m.mtime, o.m.mtime, false)
	}
}

// symbolic keeps the link at p to make it at the end. It refuses a target
// with a part "." or "..", as 7-Zip does, and puts an absolute target below the
// folder of the extraction.
func (x *extractor) symbolic(m *member, p, target string) {
	slash := target
	if runtime.GOOS == "windows" {
		slash = strings.ReplaceAll(target, `\`, "/")
	}
	bad := target == "" || strings.ContainsRune(target, 0)
	for _, part := range strings.Split(slash, "/") {
		bad = bad || part == ".." || part == "."
	}
	if runtime.GOOS == "windows" && strings.Contains(target, ":") {
		bad = true
	}
	if bad {
		x.fail("Dangerous link path was ignored : "+shownName(m.name), shownName(target))
		return
	}
	if strings.HasPrefix(slash, "/") {
		root, err := x.z.inv.PhysicalPath(path.Join(x.dir, "."), true)
		if err != nil {
			x.fail("Cannot create symbolic link : "+errText(err), p)
			return
		}
		target = strings.TrimSuffix(root, "/") + "/" + strings.TrimLeft(slash, "/")
	}
	id, ok := x.z.fileID(p, 0)
	x.z.links = append(x.z.links, link{p, target, shownName(m.name), m.mtime, m.hasTime, id, ok})
}

// makeLinks replaces the empty files in the places of the symbolic links
// with the links. It runs after the last archive, and returns the number of
// errors.
func (z *sevenZip) makeLinks() int {
	bad := 0
	fail := func(text, name string) {
		bad++
		z.writeErr("ERROR: %s : %s\n", text, name)
	}
	for _, l := range z.links {
		fsys, rel, err := z.inv.Resolve(l.path)
		if err != nil {
			fail("Cannot create symbolic link : "+errText(err), l.path)
			continue
		}
		if z.throughLink(&l) {
			fail("Dangerous link via another link was ignored : "+l.name, shownName(l.target))
			continue
		}
		// Only the empty file that holds the place gives way to the link.
		// A later member can take the place, and then it stays.
		fi, err := fs.Lstat(fsys, rel)
		if err != nil {
			fail("Cannot create symbolic link : "+errText(err), l.path)
			continue
		}
		id, ok := z.fileID(l.path, 0)
		same := ok && l.hasID && id == l.id
		if !ok && !l.hasID {
			// The system gives no identity, as js does.
			same = fi.Mode().IsRegular()
		}
		if same && fi.Size() == 0 {
			_ = vfs.Remove(fsys, rel)
		} else if fi.Mode().IsRegular() && fi.Size() > 0 {
			fail("Temporary link file is not empty", l.path)
		}
		if err := vfs.Symlink(fsys, l.target, rel); err != nil {
			fail("Cannot create symbolic link : "+errText(err), l.path)
			continue
		}
		if l.hasTime {
			_ = vfs.Chtimes(fsys, rel, l.mtime, l.mtime, false)
		}
	}
	z.links = nil
	return bad
}

// throughLink reports whether a folder in the target of l is a symbolic
// link on the disk. A target that starts at the folder of the extraction
// has no such check.
func (z *sevenZip) throughLink(l *link) bool {
	if path.IsAbs(l.target) {
		return false
	}
	parts := strings.Split(l.target, "/")
	for i := 1; i < len(parts); i++ {
		fsys, rel, err := z.inv.Resolve(path.Join(path.Dir(l.path), strings.Join(parts[:i], "/")))
		if err != nil {
			return false
		}
		if fi, err := fs.Lstat(fsys, rel); err == nil && isLinkMode(fi.Mode()) {
			return true
		}
	}
	return false
}

// hardLink makes the hard link of the member m at target. It links only to
// a regular file below the folder of the extraction, and never through a
// symbolic link.
func (x *extractor) hardLink(m *member, dir, target string) {
	parts := diskParts(m.hard)
	if x.root != "" && len(parts) > 0 && parts[0] == x.root {
		parts = parts[1:]
	}
	var err error
	for i := range parts {
		p := dir + strings.Join(parts[:i+1], "/")
		if slices.ContainsFunc(x.z.links, func(l link) bool { return l.path == p }) {
			x.fail("Dangerous link via another link was ignored : "+shownName(m.name), shownName(m.hard))
			return
		}
		var fsys fs.FS
		var rel string
		var fi fs.FileInfo
		if fsys, rel, err = x.z.inv.Resolve(p); err != nil {
			break
		}
		if fi, err = fs.Lstat(fsys, rel); err != nil {
			break
		}
		last := i == len(parts)-1
		if last && !fi.Mode().IsRegular() || !last && !fi.IsDir() {
			err = errInvalid
			break
		}
		if !last {
			continue
		}
		var to string
		if _, to, err = x.z.inv.Resolve(target); err == nil {
			err = vfs.Link(fsys, rel, to)
		}
	}
	if len(parts) == 0 {
		err = errInvalid
	}
	if err != nil {
		to := dir + strings.Join(parts, "/")
		if root, perr := x.z.inv.PhysicalPath(path.Join(dir, "."), true); perr == nil {
			to = strings.TrimSuffix(root, "/") + "/" + strings.Join(parts, "/")
		}
		x.fail("Cannot create hard link : "+errText(err)+" : "+target, to)
	}
}

// openStdin opens the archive in the standard input. Only a type that can
// be read from its start to its end works, as for 7-Zip.
func (z *sevenZip) openStdin() (*archive, error) {
	f, ok := formatOf(z.o.typ)
	if !ok {
		return nil, errNotImpl
	}
	if f.name == "7z" || f.name == "zip" {
		return nil, &openError{extra: errNotImpl}
	}
	b, err := io.ReadAll(io.LimitReader(z.in, memoryLimit+1))
	if err != nil {
		return nil, err
	}
	if len(b) > memoryLimit {
		return nil, errMemory
	}
	src := &fileSource{ReaderAt: bytes.NewReader(b), size: int64(len(b)), head: b[:min(len(b), 512)]}
	a, err := f.open(z, src)
	if err != nil {
		return nil, err
	}
	a.close = func() {}
	// 7-Zip reads the standard input once, and knows no size of it here.
	a.physical = 0
	a.props = slices.DeleteFunc(a.props, func(p [2]string) bool { return p[0] != "Code Page" && p[0] != propCharacters })
	return a, nil
}
