package sevenzip

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"
	"syscall"

	"github.com/xo/hail/vfs"
)

// diskFile is a file on the disk that the names of the command line take.
type diskFile struct {
	// path is the path on the disk, and name the name in the archive.
	path, name string
	info       fs.FileInfo
	// target is the text of a symbolic link that -snl stores.
	target string
	// from is the name of the command line that took the file.
	from string
}

// size returns the size of the data of the file in an archive.
func (f *diskFile) size() uint64 {
	switch {
	case f.info.IsDir(), f.info.Mode()&(fs.ModeNamedPipe|fs.ModeDevice|fs.ModeSocket|fs.ModeIrregular) != 0:
		return 0
	case f.info.Mode()&fs.ModeSymlink != 0:
		return uint64(len(f.target))
	}
	return uint64(max(f.info.Size(), 0))
}

// warning is a file that a scan or an update could not read.
type warning struct {
	path string
	err  error
}

// scanner finds the files that names take.
type scanner struct {
	z *sevenZip
	// exclude holds the names of -x.
	exclude *matcher
	// links keeps the symbolic links, for -snl. Otherwise the scan
	// follows them.
	links    bool
	files    []diskFile
	warnings []warning
	// above holds the folders above the current one, to find a link that
	// names one of them.
	above []fs.FileInfo
	// from is the name of the command line that the scan is at.
	from string
}

// maxDepth is the most folders inside each other that a scan enters.
const maxDepth = 1000

// scan finds the files that names take. Without a name that takes files, it
// takes the working directory when all is true.
func (z *sevenZip) scan(names []nameSpec, all bool) (*scanner, error) {
	s := &scanner{z: z, exclude: z.o.newMatcher(names, false), links: z.o.snl}
	if all && !hasIncludes(names) {
		names = append(slices.Clone(names), nameSpec{text: "*", include: true, recursion: z.o.recursion})
	}
	for _, n := range names {
		if n.include {
			s.name(n)
		}
		if z.ctx.Err() != nil {
			return nil, z.ctx.Err()
		}
	}
	return s, nil
}

// warn writes a warning at once and keeps it for the end.
func (s *scanner) warn(p string, err error) {
	s.warnings = append(s.warnings, warning{p, err})
	s.z.warnFile(p, err)
}

// warnFile writes the warning of a file that 7z cannot read.
func (z *sevenZip) warnFile(p string, err error) {
	z.warned = true
	z.writeErr("\nWARNING: %s\n%s\n\n", errText(err), p)
}

// stat returns the information of the file p, and the text of the link
// when the scan keeps links.
func (s *scanner) stat(p string) (fs.FileInfo, string, error) {
	inv := s.z.inv
	if !s.links {
		fi, err := inv.Stat(p)
		return fi, "", err
	}
	fsys, rel, err := inv.Resolve(p)
	if err != nil {
		return nil, "", err
	}
	fi, err := fs.Lstat(fsys, rel)
	if err != nil || fi.Mode()&fs.ModeSymlink == 0 {
		return fi, "", err
	}
	target, err := fs.ReadLink(fsys, rel)
	return fi, target, err
}

// name adds the files that one name takes.
func (s *scanner) name(n nameSpec) {
	o := s.z.o
	text := n.text
	s.from = text
	for len(text) > 1 && strings.HasSuffix(text, "/") {
		text = text[:len(text)-1]
	}
	wild := !o.spd && hasWildcard(text)
	if !wild && (n.recursion != recurseAll || text == "." || text == ".." || text == "/") {
		fi, target, err := s.stat(text)
		if err != nil {
			s.warn(n.text, err)
			return
		}
		name := s.logical(text)
		if name == "" && fi.IsDir() {
			s.enter(text, "", fi)
			return
		}
		s.add(text, name, fi, target)
		return
	}
	// The part before the first part with a wildcard, or before the last
	// part, is a folder to search.
	parts := strings.Split(text, "/")
	k := len(parts) - 1
	if wild {
		k = slices.IndexFunc(parts, hasWildcard)
	}
	base := strings.Join(parts[:k], "/")
	switch {
	case k > 0 && base == "":
		base = "/"
	case k == 0:
		base = "."
	}
	prefix := ""
	if k > 0 {
		prefix = s.logicalDir(base)
	}
	m := &matcher{noCase: o.noCase, exact: o.spd}
	deep := n.recursion == recurseAll || n.recursion == recurseWild && wild
	s.search(base, prefix, parts[k:], m, deep)
}

