// Package tic is the applet tic, which follows tic of ncurses 6.6 (D47, D51,
// W325). It compiles the terminfo entries of a file in the source form, or in
// the form of termcap, into a database, and prints such a file in the other
// forms. The package follows progs/tic.c, ncurses/tinfo/write_entry.c and
// ncurses/tinfo/comp_scan.c of ncurses, whose license is in LICENSE.ncurses.
//
// The flags -a, -N and -U are left out. The module github.com/xo/terminfo drops
// the capabilities that a source puts in comments, and always completes an
// entry. The checks that -v adds are left out too, and -v says so.
package tic

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"slices"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/infocmp"
	"github.com/xo/hail/applets/internal/tinfo"
	"github.com/xo/terminfo"
)

// Tic is the applet tic.
var Tic = &applet.Command{Name: "tic", Run: run}

// compiler is one run of tic.
type compiler struct {
	inv *applet.Invocation
	// extended keeps the capabilities that terminfo does not define.
	extended bool
	// summary writes how many entries there were.
	summary bool
	// check reads the file and writes nothing.
	check bool
	// resolve completes the entries of a listing with the ones that they use.
	resolve bool
	// quiet leaves the comments of the file out of a listing.
	quiet bool
	// verbose is true after -v.
	verbose bool
	// dir is the database that -o names, or "".
	dir string
	// only holds the names of the entries to compile, or is nil for all.
	only []string
	// listing prints the entries, when a flag asks for that.
	listing *infocmp.Listing
	// name is the name of the source, for the messages.
	name string
	file *tinfo.File
	// uses decodes the entries, with the last one of a name for each use.
	uses *tinfo.File
}

// run runs tic.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	c := &compiler{inv: inv, listing: infocmp.NewListing()}
	inv.Args = splitFlags(inv.Args)
	names, res, ok := inv.Parse(c.spec())
	switch {
	case !ok:
		return res
	case len(names) == 0:
		return inv.Usage(1, "file name needed")
	case len(names) > 1:
		return inv.Usage(1, "too many file names")
	}
	if c.verbose {
		inv.Errorf("hail does not have the checks that -v adds")
	}
	if !c.read(names[0]) {
		return applet.Exit(1)
	}
	switch {
	case c.check:
		return c.checkFile(ctx)
	case c.listing.On():
		return c.list(ctx)
	}
	return c.compile(ctx)
}

// read reads the source file name, and writes a message for each fault in the
// text. It reports false for a file that it cannot read.
func (c *compiler) read(name string) bool {
	var buf []byte
	var err error
	if name == "-" {
		c.name = "<stdin>"
		buf, err = tinfo.ReadAll(c.inv.Stdin)
	} else {
		c.name = tinfo.Printable(name)
		buf, err = tinfo.ReadText(c.inv, name)
	}
	if err != nil {
		c.inv.Errorf("cannot open '%s': %s", c.name, applet.ErrorText(err))
		return false
	}
	if strings.ContainsRune(string(buf), 0) {
		c.inv.Errorf("%s is not a text file", c.name)
		return false
	}
	if c.file, err = tinfo.NewFile(buf); err == nil {
		c.uses, err = c.lastNames(buf)
	}
	if err != nil {
		c.inv.Errorf("cannot read '%s': %v", c.name, err)
		return false
	}
	c.uses.Source.Lookup = c.lookup
	for i, e := range c.file.Entries {
		named := c.checkNames(i)
		for _, fault := range e.Errors {
			if named && errors.Is(fault.Err, terminfo.ErrInvalidNames) {
				continue
			}
			text := fault.Err.Error()
			if fault.Name != "" {
				text = tinfo.Printable(fault.Name) + ": " + text
			}
			c.warn(e, fault.Line, text)
		}
		if !c.extended {
			c.checkUnknown(i)
		}
	}
	return true
}

// lookup returns the entry name, for an entry that uses one outside the file.
// It is not for a name that an entry of the file has.
func (c *compiler) lookup(name string) (*terminfo.Terminfo, error) {
	return tinfo.Load(c.inv, name)
}

// reason returns the error inside a *fs.PathError, because the message names
// the file already.
func reason(err error) error {
	var pathErr *fs.PathError
	if errors.As(err, &pathErr) {
		return pathErr.Err
	}
	return err
}

// warn writes a message about the line line of the entry e, in the form of
// ncurses.
func (c *compiler) warn(e terminfo.SourceEntry, line int, text string) {
	_, _ = fmt.Fprintf(c.inv.Stderr, "\"%s\", line %d, terminal '%s': %s\n", c.name, line, tinfo.Printable(e.Names[0]), text)
}

