package lzop

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"time"

	"github.com/xo/hail/applets/internal/lzo"
)

// This file compresses, decompresses and tests one file.

// maxTime bounds the seconds of a time in a header, on both sides. A time
// beyond the year 9999 gets no date.
const maxTime = 253402300799

// compress compresses the file name.
func (p *prog) compress(name string) error {
	if name != stdinName && !p.single() && p.o.force < 2 {
		if _, suffix, ok := p.cutSuffix(name); ok {
			if suffix == p.o.suffix {
				suffix = "user"
			}
			p.warn(name, "already has %s suffix -- unchanged", suffix)
			return nil
		}
	}
	in := p.openInput(name)
	if in == nil {
		return nil
	}
	defer in.r.Close()
	var out *output
	if p.single() {
		out = p.openShared(in, p.packedMeta(name, in))
	} else {
		out = p.openOutput(in, p.packedName(name), p.packedMeta(name, in))
	}
	if out == nil {
		return nil
	}
	if p.o.verbose > 0 {
		verb, to := "compressing", "into"
		if p.o.remove {
			verb, to = "replacing", "with"
		}
		p.line("%s %s %s %s", verb, p.show(name), to, p.show(out.name))
	}
	h, level := p.header(name, in)
	err := p.pack(in, out, h, level, name)
	if err != nil {
		out.meta.mtime = time.Time{}
	}
	if out != p.shared {
		if ferr := p.finish(out); err == nil {
			err = ferr
		}
	}
	if err != nil {
		return err
	}
	p.remove(name)
	return nil
}

// packedMeta returns the mode and the times for the compressed file of the
// input name. Data of the standard input gives neither.
func (p *prog) packedMeta(name string, in *source) meta {
	if name == stdinName {
		return meta{}
	}
	return metaOf(in.info)
}

// header returns the header for the input name, and the level.
func (p *prog) header(name string, in *source) (*lzo.Header, int) {
	level := p.o.level
	if level == 0 {
		level = lzo.LevelDefault
	}
	h := &lzo.Header{Flags: lzo.SystemUnix}
	h.SetLevel(level)
	adler, packed := uint32(lzo.AdlerData), uint32(lzo.AdlerPacked)
	if p.o.crc32 {
		adler, packed = lzo.CRCData, lzo.CRCPacked
		h.Flags |= lzo.CRCHeader
	}
	if !p.o.noChecksum || h.Method == 3 {
		h.Flags |= adler
	}
	// lzop writes both checksums with a filter too, but then it cannot read a
	// block that did not get smaller. The checksum of the data covers it.
	if p.o.checksum > 1 && p.o.filter == 0 {
		h.Flags |= packed
	}
	if p.o.filter > 0 {
		h.Flags |= lzo.Filtered
		h.Filter = uint32(p.o.filter)
	}
	if name == stdinName {
		h.Flags |= lzo.FromStdin
	} else {
		_, h.Name = split(name, onWindows)
		if p.o.naming == namePath {
			h.Name = storedPath(name, onWindows)
			if dir, _ := split(h.Name, false); dir != "" {
				h.Flags |= lzo.HasPath
			}
		}
	}
	if p.o.stdout {
		h.Flags |= lzo.ToStdout
	}
	if p.many && p.single() {
		h.Flags |= lzo.Multipart
	}
	h.ModTime = p.inv.Now().Unix()
	if in.regular() {
		h.Mode, h.ModTime = modeOf(in.info), in.info.ModTime().Unix()
	}
	return h, level
}

// pack writes the member with the header h and the data of in.
func (p *prog) pack(in *source, out *output, h *lzo.Header, level int, name string) error {
	e := lzo.NewEncoder(out.w, level)
	if err := e.Header(h); err != nil {
		return p.writeError(err, out.name)
	}
	// The buffer grows with the data, so a small file takes little memory.
	size := lzo.BlockSize
	if in.regular() {
		size = int(min(int64(size), in.info.Size()+1))
	}
	buf := make([]byte, size)
	for {
		n, err := io.ReadFull(in, buf)
		if n > 0 && n == len(buf) && n < lzo.BlockSize {
			// The file grew.
			buf = append(buf, make([]byte, lzo.BlockSize-n)...)
			var more int
			more, err = io.ReadFull(in, buf[n:])
			n += more
		}
		end := errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
		if err != nil && !end {
			return p.readError(err, name)
		}
		if n > 0 {
			if err := e.Block(buf[:n]); err != nil {
				return p.writeError(err, out.name)
			}
		}
		if end {
			break
		}
	}
	if err := e.End(); err != nil {
		return p.writeError(err, out.name)
	}
	return nil
}

