package sevenzip

import (
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"time"

	"github.com/xo/hail/internal/ptrsort"
)

// archiveFiles returns the files that the command line names as archives,
// and writes the first lines about them.
func (z *sevenZip) archiveFiles() ([]diskFile, error) {
	o := z.o
	if o.si {
		return []diskFile{{path: ""}}, nil
	}
	quiet := o.ba
	if !quiet {
		fmt.Fprintln(z.out, "Scanning the drive for archives:")
	}
	names := o.archives
	if !o.an {
		names = append([]nameSpec{{text: o.archive, include: true, recursion: recurseNo}}, names...)
	}
	s := &scanner{z: z, exclude: o.newMatcher(names, false)}
	for _, n := range names {
		if !n.include {
			continue
		}
		if !hasWildcard(n.text) || o.spd {
			if _, err := z.inv.Stat(n.text); err != nil {
				z.writeErr("\nERROR: %s\n%s\n\n", errText(err), n.text)
				return nil, err
			}
		}
		s.name(n)
	}
	files := slices.DeleteFunc(slices.Clone(s.files), func(f diskFile) bool { return f.info.IsDir() })
	if len(files) == 0 {
		return nil, &usageError{"Cannot find archive", ""}
	}
	ptrsort.Func(files, func(a, b *diskFile) int { return strings.Compare(a.path, b.path) })
	files = slices.CompactFunc(files, func(a, b diskFile) bool { return a.path == b.path })
	if !quiet {
		fmt.Fprintln(z.out, count(append(files, folders(s.files)...)))
	}
	return files, nil
}

// folders returns the folders of files.
func folders(files []diskFile) []diskFile {
	return slices.DeleteFunc(slices.Clone(files), func(f diskFile) bool { return !f.info.IsDir() })
}

// writeOpenError writes the error err of the archive p, in the form of the
// command l when list is true.
func (z *sevenZip) writeOpenError(p string, oe *openError, list bool) {
	var b strings.Builder
	named := oe.typ != "" && !oe.password
	head := oe.Error()
	if named {
		head = p + "\nOpen ERROR: " + head
	}
	if list {
		fmt.Fprintf(&b, "\nERROR: %s : %s\n", p, head)
	} else {
		fmt.Fprintf(&b, "ERROR: %s\n%s\n", p, head)
	}
	if named {
		b.WriteString("\n")
	}
	if oe.reason != "" {
		fmt.Fprintf(&b, "\nERRORS:\n%s\n", oe.reason)
	} else {
		b.WriteString("\n")
	}
	if oe.extra != nil {
		fmt.Fprintf(&b, "%s\n", errText(oe.extra))
	}
	if list {
		b.WriteString("\n")
	}
	z.writeErr("%s", b.String())
}

// totals holds the sums of a list.
type totals struct {
	tally
	packed             uint64
	hasSize, hasPacked bool
	newest             time.Time
	hasTime            bool
}

// add adds the member m.
func (t *totals) add(m *member) {
	t.tally.add(m.dir, m.size)
	t.packed += m.packed
	t.hasSize = t.hasSize || m.hasSize
	t.hasPacked = t.hasPacked || m.hasPacked
	if m.hasTime && (!t.hasTime || m.mtime.After(t.newest)) {
		t.newest, t.hasTime = m.mtime, true
	}
}

// merge adds the sums u.
func (t *totals) merge(u *totals) {
	t.folders += u.folders
	t.files += u.files
	t.size += u.size
	t.packed += u.packed
	t.hasSize = t.hasSize || u.hasSize
	t.hasPacked = t.hasPacked || u.hasPacked
	if u.hasTime && (!t.hasTime || u.newest.After(t.newest)) {
		t.newest, t.hasTime = u.newest, true
	}
}

// listLine is the line above and below a list.
const listLine = "------------------- ----- ------------ ------------  ------------------------"

// row writes one line of a list.
func (z *sevenZip) row(when, attr, size, packed, name string) {
	fmt.Fprintf(z.out, "%-19s %-5s %12s %12s  %s\n", when, attr, size, packed, name)
}

// shownName returns the name s for a line, without a newline in it.
func shownName(s string) string {
	return strings.NewReplacer("\n", "_", "\r", "_").Replace(s)
}

