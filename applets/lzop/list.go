package lzop

import (
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/applets/internal/lzo"
	"github.com/xo/hail/vfs"
)

// This file holds -l, --ls and --info, and the last lines of -t. They read
// the sizes of the blocks, and decompress nothing.

// recentTime is how old a file can be before --ls shows its year and not the
// time of day.
const recentTime = 180 * 24 * time.Hour

// list lists the members of the file name.
func (p *prog) list(name string) error {
	in := p.openInput(name)
	if in == nil {
		return nil
	}
	defer in.r.Close()
	d := lzo.NewDecoder(in)
	warned := false
	_, err := p.members(d, name, func(h *lzo.Header, part int) (bool, error) {
		out, _, ok := p.target(name, h, part, &warned)
		if !ok {
			return false, nil
		}
		var r row
		for {
			size, packed, err := d.Skip()
			if err != nil {
				if ok, err := p.blockError(err, name); !ok || err != nil {
					return ok, err
				}
				break
			}
			r.plain += int64(size)
			r.packed += int64(packed)
		}
		r.mode = h.Mode
		if r.mode == 0 {
			r.mode = 0o666 &^ uint32(p.inv.Umask)
			if in.regular() {
				r.mode = modeOf(in.info)
			}
		}
		r.h, r.in, r.name, r.file = h, in, clean(out, p.outTTY), clean(name, p.outTTY)
		p.parts++
		p.packed += r.packed
		p.plain += r.plain
		return true, p.write(p.member(&r))
	})
	return err
}

// write writes the text s to the standard output.
func (p *prog) write(s string) error {
	_, err := io.WriteString(p.inv.Stdout, s)
	return err
}

// row is what a list shows of one member.
type row struct {
	h  *lzo.Header
	in *source
	// name is the name of the data, and file that of the input.
	name, file string
	// mode is the mode in the header, or that of the input.
	mode          uint32
	packed, plain int64
}

// ratio returns packed as a percentage of plain, with one digit after the
// point.
func ratio(packed, plain int64) string {
	if plain <= 0 {
		return "0.0"
	}
	// The numbers stay below 1<<50 for any file, so nothing overflows.
	n := (packed*1000 + plain/2) / plain
	return strconv.FormatInt(n/10, 10) + "." + strconv.FormatInt(n%10, 10)
}

// method returns the name of the method in the header h.
func method(h *lzo.Header) string {
	switch h.Method {
	case 2:
		return "LZO1X-1(15)"
	case 3:
		if h.NoLevel {
			return "LZO1X-999"
		}
		return "LZO1X-999/" + strconv.Itoa(int(h.Level))
	}
	return "LZO1X-1"
}

// date returns the time of the member with the header h in the form layout,
// or as many spaces.
func (p *prog) date(h *lzo.Header, layout string) string {
	t, ok := timeOf(h)
	if !ok {
		return strings.Repeat(" ", len(layout))
	}
	return t.In(p.inv.Zone()).Format(layout)
}

// member returns the lines of the member r.
func (p *prog) member(r *row) string {
	var b strings.Builder
	switch {
	case p.mode == modeLs:
		return p.lsLine(r)
	case p.mode == modeInfo:
		fmt.Fprintf(&b, "%-11s %9d %9d %5s%%  %s  %s\n", method(r.h), r.plain, r.packed, ratio(r.packed, r.plain), p.date(r.h, "2006-01-02 15:04"), r.name)
		fmt.Fprintf(&b, "   %s %s %s  Fl: 0x%08x  Mo: %012o  Me: %d/%d  OS: %2d",
			version(r.h.Version), version(r.h.Library), version(r.h.Needed), r.h.Flags, r.h.Mode, r.h.Method, r.h.Level, r.h.System())
		if r.h.Filter != 0 {
			fmt.Fprintf(&b, "  Fi: %3d", r.h.Filter)
		}
		b.WriteByte('\n')
	case p.o.verbose > 1:
		fmt.Fprintf(&b, "%s  %s  %-20s %s\n", modeText(r.mode), p.date(r.h, "2006-01-02 15:04:05"), r.file, r.name)
	case p.o.verbose == 1:
		if p.parts == 1 {
			b.WriteString("Method         Length    Packed  Ratio     Date    Time   Name\n")
			b.WriteString("------         ------    ------  -----     ----    ----   ----\n")
		}
		fmt.Fprintf(&b, "%-11s %9d %9d %5s%%  %s  %s\n", method(r.h), r.plain, r.packed, ratio(r.packed, r.plain), p.date(r.h, "2006-01-02 15:04"), r.name)
	default:
		if p.parts == 1 && !p.o.quiet {
			b.WriteString("method      compressed  uncompr. ratio uncompressed_name\n")
		}
		fmt.Fprintf(&b, "%-11s %9d %9d %5s%% %s\n", method(r.h), r.packed, r.plain, ratio(r.packed, r.plain), r.name)
	}
	return b.String()
}

