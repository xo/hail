package dos2unix

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"syscall"
	"unicode/utf8"

	"github.com/xo/hail/applet"
)

// The characters of a line break.
const (
	cr = 0x0d
	lf = 0x0a
)

// The kinds of the input.
const (
	enc8bit = iota
	encLE
	encBE
)

// binaryError is the error of a binary file: a control character other
// than a tab, a form feed or a line break.
type binaryError struct {
	sym  rune
	line int
	wide bool
}

func (e *binaryError) Error() string {
	if e.wide {
		return fmt.Sprintf("Binary symbol 0x00%02X found at line %d", e.sym, e.line)
	}
	return fmt.Sprintf("Binary symbol 0x%02X found at line %d", e.sym, e.line)
}

// utf16Error is the error of UTF-16 input that cannot be written in the
// locale. text is the message that comes before the line that names the
// file.
type utf16Error struct {
	text string
	line int
}

func (e *utf16Error) Error() string {
	return e.text
}

// writeError wraps an error of a write to the output.
type writeError struct {
	err error
}

func (e *writeError) Error() string {
	return e.err.Error()
}

func (e *writeError) Unwrap() error {
	return e.err
}

// isBinary reports whether the character u makes a file binary.
func isBinary(u rune) bool {
	return u < 0x20 && u != '\t' && u != lf && u != '\f' && u != cr
}

// converter turns one input into one output.
type converter struct {
	c   *cmd
	r   *bufio.Reader
	w   *bufio.Writer
	enc int
	// keep is true when UTF-16 input stays UTF-16 in the output.
	keep bool
	// utf8 is true in a locale of UTF-8.
	utf8 bool
	// table maps the bytes from 0x80 for -iso, or is nil.
	table []byte
	// high is a high surrogate that waits for its low half.
	high rune
	// line is the number of the line, for the messages.
	line int
	// converted counts the line breaks changed, and total the line breaks
	// that count for the message of -v.
	converted, total int
	// double is true when the next LF follows a CR that dos2unix dropped,
	// so that -l writes it twice.
	double bool
	// last is the last character of the input, or -1.
	last rune
	// prevIn is the character of the input before the one that dos2unix
	// writes, or -1.
	prevIn rune
}

// bomName returns the name of the byte order mark of the encoding enc.
func bomName(enc int) string {
	switch enc {
	case encLE:
		return "UTF-16LE"
	case encBE:
		return "UTF-16BE"
	}
	return "UTF-8"
}

// charset returns the name of the character set of the locale, as
// nl_langinfo(CODESET) of glibc gives it.
func (c *cmd) charset() string {
	if c.inv.UTF8() {
		return "UTF-8"
	}
	return "ANSI_X3.4-1968"
}

// detect reads the byte order mark of r. It returns the encoding of the
// input and the name of its mark, or "" when it has none.
func detect(r *bufio.Reader) (int, string) {
	head, _ := r.Peek(4)
	switch {
	case len(head) >= 2 && head[0] == 0xff && head[1] == 0xfe:
		_, _ = r.Discard(2)
		return encLE, "UTF-16LE"
	case len(head) >= 2 && head[0] == 0xfe && head[1] == 0xff:
		_, _ = r.Discard(2)
		return encBE, "UTF-16BE"
	case len(head) >= 3 && head[0] == 0xef && head[1] == 0xbb && head[2] == 0xbf:
		_, _ = r.Discard(3)
		return enc8bit, "UTF-8"
	case len(head) >= 4 && head[0] == 0x84 && head[1] == 0x31 && head[2] == 0x95 && head[3] == 0x33:
		_, _ = r.Discard(4)
		return enc8bit, "GB18030"
	}
	return enc8bit, ""
}

