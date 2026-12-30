// Package hardlink is the applet hardlink, which follows hardlink of util-linux
// (D47, D51). It finds files with the same data, and makes them names of one
// file, so that the data is on the disk once.
//
// hardlink replaces files of the user, so it does more than its reference to
// keep their data. It finds the files with the same data from their checksums,
// and compares the whole data again just before it replaces a file. See
// replace.go for the steps.
package hardlink

import (
	"bufio"
	"cmp"
	"context"
	"fmt"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/mode"
	"github.com/xo/hail/applets/internal/quotestyle"
	"github.com/xo/hail/applets/internal/ulopt"
	"github.com/xo/hail/applets/internal/walk"
	"github.com/xo/hail/applets/realpath"
	"github.com/xo/hail/internal/numeric"
	"github.com/xo/hail/regex"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// Hardlink is the applet hardlink.
var Hardlink = &applet.Command{Name: "hardlink", Run: run}

// options holds what the flags ask for.
type options struct {
	sameName, sameDir, sameXattrs        bool
	ignoreMode, ignoreOwner, ignoreTime  bool
	maximize, minimize, oldest, treeRank bool
	mount, dryRun, list, zero, quiet     bool
	verbose                              int
	// verboseFirst is true when -v comes before -q.
	verboseFirst                 bool
	include, exclude, excludeDir []*regex.Regexp
	minSize, maxSize             int64
	ioSize                       int
	method                       string
	// reflink is "never", "auto" or "always".
	reflink       string
	skipReflinks  bool
	contentsAlone bool
}

// name is one name of a file.
type name struct {
	// path is the absolute path, and dir the path of its folder from the
	// top folder of the walk.
	path, dir string
}

// file is one file with all its names in the trees.
type file struct {
	key   [2]uint64
	size  int64
	mtime time.Time
	mode  uint32
	// uid and gid are the owner and the group, and owned is false on a
	// system that does not give them.
	uid, gid int
	owned    bool
	// nlink is the number of names of the file, in the trees and
	// elsewhere.
	nlink uint64
	// tree is the number of the first top folder that has the file.
	tree int
	// names holds the last name of the walk first, as the reference.
	names []name
	// head and sum are the checksums of the start of the data and of the
	// whole data, and bad is true for a file that cannot be read.
	head, sum []byte
	bad       bool
}

// linker holds the state of a run.
type linker struct {
	ctx context.Context
	inv *applet.Invocation
	o   *options
	out *bufio.Writer

	// signs gives the decimal sign of a size.
	signs func() numeric.Locale

	files map[[2]uint64]*file
	// seen holds the paths of the walks, when there is more than one.
	seen  map[string]bool
	order []*file

	lists                           int
	count, linked, xattrs, compared int
	reflinked, saved                int64
	buf1, buf2                      []byte
	noOwner                         bool
}

// run runs hardlink.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	start := inv.Now()
	o := &options{minSize: 1, method: "sha256", reflink: "never", ioSize: defaultIO}
	paths, res, ok := parse(inv, o)
	if !ok {
		return res
	}
	if len(paths) == 0 {
		inv.Errorf("no directory or file specified")
		return applet.Exit(1)
	}
	l := &linker{ctx: ctx, inv: inv, o: o, out: bufio.NewWriter(inv.Stdout), files: map[[2]uint64]*file{}, signs: sync.OnceValue(inv.Numbers)}
	if len(paths) > 1 {
		l.seen = map[string]bool{}
	}
	for i, p := range paths {
		if err := l.scan(i, p); err != nil {
			return applet.Canceled(ctx)
		}
	}
	if l.noOwner {
		inv.Errorf("this system does not show the owner of a file, so --ignore-owner is needed")
		return applet.Exit(1)
	}
	l.link()
	if ctx.Err() == nil && !o.quiet && !o.list {
		l.summary(inv.Now().Sub(start))
	}
	if err := l.out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	if ctx.Err() != nil {
		return applet.Canceled(ctx)
	}
	return applet.Exit(0)
}