// members reads the headers of the file in and calls do for each member. do
// reads the blocks of the member, and returns false to leave out the rest of
// the file. members reports what is wrong with a header, and returns false
// after an error.
func (p *prog) members(d *lzo.Decoder, name string, do func(h *lzo.Header, part int) (bool, error)) (bool, error) {
	for part := 1; ; part++ {
		h, err := d.Next()
		var fault lzo.Error
		switch {
		case err == nil:
		case errors.Is(err, io.EOF):
			return true, nil
		case errors.Is(err, lzo.ErrZeros):
			if p.o.verbose > 0 {
				p.warn(name, "ignoring trailing zero bytes in lzop file")
			}
			return true, nil
		case errors.Is(err, lzo.ErrTrailing):
			p.warn(name, "ignoring trailing garbage in lzop file")
			return true, nil
		case errors.As(err, &fault):
			p.fail(name, "%s", fault)
			if fault != lzo.ErrFlags || p.o.force < 2 {
				return false, nil
			}
		default:
			return false, p.readError(err, name)
		}
		if h.Flags&lzo.ExtraField != 0 && p.o.verbose > 0 {
			p.message("%s: ignoring extra field", p.show(name))
		}
		if ok, err := do(h, part); !ok || err != nil {
			return false, err
		}
	}
}

// target finds the name of the output of the member with the header h, which
// is the member number part of the input name. warned is true after a warning
// about several members. ok is false after an error.
func (p *prog) target(name string, h *lzo.Header, part int, warned *bool) (out string, stored, ok bool) {
	several := part > 1 || h.Flags&lzo.Multipart != 0
	wanted := p.o.naming != nameDerived
	warn := func(text string) {
		if several && !*warned {
			*warned = true
			p.warn(name, "%s", text)
		}
	}
	if p.mode != modeTest && p.single() {
		warn(tryName)
		if p.o.stdout {
			return stdoutName, false, true
		}
		return p.o.output, false, true
	}
	if !several && !wanted {
		return p.derived(name, false)
	}
	s, ok := storedName(h, p.o.naming == namePath, onWindows)
	switch {
	case p.mode == modeTest:
		if !ok || !wanted {
			warn(tryName)
		}
	case several && !ok:
		p.fail(name, "multipart archive, but no filename stored (use option '-o')")
		return "", false, false
	case !wanted:
		warn("multipart archive -- restoring file names")
	}
	if !ok {
		return p.derived(name, true)
	}
	return p.inDir(name) + s, true, true
}

// tryName is the warning about several members in one output.
const tryName = "this is a multipart archive (try option '-N')"

// derived names the output of the input name without a header. stored is true
// when the header had no good name.
func (p *prog) derived(name string, stored bool) (string, bool, bool) {
	if name == stdinName || p.o.stdout {
		option := "try option '-N'"
		if stored {
			option = "use option '-o'"
		}
		if p.mode == modeDecompress {
			p.fail(name, "can't determine name of output file (%s)", option)
			p.skipping(name, "<unknown>")
			return "", false, false
		}
		return stdoutName, false, true
	}
	out, known := p.plainName(name)
	if !known && p.mode == modeDecompress && p.o.force < 2 {
		p.fail(name, "unknown suffix -- ignored")
		p.skipping(name, out)
		return "", false, false
	}
	return out, false, true
}

