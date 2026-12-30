package infocmp

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"slices"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/tinfo"
	"github.com/xo/terminfo"
)

// maxMatches is the largest number of matches that infocmp lists for an entry,
// as MAX_CROSSLINKS in ncurses.
const maxMatches = 16

// sourceFile is a file with entries in the source form.
type sourceFile struct {
	*tinfo.File
	name string
	// merge completes each entry with the ones that it uses.
	merge bool
	// index holds the places in Entries of each name.
	index map[string][]int
}

// compareFiles compares the entries of the two files names, for -F.
func (o *options) compareFiles(ctx context.Context, inv *applet.Invocation, names []string) applet.Result {
	// As in ncurses, a run without two files writes a message and succeeds.
	message := ""
	switch {
	case o.mode == compareUses:
		message = "-u does not work with -F"
	case o.mode == compareNone:
		message = "-F compares two files, and it got one"
	case len(names) != 2:
		message = "-F compares exactly two files"
	}
	if message != "" {
		inv.Errorf("%s", message)
		return applet.Exit(0)
	}
	var files [2]*sourceFile
	for i, name := range names {
		f, ok := o.readFile(inv, name)
		if !ok {
			return applet.Exit(1)
		}
		files[i] = f
	}
	out := bufio.NewWriter(inv.Stdout)
	err := o.writeFiles(ctx, inv, out, files)
	if flushErr := out.Flush(); flushErr != nil {
		return inv.WriteError(flushErr)
	}
	if err != nil {
		inv.Errorf("%v", err)
		return applet.Exit(1)
	}
	return applet.Exit(0)
}

// readFile reads the file name, and writes a message for each fault in it.
func (o *options) readFile(inv *applet.Invocation, name string) (*sourceFile, bool) {
	buf, err := tinfo.ReadText(inv, name)
	if err != nil {
		var pathErr *fs.PathError
		if errors.As(err, &pathErr) {
			err = pathErr.Err
		}
		inv.Errorf("cannot open %s: %v", tinfo.Printable(name), err)
		return nil, false
	}
	file, err := tinfo.NewFile(buf)
	if err != nil {
		inv.Errorf("cannot read %s: %v", tinfo.Printable(name), err)
		return nil, false
	}
	f := &sourceFile{File: file, name: tinfo.Printable(name), merge: o.merge, index: map[string][]int{}}
	f.Source.Lookup = func(name string) (*terminfo.Terminfo, error) { return tinfo.Load(inv, name) }
	for i, e := range f.Entries {
		for _, fault := range e.Errors {
			f.warn(inv, e, fault.Line, fault.Name, fault.Err.Error())
		}
		for _, alias := range tinfo.Aliases(e.Names) {
			if len(f.index[alias]) > 0 {
				f.warn(inv, e, e.Line, "", "another entry has the name "+tinfo.Printable(alias))
				return nil, false
			}
			f.index[alias] = append(f.index[alias], i)
		}
	}
	return f, f.checkUses(inv)
}

// warn writes a message about the line line of the entry e.
func (f *sourceFile) warn(inv *applet.Invocation, e terminfo.SourceEntry, line int, name, text string) {
	if name != "" {
		text = tinfo.Printable(name) + ": " + text
	}
	inv.Errorf("%s, line %d, terminal %s: %s", f.name, line, tinfo.Printable(e.Names[0]), text)
}

// checkUses reports whether the entries that the entries use exist. An entry
// can use one of the database.
func (f *sourceFile) checkUses(inv *applet.Invocation) bool {
	ok := true
	known := map[string]bool{}
	for _, e := range f.Entries {
		for _, use := range e.Uses {
			if len(f.index[use.Name]) > 0 {
				continue
			}
			found, seen := known[use.Name]
			if !seen {
				_, err := tinfo.Load(inv, use.Name)
				found = err == nil
				known[use.Name] = found
			}
			if !found {
				f.warn(inv, e, use.Line, "", "there is no entry "+tinfo.Printable(use.Name)+" to use")
				ok = false
			}
		}
	}
	return ok
}

