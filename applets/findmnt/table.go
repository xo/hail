package findmnt

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/mounts"
	"github.com/xo/hail/applets/internal/smartcols"
	"github.com/xo/hail/vfs"
)

// maxTable is the size of a table that findmnt reads at most, and maxFiles is
// the number of files in a folder of them.
const (
	maxTable = 1 << 24
	maxFiles = 1024
)

// form is the form of the files of -F and -N.
type form int

const (
	formUnknown form = iota
	formMountinfo
	formFstab
)

// errEmpty is the error of an fstab with nothing in it.
var errEmpty = errors.New("the file is empty")

// entry is a mount, or a line of an fstab.
type entry struct {
	mounts.Entry
	// fstab is true for a line of an fstab, whose options are in Attrs.
	fstab      bool
	freq, pass int
	// numbered is true when the table gives the numbers ID and Parent.
	numbered bool
	// fields holds the optional fields of mountinfo.
	fields string
	tid    int
}

// options returns all the options of e.
func (e *entry) options() string {
	if e.fstab {
		return e.Attrs
	}
	return e.Options()
}

// readFile reads the file p, up to maxTable bytes.
func (f *finder) readFile(p string) (string, error) {
	file, err := f.inv.Open(p)
	if err != nil {
		return "", err
	}
	defer file.Close()
	b, err := io.ReadAll(io.LimitReader(file, maxTable))
	return string(b), err
}

// loadFile adds the entries of the file p, or of the files in the folder p
// when it is a folder and the flags ask for an fstab.
func (f *finder) loadFile(p string) error {
	fstab := f.fstab || f.verify && !f.kernel && !f.mtab
	if !fstab {
		data, err := f.readFile(p)
		if err != nil {
			return err
		}
		// The first file gives the form of all of them.
		if f.form == formUnknown {
			f.form = formFstab
			if isMountinfo(data) || data == "" {
				f.form = formMountinfo
			}
		}
		if f.form == formMountinfo {
			f.addMountinfo(p, data)
		} else {
			f.addFstab(p, data)
		}
		return nil
	}
	names := []string{p}
	if info, err := f.inv.Stat(p); err != nil {
		return err
	} else if info.IsDir() {
		if names, err = f.fstabNames(p); err != nil {
			return err
		}
	}
	empty := true
	for _, name := range names {
		data, err := f.readFile(name)
		if err != nil {
			return err
		}
		empty = empty && data == ""
		f.addFstab(name, data)
	}
	if empty {
		return errEmpty
	}
	return nil
}

// fstabNames returns the files of the folder dir that end in .fstab, in the
// order of their numbers and names.
func (f *finder) fstabNames(dir string) ([]string, error) {
	fsys, name, err := f.inv.Resolve(dir)
	if err != nil {
		return nil, err
	}
	list, err := fs.ReadDir(fsys, name)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range list {
		if n := e.Name(); strings.HasSuffix(n, ".fstab") && n[0] != '.' && len(names) < maxFiles {
			names = append(names, n)
		}
	}
	slices.SortFunc(names, compareNames)
	for i, n := range names {
		names[i] = path.Join(dir, n)
	}
	return names, nil
}

// compareNames compares two names, and reads a run of digits as a number, so
// that 9.fstab comes before 10.fstab.
func compareNames(a, b string) int {
	digits := func(s string) string { return s[:len(s)-len(strings.TrimLeft(s, "0123456789"))] }
	for x, y := a, b; x != "" && y != ""; {
		dx, dy := digits(x), digits(y)
		if dx != "" && dy != "" {
			nx, ny := strings.TrimLeft(dx, "0"), strings.TrimLeft(dy, "0")
			if n := cmp.Or(cmp.Compare(len(nx), len(ny)), strings.Compare(nx, ny)); n != 0 {
				return n
			}
			x, y = x[len(dx):], y[len(dy):]
			continue
		}
		if x[0] != y[0] {
			return cmp.Compare(x[0], y[0])
		}
		x, y = x[1:], y[1:]
	}
	return strings.Compare(a, b)
}