// logical returns the name in the archive of the path p: the path itself,
// or its last part when it is absolute or has a part "." or "..". It is ""
// for a path that ends in such a part.
func (s *scanner) logical(p string) string {
	switch s.z.o.spf {
	case 1:
		return p
	case 2:
		return strings.TrimLeft(p, "/")
	}
	parts := strings.Split(p, "/")
	last := parts[len(parts)-1]
	if last == "." || last == ".." || last == "" {
		return ""
	}
	if parts[0] == "" || slices.Contains(parts, ".") || slices.Contains(parts, "..") {
		return last
	}
	return path.Clean(p)
}

// logicalDir returns the name in the archive of a folder to search, which
// is "" when the names in the archive start in it.
func (s *scanner) logicalDir(p string) string {
	if s.z.o.spf == 0 && (path.IsAbs(p) || slices.Contains(strings.Split(p, "/"), ".") || slices.Contains(strings.Split(p, "/"), "..")) {
		return ""
	}
	return s.logical(p)
}

// join joins the name of a folder and of a file in it.
func join(dir, name string) string {
	switch {
	case dir == "" || dir == ".":
		return name
	case strings.HasSuffix(dir, "/"):
		return dir + name
	}
	return dir + "/" + name
}

// readDir returns the names in the folder p, in order.
func (s *scanner) readDir(p string) ([]string, error) {
	fsys, rel, err := s.z.inv.Resolve(p)
	if err != nil {
		return nil, err
	}
	entries, err := fs.ReadDir(fsys, rel)
	if err != nil {
		return nil, err
	}
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.Name()
	}
	slices.Sort(names)
	return names, nil
}

// search adds the files below the folder dir that the parts of a pattern
// match. The names in the archive start with prefix. deep also searches
// the folders below.
func (s *scanner) search(dir, prefix string, parts []string, m *matcher, deep bool) {
	names, err := s.readDir(dir)
	if err != nil {
		s.warn(dir, err)
		return
	}
	if len(s.above) >= maxDepth {
		s.warn(dir, syscall.ELOOP)
		return
	}
	for _, e := range names {
		if s.z.ctx.Err() != nil {
			return
		}
		p, name := join(dir, e), join(prefix, e)
		if s.exclude.excluded(name) {
			continue
		}
		first := m.part(parts[0], e)
		if !first && !deep {
			continue
		}
		fi, target, err := s.stat(p)
		if err != nil {
			if first {
				s.warn(p, err)
			}
			continue
		}
		if first && len(parts) == 1 {
			s.add(p, name, fi, target)
			continue
		}
		if !fi.IsDir() || !s.push(p, fi) {
			continue
		}
		if first {
			s.search(p, name, parts[1:], m, false)
		}
		if deep {
			s.search(p, name, parts, m, true)
		}
		s.above = s.above[:len(s.above)-1]
	}
}

// push adds the folder p to the folders above. It returns false, after a
// warning, when a link made the scan come back to one of them.
func (s *scanner) push(p string, fi fs.FileInfo) bool {
	loop := len(s.above) >= maxDepth || slices.ContainsFunc(s.above, func(a fs.FileInfo) bool { return vfs.SameFile(a, fi) })
	if loop {
		s.warn(p, syscall.ELOOP)
		return false
	}
	s.above = append(s.above, fi)
	return true
}

// add adds the file p, and the files in it when it is a folder.
func (s *scanner) add(p, name string, fi fs.FileInfo, target string) {
	if s.exclude.excluded(name) {
		return
	}
	switch {
	case fi.IsDir():
		s.files = append(s.files, diskFile{path: p, name: name, info: fi, from: s.from})
		s.enter(p, name, fi)
	default:
		s.files = append(s.files, diskFile{path: p, name: name, info: fi, target: target, from: s.from})
	}
}

// errNotRegular is the error of a file whose data can have no end.
var errNotRegular = errors.New("not a regular file")

