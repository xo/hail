package tic

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/infocmp"
	"github.com/xo/hail/applets/internal/tinfo"
	"github.com/xo/terminfo"
)

// list prints the entries of the file, for -C, -I and -L.
func (c *compiler) list(ctx context.Context) applet.Result {
	var entries map[int]*terminfo.Terminfo
	if c.resolve {
		var ok bool
		if entries, ok = c.decodeAll(ctx); !ok {
			return applet.Exit(1)
		}
	}
	out := bufio.NewWriter(c.inv.Stdout)
	for i, e := range c.file.Entries {
		if ctx.Err() != nil {
			return applet.Exit(1)
		}
		if !c.selected(i) {
			continue
		}
		ti := entries[i]
		var uses []string
		if ti == nil {
			own, err := c.file.Own(i)
			if err != nil {
				c.warn(e, e.Line, err.Error())
				return applet.Exit(1)
			}
			ti = own
			same := *ti
			same.Names = c.names(i)
			ti = &same
			for _, use := range e.Uses {
				uses = append(uses, tinfo.Printable(use.Name))
			}
		}
		if !c.quiet {
			c.writeComments(out, c.file.Before(i))
		}
		notes, text, warning := c.listing.Entry(ti, uses)
		_, _ = out.WriteString(notes + text)
		if warning != "" {
			c.inv.Errorf("%s", warning)
		}
	}
	if n := len(c.file.Entries); n > 0 && c.only == nil && !c.quiet {
		for _, line := range c.file.Before(n) {
			_, _ = out.WriteString(printableLine(line))
		}
	}
	if err := out.Flush(); err != nil {
		return c.inv.WriteError(err)
	}
	return applet.Exit(0)
}

// printableLine returns line with a "?" for each control character but the tab
// and the end of the line (D82).
func printableLine(line []byte) string {
	text, end := strings.CutSuffix(string(line), "\n")
	fields := strings.Split(text, "\t")
	for i, field := range fields {
		fields[i] = tinfo.Printable(field)
	}
	text = strings.Join(fields, "\t")
	if end {
		text += "\n"
	}
	return text
}

// writeComments writes the comments lines. For termcap, a name of terminfo in
// angle brackets becomes the name of termcap between colons.
func (c *compiler) writeComments(out io.StringWriter, lines [][]byte) {
	for _, line := range lines {
		text := printableLine(line)
		if c.listing.Termcap() && bytes.IndexByte(line, '<') >= 0 {
			text = translate(text)
		}
		_, _ = out.WriteString(text)
	}
}

// translate returns line with the names of termcap for those of terminfo.
func translate(line string) string {
	var b strings.Builder
	for {
		before, rest, found := strings.Cut(line, "<")
		b.WriteString(before)
		if !found {
			return b.String()
		}
		end := strings.IndexAny(rest, ">@\n")
		if end < 0 || rest[end] != '>' {
			// This is no name.
			b.WriteByte('<')
			if end < 0 {
				end = len(rest) - 1
			}
			b.WriteString(rest[:end+1])
			line = rest[end+1:]
			continue
		}
		name, value := rest[:end], ""
		if i := strings.IndexByte(name, '#'); i >= 0 {
			name, value = name[:i], name[i:]
		} else if i := strings.IndexByte(name, '='); i >= 0 {
			name, value = name[:i], name[i:]
		}
		if short := infocmp.TermcapName(name); short != "" {
			b.WriteString(":" + short + value + ":")
		} else {
			b.WriteString("<" + name + value + ">")
		}
		line = rest[end+1:]
	}
}
