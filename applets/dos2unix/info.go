package dos2unix

import (
	"bufio"
	"fmt"
	"io"
	"path"
	"strings"

	"github.com/xo/hail/applet"
)

// infoLetters holds the letters that -i takes.
const infoLetters = "dumbtechp0"

// stats holds what -i finds in one file.
type stats struct {
	dos, unix, mac int
	bom            string
	binary         bool
	// last is the kind of the last line break: "noeol", "dos", "unix" or
	// "mac".
	last string
}

// infoFile writes the information of the file name, for -i.
func (c *cmd) infoFile(name string) {
	fi, err := c.inv.Stat(name)
	if err != nil {
		c.warn("%s: %s", name, applet.ErrorText(err))
		c.warn("Skipping %s, not a regular file.", name)
		c.fail(err)
		return
	}
	if !fi.Mode().IsRegular() {
		c.warn("Skipping %s, not a regular file.", name)
		return
	}
	f, err := c.inv.Open(name)
	if err != nil {
		c.warn("%s: %s", name, applet.ErrorText(err))
		c.fail(err)
		return
	}
	defer f.Close()
	c.info(f, name)
}

// infoStdin writes the information of the standard input, for -i without
// a file.
func (c *cmd) infoStdin() {
	c.info(c.inv.Stdin, "")
}

// info reads r and writes its information under the name name.
func (c *cmd) info(r io.Reader, name string) {
	st, err := c.count(bufio.NewReaderSize(r, 64*1024))
	if err != nil {
		c.warn("cannot read from input file %s: %s", name, applet.ErrorText(err))
		c.fail(err)
		return
	}
	flags := c.o.infoFlags
	if !strings.ContainsAny(flags, "dumbtec") {
		flags += "dumbt"
	}
	has := func(l byte) bool { return strings.IndexByte(flags, l) >= 0 }
	var b strings.Builder
	if has('h') && !c.header {
		c.header = true
		cols := false
		for _, col := range []struct {
			l    byte
			text string
		}{{'d', "     DOS"}, {'u', "    UNIX"}, {'m', "     MAC"}, {'b', "  BOM     "}, {'t', "  TXTBIN"}, {'e', " LASTLN"}} {
			if has(col.l) {
				b.WriteString(col.text)
				cols = true
			}
		}
		if cols {
			b.WriteString("  ")
		}
		b.WriteString("FILE\n")
	}
	if has('c') && !c.wouldConvert(st) {
		c.write(b.String())
		return
	}
	cols := false
	if has('d') {
		fmt.Fprintf(&b, "%8d", st.dos)
		cols = true
	}
	if has('u') {
		fmt.Fprintf(&b, "%8d", st.unix)
		cols = true
	}
	if has('m') {
		fmt.Fprintf(&b, "%8d", st.mac)
		cols = true
	}
	if has('b') {
		bom := st.bom
		if bom == "" {
			bom = "no_bom"
		}
		fmt.Fprintf(&b, "  %-8s", bom)
		cols = true
	}
	if has('t') {
		kind := "text"
		if st.binary {
			kind = "binary"
		}
		fmt.Fprintf(&b, "  %-6s", kind)
		cols = true
	}
	if has('e') {
		fmt.Fprintf(&b, " %-6s", st.last)
		cols = true
	}
	if name != "" {
		// dos2unix writes no name for the standard input.
		if cols {
			b.WriteString("  ")
		}
		if has('p') {
			name = path.Base(name)
		}
		b.WriteString(name)
	}
	if has('0') {
		b.WriteByte(0)
	} else {
		b.WriteByte('\n')
	}
	c.write(b.String())
}

// wouldConvert reports whether a run without -i would change a file with
// the statistics st, for the letter c of -i.
func (c *cmd) wouldConvert(st stats) bool {
	if st.binary && !c.o.force {
		return false
	}
	switch {
	case c.o.toDOS:
		return st.unix > 0
	case c.o.mac:
		return st.mac > 0
	}
	return st.dos > 0
}

// write writes s to the standard output.
func (c *cmd) write(s string) {
	if s == "" {
		return
	}
	if _, err := io.WriteString(c.inv.Stdout, s); err != nil {
		c.fail(err)
	}
}

// count reads r and counts its line breaks.
func (c *cmd) count(r *bufio.Reader) (stats, error) {
	enc, bom := detect(r)
	if bom == "" && c.o.assume != assumeNone {
		enc = encLE
		if c.o.assume == assumeBE {
			enc = encBE
		}
	}
	st := stats{bom: bom, last: "noeol"}
	cv := &converter{c: c, r: r, enc: enc}
	force := c.o.force
	c.o.force = true
	defer func() { c.o.force = force }()
	prev := rune(-1)
	for n := 0; ; n++ {
		if n%4096 == 0 {
			if err := c.ctx.Err(); err != nil {
				return st, err
			}
		}
		u, err := cv.next()
		if err != nil {
			return st, err
		}
		if prev == cr && u != lf {
			st.mac++
			st.last = "mac"
		}
		if u < 0 {
			break
		}
		switch {
		case u == lf && prev == cr:
			st.dos++
			st.last = "dos"
		case u == lf:
			st.unix++
			st.last = "unix"
		case u != cr:
			st.last = "noeol"
			if isBinary(u) {
				st.binary = true
			}
		}
		prev = u
	}
	return st, nil
}