// parse reads the arguments into o.
func parse(inv *applet.Invocation, o *options) ([]string, applet.Result, bool) {
	size := func(what string, set func(n int64)) func(*ox.Context, string) error {
		return func(_ *ox.Context, s string) error {
			n, err := ulopt.Size(inv.Numbers().Swap(s))
			if err != nil {
				quotestyle.Errorf(inv, "failed to parse %s: '%s': %s", what, s, applet.ErrorText(err))
				return &applet.Stop{Status: 1}
			}
			set(int64(min(n, 1<<62)))
			return nil
		}
	}
	pattern := func(list *[]*regex.Regexp) func(*ox.Context, string) error {
		return func(_ *ox.Context, s string) error {
			flags := regex.Extended
			if inv.UTF8() {
				flags |= regex.UTF8
			}
			re, err := regex.Compile(s, flags)
			if err != nil {
				quotestyle.Errorf(inv, "could not compile regular expression %s: %s", s, err.Error())
				return &applet.Stop{Status: 1}
			}
			*list = append(*list, re)
			return nil
		}
	}
	paths, res, ok := ulopt.Parse(inv, applet.Spec{
		Usage:    "link files with the same data to one file",
		Operands: "DIRECTORY|FILE...",
		Flags: ox.Flags().
			Bool("content", "compare only the data, the same as -p -o -t", ox.Short("c"), ox.Bind(&o.contentsAlone)).
			Var("io-size", "read SIZE bytes at once", ox.HookT, ox.Short("b"), ox.Spec("SIZE"), ox.Default(size("I/O size", func(n int64) {
				if n > 0 {
					o.ioSize = int(min(n, maxIO))
				}
			}))).
			Bool("respect-dir", "link only files with the same folder below the DIRECTORY", ox.Short("d"), ox.Bind(&o.sameDir)).
			Bool("respect-name", "link only files with the same name", ox.Short("f"), ox.Bind(&o.sameName)).
			Bool("prioritize-trees", "keep the file of the first DIRECTORY", ox.Short("F"), ox.Bind(&o.treeRank)).
			Var("include", "use only the files whose path matches REGEX, or take back what -x left out", ox.HookT, ox.Short("i"), ox.Spec("REGEX"), ox.Default(pattern(&o.include))).
			Bool("list-duplicates", "show the files with the same data, and link nothing", ox.Short("l"), ox.Bind(&o.list)).
			Bool("maximize", "keep the file with the most links", ox.Short("m"), ox.Bind(&o.maximize)).
			Bool("minimize", "keep the file with the fewest links", ox.Short("M"), ox.Bind(&o.minimize)).
			Bool("mount", "stay in the file system of each DIRECTORY", ox.Bind(&o.mount)).
			Bool("dry-run", "show what hardlink does, and link nothing", ox.Short("n"), ox.Bind(&o.dryRun)).
			Bool("ignore-owner", "link files with other owners or groups too", ox.Short("o"), ox.Bind(&o.ignoreOwner)).
			Bool("keep-oldest", "keep the oldest file, and not the newest", ox.Short("O"), ox.Bind(&o.oldest)).
			Bool("ignore-mode", "link files with other modes too", ox.Short("p"), ox.Bind(&o.ignoreMode)).
			Bool("quiet", "show nothing", ox.Short("q"), ox.Bind(&o.quiet)).
			Var("cache-size", "take SIZE and do nothing with it, because the checksums need little memory", ox.HookT, ox.Short("r"), ox.Spec("SIZE"), ox.Default(size("cache size", func(int64) {}))).
			Var("reflink", "share the blocks of the files, and keep them as two files (WHEN is auto, always or never)", ox.HookT, ox.OptionalValue("WHEN"), ox.Default(func(_ *ox.Context, s string) error {
				if s == "" {
					s = "auto"
				}
				if s != "auto" && s != "always" && s != "never" {
					quotestyle.Errorf(inv, "unsupported reflink mode: %s", s)
					return &applet.Stop{Status: 1}
				}
				o.reflink = s
				return nil
			})).
			Bool("skip-reflinks", "leave out files that share their blocks already", ox.Bind(&o.skipReflinks)).
			Var("minimum-size", "leave out files with less than SIZE bytes, 1 by default", ox.HookT, ox.Short("s"), ox.Spec("SIZE"), ox.Default(size("minimum size", func(n int64) { o.minSize = n }))).
			Var("maximum-size", "leave out files with more than SIZE bytes", ox.HookT, ox.Short("S"), ox.Spec("SIZE"), ox.Default(size("maximum size", func(n int64) { o.maxSize = n }))).
			Bool("ignore-time", "link files with other times too", ox.Short("t"), ox.Bind(&o.ignoreTime)).
			Var("verbose", "show each file, and with -vv the files that are too small or too large", ox.HookT, ox.Short("v"), ox.NoArg(true, ""), ox.Default(func(*ox.Context, string) error {
				o.verbose++
				o.verboseFirst = o.verboseFirst || !o.quiet
				return nil
			})).
			Var("exclude", "leave out the files whose path matches REGEX", ox.HookT, ox.Short("x"), ox.Spec("REGEX"), ox.Default(pattern(&o.exclude))).
			Var("exclude-subtree", "leave out the folders whose path matches REGEX", ox.HookT, ox.Spec("REGEX"), ox.Default(pattern(&o.excludeDir))).
			Bool("respect-xattrs", "link only files with the same extended attributes", ox.Short("X"), ox.Bind(&o.sameXattrs)).
			Var("method", "compare with NAME first: sha256, sha1, crc32c or memcmp", ox.HookT, ox.Short("y"), ox.Spec("NAME"), ox.Default(func(_ *ox.Context, s string) error {
				if _, ok := methods[s]; !ok {
					quotestyle.Errorf(inv, "unsupported method: %s", s)
					return &applet.Stop{Status: 1}
				}
				o.method = s
				return nil
			})).
			Bool("zero", "end each line of -l with a zero byte", ox.Short("z"), ox.Bind(&o.zero)),
	})
	if !ok {
		return nil, res, false
	}
	if o.quiet && o.verbose > 0 {
		first, second := "quiet", "verbose"
		if o.verboseFirst {
			first, second = second, first
		}
		inv.Errorf("options --%s and --%s cannot be combined", first, second)
		return nil, applet.Exit(1), false
	}
	if o.contentsAlone {
		o.ignoreMode, o.ignoreOwner, o.ignoreTime = true, true, true
	}
	if o.reflink != "never" {
		o.skipReflinks = true
	}
	if o.list {
		o.dryRun = true
	}
	return paths, applet.Result{}, true
}