// selected reports whether the user asks for the entry i.
func (c *compiler) selected(i int) bool {
	return c.only == nil || slices.ContainsFunc(tinfo.Aliases(c.names(i)), func(name string) bool { return slices.Contains(c.only, name) })
}

// names returns the names of the entry i. An old file of termcap can start with
// a name of two letters, which is no name of the terminal.
func (c *compiler) names(i int) []string {
	names := c.file.Entries[i].Names
	if !c.extended && len(names) > 1 && len(names[0]) == 2 && isTermcap(c.file.Header(i)) {
		return names[1:]
	}
	return names
}

// isTermcap reports whether the line header, which holds the names of an entry,
// is in the form of termcap.
func isTermcap(header []byte) bool {
	i := strings.IndexAny(string(header), ":,")
	return i >= 0 && header[i] == ':'
}

// decode returns the entry i with the entries that it uses.
func (c *compiler) decode(i int) (*terminfo.Terminfo, error) {
	ti, err := c.uses.Source.DecodeEntry(c.uses.Entries[i])
	if err != nil {
		return nil, err //nolint:wrapcheck // the message names the entry
	}
	return c.finish(i, ti), nil
}

// vt100Lines is the map of the characters for lines of the VT100, as VT_ACSC in
// ncurses.
const vt100Lines = "``aaffggiijjkkllmmnnooppqqrrssttuuvvwwxxyyzz{{||}}~~"

// finish returns ti with the names of the entry i. A terminal that selects a set
// of characters for lines, and does not say which ones, gets those of the VT100.
func (c *compiler) finish(i int, ti *terminfo.Terminfo) *terminfo.Terminfo {
	same := *ti
	same.Names = c.names(i)
	if ti.Strings[terminfo.AcsChars] == nil && !ti.StringsM[terminfo.AcsChars] &&
		ti.Strings[terminfo.EnterAltCharsetMode] != nil && ti.Strings[terminfo.ExitAltCharsetMode] != nil {
		same.Strings = maps.Clone(ti.Strings)
		same.Strings[terminfo.AcsChars] = []byte(vt100Lines)
	}
	return &same
}

// decodeAll decodes every entry, and returns those that the user asks for, by
// their place in the file. As in ncurses, a fault in one entry counts also when
// the user asks for another one. It reports false after a fault.
func (c *compiler) decodeAll(ctx context.Context) (map[int]*terminfo.Terminfo, bool) {
	list := map[int]*terminfo.Terminfo{}
	ok := c.checkUses()
	if !ok && !c.check {
		return nil, false
	}
	for i, e := range c.file.Entries {
		if ctx.Err() != nil {
			return nil, false
		}
		ti, err := c.decode(i)
		if err != nil {
			// checkUses has a message about an entry that is not there.
			if ok {
				c.warn(e, e.Line, err.Error())
			}
			ok = false
			continue
		}
		if c.selected(i) {
			list[i] = ti
		}
	}
	return list, ok
}

// compile writes the entries to the database.
func (c *compiler) compile(ctx context.Context) applet.Result {
	entries, ok := c.decodeAll(ctx)
	if !ok {
		return applet.Exit(1)
	}
	d, err := c.openDatabase()
	if err != nil {
		c.inv.Errorf("%v", err)
		return applet.Exit(1)
	}
	count := 0
	for i, e := range c.file.Entries {
		ti := entries[i]
		if ti == nil {
			continue
		}
		if ctx.Err() != nil {
			return applet.Exit(1)
		}
		if !c.extended {
			ti = tinfo.Plain(ti)
		}
		code, err := ti.Encode()
		if err == nil {
			err = d.write(ti.Names, code, func(text string) { c.warn(e, e.Line, text) })
		}
		if err != nil {
			c.warn(e, e.Line, err.Error())
			return applet.Exit(1)
		}
		count++
	}
	if c.summary {
		if count > 0 {
			_, _ = fmt.Fprintf(c.inv.Stderr, "%d entries written to %s\n", count, tinfo.Printable(c.inv.Abs(d.dir)))
		} else {
			_, _ = fmt.Fprintln(c.inv.Stderr, "No entries written")
		}
	}
	return applet.Exit(0)
}

// showDatabases prints the databases that tic can write, for -D.
func (c *compiler) showDatabases() applet.Result {
	dirs, specific := c.outputs()
	failed := ""
	for i, dir := range dirs {
		if !c.usable(dir) {
			if i == 0 || !specific {
				failed = dir
			}
			continue
		}
		if _, err := io.WriteString(c.inv.Stdout, tinfo.Printable(dir)+"\n"); err != nil {
			return c.inv.WriteError(err)
		}
	}
	if failed != "" {
		c.inv.Errorf("%s (no permission)", tinfo.Printable(failed))
		return applet.Exit(1)
	}
	return applet.Exit(0)
}