// writeTotals writes the last line of a list.
func (z *sevenZip) writeTotals(t *totals) {
	fmt.Fprintln(z.out, listLine)
	when, size, packed := "", "", ""
	if t.hasTime {
		when = z.timeText(t.newest, 0)
	}
	if t.hasSize {
		size = fmt.Sprint(t.size)
	}
	if t.hasPacked {
		packed = fmt.Sprint(t.packed)
	}
	text := fmt.Sprintf("%d files", t.files)
	if t.folders > 0 {
		text += fmt.Sprintf(", %d folders", t.folders)
	}
	z.row(when, "", size, packed, text)
}

// list lists the archives.
func (z *sevenZip) list() error {
	files, err := z.archiveFiles()
	if err != nil {
		return err
	}
	o := z.o
	match := o.newMatcher(o.names, true)
	var all totals
	opened, volumes, failures, warnings := 0, 0, 0, 0
	var bytes uint64
	for _, f := range files {
		if z.ctx.Err() != nil {
			return z.ctx.Err()
		}
		if f.info != nil {
			bytes += f.size()
		}
		if !o.ba {
			fmt.Fprintf(z.out, "\nListing archive: %s\n\n", f.path)
		}
		a, err := z.openInput(f.path)
		if err != nil {
			var oe *openError
			if !errors.As(err, &oe) {
				if errors.Is(err, errBreak) || errors.Is(err, errNotImpl) {
					return err
				}
				oe = &openError{extra: err}
			}
			failures++
			z.failed = true
			z.writeOpenError(f.path, oe, true)
			continue
		}
		opened++
		volumes++
		if a.wrongType != "" || a.tail > 0 {
			warnings++
		}
		if a.broken {
			failures++
			z.failed = true
		}
		t := z.listArchive(a, match)
		a.close()
		all.merge(t)
	}
	if o.ba {
		return nil
	}
	if len(files) > 1 {
		fmt.Fprintln(z.out)
		if opened == 0 {
			fmt.Fprintf(z.out, "%s\n%53s0 files\n", listLine, "")
		} else {
			z.writeTotals(&all)
		}
		fmt.Fprintf(z.out, "\nArchives: %d\nVolumes: %d\nTotal archives size: %d\n", opened, volumes, bytes)
	}
	if warnings > 0 {
		fmt.Fprintf(z.out, "\nWarnings: %d\n", warnings)
	}
	if failures > 0 {
		fmt.Fprintf(z.out, "\nErrors: %d\n", failures)
	}
	return nil
}

// listArchive lists the members of a that match takes, and returns their
// sums.
func (z *sevenZip) listArchive(a *archive, match *matcher) *totals {
	o := z.o
	if !o.ba {
		z.writeProps(a)
		fmt.Fprintln(z.out)
		if o.slt {
			fmt.Fprintln(z.out, "----------")
		} else {
			fmt.Fprintf(z.out, "   Date      Time    Attr         Size   Compressed  Name\n%s\n", listLine)
		}
	}
	t := &totals{hasSize: len(a.members) == 0, hasPacked: true}
	matched := false
	for i := range a.members {
		m := &a.members[i]
		if !match.match(m.name) {
			continue
		}
		if !matched {
			matched = true
			t.hasSize, t.hasPacked = false, false
		}
		t.add(m)
		if o.slt {
			if a.typ != "bzip2" && a.typ != "xz" {
				fmt.Fprintf(z.out, "Path = %s\n", shownName(m.name))
			}
			for _, p := range m.props {
				fmt.Fprintf(z.out, "%s = %s\n", p[0], shownName(p[1]))
			}
			fmt.Fprintln(z.out)
			continue
		}
		when, size, packed := "", "", ""
		if m.hasTime {
			when = z.timeText(m.mtime, 0)
		}
		if m.hasSize {
			size = fmt.Sprint(m.size)
		}
		if m.hasPacked {
			packed = fmt.Sprint(m.packed)
		}
		z.row(when, m.attributes(), size, packed, shownName(m.name))
	}
	if !matched {
		t.hasSize = true
	}
	if matched && !t.hasPacked {
		// 7-Zip then gives the size of the file.
		t.packed, t.hasPacked = uint64(a.size), true
	}
	if !o.ba && !o.slt {
		z.writeTotals(t)
	}
	return t
}

// openInput opens the archive p, or the standard input for -si.
func (z *sevenZip) openInput(p string) (*archive, error) {
	if z.o.si {
		return z.openStdin()
	}
	return z.openArchive(p)
}

// isLinkMode reports whether the mode is that of a symbolic link.
func isLinkMode(m fs.FileMode) bool {
	return m&fs.ModeSymlink != 0
}
