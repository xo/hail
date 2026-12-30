// Package toe is the applet toe, which follows toe of ncurses 6.6 (D47, D51,
// W325). It lists the terminals of the terminfo databases, with their
// descriptions. The package follows progs/toe.c of ncurses, whose license is
// in LICENSE.ncurses.
//
// -u and -U are left out. They read the source form of terminfo, for which the
// module github.com/xo/terminfo has no public reader yet.
package toe

import (
	"bufio"
	"cmp"
	"context"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/tinfo"
	"github.com/xo/hail/internal/terminals"
	"github.com/xo/ox"
	"github.com/xo/terminfo"
)

// Toe is the applet toe.
var Toe = &applet.Command{Name: "toe", Run: run}

// terminal is one terminal of a database.
type terminal struct {
	name, description string
	// db is the place of the database in the list, and sum is a checksum of
	// the entry.
	db  int
	sum uint64
}

// lister is one run of toe.
type lister struct {
	inv *applet.Invocation
	out *bufio.Writer
	// header writes the name of each database, and sort sorts the terminals
	// of all of them by name.
	header, sort bool
	dbs          []string
	found        []terminal
}

// run runs toe.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	l := &lister{inv: inv, out: bufio.NewWriter(inv.Stdout)}
	all := false
	missing := func(flag string) ox.Option {
		return ox.Default(func(*ox.Context, string) error {
			inv.Errorf("hail does not support -%s, because it needs a reader of every entry of a file in the source form", flag)
			return &applet.Stop{Status: 1}
		})
	}
	dirs, res, ok := inv.Parse(applet.Spec{
		Usage:        "list the terminals of the terminfo databases",
		Operands:     "[DIR]...",
		VersionShort: "V",
		Flags: ox.Flags().
			Bool("all", "list every database, not only the first", ox.Short("a"), ox.ShortOnly(), ox.Bind(&all)).
			Bool("header", "write the name of each database before its terminals", ox.Short("h"), ox.ShortOnly(), ox.Bind(&l.header)).
			Bool("sort", "sort by name, and show which databases have the same entry", ox.Short("s"), ox.ShortOnly(), ox.Bind(&l.sort)).
			Var("uses", "not in hail: list the entries that each entry of FILE uses", ox.HookT, ox.Short("u"), ox.ShortOnly(), ox.Spec("FILE"), missing("u")).
			Var("users", "not in hail: list the entries of FILE that use each entry", ox.HookT, ox.Short("U"), ox.ShortOnly(), ox.Spec("FILE"), missing("U")).
			Var("verbose", "accepted, because it only traces a build of ncurses for tests", ox.HookT, ox.Short("v"), ox.ShortOnly(),
				ox.Spec("LEVEL"), ox.NoArg(true, "1"), ox.OptionalValue("LEVEL"), ox.Default(func(_ *ox.Context, s string) error {
					if _, err := strconv.ParseUint(s, 10, 32); err != nil {
						inv.Errorf("%s: not a level", tinfo.Printable(s))
						return &applet.Stop{Status: 1, Usage: true}
					}
					return nil
				})),
	})
	if !ok {
		return res
	}
	if l.dbs = dirs; len(dirs) == 0 {
		l.dbs = databases(inv, all)
	}
	for i, db := range l.dbs {
		if ctx.Err() != nil {
			break
		}
		if db == tinfo.Builtin && len(dirs) == 0 {
			l.builtin(i)
		} else {
			l.folder(ctx, i, db)
		}
	}
	if l.sort {
		l.show()
	}
	if err := l.out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(0)
}

// databases returns the databases that toe lists without an operand: the first
// one, or each one when all is true. On a system without a database, this is
// the list in hail. A message names each text file of FreeBSD and NetBSD, whose
// terminals toe cannot list.
func databases(inv *applet.Invocation, all bool) []string {
	dbs := tinfo.Databases(inv)
	if len(dbs) == 0 {
		for _, file := range tinfo.Sources(inv) {
			inv.Errorf("hail cannot list the terminals of %s, and lists those that it holds itself", file)
		}
		return []string{tinfo.Builtin}
	}
	if !all {
		dbs = dbs[:1]
	}
	return slices.DeleteFunc(dbs, tinfo.IsQuickdump)
}

// start writes the header of the database db.
func (l *lister) start(db string) {
	if l.header {
		fmt.Fprintf(l.out, "#\n#%s:\n#\n", tinfo.Printable(db))
	}
}

// add adds the terminal ti of the database i.
func (l *lister) add(i int, ti *terminfo.Terminfo) {
	t := terminal{name: tinfo.Printable(ti.Names[0]), description: tinfo.Printable(ti.Names[len(ti.Names)-1]), db: i}
	if len(ti.Names) == 1 || t.description == "" {
		t.description = "(No description)"
	}
	if !l.sort {
		l.write(t)
		return
	}
	if len(l.dbs) > 1 {
		t.sum = checksum(ti)
	}
	l.found = append(l.found, t)
}