// entry returns the entry i of the file.
func (f *sourceFile) entry(i int, extended bool) (*entry, error) {
	e := f.Entries[i]
	var ti *terminfo.Terminfo
	var err error
	if f.merge {
		ti, err = f.Source.DecodeEntry(e)
	} else {
		ti, err = f.Own(i)
	}
	if err != nil {
		return nil, fmt.Errorf("%s, line %d, terminal %s: %w", f.name, e.Line, tinfo.Printable(e.Names[0]), err)
	}
	own := newEntry(ti, extended)
	if !f.merge {
		for _, use := range e.Uses {
			own.uses = append(own.uses, tinfo.Printable(use.Name))
		}
	}
	return own, nil
}

// matches returns the places in g of the entries that share a name with each
// entry of f.
func (f *sourceFile) matches(g *sourceFile) [][]int {
	list := make([][]int, len(f.Entries))
	for i, e := range f.Entries {
		for _, name := range tinfo.Aliases(e.Names) {
			list[i] = append(list[i], g.index[name]...)
		}
		slices.Sort(list[i])
		list[i] = slices.Compact(list[i])
	}
	return list
}

// first returns the first name of the entry i.
func (f *sourceFile) first(i int) string { return tinfo.Printable(f.Entries[i].Names[0]) }

// writeFiles writes the comparison of the files to out.
func (o *options) writeFiles(ctx context.Context, inv *applet.Invocation, out *bufio.Writer, files [2]*sourceFile) error {
	var pairs [2][][]int
	for n, f := range files {
		g := files[1-n]
		pairs[n] = f.matches(g)
		for i, list := range pairs[n] {
			if len(list) < 2 {
				continue
			}
			inv.Errorf("%s in file %d (%s) has %d matches in file %d (%s):", f.first(i), n+1, f.name, len(list), 2-n, g.name)
			for _, j := range list[:min(len(list), maxMatches)] {
				fmt.Fprintf(inv.Stderr, "\t%s\n", g.first(j))
			}
		}
	}
	for n, f := range files {
		fmt.Fprintf(out, "In file %d (%s) only:\n", n+1, f.name)
		for i, list := range pairs[n] {
			if len(list) == 0 {
				fmt.Fprintf(out, "\t%s\n", f.first(i))
			}
		}
	}
	// load returns the entries of the pair i.
	load := func(i int) ([]*entry, error) {
		if err := ctx.Err(); err != nil {
			return nil, err //nolint:wrapcheck // the message needs no more
		}
		a, err := files[0].entry(i, o.extended)
		if err != nil {
			return nil, err
		}
		b, err := files[1].entry(pairs[0][i][0], o.extended)
		if err != nil {
			return nil, err
		}
		list := []*entry{a, b}
		align(list)
		return list, nil
	}
	var differ []int
	out.WriteString("The following entries are equivalent:\n")
	for i, list := range pairs[0] {
		if len(list) != 1 {
			continue
		}
		pair, err := load(i)
		if err != nil {
			return err
		}
		if pair[0].equal(pair[1], o.noPads) {
			fmt.Fprintf(out, "%s = %s\n", files[0].first(i), files[1].first(list[0]))
		} else {
			differ = append(differ, i)
		}
	}
	out.WriteString("Differing entries:\n")
	f := &format{
		names: terminfoNames, sort: sortShort, extended: o.extended, numbers: o.numbers, literal: true,
		fewEscapes: o.names != terminfoNames,
	}
	for _, i := range differ {
		pair, err := load(i)
		if err != nil {
			return err
		}
		c := &comparison{format: f, mode: o.mode, entries: pair, quiet: o.quiet, noPads: o.noPads}
		fmt.Fprintf(out, "comparing %s to %s.\n%s", files[0].first(i), files[1].first(pairs[0][i][0]), c.run())
	}
	return nil
}

// equal reports whether e and o have the same capabilities, and use the same
// entries. The two have the same extended capabilities.
func (e *entry) equal(o *entry, noPads bool) bool {
	return slices.Equal(e.bools, o.bools) && slices.Equal(e.nums, o.nums) && sameUses(e.uses, o.uses) &&
		!slices.ContainsFunc(e.order(text, sortNone), func(i int) bool { return !sameString(i, e.strs[i], o.strs[i], noPads) })
}