// convert converts r into w. name names the input in the messages. It
// returns the encoding of the input.
func (c *cmd) convert(ctx context.Context, r *bufio.Reader, w *bufio.Writer, name string) (int, error) {
	enc, bom := detect(r)
	if bom != "" {
		c.verbose("Input file %s has %s BOM.", name, bom)
	} else if c.o.assume != assumeNone {
		enc = encLE
		if c.o.assume == assumeBE {
			enc = encBE
		}
		c.verbose("Assuming %s encoding.", bomName(enc))
	}
	cv := &converter{c: c, r: r, w: w, enc: enc, utf8: c.inv.UTF8(), line: 1, last: -1, prevIn: -1}
	cv.keep = enc != enc8bit && c.o.keepUTF16
	if c.o.mode == modeISO {
		cp := c.o.codePage
		if cp == 0 {
			if !c.queried {
				c.queried = true
				c.warn("active code page: 0")
			}
			cp = 437
		}
		c.warn("using code page %d.", cp)
		cv.table = codeTable(cp, c.o.toDOS)
	}
	if c.o.bom == bomAdd || c.o.bom == bomKeep && bom != "" {
		if err := cv.writeBOM(bom); err != nil {
			return enc, err
		}
	}
	var err error
	if c.o.toDOS {
		err = cv.toDOS(ctx)
	} else {
		err = cv.toUnix(ctx)
	}
	if err != nil {
		return enc, err
	}
	if c.o.addEOL && cv.last >= 0 && !cv.endsLine() {
		c.verbose("Added line break to last line.")
		if err := cv.lineBreak(); err != nil {
			return enc, err
		}
	}
	c.verbose("Converted %d out of %d line breaks.", cv.converted, cv.total)
	return enc, nil
}

// writeBOM writes the byte order mark of the output. bom is the name of
// the mark of the input, or "".
func (cv *converter) writeBOM(bom string) error {
	var b []byte
	name := "UTF-8"
	switch {
	case cv.keep && cv.enc == encLE:
		b, name = []byte{0xff, 0xfe}, "UTF-16LE"
	case cv.keep && cv.enc == encBE:
		b, name = []byte{0xfe, 0xff}, "UTF-16BE"
	case bom == "GB18030" && cv.c.o.bom == bomKeep:
		b, name = []byte{0x84, 0x31, 0x95, 0x33}, "GB18030"
	default:
		b = []byte{0xef, 0xbb, 0xbf}
	}
	cv.c.verbose("Writing %s BOM.", name)
	if _, err := cv.w.Write(b); err != nil {
		return &writeError{err}
	}
	return nil
}

// endsLine reports whether the last character of the input ends a line.
func (cv *converter) endsLine() bool {
	if cv.last == lf {
		return true
	}
	return cv.c.o.mac && !cv.c.o.toDOS && cv.last == cr
}

// lineBreak writes the line break of the output format, for -e.
func (cv *converter) lineBreak() error {
	switch {
	case !cv.c.o.toDOS:
		return cv.put(lf)
	case cv.c.o.mac:
		return cv.put(cr)
	}
	if err := cv.put(cr); err != nil {
		return err
	}
	return cv.put(lf)
}

// next reads the next character of the input: a byte, or a unit of
// UTF-16. It returns -1 at the end of the input. A binary character is an
// error, unless -f is given.
func (cv *converter) next() (rune, error) {
	var u rune
	if cv.enc == enc8bit {
		b, err := cv.r.ReadByte()
		if err == io.EOF {
			return -1, nil
		} else if err != nil {
			return -1, err
		}
		u = rune(b)
	} else {
		var b [2]byte
		if _, err := io.ReadFull(cv.r, b[:]); errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			// dos2unix drops an odd byte at the end.
			return -1, nil
		} else if err != nil {
			return -1, err
		}
		if cv.enc == encLE {
			u = rune(b[0]) | rune(b[1])<<8
		} else {
			u = rune(b[0])<<8 | rune(b[1])
		}
	}
	if !cv.c.o.force && isBinary(u) {
		return -1, &binaryError{sym: u, line: cv.line, wide: cv.enc != enc8bit}
	}
	return u, nil
}