// isMountinfo reports whether the first line of data has the form of
// mountinfo, and not that of an fstab.
func isMountinfo(data string) bool {
	line, _, _ := strings.Cut(data, "\n")
	f := strings.Fields(line)
	if len(f) < 3 {
		return false
	}
	major, minor, ok := strings.Cut(f[2], ":")
	for _, s := range [...]string{f[0], f[1], major, minor} {
		if _, err := strconv.ParseUint(s, 10, 32); err != nil {
			return false
		}
	}
	return ok
}

// reject writes a warning about the line n of the file p.
func (f *finder) reject(p string, n int) {
	f.bad++
	f.inv.Errorf("%s: parse error at line %d -- ignored", smartcols.Raw(p), n)
}

// addMountinfo adds the mounts of data, the text of the file p in the form of
// mountinfo.
func (f *finder) addMountinfo(p, data string) {
	n := 0
	for line := range strings.SplitSeq(data, "\n") {
		n++
		if strings.TrimSpace(line) == "" {
			continue
		}
		list := mounts.ParseMountinfo(line)
		if len(list) == 0 || !list[0].HasDev {
			f.reject(p, n)
			continue
		}
		f.entries = append(f.entries, &entry{Entry: list[0], numbered: true, fields: mounts.OptionalFields(line)})
	}
}

// addFstab adds the entries of data, the text of the fstab p.
func (f *finder) addFstab(p, data string) {
	list, bad := mounts.ParseFstab(data)
	for _, n := range bad {
		f.reject(p, n)
	}
	for _, l := range list {
		e := mounts.Entry{Source: l.Source, Target: l.Target, Type: l.Type, Attrs: l.Options}
		f.entries = append(f.entries, &entry{Entry: e, fstab: true, freq: l.Freq, pass: l.Pass})
	}
}

// loadKernel adds the mounts of the system. A system without mountinfo gives
// them without a number, and there the paths tell which mount is on which.
func (f *finder) loadKernel() error {
	const mountinfo = "/proc/self/mountinfo"
	if f.inv.Host.Mounts == nil {
		if data, err := f.readFile(mountinfo); err == nil {
			f.addMountinfo(mountinfo, data)
			return nil
		}
	}
	list, err := mounts.Read(f.inv)
	if err != nil {
		return err
	}
	for i, e := range list {
		above := mounts.At(list[:i], e.Target)
		if above == nil {
			above = mounts.Of(list[:i], path.Dir(e.Target))
		}
		e.ID = i + 1
		if above != nil {
			e.Parent = above.ID
		}
		list[i] = e
		f.entries = append(f.entries, &entry{Entry: e})
	}
	return nil
}

// dropHidden removes each entry whose target a later entry has too. The
// mounts on a removed mount move to the mount below it.
func (f *finder) dropHidden() {
	last := make(map[string]int)
	for i, e := range f.entries {
		last[trimPath(e.Target)] = i
	}
	kept := f.entries[:0:0]
	for i, e := range f.entries {
		if last[trimPath(e.Target)] == i {
			kept = append(kept, e)
			continue
		}
		for _, k := range f.entries {
			if k.Parent == e.ID && !k.fstab {
				k.Parent = e.Parent
			}
		}
	}
	f.entries = kept
}

// trimPath returns the path p without the slashes at its end.
func trimPath(p string) string {
	if s := strings.TrimRight(p, "/"); s != "" || p == "" {
		return s
	}
	return "/"
}

// asTree reports whether the output is a tree.
func (f *finder) asTree() bool {
	if len(f.files)+len(f.tasks) > 1 || f.entries[0].fstab {
		return false
	}
	if f.tree || f.below() && !f.list && !f.raw && !f.pairs {
		return true
	}
	return !f.list && !f.raw && !f.pairs && !f.mtab && !f.df && !f.dfInodes && !f.first && !f.named()
}