// scan adds the files of the tree at p, whose number is tree. It fails only
// when the run is canceled.
func (l *linker) scan(tree int, p string) error {
	root, err := realpath.Canonicalize(l.inv, p, realpath.Options{Missing: realpath.Existing})
	if err != nil {
		quotestyle.Errorf(l.inv, "cannot get realpath: %s: %s", p, errorText(err))
		return nil
	}
	return walk.Walk(l.ctx, l.inv, root, walk.Options{OneFS: l.o.mount}, func(e *walk.Entry) error { //nolint:wrapcheck // the end of the context
		switch {
		case e.Err != nil:
			quotestyle.Errorf(l.inv, "cannot read %s: %s", e.Path, errorText(e.Err))
		case e.Info.IsDir():
			if matchAny(l.o.excludeDir, e.Path) {
				return walk.SkipDir
			}
		case e.Info.Mode().IsRegular():
			l.add(tree, root, e)
		}
		return nil
	})
}

// add adds the file e of the tree at root.
func (l *linker) add(tree int, root string, e *walk.Entry) {
	o := l.o
	if in := matchAny(o.include, e.Path); !in && (len(o.include) > 0 && len(o.exclude) == 0 || matchAny(o.exclude, e.Path)) {
		return
	}
	l.count++
	size := e.Info.Size()
	if size < o.minSize || o.maxSize > 0 && size > o.maxSize {
		if o.verbose > 1 && !o.list {
			why := "smaller"
			if size >= o.minSize {
				why = "larger"
			}
			fmt.Fprintf(l.out, "Skipped (%s than configured size) %s\n", why, l.show(e.Path))
		}
		return
	}
	if l.seen[e.Path] {
		return
	}
	if l.seen != nil {
		l.seen[e.Path] = true
	}
	key, nlink, ok := vfs.FileID(e.Info)
	if !ok {
		quotestyle.Errorf(l.inv, "cannot read %s: %s", e.Path, "the system does not tell which file it is")
		return
	}
	n := name{path: e.Path}
	if e.Path != root {
		n.dir = strings.TrimPrefix(path.Dir(e.Path), root)
	}
	f := l.files[key]
	if f == nil {
		f = &file{
			key: key, size: size, mtime: e.Info.ModTime(), mode: mode.FromFileMode(e.Info.Mode()),
			nlink: max(nlink, 1), tree: tree,
		}
		if st, ok := vfs.StatOf(e.Info); ok {
			f.uid, f.gid, f.owned = st.UID, st.GID, true
		} else if !o.ignoreOwner {
			l.noOwner = true
		}
		l.files[key] = f
		l.order = append(l.order, f)
	}
	f.names = append(f.names, n)
}

