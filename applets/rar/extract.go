package rar

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
	"github.com/xo/magic/compress/rar"
)

// stepSize is how many bytes the program handles between two percentages.
const stepSize = 4 << 20

// maxTarget is the longest target of a symbolic link.
const maxTarget = 1 << 16

// folderEnd is a folder whose mode and time the program sets at the end,
// after it made the files in it.
type folderEnd struct {
	path    string
	id      [2]uint64
	mode    fs.FileMode
	hasMode bool
	mtime   time.Time
	atime   time.Time
}

// extractor extracts or tests one archive.
type extractor struct {
	p *program
	a *archive
	// verb is the word before the name of a file, and title the text before
	// the name of the archive.
	verb, title string
	// dir is the folder of the extraction, with "/" at its end or "".
	dir string
	// vol is the volume that the messages are at.
	vol int
	// count is the number of files that the names take.
	count int
	// skipped is true after a file that exists and stays.
	skipped bool
	folders []folderEnd
	// ready is true after the program made the folder of the extraction.
	ready bool
	buf   []byte
}

// extract runs the commands x, e, t and p.
func (p *program) extract() error {
	files := p.archiveNames()
	count, skipped := 0, false
	first := true
	done := map[string]bool{}
	for _, name := range files {
		if err := p.ctx.Err(); err != nil {
			return err
		}
		if done[name] {
			p.say("\n")
			continue
		}
		if !first && p.o.command != "p" {
			p.say("\n")
		}
		first = false
		x, err := p.extractArchive(name)
		if x != nil {
			for _, v := range x.a.vols {
				done[v.path] = true
			}
			count += x.count
			skipped = skipped || x.skipped
		}
		if err != nil {
			return err
		}
	}
	if p.o.command == "p" {
		if count == 0 {
			p.setStatus(statusNoFiles)
		}
		p.spoke = p.spoke && count == 0
		return nil
	}
	switch {
	case count == 0 && !skipped:
		p.say("\nNo files to extract")
		p.setStatus(statusNoFiles)
	case p.errors > 0:
		p.say("\nTotal errors: %d", p.errors)
	default:
		p.done("All OK")
	}
	return nil
}

// extractArchive extracts or tests the archive name.
func (p *program) extractArchive(name string) (*extractor, error) {
	a, err := p.open(name, true)
	if err != nil {
		return nil, p.openFailed(name, err, true)
	}
	defer a.close()
	x := &extractor{p: p, a: a, verb: "Extracting", title: "Extracting from", buf: make([]byte, 64<<10)}
	if p.o.command == "t" {
		x.verb, x.title = "Testing", "Testing archive"
	}
	if a.damaged {
		a.writeDamage()
	}
	print := p.o.command == "p"
	if !print {
		if err := p.showComment(a.r); err != nil {
			return x, err
		}
		p.say("\n%s %s\n", x.title, shown(name))
		if a.vols[0].path != name {
			p.say("\n%s %s\n", x.title, shown(a.vols[0].path))
		}
	}
	if err := x.logStart(name); err != nil {
		return x, err
	}
	x.dir = p.destination(name)
	last := 0
	for i, f := range a.r.Files {
		if !f.Dir && p.wants(f, a.r.Format) {
			last = i
		}
	}
	for i, f := range a.r.Files {
		if err := p.ctx.Err(); err != nil {
			return x, err
		}
		if !p.wants(f, a.r.Format) {
			if i < last && !f.Dir && a.r.Solid {
				if err := x.skip(i, f); err != nil {
					return x, err
				}
			}
			continue
		}
		if err := x.file(i, f); err != nil {
			x.finishFolders()
			return x, err
		}
	}
	if a.cut {
		a.writeDamage()
	}
	x.finishFolders()
	x.testRecord(a.vols[x.vol])
	if p.o.command == "t" && a.r.Volume && a.missing == "" {
		if err := x.testRecoveryVolumes(); err != nil {
			return x, err
		}
	}
	if p.o.deleteArc && !print && p.o.command != "t" && p.status == 0 {
		for _, v := range a.vols {
			p.deleteFile(v.path, false, -1)
		}
	}
	return x, nil
}

// destination returns the folder of the extraction of the archive name.
func (p *program) destination(name string) string {
	dir := p.o.dest
	base := path.Base(name)
	switch p.o.outDir {
	case 1:
		dir += strings.TrimSuffix(base, path.Ext(base)) + "/"
	case 2:
		if d := path.Dir(name); d != "." {
			dir = strings.TrimSuffix(d, "/") + "/"
		}
	}
	return dir
}

// place returns the volume that holds the end of the file i, and the end of
// its data there.
func (x *extractor) place(i int) (vol int, at int64) {
	for v := len(x.a.files) - 1; v >= 0; v-- {
		if j := slices.Index(x.a.files[v], i); j >= 0 {
			if j < len(x.a.ends[v]) {
				return v, x.a.ends[v][j]
			}
			return v, 0
		}
	}
	return x.vol, 0
}