// named reports whether the flags or the operands name a source or a target.
func (f *finder) named() bool {
	return f.hasSource || f.hasTarget || f.hasMountpoint
}

// below reports whether the output holds the mounts below each mount found.
// It needs a flag that says what to find.
func (f *finder) below() bool {
	return f.submounts && !f.entries[0].fstab && (f.named() || f.hasID || f.hasTypes || f.hasFSOptions)
}

// node is an entry in the output, with the entries below it.
type node struct {
	e    *entry
	kids []*node
}

// find returns the entries to show. It fails when a list has none, and for a
// filter that cannot compare the values of an entry.
func (f *finder) find(ctx context.Context) ([]*node, error) {
	list, err := f.search(ctx)
	if f.filterErr != nil {
		return nil, fmt.Errorf("failed to apply filter: %s", applet.ErrorText(f.filterErr))
	}
	return list, err
}

// takes reports whether the filter of --filter takes e. After an error, which
// it keeps in f.filterErr, it takes nothing.
func (f *finder) takes(e *entry) bool {
	if f.filter == nil {
		return true
	}
	if f.filterErr != nil {
		return false
	}
	v := &values{f: f, e: e}
	ok, err := f.filter.Match(func(id int) string { return v.value(columns[id].name) })
	f.filterErr = err
	return ok
}

// search returns the entries that the flags and the operands choose. It fails
// when a list has none.
func (f *finder) search(ctx context.Context) ([]*node, error) {
	tree := f.asTree()
	below := f.below()
	if tree && !f.named() && !below {
		match, err := f.matcher(false)
		if err != nil {
			return nil, err
		}
		return f.nodes(f.tops(), func(e *entry) bool { return match(e) && f.takes(e) }, make(map[*entry]bool)), nil
	}
	var found []*entry
	for _, swap := range [...]bool{false, true} {
		match, err := f.matcher(swap)
		if err != nil {
			return nil, err
		}
		for i := range f.entries {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			e := f.entries[i]
			if f.backward {
				e = f.entries[len(f.entries)-1-i]
			}
			if match(e) && (below || f.takes(e)) {
				found = append(found, e)
				if f.first {
					break
				}
			}
		}
		if len(found) > 0 || !f.operand {
			break
		}
	}
	if len(found) == 0 {
		return nil, errReported
	}
	var list []*node
	switch {
	case below:
		seen := make(map[*entry]bool)
		for _, e := range found {
			list = append(list, f.nodes([]*entry{e}, f.takes, seen)...)
		}
	case tree:
		list = f.nodes(f.tops(), func(e *entry) bool { return slices.Contains(found, e) }, make(map[*entry]bool))
	default:
		for _, e := range found {
			list = append(list, &node{e: e})
		}
	}
	if !tree {
		list = flatten(list)
	}
	return list, nil
}

// flatten returns the nodes of list and the nodes below them in one list.
func flatten(list []*node) []*node {
	var flat []*node
	for _, n := range list {
		flat = append(append(flat, &node{e: n.e}), flatten(n.kids)...)
	}
	return flat
}

// tops returns the mounts at the top of each tree, in the order of the table:
// the first mount of the table is in the first tree.
func (f *finder) tops() []*entry {
	var list []*entry
	reached := make(map[*entry]bool)
	var walk func(e *entry)
	walk = func(e *entry) {
		if !reached[e] {
			reached[e] = true
			for _, k := range f.kids(e) {
				walk(k)
			}
		}
	}
	for _, e := range f.entries {
		if !reached[e] {
			top := f.top(e)
			list = append(list, top)
			walk(top)
		}
	}
	return list
}

// top returns the mount at the top of the tree of e, or e itself when its
// tree is a circle, which no real table has.
func (f *finder) top(e *entry) *entry {
	top := e
	for range f.entries {
		i := slices.IndexFunc(f.entries, func(k *entry) bool { return k.ID == top.Parent && k != top })
		if i < 0 {
			return top
		}
		top = f.entries[i]
	}
	return e
}

