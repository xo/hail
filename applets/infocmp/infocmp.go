// Package infocmp is the applet infocmp, which follows infocmp of ncurses 6.6
// (D47, D51, W325). It prints the terminfo entry of a terminal in its source
// form, and compares entries. The package follows progs/infocmp.c,
// progs/dump_entry.c and ncurses/tinfo/comp_expand.c of ncurses, whose license
// is in LICENSE.ncurses.
//
// The flags -a and -U are left out. The module github.com/xo/terminfo drops the
// capabilities that a source puts in comments, and always completes an entry.
package infocmp

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/tinfo"
)

// Infocmp is the applet infocmp.
var Infocmp = &applet.Command{Name: "infocmp", Run: run}

// options holds what the arguments ask for.
type options struct {
	format
	// mode is the comparison.
	mode int
	// first and rest are the databases of the first entry and of the others,
	// or "".
	first, rest string
	// cValue and cTables print the entry as C, and analyze names the
	// sequences of the strings that start and reset the terminal.
	cValue, cTables, analyze bool
	quiet, noPads            bool
	// files compares two files of the source form, and merge completes their
	// entries from the ones that they use.
	files, merge bool
	// compiled is the form of a compiled entry that -Q prints: 1 for hexadecimal
	// digits, 2 for base64, 3 for both, or 0.
	compiled int
	// trace is the level of the messages about the work.
	trace int
}

// run runs infocmp.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	o := &options{format: format{width: 60}}
	names, res, ok := inv.Parse(o.spec(inv))
	if !ok {
		return res
	}
	if o.sort == sortDefault {
		o.sort = sortShort
	}
	// Without a name, and with one name for a comparison, the terminal of the
	// user counts.
	for len(names) == 0 || o.mode != compareNone && len(names) == 1 {
		term := tinfo.Term(inv)
		if _, set := inv.Env.Lookup("TERM"); !set && term == "" {
			inv.Errorf("environment variable TERM not set")
			return applet.Exit(1)
		}
		names = append(names, term)
	}
	if o.mode == compareNone && len(names) > 1 {
		if len(names) > 2 {
			inv.Errorf("too many names to compare")
			return applet.Exit(1)
		}
		o.mode = compareDiffer
	}
	o.traceFormat(inv)
	if o.files {
		return o.compareFiles(ctx, inv, names)
	}
	entries := make([]*entry, 0, len(names))
	place := ""
	for i, name := range names {
		ti, p, ok := o.read(inv, name, i > 0)
		if !ok {
			return applet.Exit(1)
		}
		if i == 0 {
			place = p
			if o.compiled != 0 && o.mode == compareNone {
				return o.showCompiled(inv, ti, tinfo.Printable(p))
			}
		}
		entries = append(entries, newEntry(ti, o.extended))
	}
	if len(entries) > 1 {
		align(entries)
	}
	for i, name := range names {
		names[i] = tinfo.Printable(name)
	}
	if _, err := io.WriteString(inv.Stdout, o.show(inv, names, entries, tinfo.Printable(place))); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(0)
}

// showCompiled prints the compiled form of the entry ti, for -Q. place is where
// it comes from.
func (o *options) showCompiled(inv *applet.Invocation, ti *terminfoEntry, place string) applet.Result {
	text, err := o.quickdump(ti, o.compiled)
	if err != nil {
		inv.Errorf("error: %v", err)
		return applet.Exit(1)
	}
	if !o.quiet {
		text = header(inv, place) + text
	}
	if _, err := io.WriteString(inv.Stdout, text); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(0)
}

// header returns the line before the listing of an entry from place.
func header(inv *applet.Invocation, place string) string {
	return fmt.Sprintf("#\tReconstructed via %s from file: %s\n", inv.ShortName(), place)
}

// show returns what infocmp prints for the entries, whose names are names.
// place is where the first one comes from.
func (o *options) show(inv *applet.Invocation, names []string, entries []*entry, place string) string {
	var b strings.Builder
	first := entries[0]
	switch {
	case o.cValue || o.cTables:
		if o.cValue {
			b.WriteString(first.initializer())
		}
		if o.cTables {
			b.WriteString(first.tables())
		}
	case o.analyze:
		b.WriteString(o.format.analyze(first))
	case o.mode == compareNone || o.mode == compareUses:
		pred, uses := first.itself, names[1:]
		if o.mode == compareUses {
			o.tracef(inv, "dumping use entry")
			pred = changes(first, entries[1:], o.noPads)
		} else {
			o.tracef(inv, "about to dump %s", names[0])
			if !o.quiet {
				b.WriteString(header(inv, place))
			}
		}
		notes, text, warning := o.dump(first, pred, uses)
		text = notes + text
		if warning != "" {
			inv.Errorf("%s", warning)
		}
		o.tracef(inv, "length %d", len(text)-1)
		b.WriteString(text)
	default:
		if o.mode == compareCommon {
			o.tracef(inv, "dumping common capabilities")
		} else {
			o.tracef(inv, "dumping differences")
		}
		fmt.Fprintf(&b, "comparing %s to %s.\n", names[0], strings.Join(names[1:], ", "))
		c := &comparison{format: &o.format, mode: o.mode, entries: entries, quiet: o.quiet, noPads: o.noPads}
		b.WriteString(c.run())
	}
	return b.String()
}

// read reads the entry of the terminal name. rest is true for an entry after
// the first one. It returns the entry and its place, and writes an error.
func (o *options) read(inv *applet.Invocation, name string, rest bool) (*terminfoEntry, string, bool) {
	dir := o.first
	if rest {
		dir = o.rest
	}
	find := tinfo.FindListed
	if dir != "" {
		o.tracef(inv, "reading entry %s from folder %s", tinfo.Printable(name), tinfo.Printable(dir))
		find = func(inv *applet.Invocation, name string) (*terminfoEntry, string, error) {
			return tinfo.FindIn(inv, dir, name)
		}
	} else {
		o.tracef(inv, "reading entry %s from database", tinfo.Printable(name))
	}
	ti, place, err := find(inv, name)
	if err != nil {
		inv.Errorf("error: no match in terminfo database for terminal type \"%s\"", tinfo.Printable(name))
		return nil, "", false
	}
	return ti, place, true
}

// tracef writes a message about the work, with -v.
func (o *options) tracef(inv *applet.Invocation, format string, args ...any) {
	if o.trace != 0 {
		inv.Errorf(format, args...)
	}
}

// traceFormat writes the format, with -v.
func (o *options) traceFormat(inv *applet.Invocation) {
	o.tracef(inv, "sorting by %s order", [...]string{
		sortNone: "term structure", sortShort: "terminfo name", sortLong: "C variable", sortTermcap: "termcap name",
	}[o.sort])
	o.tracef(inv, "width = %d, tversion = %d, outform = %d", o.width, o.version, o.names)
}