// version returns the version v as lzop writes it, such as 1.040.
func version(v uint16) string {
	return fmt.Sprintf("%x.%03x", v>>12, v&0xfff)
}

// modeText returns the permissions of mode as ls shows them. lzop shows
// every member as a regular file.
func modeText(mode uint32) string {
	b := []byte("-rwxrwxrwx")
	for i := range 9 {
		if mode&(1<<(8-i)) == 0 {
			b[i+1] = '-'
		}
	}
	for _, s := range []struct {
		bit  uint32
		at   int
		c, x byte
	}{{0o4000, 3, 'S', 's'}, {0o2000, 6, 'S', 's'}, {0o1000, 9, 'T', 't'}} {
		if mode&s.bit == 0 {
			continue
		}
		if b[s.at] == 'x' {
			b[s.at] = s.x
		} else {
			b[s.at] = s.c
		}
	}
	return string(b)
}

// lsLine returns the line of --ls for the member r.
func (p *prog) lsLine(r *row) string {
	user, group := "user", "group"
	if r.in.info != nil && r.file != stdinName {
		if st, ok := vfs.StatOf(r.in.info); ok {
			user, group = strconv.Itoa(st.UID), strconv.Itoa(st.GID)
		}
	}
	has := func(c string) bool { return strings.Contains(p.o.lsFlags, c) }
	owner := fmt.Sprintf("%-8s", user)
	if !has("G") {
		owner += fmt.Sprintf(" %-8s", group)
	}
	t, ok := timeOf(r.h)
	if !ok && r.h.ModTime == 0 {
		t, ok = p.inv.Now(), true
	}
	date := strings.Repeat(" ", 12)
	if ok {
		layout := "Jan _2  2006"
		if age := p.inv.Now().Sub(t); age <= recentTime && age >= -time.Hour {
			layout = "Jan _2 15:04"
		}
		date = t.In(p.inv.Zone()).Format(layout)
	}
	name := r.name
	if has("Q") {
		name = `"` + name + `"`
	}
	if has("F") && r.mode&0o111 != 0 {
		name += "*"
	}
	return fmt.Sprintf("%s   1 %s %8d %s %s\n", modeText(r.mode), owner, r.plain, date, name)
}

// summary writes the totals of -l and of -t.
func (p *prog) summary() error {
	if p.parts == 0 || p.o.quiet {
		return nil
	}
	switch p.mode {
	case modeTest:
		if p.o.verbose == 0 || !p.many && p.parts == 1 {
			return nil
		}
		s := plural(p.files, "file was", "files were") + " successfully tested"
		if p.parts != p.files {
			s += fmt.Sprintf(" [containing %s]", plural(p.parts, "file", "files"))
		}
		p.line("%s", s)
	case modeList:
		if p.parts < 2 {
			return nil
		}
		switch p.o.verbose {
		case 0:
			return p.write(fmt.Sprintf("%-11s %9d %9d %5s%% (totals -- %d files)\n", "", p.packed, p.plain, ratio(p.packed, p.plain), p.parts))
		case 1:
			return p.write(fmt.Sprintf("%-14s-------   -------  -----%20s----\n%-11s %9d %9d %5s%%%20s%d files\n",
				"", "", "", p.plain, p.packed, ratio(p.packed, p.plain), "", p.parts))
		}
	}
	return nil
}

// plural returns the number n with the word for it.
func plural(n int, one, more string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + more
}