// write writes the line of the terminal t.
func (l *lister) write(t terminal) { fmt.Fprintf(l.out, "%-10s\t%s\n", t.name, t.description) }

// builtin lists the terminals of the list in hail, as the database i.
func (l *lister) builtin(i int) {
	l.start(tinfo.Builtin)
	for b := range terminals.All() {
		if ti, err := terminfo.Decode(b); err == nil {
			l.add(i, ti)
		}
	}
}

// folder lists the terminals of the folder dir, as the database i. A name that
// is no folder has no terminals.
func (l *lister) folder(ctx context.Context, i int, dir string) {
	if fi, err := l.inv.Stat(dir); err != nil || !fi.IsDir() {
		return
	}
	letters, err := l.list(dir)
	if err != nil {
		l.fail("can't open terminfo directory %s", dir)
		return
	}
	l.start(dir)
	for _, letter := range letters {
		sub := dir + "/" + letter
		names, err := l.list(sub)
		if err != nil {
			continue
		}
		for _, name := range names {
			if ctx.Err() != nil {
				return
			}
			file := sub + "/" + name
			if fi, err := l.inv.Stat(file); err != nil || !fi.Mode().IsRegular() {
				continue
			}
			ti, err := tinfo.ReadFile(l.inv, file)
			if err != nil {
				l.fail("couldn't open terminfo file %s.", name)
				continue
			}
			// An entry has a file for each of its names, and counts once.
			if len(ti.Names) > 0 && ti.Names[0] == name {
				l.add(i, ti)
			}
		}
	}
}

// fail writes a message about the file or folder name.
func (l *lister) fail(format, name string) {
	_ = l.out.Flush()
	l.inv.Errorf(format, tinfo.Printable(name))
}

// list returns the names in the folder dir, sorted, without those that start
// with a dot.
func (l *lister) list(dir string) ([]string, error) {
	f, err := l.inv.Open(dir)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	d, ok := f.(fs.ReadDirFile)
	if !ok {
		return nil, fs.ErrInvalid
	}
	entries, err := d.ReadDir(-1)
	if err != nil {
		return nil, err //nolint:wrapcheck // the caller drops it
	}
	var names []string
	for _, e := range entries {
		if e.Name() != "." && e.Name() != ".." {
			names = append(names, e.Name())
		}
	}
	slices.Sort(names)
	return names, nil
}

// checksum returns the sum of the values of the entry ti, as toe of ncurses
// makes it.
func checksum(ti *terminfo.Terminfo) uint64 {
	var sum uint64
	text := func(b []byte) {
		for _, c := range b {
			sum += uint64(c)
		}
	}
	text([]byte(strings.Join(ti.Names, "|")))
	for on := range maps.Values(ti.Bools) {
		if on {
			sum++
		}
	}
	for i := range terminfo.CapCountNum {
		n, ok := ti.Nums[i]
		if !ok {
			n = -1
		}
		sum += uint64(n)
	}
	for on := range maps.Values(ti.ExtBools) {
		if on {
			sum++
		}
	}
	for _, n := range ti.ExtNums {
		sum += uint64(n)
	}
	for _, b := range ti.Strings {
		text(b)
	}
	for _, b := range ti.ExtStrings {
		text(b)
	}
	return sum - uint64(len(ti.BoolsM)*2+len(ti.StringsM)+len(ti.ExtStringsM))
}

// show writes the terminals that add collected, sorted by name. For more than
// one database, it shows with "*" and "+" which ones have the terminal. A "+"
// marks an entry that equals the one before it.
func (l *lister) show() {
	if len(l.found) == 0 {
		return
	}
	many := len(l.dbs) > 1
	if many {
		for i, db := range l.dbs {
			fmt.Fprintf(l.out, "%s> %s\n", strings.Repeat("--", i+1), tinfo.Printable(db))
		}
	}
	slices.SortStableFunc(l.found, func(a, b terminal) int {
		return cmp.Or(strings.Compare(a.name, b.name), a.db-b.db)
	})
	for len(l.found) > 0 {
		n := 1
		if many {
			for n < len(l.found) && l.found[n].name == l.found[0].name {
				n++
			}
			l.marks(l.found[:n])
		}
		l.write(l.found[0])
		l.found = l.found[n:]
	}
}

// marks writes the marks of the databases that have the terminal same.
func (l *lister) marks(same []terminal) {
	at := 0
	var sum uint64
	for _, t := range same {
		l.pad(t.db - at)
		mark := "*-"
		if sum != 0 && sum == t.sum {
			mark = "+-"
		}
		_, _ = l.out.WriteString(mark)
		sum, at = t.sum, max(t.db, at)+1
	}
	l.pad(len(l.dbs) - at)
	_, _ = l.out.WriteString(":\t")
}

// pad writes the marks of n databases that lack a terminal.
func (l *lister) pad(n int) {
	for range n {
		_, _ = l.out.WriteString("--")
	}
}