// toUnix converts to the line breaks of Unix. dos2unix reads one
// character ahead, and writes a character only after it read the next.
func (cv *converter) toUnix(ctx context.Context) error {
	mac := cv.c.o.mac
	prev := rune(-1)
	for n := 0; ; n++ {
		if n%4096 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		u, err := cv.next()
		if err != nil {
			return err
		}
		switch {
		case u == lf && !mac:
			cv.line++
		case mac && prev == cr && u != lf:
			cv.line++
		}
		if prev >= 0 {
			if err := cv.unixChar(prev, u, mac); err != nil {
				return err
			}
			cv.prevIn = prev
		}
		if u < 0 {
			return nil
		}
		cv.last = u
		prev = u
	}
}

// unixChar writes the character u of the input, which next follows, in
// the format of Unix.
func (cv *converter) unixChar(u, next rune, mac bool) error {
	switch {
	case u == cr && !mac && next == lf:
		cv.converted++
		cv.double = true
		return nil
	case u == cr && mac && next != lf:
		cv.converted++
		cv.total++
		if cv.c.o.newline {
			if err := cv.put(lf); err != nil {
				return err
			}
		}
		return cv.put(lf)
	case u == lf:
		if !mac || cv.prevIn != cr {
			cv.total++
		}
		if cv.double && cv.c.o.newline {
			if err := cv.put(lf); err != nil {
				return err
			}
		}
		cv.double = false
		return cv.put(lf)
	}
	return cv.put(u)
}

// toDOS converts to the line breaks of DOS, or of a Mac with -c mac.
func (cv *converter) toDOS(ctx context.Context) error {
	brk := []rune{cr, lf}
	if cv.c.o.mac {
		brk = []rune{cr}
	}
	prev := rune(-1)
	for n := 0; ; n++ {
		if n%4096 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		u, err := cv.next()
		if err != nil {
			return err
		}
		if u < 0 {
			return nil
		}
		cv.last = u
		if u != lf {
			prev = u
			if err := cv.put(u); err != nil {
				return err
			}
			continue
		}
		cv.line++
		cv.total++
		if prev == cr {
			prev = u
			if err := cv.put(lf); err != nil {
				return err
			}
			continue
		}
		prev = u
		cv.converted++
		times := 1
		if cv.c.o.newline {
			times = 2
		}
		for range times {
			for _, b := range brk {
				if err := cv.put(b); err != nil {
					return err
				}
			}
		}
	}
}

// put writes the character u to the output, in the encoding of the
// output.
func (cv *converter) put(u rune) error {
	var err error
	switch {
	case cv.enc == enc8bit:
		b := byte(u)
		if b >= 0x80 {
			switch cv.c.o.mode {
			case mode7bit:
				b = ' '
			case modeISO:
				if cv.table != nil {
					b = cv.table[b-0x80]
				}
			}
		}
		err = cv.w.WriteByte(b)
	case cv.keep && cv.enc == encLE:
		_, err = cv.w.Write([]byte{byte(u), byte(u >> 8)})
	case cv.keep:
		_, err = cv.w.Write([]byte{byte(u >> 8), byte(u)})
	default:
		return cv.putWide(u)
	}
	if err != nil {
		return &writeError{err}
	}
	return nil
}

// putWide writes the unit u of UTF-16 in the character set of the locale.
func (cv *converter) putWide(u rune) error {
	switch {
	case u >= 0xd800 && u < 0xdc00:
		if cv.high != 0 {
			return &utf16Error{text: "error: Invalid surrogate pair. Missing low surrogate.", line: cv.line}
		}
		cv.high = u
		return nil
	case u >= 0xdc00 && u < 0xe000:
		if cv.high == 0 {
			return &utf16Error{text: "error: Invalid surrogate pair. Missing high surrogate.", line: cv.line}
		}
		u = 0x10000 + (cv.high-0xd800)<<10 + (u - 0xdc00)
		cv.high = 0
	case cv.high != 0:
		return &utf16Error{text: "error: Invalid surrogate pair. Missing low surrogate.", line: cv.line}
	}
	if u >= 0x80 && !cv.utf8 {
		return &utf16Error{text: applet.ErrorText(syscall.EILSEQ), line: cv.line}
	}
	var buf [utf8.UTFMax]byte
	n := utf8.EncodeRune(buf[:], u)
	if _, err := cv.w.Write(buf[:n]); err != nil {
		return &writeError{err}
	}
	return nil
}