// matchAny reports whether a pattern of list matches the path p.
func matchAny(list []*regex.Regexp, p string) bool {
	return slices.ContainsFunc(list, func(re *regex.Regexp) bool {
		ok, err := re.Match(p)
		return ok && err == nil
	})
}

// link links the files, one size after the other.
func (l *linker) link() {
	for _, f := range l.order {
		slices.Reverse(f.names)
	}
	slices.SortFunc(l.order, l.compare)
	for i := 0; i < len(l.order) && l.ctx.Err() == nil; {
		j := i + 1
		for j < len(l.order) && l.order[j].size == l.order[i].size && l.order[j].key[0] == l.order[i].key[0] {
			j++
		}
		l.group(l.order[i:j])
		i = j
	}
}

// compare orders the files by their size and device, and then with the file to
// keep first.
func (l *linker) compare(a, b *file) int {
	c := cmp.Or(cmp.Compare(a.size, b.size), cmp.Compare(a.key[0], b.key[0]))
	if c == 0 && l.o.minimize {
		c = cmp.Compare(a.nlink, b.nlink)
	}
	if c == 0 && l.o.maximize {
		c = cmp.Compare(b.nlink, a.nlink)
	}
	if c == 0 && l.o.treeRank {
		c = cmp.Compare(a.tree, b.tree)
	}
	if c == 0 {
		// Files of one second count as files of one time, as for match.
		c = cmp.Compare(a.mtime.Unix(), b.mtime.Unix())
		if !l.o.oldest {
			c = -c
		}
	}
	return cmp.Or(c, cmp.Compare(a.key[1], b.key[1]))
}

// group links the files of list, which have one size and one device.
func (l *linker) group(list []*file) {
	for i, keep := range list {
		if len(keep.names) == 0 || keep.bad {
			continue
		}
		var same []*file
		for _, f := range list[i+1:] {
			if l.ctx.Err() != nil {
				return
			}
			if len(f.names) == 0 || f.bad || !l.match(keep, f) {
				continue
			}
			if l.o.list {
				same = append(same, f)
				continue
			}
			l.join(keep, f)
		}
		if l.o.list {
			l.duplicates(keep, same)
		}
	}
}

// match reports whether f can become a name of keep.
func (l *linker) match(keep, f *file) bool {
	o := l.o
	if !o.ignoreMode && keep.mode != f.mode ||
		!o.ignoreOwner && (keep.uid != f.uid || keep.gid != f.gid) ||
		!o.ignoreTime && keep.mtime.Unix() != f.mtime.Unix() {
		return false
	}
	if (o.sameName || o.sameDir) && !slices.ContainsFunc(f.names, func(n name) bool { return l.partner(keep, n) != nil }) {
		return false
	}
	if o.sameXattrs {
		l.xattrs++
		if !l.equalXattrs(keep.names[0].path, f.names[0].path) {
			return false
		}
	}
	if o.skipReflinks && l.shared(keep.names[0].path, f.names[0].path) {
		l.reflinked++
		return false
	}
	l.compared++
	return l.equalSums(keep, f)
}

// partner returns the name of keep that n can link to, or nil when -f or -d
// allows none.
func (l *linker) partner(keep *file, n name) *name {
	for i := range keep.names {
		k := &keep.names[i]
		if (!l.o.sameName || path.Base(k.path) == path.Base(n.path)) && (!l.o.sameDir || k.dir == n.dir) {
			return k
		}
	}
	return nil
}