// kids returns the mounts on e by their numbers.
func (f *finder) kids(e *entry) []*entry {
	var list []*entry
	for _, k := range f.entries {
		if k.Parent == e.ID && k != e {
			list = append(list, k)
		}
	}
	slices.SortStableFunc(list, func(a, b *entry) int { return cmp.Compare(a.ID, b.ID) })
	return list
}

// nodes returns the entries of list that match keeps, with the entries below
// them. An entry below one that match drops moves up. seen holds the entries
// that the tree has already.
func (f *finder) nodes(list []*entry, match func(*entry) bool, seen map[*entry]bool) []*node {
	var out []*node
	for _, e := range list {
		if seen[e] {
			continue
		}
		seen[e] = true
		kids := f.nodes(f.kids(e), match, seen)
		if match(e) {
			out = append(out, &node{e: e, kids: kids})
		} else {
			out = append(out, kids...)
		}
	}
	return out
}

// matcher returns the function that reports whether findmnt shows an entry.
// With swap, the source of the operand is a mount point.
func (f *finder) matcher(swap bool) (func(*entry) bool, error) {
	source, target := f.source, f.mountpoint
	hasSource, hasTarget := f.hasSource, f.hasMountpoint
	if swap {
		source, hasSource, target, hasTarget = "", false, source, true
	}
	if f.hasTarget {
		target, hasTarget = f.target, true
		if !f.entries[0].fstab {
			var ok bool
			if target, ok = f.mountOf(target); !ok {
				return nil, errReported
			}
		}
	}
	var isSource func(*entry) bool
	if hasSource {
		isSource = f.sourceMatcher(source)
	}
	var isTarget func(*entry) bool
	if hasTarget {
		isTarget = f.targetMatcher(target)
	}
	return func(e *entry) bool {
		switch {
		case f.real && isPseudo(e.Type, e.numbered || e.fstab),
			f.pseudo && !isPseudo(e.Type, e.numbered || e.fstab),
			(f.df || f.dfInodes) && !f.all && !hasSize(e.Type, e.numbered || e.fstab),
			f.shadowed && !f.isShadowed(e):
			return false
		}
		ok := (!f.hasID || e.numbered && e.ID == f.id) &&
			(!f.hasTypes || matchType(e.Type, f.types)) &&
			(!f.hasFSOptions || matchOptions(e.options(), f.fsOptions)) &&
			(isSource == nil || isSource(e)) &&
			(isTarget == nil || isTarget(e))
		return ok != f.invert
	}, nil
}

// isShadowed reports whether another mount is on the same place on top of e.
func (f *finder) isShadowed(e *entry) bool {
	return !e.fstab && slices.ContainsFunc(f.entries, func(k *entry) bool {
		return k != e && k.Parent == e.ID && k.Target == e.Target
	})
}

// matchType reports whether list, the value of -t, names the type typ. A list
// that starts with "no" names the types to skip.
func matchType(typ, list string) bool {
	rest, not := cutNo(list)
	for s := range strings.SplitSeq(rest, ",") {
		if not {
			s, _ = cutNo(s)
		}
		if s != "" && strings.EqualFold(s, typ) {
			return !not
		}
	}
	return not
}

// cutNo returns s without the prefix "no" in any case, and whether s has it.
func cutNo(s string) (string, bool) {
	if len(s) > 2 && strings.EqualFold(s[:2], "no") {
		return s[2:], true
	}
	return s, false
}

// matchOptions reports whether the options opts have each option of list, the
// value of -O. An option with "no" in front of it must be missing, and one
// with "+" in front of it is taken as it is. The option size matches size=1M
// too.
func matchOptions(opts, list string) bool {
	has := func(want string) bool {
		for o := range strings.SplitSeq(opts, ",") {
			name, _, _ := strings.Cut(o, "=")
			if o == want || name == want {
				return true
			}
		}
		return false
	}
	for want := range strings.SplitSeq(list, ",") {
		if want == "" {
			continue
		}
		if s, ok := strings.CutPrefix(want, "+"); ok {
			if !has(s) {
				return false
			}
		} else if s, ok := strings.CutPrefix(want, "no"); ok && s != "" {
			if has(s) {
				return false
			}
		} else if !has(want) {
			return false
		}
	}
	return true
}