// volumesOf returns the first and the last volume that hold the file i.
func (x *extractor) volumesOf(i int) (first, last int) {
	first, last = -1, -1
	for v, files := range x.a.files {
		if slices.Contains(files, i) {
			if first < 0 {
				first = v
			}
			last = v
		}
	}
	return first, last
}

// logStart writes the name of the archive to the files of -log, and that of
// its first volume when it is another file.
func (x *extractor) logStart(name string) error {
	if err := x.p.logArchive(name); err != nil {
		return err
	}
	if first := x.a.vols[0].path; first != name {
		return x.p.logArchive(first)
	}
	return nil
}

// goTo writes the names of the volumes up to the volume v.
func (x *extractor) goTo(v int) error {
	for x.vol < v {
		print := x.p.o.command == "p" || x.p.o.command == "i"
		if !print {
			x.testRecord(x.a.vols[x.vol])
		}
		x.vol++
		if !print {
			x.p.say("\n\n%s %s\n", x.title, shown(x.a.vols[x.vol].path))
		}
		if err := x.p.logArchive(x.a.vols[x.vol].path); err != nil {
			return err
		}
	}
	return nil
}

// skip writes the line of a file that the program must unpack before it can
// unpack a later one of a solid archive.
func (x *extractor) skip(i int, f *rar.File) error {
	if err := x.p.logMember(f.Name); err != nil {
		return err
	}
	v, at := x.place(i)
	if x.p.o.command == "p" || x.p.o.command == "i" {
		return x.goTo(v)
	}
	x.start("Skipping", testName(f))
	if err := x.goTo(v); err != nil {
		return err
	}
	x.p.percent(x.a.percentAt(v, at))
	x.p.say("\b\b\b\b\b     ")
	return nil
}

// start writes the start of the line of a file, with room for a percentage.
func (x *extractor) start(verb, name string) {
	x.p.line("\n%-10s  %s", verb, pad(name, 56))
	if !x.p.o.noPercent {
		x.p.line("     ")
	}
}

// file extracts, writes or tests the file i.
func (x *extractor) file(i int, f *rar.File) error {
	p := x.p
	if f.Dir {
		if p.o.command != "p" {
			return x.folder(f)
		}
		return nil
	}
	first, last := x.volumesOf(i)
	if err := x.goTo(first); err != nil {
		return err
	}
	if x.a.r.Volume && splits(f) && (x.a.missing == "" || last < len(x.a.vols)-1) {
		p.complain("\nWARNING: You need to start extraction from a previous volume to unpack %s", shown(f.Name))
		p.count(statusOpen)
		return nil
	}
	if f.Encrypted {
		if ok, err := x.unlock(f); err != nil || !ok {
			return err
		}
		f = x.a.r.Files[i]
	}
	if limit := max(p.o.maxDictionary, maxDictionary); f.Dictionary > limit {
		g := (f.Dictionary + 1<<30 - 1) >> 30
		p.say("\n%s\n%d GB dictionary exceeds %d GB limit and needs more than %d GB memory to unpack.\nUse -md%dg or -mdx%dg switches to extract anyway.\n",
			shown(f.Name), g, limit>>30, g, g, g)
		p.setStatus(statusFatal)
		return nil
	}
	switch p.o.command {
	case "p", "i", "t":
		if err := p.logMember(f.Name); err != nil {
			return err
		}
	}
	switch p.o.command {
	case "p":
		x.count++
		if err := x.print(i, f); err != nil {
			return err
		}
		return x.goTo(last)
	case "i":
		return x.search(i, f)
	case "t":
		x.count++
		x.start(x.verb, testName(f))
		if f.Link == rar.LinkSymlink && f.Linkname == "" {
			// RAR writes no percentage and no result here.
			if _, err := readTarget(f); err != nil {
				x.checksum(f, statusChecksum)
			}
			return nil
		}
		return x.copy(i, f, io.Discard, nil)
	}
	return x.write(i, f)
}