// enter adds the files in the folder p.
func (s *scanner) enter(p, name string, fi fs.FileInfo) {
	names, err := s.readDir(p)
	if err != nil {
		s.warn(p+"/", err)
		return
	}
	if !s.push(p, fi) {
		return
	}
	for _, e := range names {
		if s.z.ctx.Err() != nil {
			return
		}
		child := join(p, e)
		info, target, err := s.stat(child)
		if err != nil {
			s.warn(child, err)
			continue
		}
		s.add(child, join(name, e), info, target)
	}
	s.above = s.above[:len(s.above)-1]
}

// unique removes each file that two names of the command line take, such as
// d/a and d. It returns a name that two files get in the archive, or "".
// Like 7-Zip, it does not take the same name twice.
func (s *scanner) unique() string {
	seen := make(map[string]*diskFile, len(s.files))
	duplicates := []string{}
	out := make([]diskFile, 0, len(s.files))
	for i := range s.files {
		f := &s.files[i]
		old := seen[f.name]
		if old != nil && old.path == f.path && old.from != f.from {
			continue
		}
		if old != nil {
			duplicates = append(duplicates, f.name)
		}
		seen[f.name] = f
		out = append(out, *f)
	}
	s.files = out
	if len(duplicates) == 0 {
		return ""
	}
	return slices.MinFunc(duplicates, comparePaths)
}

// tally counts folders, files and the bytes in the files.
type tally struct {
	folders, files int
	size           uint64
	// unknown is true when the size of a file is not known.
	unknown bool
}

// add counts a file, or a folder when dir is true.
func (t *tally) add(dir bool, size uint64) {
	if dir {
		t.folders++
		return
	}
	t.files++
	t.size += size
}

// count returns the tally of files.
func count(files []diskFile) tally {
	var t tally
	for i := range files {
		size := files[i].size()
		if files[i].info.Mode()&fs.ModeSymlink != 0 {
			// 7-Zip counts the size of a link only later.
			size = 0
		}
		t.add(files[i].info.IsDir(), size)
	}
	return t
}

// String returns the text of the tally, such as "1 folder, 2 files, 12
// bytes (1 KiB)".
func (t tally) String() string {
	var b strings.Builder
	if t.folders > 0 {
		fmt.Fprintf(&b, "%d folder%s, ", t.folders, plural(t.folders))
	}
	fmt.Fprintf(&b, "%d file%s", t.files, plural(t.files))
	if !t.unknown {
		b.WriteString(", " + sizeText(t.size))
	}
	return b.String()
}

// plural returns the ending of a word for n things.
func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

// sizeText returns the text of a size, such as "12 bytes (1 KiB)", rounded
// up.
func sizeText(n uint64) string {
	if n == 0 {
		return "0 bytes"
	}
	shift, unit := 10, "KiB"
	switch {
	case n >= 10<<30:
		shift, unit = 30, "GiB"
	case n >= 10<<20:
		shift, unit = 20, "MiB"
	}
	u := n >> shift
	if n&(1<<shift-1) != 0 {
		u++
	}
	return fmt.Sprintf("%d bytes (%d %s)", n, u, unit)
}

// summary returns where the warnings at the end of a command go: the
// messages, or the errors when -bso0 leaves out the messages.
func (z *sevenZip) summary() *bufio.Writer {
	if z.o.bso == 0 {
		return z.msg
	}
	return z.out
}

// fileSummary writes the warnings of the files that a command could not
// open, at its end.
func (z *sevenZip) fileSummary(warnings []warning) {
	if len(warnings) == 0 {
		return
	}
	w := z.summary()
	fmt.Fprint(w, "\nWARNINGS for files:\n\n")
	for _, f := range warnings {
		fmt.Fprintf(w, "%s : %s\n", f.path, errText(f.err))
	}
	fmt.Fprintf(w, "----------------\nWARNING: Cannot open %d file%s\n", len(warnings), plural(len(warnings)))
}

// scanSummary writes the warnings of the scan again, at the end of a
// command.
func (z *sevenZip) scanSummary(s *scanner) {
	if s == nil || len(s.warnings) == 0 {
		return
	}
	w := z.summary()
	fmt.Fprint(w, "\nScan WARNINGS for files and folders:\n\n")
	for _, f := range s.warnings {
		fmt.Fprintf(w, "%s : %s\n", f.path, errText(f.err))
	}
	fmt.Fprintf(w, "----------------\nScan WARNINGS: %d\n", len(s.warnings))
}