// canonical returns the path p without a symbolic link, or p itself when a
// part of it does not exist, or with the flag -C.
func (f *finder) canonical(p string) string {
	if f.noCanonical {
		return p
	}
	s, ok := f.canon[p]
	if !ok {
		var err error
		if s, err = mounts.Canonical(f.inv, p); err != nil {
			s = p
		}
		f.canon[p] = s
	}
	return s
}

// device returns the device of the source s: that of its tag, or its path
// without a symbolic link. It returns false for a tag that no device has.
func (f *finder) device(s string) (string, bool) {
	tag, value, ok := mounts.SplitTag(s)
	if !ok {
		return f.canonical(s), true
	}
	key := tag + "=" + value
	p, ok := f.canon[key]
	if !ok {
		// Without a device, the value is empty.
		p, _ = mounts.TagDevice(f.inv, tag, value)
		f.canon[key] = p
	}
	return p, p != ""
}

// hasDevice reports whether the source of e can be a path or a tag, and not
// only a name, such as that of a tmpfs.
func hasDevice(e *entry) bool {
	return !isPseudo(e.Type, true) && !isNet(e.Type)
}

// sourceMatcher returns the function that reports whether an entry has the
// source s: a device, a tag, a name or a number such as 8:1.
func (f *finder) sourceMatcher(s string) func(*entry) bool {
	major, minor, isNumber := strings.Cut(s, ":")
	x, err1 := strconv.ParseUint(major, 10, 32)
	y, err2 := strconv.ParseUint(minor, 10, 32)
	isNumber = isNumber && err1 == nil && err2 == nil
	dev, ok := "", false
	if !f.noCanonical {
		dev, ok = f.device(s)
	}
	return func(e *entry) bool {
		switch {
		case trimPath(e.Source) == trimPath(s), ok && e.Source == dev:
			return true
		case isNumber && e.HasDev && e.Major == x && e.Minor == y:
			return true
		case !ok || !hasDevice(e):
			return false
		}
		d, found := f.device(e.Source)
		return found && d == dev
	}
}

// targetMatcher returns the function that reports whether an entry is mounted
// on the path p.
func (f *finder) targetMatcher(p string) func(*entry) bool {
	p = trimPath(p)
	real := f.canonical(p)
	return func(e *entry) bool {
		t := trimPath(e.Target)
		return t == p || t == real || e.fstab && strings.HasPrefix(t, "/") && f.canonical(t) == real
	}
}

// mountOf returns the place of the mount that holds the path p, and false
// when p does not exist. On macOS only the system knows it: /Users is a
// folder of /System/Volumes/Data.
func (f *finder) mountOf(p string) (string, bool) {
	if _, err := f.inv.Stat(p); err != nil {
		return "", false
	}
	if len(f.files) == 0 && f.inv.Host.Mounts != nil {
		if st, err := f.statfs(p); err == nil && st.Target != "" {
			return st.Target, true
		}
	}
	p = f.canonical(p)
	if !path.IsAbs(p) {
		p = f.inv.Abs(p)
	}
	list := make([]mounts.Entry, len(f.entries))
	for i, e := range f.entries {
		list[i] = e.Entry
	}
	e := mounts.Of(list, path.Clean(p))
	if e == nil {
		return "", false
	}
	return e.Target, true
}

// statfs returns the numbers of the file system that holds the path p.
func (f *finder) statfs(p string) (vfs.Statfs, error) {
	fsys, name, err := f.inv.Resolve(p)
	if err != nil {
		return vfs.Statfs{}, err
	}
	return vfs.StatFilesystem(fsys, name)
}