// unlock finds the password of the file f. ok is false when it is not
// known, after a message.
func (x *extractor) unlock(f *rar.File) (ok bool, err error) {
	p := x.p
	if p.hasPassword && !p.o.hasPassword && !p.keep && !x.a.r.Encrypted {
		p.ask(fmt.Sprintf("\n%s - use current password? [Y]es, [N]o, [A]ll ", shown(f.Name)))
		line, err := p.readLine()
		if err != nil {
			return false, err
		}
		k := strings.ToLower(line)
		p.keep, p.hasPassword = strings.HasPrefix(k, "a"), !strings.HasPrefix(k, "n")
	}
	for range 1000 {
		if !p.hasPassword {
			if p.o.hasPassword {
				p.password = p.o.password
			} else {
				if p.o.noPassword && x.a.r.Format < rar.RAR50 {
					// RAR tries without a password here.
					return true, nil
				}
				if p.o.noPassword {
					p.complain("\nIncorrect password for %s", shown(f.Name))
					p.count(statusPassword)
					return false, nil
				}
				if p.password, err = p.readPassword(f.Name); err != nil {
					return false, err
				}
			}
			p.hasPassword = true
			if err := x.a.reopen(); err != nil {
				return false, nil
			}
		}
		if x.a.r.Format < rar.RAR50 {
			return true, nil
		}
		k := slices.IndexFunc(x.a.r.Files, func(g *rar.File) bool { return g.Name == f.Name && g.Version == f.Version && g.CRC32 == f.CRC32 })
		if k < 0 {
			return true, nil
		}
		rc, err := x.a.r.Files[k].Open()
		if err == nil {
			_ = rc.Close()
			return true, nil
		}
		if !errors.Is(err, rar.ErrWrongPassword) {
			return true, nil
		}
		if p.o.hasPassword || p.o.noPassword {
			p.complain("\nIncorrect password for %s", shown(f.Name))
			p.count(statusPassword)
			return false, nil
		}
		p.complain("\nThe specified password is incorrect.")
		p.hasPassword = false
	}
	return false, nil
}

// print writes the data of the file i to the standard output.
func (x *extractor) print(i int, f *rar.File) error {
	p := x.p
	if f.Link != rar.LinkNone && f.Link != rar.LinkCopy {
		return nil
	}
	_ = p.out.Flush()
	return x.copy(i, f, &stdout{p, p.inv.Stdout}, nil)
}

// stdout marks the errors of the standard output. As in RAR, -limd counts
// what the command p writes.
type stdout struct {
	p *program
	w io.Writer
}

func (s *stdout) Write(b []byte) (int, error) {
	if err := s.p.countWrite(len(b)); err != nil {
		return 0, err
	}
	n, err := s.w.Write(b)
	if err != nil {
		err = &writeError{err}
	}
	return n, err
}

// writeError is an error of the output, and not of the archive.
type writeError struct{ err error }

func (e *writeError) Error() string { return e.err.Error() }

func (e *writeError) Unwrap() error { return e.err }

// source returns the data of the file f: for a file reference, the data of
// the file that it names.
func (x *extractor) source(f *rar.File) (io.ReadCloser, error) {
	for range 100 {
		if f.Link != rar.LinkCopy {
			return f.Open()
		}
		k := slices.IndexFunc(x.a.r.Files, func(g *rar.File) bool { return g.Name == f.Linkname && g != f })
		if k < 0 {
			return nil, rar.ErrLink
		}
		f = x.a.r.Files[k]
	}
	return nil, rar.ErrLink
}

// copy copies the data of the file i to w and writes the percentages and
// the result. broken runs after an error, to remove the file.
func (x *extractor) copy(i int, f *rar.File, w io.Writer, broken func()) error {
	p := x.p
	print := p.o.command == "p"
	var err error
	if f.Link == rar.LinkNone || f.Link == rar.LinkCopy || f.Linkname == "" {
		err = x.transfer(i, f, w)
	}
	var we *writeError
	switch {
	case errors.Is(err, errAbort):
		if broken != nil {
			broken()
		}
		return errAbort
	case p.ctx.Err() != nil:
		if broken != nil {
			broken()
		}
		return p.ctx.Err()
	case err == nil:
		if !print {
			p.line("%s", x.ok())
		}
		return nil
	case errors.As(err, &we):
		if print {
			return we.err
		}
		p.say("\n")
		p.fail(statusWrite, "Write error in the file", x.dir+f.Name, we.err)
	case errors.Is(err, rar.ErrVolume):
		p.complain("\nCannot find volume %s", shown(x.a.missing))
		p.count(statusOpen)
		x.checksum(f, statusOpen)
	case errors.Is(err, rar.ErrUnsupported):
		p.complain("\nUnknown method in %s", shown(f.Name))
		p.count(statusFatal)
	default:
		x.checksum(f, statusChecksum)
	}
	if broken != nil && !p.o.keepBroken {
		broken()
	}
	return nil
}

// ok returns the text after the percentage of a good file.
func (x *extractor) ok() string {
	if x.p.o.noPercent {
		return "  OK "
	}
	return "\b\b\b\b\b  OK "
}

// checksum writes the error of a file whose data does not match.
func (x *extractor) checksum(f *rar.File, status int) {
	p := x.p
	if f.Encrypted && x.a.r.Format < rar.RAR50 {
		p.complain("\nChecksum error in the encrypted file %s. Corrupt file or wrong password.", shown(f.Name))
	} else {
		p.complain("\n%s - checksum error", pad(f.Name, 20))
	}
	p.count(status)
}