// decompress decompresses or tests the file name.
func (p *prog) decompress(name string) error {
	in := p.openInput(name)
	if in == nil {
		return nil
	}
	defer in.r.Close()
	d := lzo.NewDecoder(in)
	d.NoChecksum = p.o.noChecksum && p.mode == modeDecompress
	warned, good, parts := false, true, 0
	ok, err := p.members(d, name, func(h *lzo.Header, part int) (bool, error) {
		out, stored, ok := p.target(name, h, part, &warned)
		if !ok {
			good = false
			return p.skip(d, name)
		}
		if p.mode == modeTest {
			parts++
			return p.test(d, name, out)
		}
		o := p.openPlain(in, name, out, stored, h)
		if o == nil {
			good = false
			return p.skip(d, name)
		}
		if p.o.verbose > 0 {
			verb := "decompressing %s into %s"
			if p.o.remove {
				verb = "restoring %s into %s"
			}
			p.line(verb, p.show(name), p.show(o.name))
		}
		ok, err := p.unpack(d, o, name)
		if !ok || err != nil {
			// The data before the fault stays, with the time of now.
			o.meta.mtime = time.Time{}
		}
		if o != p.shared {
			if ferr := p.finish(o); err == nil {
				err = ferr
			}
		}
		return ok, err
	})
	if !ok && p.shared != nil {
		p.shared.meta.mtime = time.Time{}
	}
	if err != nil {
		return err
	}
	if ok && good && p.mode == modeDecompress {
		p.remove(name)
	}
	if ok && p.mode == modeTest {
		p.files++
		p.parts += parts
	}
	return nil
}

// openPlain opens the output out for the member with the header h of the
// input name. It returns nil after a message.
func (p *prog) openPlain(in *source, name, out string, stored bool, h *lzo.Header) *output {
	m := metaOf(in.info)
	if h.Mode != 0 && !p.o.noMode {
		m.mode, m.hasMode = fs.FileMode(h.Mode)&permBits, true
	}
	if h.ModTime != 0 && !p.o.noTime {
		// A time that no system can hold leaves the time of now.
		t, _ := timeOf(h)
		m.mtime, m.atime = t, t
	}
	if p.single() {
		if name == stdinName {
			m = meta{}
		}
		return p.openShared(in, m)
	}
	if stored && h.Flags&lzo.HasPath != 0 {
		p.makeDirs(p.inDir(name), out)
	}
	o := p.openOutput(in, out, m)
	if o == nil {
		p.skipping(name, out)
	}
	return o
}

// blockError reports the error err of a block of the input name. ok is
// false after a message.
func (p *prog) blockError(err error, name string) (ok bool, _ error) {
	var fault lzo.Error
	switch {
	case errors.Is(err, io.EOF):
		return true, nil
	case !errors.As(err, &fault):
		return false, p.readError(err, name)
	}
	p.fail(name, "%s", fault)
	if p.mode <= modeTest && p.o.verbose > 0 || p.mode == modeTest && !p.o.quiet {
		p.line(" FAILED")
	}
	return false, nil
}

// skip skips the blocks of a member.
func (p *prog) skip(d *lzo.Decoder, name string) (bool, error) {
	for {
		if _, _, err := d.Skip(); err != nil {
			return p.blockError(err, name)
		}
	}
}

// unpack writes the data of a member to o.
func (p *prog) unpack(d *lzo.Decoder, o *output, name string) (bool, error) {
	for {
		b, err := d.Block()
		if err != nil {
			return p.blockError(err, name)
		}
		if _, err := o.w.Write(b); err != nil {
			return false, p.writeError(err, o.name)
		}
	}
}

// test reads the blocks of a member, whose data has the name out.
func (p *prog) test(d *lzo.Decoder, name, out string) (bool, error) {
	if !p.o.quiet {
		fmt.Fprintf(p.inv.Stderr, "testing %s", p.show(name))
		if p.o.verbose > 1 {
			fmt.Fprintf(p.inv.Stderr, " [%s]", p.show(out))
		}
		p.open = true
	}
	for {
		_, err := d.Block()
		if err == nil {
			continue
		}
		ok, err := p.blockError(err, name)
		if !ok || err != nil {
			return ok, err
		}
		break
	}
	if !p.o.quiet {
		p.open = false
		fmt.Fprintln(p.inv.Stderr, " OK")
	}
	return true, nil
}

// timeOf returns the time of the member with the header h, and false when it
// has none that the applet can use.
func timeOf(h *lzo.Header) (time.Time, bool) {
	if h.ModTime == 0 || h.ModTime > maxTime || h.ModTime < -maxTime {
		return time.Time{}, false
	}
	return time.Unix(h.ModTime, 0), true
}