// join makes each name of f a name of keep.
func (l *linker) join(keep, f *file) {
	var rest, moved []name
	for i, n := range f.names {
		k := l.partner(keep, n)
		if k == nil {
			rest = append(rest, n)
			continue
		}
		reflink := l.o.reflink != "never"
		if !l.o.dryRun {
			var err error
			if reflink, err = l.replace(keep, f, k.path, n.path); err != nil {
				if l.ctx.Err() == nil {
					quotestyle.Errorf(l.inv, "cannot link %s to %s: %s", k.path, n.path, errorText(err))
				}
				rest = append(rest, n)
				continue
			}
		}
		if l.o.verbose > 0 {
			dry, what := "", "Linking"
			if l.o.dryRun {
				dry = "[DryRun] "
			}
			if reflink {
				what = "RefLinking"
			}
			fmt.Fprintf(l.out, "%s%s %s to %s (-%s)\n", dry, what, l.show(k.path), l.show(n.path), l.human(f.size))
		}
		l.linked++
		if reflink {
			// The data of the other names is the same data, and f
			// stays a file of its own.
			l.saved += f.size
			f.names = nil
			return
		}
		keep.nlink++
		if f.nlink--; f.nlink == 0 {
			l.saved += f.size
		}
		moved = append(moved, f.names[i])
	}
	keep.names = append(keep.names, moved...)
	f.names = rest
}

// duplicates shows keep and the files same, which have the same data, with one
// number for all of them.
func (l *linker) duplicates(keep *file, same []*file) {
	names := slices.Clone(keep.names)
	for _, f := range same {
		names = append(names, f.names...)
		f.names = nil
	}
	if len(names) < 2 {
		return
	}
	l.lists++
	for _, n := range names {
		if l.o.zero {
			fmt.Fprintf(l.out, "%016d\t%s\x00", l.lists, n.path)
		} else {
			fmt.Fprintf(l.out, "%016d\t%s\n", l.lists, l.show(n.path))
		}
	}
}

// summary shows the numbers of the run, which took the time d.
func (l *linker) summary(d time.Duration) {
	m := "real"
	if l.o.dryRun {
		m = "dry-run"
	}
	line := func(name, format string, args ...any) {
		fmt.Fprintf(l.out, "%-25s "+format+"\n", append([]any{name + ":"}, args...)...)
	}
	line("Mode", "%s", m)
	line("Method", "%s", l.o.method)
	line("Files", "%d", l.count)
	line("Linked", "%d files", l.linked)
	line("Compared", "%d xattrs", l.xattrs)
	line("Compared", "%d files", l.compared)
	if l.o.skipReflinks {
		line("Skipped reflinks", "%d files", l.reflinked)
	}
	line("Saved", "%s", l.human(l.saved))
	line("Duration", "%.6f seconds", max(d, 0).Seconds())
}

// show returns the path p for the standard output.
func (l *linker) show(p string) string { return quotestyle.Terminal(l.inv, 1, p) }

// human returns the number of bytes n as the function human does, with the
// decimal sign of the locale.
func (l *linker) human(n int64) string { return l.signs().Swap(human(n)) }

// human returns the number of bytes n with the largest unit that fits, and at
// most two digits of a fraction, such as "195.31 KiB".
func human(n int64) string {
	units := []string{"B", "KiB", "MiB", "GiB", "TiB", "PiB", "EiB"}
	unit := int64(1)
	i := 0
	for ; n/unit >= 1024; i++ {
		unit *= 1024
	}
	// The remainder times 100 can be more than an int64 holds.
	whole, part := n/unit, int64(float64(n%unit)/float64(unit)*100+0.5)
	if part == 100 {
		whole, part = whole+1, 0
	}
	s := fmt.Sprintf("%d.%02d", whole, part)
	return strings.TrimSuffix(strings.TrimRight(s, "0"), ".") + " " + units[i]
}

// errorText returns the text of the error err of a file.
func errorText(err error) string { return applet.ErrorText(applet.Unwrap(err)) }