// transfer copies the data of the file i to w, and writes the percentages.
func (x *extractor) transfer(i int, f *rar.File, w io.Writer) error {
	p := x.p
	quiet := p.o.command == "p"
	_, last := x.volumesOf(i)
	if err := p.checkMemory(f); err != nil {
		return err
	}
	var logged error
	advance := func(v int, at int64) {
		switch {
		case quiet:
			return
		case f.Link == rar.LinkCopy:
			if p.o.command != "t" {
				p.percent(0)
			}
			return
		}
		for x.vol < v {
			end := x.a.vols[x.vol].size
			if ends := x.a.ends[x.vol]; len(ends) > 0 && ends[len(ends)-1] > 0 {
				end = ends[len(ends)-1]
			}
			p.percent(x.a.percentAt(x.vol, end))
			if err := x.goTo(x.vol + 1); logged == nil {
				logged = err
			}
			x.start("...", f.Name)
		}
		p.percent(x.a.percentAt(v, at))
	}
	rc, err := x.source(f)
	if err != nil {
		if errors.Is(err, rar.ErrVolume) {
			_, at := x.place(i)
			advance(last, at)
			p.line("     ")
		}
		if errors.Is(err, rar.ErrPassword) {
			advance(x.place(i))
		}
		return err
	}
	defer func() { _ = rc.Close() }()
	var n, step int64
	for {
		if err := p.ctx.Err(); err != nil {
			return err
		}
		k, err := rc.Read(x.buf)
		if k > 0 {
			n += int64(k)
			step += int64(k)
			if _, werr := w.Write(x.buf[:k]); werr != nil {
				return &writeError{applet.Unwrap(werr)}
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			v, at := x.place(i)
			advance(v, at)
			return err
		}
		if step >= stepSize && f.UnpackedSize-n > 0 {
			step = 0
			v := x.vol
			for v < last && x.a.vols[v+1].position() > 0 {
				v++
			}
			advance(v, x.a.vols[v].position())
		}
	}
	v, at := x.place(i)
	advance(v, at)
	return logged
}

// diskParts returns the parts of the path of a member below the folder of
// the extraction. It takes only what comes after the last "..", and leaves
// out each part that is empty or ".", so that the path never leaves the
// folder. On Windows it replaces the characters that divide a path or name
// a drive or a stream.
func diskParts(name string) []string {
	var parts []string
	for _, s := range strings.Split(name, "/") {
		switch s {
		case "..":
			parts = nil
			continue
		case "", ".":
			continue
		}
		if runtime.GOOS == "windows" {
			s = strings.Map(func(r rune) rune {
				if r < ' ' || strings.ContainsRune(`\:*?"<>|`, r) {
					return '_'
				}
				return r
			}, s)
			if s = strings.TrimRight(s, ". "); s == "" {
				s = "_"
			}
		}
		parts = append(parts, strings.ReplaceAll(s, "\x00", "_"))
	}
	return parts
}

// testName returns the name of the file f that the command t shows: the path
// that x gives the file.
func testName(f *rar.File) string { return strings.Join(diskParts(f.Name), "/") }

// parts returns the parts of the path of the file f on the disk, after the
// switches change its name.
func (x *extractor) parts(f *rar.File) []string {
	o := x.p.o
	name := strings.TrimSuffix(f.Name, "/")
	if f.Version > 0 && o.hasVersions && o.versions > 0 {
		name = baseVersion(name)
	}
	if o.lower {
		name = strings.ToLower(name)
	}
	if o.upper {
		name = strings.ToUpper(name)
	}
	list := diskParts(name)
	if o.command == "e" || o.paths == pathsNone {
		if f.Dir || len(list) == 0 {
			return nil
		}
		return list[len(list)-1:]
	}
	cut := diskParts(o.inside)
	if o.paths == pathsNoPrefix {
		cut = append(cut, diskParts(o.prefix)...)
	}
	if o.paths == pathsNoBase {
		cut = append(cut, x.base(list)...)
	}
	if len(cut) > 0 && len(list) >= len(cut) && slices.Equal(list[:len(cut)], cut) {
		list = list[len(cut):]
	}
	return list
}

// base returns the folder of the name of the command line that takes the
// path list, for -ep1.
func (x *extractor) base(list []string) []string {
	name := strings.Join(list, "/")
	for _, m := range x.p.o.names {
		m = strings.TrimSuffix(m, "/")
		if matches(m, name) {
			dir := diskParts(path.Dir(m))
			if !hasWildcard(path.Dir(m)) {
				return dir
			}
		}
	}
	return nil
}

// folder makes the folder of the member f, or tests it.
func (x *extractor) folder(f *rar.File) error {
	p := x.p
	if p.o.command == "t" {
		x.count++
		if name := testName(f); name != "" {
			p.line("\n%-10s  %s  OK", x.verb, pad(name, 56))
		}
		return nil
	}
	parts := x.parts(f)
	if len(parts) == 0 {
		return nil
	}
	target := x.dir + strings.Join(parts, "/")
	if err := p.logMember(f.Name); err != nil {
		return err
	}
	fi, err := p.lstat(target)
	if p.o.fresh && err != nil {
		return nil
	}
	if !p.o.fresh && !p.o.update || err == nil && !fi.ModTime().Equal(x.mtime(f)) {
		// With -f and -u, a folder that has its time already does not count.
		x.count++
	}
	if err := x.parents(parts); err != nil {
		p.fail(statusCreate, "Cannot create directory", target, err)
		return nil
	}
	if err != nil || !fi.IsDir() {
		if err == nil && (isLink(fi.Mode()) || p.overwrite == overwriteAll) {
			_ = p.unlink(target)
		}
		if err := x.mkdir(target); err != nil {
			p.fail(statusCreate, "Cannot create directory", target, err)
			return nil
		}
	}
	if fi, err := p.lstat(target); err == nil && fi.IsDir() {
		if id, _, ok := vfs.FileID(fi); ok {
			mode, has := x.mode(f)
			x.folders = append(x.folders, folderEnd{target, id, mode, has, x.mtime(f), x.atime(f)})
		}
	}
	return nil
}

// makeRoot makes the folder of the extraction.
func (x *extractor) makeRoot() error {
	if x.ready || x.dir == "" {
		return nil
	}
	root := path.Clean(x.dir)
	parts := strings.Split(root, "/")
	for i := range parts {
		dir := strings.Join(parts[:i+1], "/")
		if dir == "" {
			continue
		}
		if fi, err := x.p.inv.Stat(dir); err == nil {
			if !fi.IsDir() {
				return syscall.ENOTDIR
			}
			continue
		}
		if err := x.mkdir(dir); err != nil {
			return err
		}
	}
	x.ready = true
	return nil
}

// mkdir makes the folder dir and writes its line.
func (x *extractor) mkdir(dir string) error {
	p := x.p
	fsys, rel, err := p.inv.Resolve(dir)
	if err != nil {
		return err
	}
	if err := vfs.Mkdir(fsys, rel, 0o777&^p.inv.Umask); err != nil {
		return err
	}
	p.line("\nCreating    %s  OK", pad(dir, 56))
	return nil
}

// parents makes the folder of the extraction, and the folders above the last
// of parts. A folder takes the place of a symbolic link below the folder of
// the extraction, so that nothing is written through one.
func (x *extractor) parents(parts []string) error {
	if err := x.makeRoot(); err != nil {
		return err
	}
	for i := 1; i < len(parts); i++ {
		dir := x.dir + strings.Join(parts[:i], "/")
		fi, err := x.p.lstat(dir)
		if err == nil && fi.IsDir() {
			continue
		}
		if err == nil {
			if !isLink(fi.Mode()) {
				return syscall.ENOTDIR
			}
			if err := x.p.unlink(dir); err != nil {
				return err
			}
		}
		if err := x.mkdir(dir); err != nil {
			return err
		}
	}
	return nil
}

// isLink reports whether the mode m is that of a link or a junction.
func isLink(m fs.FileMode) bool { return m&(fs.ModeSymlink|fs.ModeIrregular) != 0 }

// mode returns the mode of the member f on the disk, less the umask and
// without the bits of set-user-ID and set-group-ID. ok is false when the
// archive holds none.
func (x *extractor) mode(f *rar.File) (m fs.FileMode, ok bool) {
	umask := x.p.inv.Umask
	base := fs.FileMode(0o666)
	if f.Dir {
		base = 0o777
	}
	if x.p.o.noAttributes {
		return base &^ umask, !f.Dir
	}
	if f.HostOS != rar.HostUnix {
		return base &^ umask, !f.Dir
	}
	return fs.FileMode(f.Attributes&0o777) &^ umask, true
}

// mtime returns the time of the last change that the member f gets.
func (x *extractor) mtime(f *rar.File) time.Time {
	if x.p.o.mtime == 0 {
		return time.Time{}
	}
	return x.p.zone(f.Modified, x.a.r.Format)
}

// atime returns the time of the last access that the member f gets: the
// time in the archive with -tsa, and else the time of the last change.
func (x *extractor) atime(f *rar.File) time.Time {
	if x.p.o.atime > 0 && !f.Accessed.IsZero() {
		return x.p.zone(f.Accessed, x.a.r.Format)
	}
	return x.mtime(f)
}

// finishFolders sets the modes and the times of the folders, the deepest
// first. A later member can put a file in the place of a folder, so it
// checks that the place still holds the same folder.
func (x *extractor) finishFolders() {
	depth := func(f folderEnd) int { return strings.Count(f.path, "/") }
	slices.SortStableFunc(x.folders, func(a, b folderEnd) int { return depth(b) - depth(a) })
	for _, f := range x.folders {
		fi, err := x.p.lstat(f.path)
		if err != nil || !fi.IsDir() {
			continue
		}
		if id, _, ok := vfs.FileID(fi); !ok || id != f.id {
			continue
		}
		fsys, rel, err := x.p.inv.Resolve(f.path)
		if err != nil {
			continue
		}
		if f.hasMode {
			_ = vfs.Chmod(fsys, rel, f.mode)
		}
		if !f.mtime.IsZero() {
			_ = vfs.Chtimes(fsys, rel, f.atime, f.mtime, false)
		}
	}
	x.folders = nil
}

// write extracts the file i to the disk.
func (x *extractor) write(i int, f *rar.File) error {
	p, o := x.p, x.p.o
	parts := x.parts(f)
	if len(parts) == 0 {
		return nil
	}
	target := x.dir + strings.Join(parts, "/")
	if o.fresh || o.update {
		fi, err := p.lstat(target)
		if err != nil && o.fresh || err == nil && !x.mtime(f).After(fi.ModTime()) {
			return nil
		}
	}
	link := f.Link != rar.LinkNone && f.Link != rar.LinkCopy
	if link && f.Link != rar.LinkHard && o.links == linksSkip {
		return nil
	}
	if link {
		x.count++
		if err := p.logMember(f.Name); err != nil {
			return err
		}
		return x.link(i, f, parts, target)
	}
	to, skip, err := x.replace(f, target)
	if err != nil {
		return err
	}
	if skip {
		x.skipped = x.skipped || p.overwrite == overwriteNever
		return nil
	}
	if err := p.logMember(f.Name); err != nil {
		return err
	}
	if to != target {
		target = to
		parts = append(slices.Clone(parts[:len(parts)-1]), path.Base(to))
	}
	if err := x.parents(parts); err != nil {
		p.fail(statusCreate, "Cannot create", target, err)
		return nil
	}
	if fi, err := p.lstat(target); err == nil {
		if fi.IsDir() && p.overwrite != overwriteAll {
			p.fail(statusCreate, "Cannot create", target, syscall.EISDIR)
			p.complain("\nDirectory with such name already exists")
			return nil
		}
		// This removes a folder only when it is empty.
		if err := p.unlink(target); err != nil {
			p.fail(statusCreate, "Cannot create", target, err)
			return nil
		}
	}
	out, done, err := p.create(target, 0o600)
	if err != nil {
		p.fail(statusCreate, "Cannot create", target, err)
		return nil
	}
	defer done()
	x.count++
	x.start(x.verb, target)
	failed := false
	err = x.copy(i, f, out, func() { failed = true })
	if cerr := out.Close(); cerr != nil && err == nil && !failed {
		p.fail(statusWrite, "Write error in the file", target, cerr)
		failed = !o.keepBroken
	}
	if failed {
		_ = p.unlink(target)
		return err
	}
	x.finishFile(f, target)
	return err
}

// finishFile sets the mode, the owner and the times of the file at target.
func (x *extractor) finishFile(f *rar.File, target string) {
	fsys, rel, err := x.p.inv.Resolve(target)
	if err != nil {
		return
	}
	if x.p.o.owners && f.Owner != nil {
		x.setOwner(f, fsys, rel)
	}
	if mode, ok := x.mode(f); ok {
		_ = vfs.Chmod(fsys, rel, mode)
	}
	if t := x.mtime(f); !t.IsZero() {
		_ = vfs.Chtimes(fsys, rel, x.atime(f), t, false)
	}
}

// setOwner gives the file rel the owner in the archive, for -ow. It takes
// the names first, as RAR does.
func (x *extractor) setOwner(f *rar.File, fsys fs.FS, rel string) {
	users := x.p.inv.Host.Users
	if users == nil {
		return
	}
	uid, gid := -1, -1
	o := f.Owner
	if u, err := users.LookupUser(o.User, 0, false); err == nil && o.User != "" {
		uid = u.UID
	} else if o.HasUID && o.UID < 1<<31 {
		uid = int(o.UID)
	}
	if g, err := users.LookupGroup(o.Group, 0, false); err == nil && o.Group != "" {
		gid = g.GID
	} else if o.HasGID && o.GID < 1<<31 {
		gid = int(o.GID)
	}
	if uid < 0 && gid < 0 {
		return
	}
	if err := vfs.Lchown(fsys, rel, uid, gid); err != nil {
		x.p.complain("\nCannot set %s owner and group for %s", shown(o.User+":"+o.Group), shown(f.Name))
		x.p.count(statusWarning)
	}
}

// replace decides what happens to a file at the path target. It returns
// the path to write.
func (x *extractor) replace(f *rar.File, target string) (to string, skip bool, err error) {
	p := x.p
	fi, err := p.lstat(target)
	if err != nil {
		return target, false, nil
	}
	answer := p.overwrite
	if answer == overwriteAsk {
		text := fmt.Sprintf("\n\nWould you like to replace the existing file %s\n%6d bytes, modified on %s\nwith a new one\n%6d bytes, modified on %s\n",
			shown(target), max(fi.Size(), 0), fi.ModTime().In(p.inv.Zone()).Format("2006-01-02 15:04"),
			max(f.UnpackedSize, 0), p.zone(f.Modified, x.a.r.Format).Format("2006-01-02 15:04"))
		if answer, err = p.choose(text+question, "ynaerq"); err != nil {
			return "", false, err
		}
	}
	switch answer {
	case 'q':
		p.setStatus(statusBreak)
		return "", false, errAbort
	case overwriteNever:
		p.overwrite = overwriteNever
		return "", true, nil
	case 'n':
		return "", true, nil
	case overwriteAll:
		p.overwrite = overwriteAll
	case overwriteRename:
		if p.overwrite == overwriteRename {
			return p.freeName(target), false, nil
		}
		p.say("\nEnter new name: ")
		_ = p.out.Flush()
		name, err := p.readLine()
		if err != nil {
			return "", false, err
		}
		if name = path.Base(name); name == "." || name == "/" || name == ".." {
			return "", true, nil
		}
		if dir, _ := path.Split(target); p.exists(dir + name) {
			return x.replace(f, dir+name)
		}
		return path.Dir(target) + "/" + name, false, nil
	}
	return target, false, nil
}

// question is the line of the answers to a file that exists.
const question = "\n[Y]es, [N]o, [A]ll, n[E]ver, [R]ename, [Q]uit "

// freeName returns the path name with a number before its extension that no
// file has.
func (p *program) freeName(name string) string {
	ext := path.Ext(name)
	base := strings.TrimSuffix(name, ext)
	for i := 1; ; i++ {
		s := base + "(" + strconv.Itoa(i) + ")" + ext
		if !p.exists(s) {
			return s
		}
	}
}

// readTarget returns the target of a symbolic link of RAR 1.5 to 4, which is
// the data of the member.
func readTarget(f *rar.File) (string, error) {
	rc, err := f.Open()
	if err != nil {
		return "", err
	}
	defer func() { _ = rc.Close() }()
	b, err := io.ReadAll(io.LimitReader(rc, maxTarget+1))
	if err == nil && len(b) > maxTarget {
		err = rar.ErrLink
	}
	return string(b), err
}

// safeTarget reports whether a link with the target stays in the folder of
// the extraction, when depth folders are between the link and that folder.
// Each ".." must come first, because a later one can follow another link.
func safeTarget(target string, depth int) bool {
	if target == "" || target[0] == '/' || strings.ContainsRune(target, 0) {
		return false
	}
	if runtime.GOOS == "windows" && strings.ContainsAny(target, `\:`) {
		return false
	}
	up, down := 0, false
	for _, s := range strings.Split(target, "/") {
		switch s {
		case "", ".":
		case "..":
			if down {
				return false
			}
			up++
		default:
			down = true
		}
	}
	return up <= depth
}

// link makes the link of the member f.
func (x *extractor) link(i int, f *rar.File, parts []string, target string) error {
	p := x.p
	x.start(x.verb, target)
	if f.Link == rar.LinkHard {
		return x.hardLink(f, parts, target)
	}
	to := f.Linkname
	if to == "" {
		var err error
		if to, err = readTarget(f); err != nil {
			x.checksum(f, statusChecksum)
			return nil
		}
		_, at := x.place(i)
		p.percent(x.a.percentAt(x.vol, at))
	}
	if f.Link != rar.LinkSymlink {
		to = strings.TrimPrefix(strings.ReplaceAll(to, `\`, "/"), "/??/")
	}
	// The depth in the archive counts too, because e, -ep and -ap move the
	// link.
	depth := min(len(parts)-1, len(diskParts(f.Name))-1)
	if !p.o.unsafeLinks && !safeTarget(to, depth) {
		p.complain("\nSkipping the potentially unsafe %s -> %s link. For archives from a trustworthy source use -ola to extract it anyway.", shown(f.Name), shown(to))
		p.say("\n")
		p.count(statusWarning)
		return nil
	}
	err := x.parents(parts)
	if err == nil {
		err = x.symlink(to, target)
	}
	if err != nil {
		p.say("\n")
		p.complain("\nCannot create symbolic link %s\n%s", shown(target), applet.ErrorText(applet.Unwrap(err)))
		p.count(statusWarning)
		return nil
	}
	if t := x.mtime(f); !t.IsZero() {
		if fsys, rel, err := p.inv.Resolve(target); err == nil {
			_ = vfs.Chtimes(fsys, rel, x.atime(f), t, false)
		}
	}
	p.line("%s", x.ok())
	return nil
}

// symlink makes the symbolic link target. It replaces a file or a link, but
// not a folder.
func (x *extractor) symlink(to, target string) error {
	if fi, err := x.p.lstat(target); err == nil && !fi.IsDir() {
		if x.p.overwrite == overwriteNever {
			return nil
		}
		if err := x.p.unlink(target); err != nil {
			return err
		}
	}
	fsys, rel, err := x.p.inv.Resolve(target)
	if err != nil {
		return err
	}
	return vfs.Symlink(fsys, to, rel)
}

// hardLink makes the hard link of the member f at target. It links only to
// a regular file below the folder of the extraction, and never through a
// symbolic link.
func (x *extractor) hardLink(f *rar.File, parts []string, target string) error {
	p := x.p
	from := &rar.File{FileHeader: rar.FileHeader{Name: f.Linkname}}
	list := x.parts(from)
	err := errLinkFirst
	if len(list) > 0 {
		err = nil
	}
	source := x.dir + strings.Join(list, "/")
	for i := range list {
		fi, serr := p.lstat(x.dir + strings.Join(list[:i+1], "/"))
		if serr != nil || i < len(list)-1 && !fi.IsDir() || i == len(list)-1 && !fi.Mode().IsRegular() {
			err = errLinkFirst
			break
		}
	}
	if err == nil && source != target {
		if err = x.parents(parts); err == nil {
			err = x.makeHardLink(source, target)
		}
	}
	if err != nil {
		p.say("     ")
		if errors.Is(err, errLinkFirst) {
			p.complain("\nCannot create hard link %s\nYou need to unpack the link target first", shown(target))
		} else {
			p.complain("\nCannot create hard link %s\n%s", shown(target), applet.ErrorText(applet.Unwrap(err)))
		}
		p.count(statusCreate)
		return nil
	}
	p.line("%s", x.ok())
	return nil
}

// errLinkFirst is the error of a hard link whose target is not there.
var errLinkFirst = errors.New("no target")

// makeHardLink links target to the file source.
func (x *extractor) makeHardLink(source, target string) error {
	if fi, err := x.p.lstat(target); err == nil {
		if fi.IsDir() {
			return syscall.EISDIR
		}
		if x.p.overwrite == overwriteNever {
			return nil
		}
		if err := x.p.unlink(target); err != nil {
			return err
		}
	}
	fsys, rel, err := x.p.inv.Resolve(source)
	if err != nil {
		return err
	}
	_, to, err := x.p.inv.Resolve(target)
	if err != nil {
		return err
	}
	return vfs.Link(fsys, rel, to)
}

// testRecoveryVolumes tests the files .rev of the set.
func (x *extractor) testRecoveryVolumes() error {
	p := x.p
	set, err := p.openSet(x.a.vols[0].path)
	if err != nil {
		return nil
	}
	defer set.close()
	vols := make([]rar.Volume, len(x.a.vols))
	for i, v := range x.a.vols {
		vols[i] = rar.Volume{R: v, Size: v.size}
	}
	for i, v := range set.revs {
		if err := p.ctx.Err(); err != nil {
			return err
		}
		if i == 0 {
			p.say("\n")
		}
		x.start("Testing", v.path)
		report, err := rar.RepairVolumes(func(int) (io.WriteCloser, error) { return nil, rar.ErrRepair }, vols,
			[]rar.RecoveryVolume{{Name: path.Base(v.path), R: v, Size: v.size}},
			&rar.RepairOptions{Password: p.password, TempFile: p.spool(path.Join(p.scratch(v.path), "rar"))})
		if err != nil || len(report.Damaged) > 0 {
			p.complain("\n%s - checksum error", pad(v.path, 20))
			p.count(statusChecksum)
			continue
		}
		p.line("%s", x.ok())
	}
	return nil
}

// testRecord tests the recovery record of the volume v of RAR 5.
func (x *extractor) testRecord(v *volume) {
	p := x.p
	if p.o.command != "t" || p.name != "rar" || v.arc.RecoveryOffset == 0 || v.arc.Format < rar.RAR50 {
		return
	}
	p.say("\nTesting the recovery record      ")
	report, err := rar.Repair(io.Discard, v, v.size, &rar.RepairOptions{Password: p.password, TempFile: p.spool(path.Join(p.scratch(v.path), "rar"))})
	if err != nil || report.RecordError != nil || !report.Verified {
		p.say("\b\b\b\b  Failed")
		p.complain("\nRecovery record is corrupt.")
		p.count(statusChecksum)
		return
	}
	steps := int64(1)
	services, _ := v.services()
	for _, s := range services {
		if s.percent > 0 {
			// The record has a part for each percent of the parts of the
			// data, whose number is even.
			steps = max(min(recordSteps, (v.arc.RecoveryOffset+2047)/2048*2)*int64(min(s.percent, 1000))/100, 1)
		}
	}
	for i := int64(1); i <= steps; i++ {
		p.percent(i * 100 / steps)
	}
	p.say("\b\b\b\b   OK")
}
