package sevenzip

import (
	"fmt"
	"io"
	"strings"
)

// The widths of the columns of the command h.
const (
	hashSizeWidth = 13
	hashNameLine  = "------------"
)

// hash runs the command h.
func (z *sevenZip) hash() error {
	o := z.o
	if err := z.readNames(false); err != nil {
		return err
	}
	methods := o.hashes
	if len(methods) == 0 {
		methods = []string{"CRC32"}
	}
	var s *scanner
	if !o.si {
		if !o.ba {
			fmt.Fprintln(z.out, "Scanning")
		}
		var err error
		if s, err = z.scan(o.names, true); err != nil {
			return err
		}
		if !o.ba {
			fmt.Fprintf(z.out, "%s\n\n", count(s.files))
		}
	}
	sums, err := newSummer(methods)
	if err != nil {
		return err
	}
	if !o.ba {
		z.hashRow(sums, func(r *running) string { return r.name }, "Size", "Name")
		z.hashLine(sums)
	}
	var all tally
	var bad []warning
	file := func(name string, r io.Reader) error {
		sums.start()
		n, err := z.copyInput(sums, r)
		if err != nil {
			return err
		}
		sums.end(name, false)
		all.add(false, n)
		z.hashRow(sums, func(r *running) string { return digestText(r.digest) }, fmt.Sprint(n), shownName(name))
		return nil
	}
	if o.si {
		name := o.stdinName
		if name == "" {
			name = "[Content]"
		}
		if err := file(name, z.in); err != nil {
			return err
		}
	} else {
		for i := range s.files {
			f := &s.files[i]
			if z.ctx.Err() != nil {
				return z.ctx.Err()
			}
			switch {
			case f.info.IsDir():
				all.add(true, 0)
				sums.start()
				sums.end(f.name, true)
				z.hashRow(sums, func(*running) string { return "" }, "", shownName(f.name)+"/")
				continue
			case f.target != "":
				err = file(f.name, strings.NewReader(f.target))
			case !f.info.Mode().IsRegular():
				err = errNotRegular
			default:
				in, oerr := z.inv.Open(f.path)
				if err = oerr; err == nil {
					err = file(f.name, in)
					_ = in.Close()
				}
			}
			if err != nil {
				bad = append(bad, warning{f.path, err})
				z.warnFile(f.path, err)
			}
		}
	}
	if o.ba {
		return nil
	}
	z.hashLine(sums)
	z.hashRow(sums, func(r *running) string { return r.data.text(r.size) }, fmt.Sprint(all.size), "")
	fmt.Fprintln(z.out)
	if all.folders > 0 {
		fmt.Fprintf(z.out, "Folders: %d\n", all.folders)
	}
	if all.files != 1 || all.folders > 0 {
		fmt.Fprintf(z.out, "Files: %d\n", all.files)
	}
	fmt.Fprintf(z.out, "Size: %d\n", all.size)
	sums.write(z.out, all.files+all.folders != 1)
	if z.warned {
		fmt.Fprintln(z.out)
	}
	z.scanSummary(s)
	z.fileSummary(bad)
	if !z.warned {
		fmt.Fprint(z.out, "\nEverything is Ok\n")
	}
	return nil
}

// hashRow writes a line of the command h: the text of each method, the size
// and the name, or the columns that -slf names.
func (z *sevenZip) hashRow(sums *summer, text func(r *running) string, size, name string) {
	fields := z.o.fields
	has := func(c string) bool { return fields == "" || strings.Contains(fields, c) }
	var b strings.Builder
	if has("h") {
		for i, r := range sums.methods {
			if i > 0 {
				b.WriteByte(' ')
			}
			fmt.Fprintf(&b, "%-*s", hashWidth(r), text(r))
		}
	}
	if has("s") {
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		fmt.Fprintf(&b, "%*s", hashSizeWidth, size)
	}
	if has("n") {
		if b.Len() > 0 {
			b.WriteString("  ")
		}
		b.WriteString(name)
	}
	fmt.Fprintln(z.out, b.String())
}

// hashWidth returns the width of the column of the method r.
func hashWidth(r *running) int {
	return max(2*r.size, len(r.name))
}

// hashLine writes the line above and below the list of files.
func (z *sevenZip) hashLine(sums *summer) {
	z.hashRow(sums, func(r *running) string { return strings.Repeat("-", hashWidth(r)) }, strings.Repeat("-", hashSizeWidth), hashNameLine)
}

// copyInput copies r to w until its end or the end of the context, and
// returns the number of bytes.
func (z *sevenZip) copyInput(w io.Writer, r io.Reader) (uint64, error) {
	buf := make([]byte, 64<<10)
	var n uint64
	for {
		if z.ctx.Err() != nil {
			return n, z.ctx.Err()
		}
		k, err := r.Read(buf)
		if k > 0 {
			if _, werr := w.Write(buf[:k]); werr != nil {
				return n, &writeError{"Cannot write", "", werr}
			}
			n += uint64(k)
		}
		if err == io.EOF {
			return n, nil
		}
		if err != nil {
			return n, err
		}
	}
}

// info runs the command i: it lists the types, the methods and the
// checksums that hail has.
func (z *sevenZip) info() error {
	if err := z.readNames(false); err != nil {
		return err
	}
	fmt.Fprint(z.out, "\nFormats:\n")
	for _, f := range formats() {
		c := "."
		if f.create {
			c = "C"
		}
		exts := append([]string{}, f.exts...)
		for _, e := range f.tarExts {
			exts = append(exts, e+" (.tar)")
		}
		fmt.Fprintf(z.out, "   %s  %-8s %s\n", c, f.name, strings.Join(exts, " "))
	}
	fmt.Fprint(z.out, "\nCodecs:\n")
	for _, id := range codecs() {
		e := "."
		if canEncode(id) {
			e = "E"
		}
		fmt.Fprintf(z.out, "   %sD  %8X  %s\n", e, id, methodName(id))
	}
	fmt.Fprint(z.out, "\nHashers:\n")
	for _, c := range checksums() {
		fmt.Fprintf(z.out, "   %3d  %s\n", c.size, c.name)
	}
	return nil
}
