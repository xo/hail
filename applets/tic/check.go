package tic

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/tinfo"
)

// maxAlias is the longest name that every program can use.
const maxAlias = 32

// checkNames writes a message about each doubtful name of the entry i. It
// reports whether a name has a character that no name can have.
func (c *compiler) checkNames(i int) bool {
	e := c.file.Entries[i]
	if n := len(e.Names); n > 1 {
		switch last := e.Names[n-1]; {
		case last == "":
			c.warn(e, e.Line, "empty longname field")
		case !strings.Contains(last, " "):
			c.warn(e, e.Line, "older tic versions may treat the description field as an alias")
		}
	}
	names := tinfo.Aliases(e.Names)
	j := strings.IndexAny(strings.Join(names, "|"), " \t/$[]!*?")
	if j >= 0 {
		switch ch := strings.Join(names, "|")[j]; ch {
		case ' ', '\t':
			c.warn(e, e.Line, "whitespace in name or alias field")
		case '/':
			c.warn(e, e.Line, "slashes aren't allowed in names or aliases")
		default:
			c.warn(e, e.Line, fmt.Sprintf("dubious character `%c' in name or alias field", ch))
		}
	}
	for k, name := range names {
		if len(name) > maxAlias {
			c.warn(e, e.Line, fmt.Sprintf("%s `%s' may be too long", [...]string{"primary name", "alias"}[min(k, 1)], tinfo.Printable(name)))
		}
	}
	return j >= 0
}

// checkUnknown writes a message for each capability in the text of the entry i
// that terminfo does not define. Only -x keeps them.
func (c *compiler) checkUnknown(i int) {
	own, err := c.file.Own(i)
	if err != nil {
		return
	}
	type place struct {
		name         string
		line, column int
	}
	separator := byte(',')
	if isTermcap(c.file.Header(i)) {
		separator = ':'
	}
	var list []place
	for _, name := range tinfo.Unknown(own) {
		p := place{name: name}
		for j, line := range c.file.Text(i) {
			if column := capabilityIndex(line, name); column >= 0 && (j > 0 || column > 0) {
				p.line, p.column = j+valueLines(c.file.Text(i)[j:], column, separator), column
				break
			}
		}
		list = append(list, p)
	}
	slices.SortStableFunc(list, func(a, b place) int { return cmp.Or(cmp.Compare(a.line, b.line), cmp.Compare(a.column, b.column)) })
	e := c.file.Entries[i]
	for _, p := range list {
		c.warn(e, e.Line+p.line, "unknown capability '"+tinfo.Printable(p.name)+"'")
	}
}

// valueLines returns how many ends of lines the capability at column of the
// first line of text has in it, up to the character separator. ncurses names the line where the value ends.
func valueLines(text [][]byte, column int, separator byte) int {
	for i, line := range text {
		for j := column; j < len(line); j++ {
			switch line[j] {
			case separator:
				return i
			case '\\', '^':
				j++
			}
		}
		column = 0
	}
	return 0
}

// capabilityIndex returns the place of the capability name in line, or -1.
func capabilityIndex(line []byte, name string) int {
	for start := 0; ; {
		i := bytes.Index(line[start:], []byte(name))
		if i < 0 {
			return -1
		}
		i += start
		end := i + len(name)
		if (i == 0 || bytes.IndexByte([]byte(" \t,:"), line[i-1]) >= 0) && (end == len(line) || bytes.IndexByte([]byte("=#@,: \t\r\n"), line[end]) >= 0) {
			return i
		}
		start = i + 1
	}
}

// checkUses reports whether the entries that the entries use exist, and writes
// a message about each one that does not.
func (c *compiler) checkUses() bool {
	known := map[string]bool{}
	for _, e := range c.uses.Entries {
		for _, name := range tinfo.Aliases(e.Names) {
			known[name] = true
		}
	}
	ok := true
	for i, e := range c.uses.Entries {
		own := tinfo.Aliases(e.Names)
		for _, use := range e.Uses {
			found, seen := known[use.Name]
			if !seen || slices.Contains(own, use.Name) {
				_, err := c.lookup(use.Name)
				found = err == nil
				if !seen {
					known[use.Name] = found
				}
			}
			if !found {
				c.warn(c.file.Entries[i], use.Line, "resolution of use="+tinfo.Printable(use.Name)+" failed")
				ok = false
			}
		}
	}
	return ok
}

// lastNames returns the file with the text buf, in which each name belongs to
// one entry: the last one that has it. ncurses takes that entry for "use=", and
// github.com/xo/terminfo takes the first one. An earlier entry gets another
// name in place of each name that it loses, and so does an entry of termcap for
// a first name that does not count.
func (c *compiler) lastNames(buf []byte) (*tinfo.File, error) {
	last := map[string]int{}
	lost := false
	for i, e := range c.file.Entries {
		names := c.names(i)
		lost = lost || len(names) < len(e.Names)
		for _, name := range tinfo.Aliases(names) {
			_, seen := last[name]
			lost = lost || seen
			last[name] = i
		}
	}
	if !lost {
		return tinfo.NewFile(buf)
	}
	lines := bytes.SplitAfter(slices.Clone(buf), []byte("\n"))
	count := 0
	for i, e := range c.file.Entries {
		fields := strings.Split(string(lines[e.Line-1]), "|")
		names := tinfo.Aliases(e.Names)
		for j, name := range names {
			own, seen := last[name]
			if seen && own == i || j >= len(fields) || !strings.HasPrefix(fields[j], name) {
				continue
			}
			other := ""
			for seen := true; seen; count++ {
				other = fmt.Sprintf("hail%d", count)
				_, seen = last[other]
			}
			fields[j] = other + fields[j][len(name):]
		}
		lines[e.Line-1] = []byte(strings.Join(fields, "|"))
	}
	file, err := tinfo.NewFile(bytes.Join(lines, nil))
	if err == nil && len(file.Entries) != len(c.file.Entries) {
		err = fmt.Errorf("two entries have one name")
	}
	return file, err //nolint:wrapcheck // the caller names the file
}

// checkFile checks the file, for -c. Every message is a warning, so the status
// is 0. With -C, -I or -L, it also names each entry that is too long, and what a
// listing leaves out.
func (c *compiler) checkFile(ctx context.Context) applet.Result {
	entries, _ := c.decodeAll(ctx)
	if ctx.Err() != nil {
		return applet.Exit(1)
	}
	if !c.listing.On() {
		return applet.Exit(0)
	}
	for i := range c.file.Entries {
		ti := entries[i]
		if ti == nil {
			continue
		}
		if n := c.listing.TooLong(ti); n > 0 {
			c.inv.Errorf("resolved %s entry is %d bytes long", tinfo.Printable(ti.Names[0]), n)
		}
	}
	for i := range c.file.Entries {
		ti := entries[i]
		if ti == nil {
			continue
		}
		notes, _, warning := c.listing.Entry(ti, nil)
		if _, err := io.WriteString(c.inv.Stdout, notes); err != nil {
			return c.inv.WriteError(err)
		}
		if warning != "" {
			c.inv.Errorf("%s", warning)
		}
	}
	return applet.Exit(0)
}
