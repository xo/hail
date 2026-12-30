package more

import (
	"context"
	"io"
	"strconv"

	"github.com/xo/hail/applets/internal/tinfo"
	"github.com/xo/magic"
	"github.com/xo/terminfo"
)

// The bits and the places in the settings of a terminal of Linux, which
// applet.Termios holds on every system.
const (
	lflagICANON = 0o2
	lflagECHO   = 0o10
	oflagTABDLY = 0o14000
	oflagTAB3   = 0o14000
	ccVTIME     = 5
	ccVMIN      = 6
)

// initTerm finds out which descriptors are terminals, reads the size and
// the strings of the terminal, and makes the settings that more reads
// its keys with.
func (p *pager) initTerm() {
	inv := p.inv
	terms := inv.Host.Terms
	p.noTTYOut = !inv.IsTerminal(1)
	p.noTTYIn = !inv.IsTerminal(0)
	p.noTTYErr = !inv.IsTerminal(2)
	p.out = &output{w: inv.Stdout, line: !p.noTTYOut}
	// util-linux keeps the settings of the last of the three descriptors
	// that is a terminal, and gives them to the standard error.
	for fd, no := range []bool{p.noTTYOut, p.noTTYIn, p.noTTYErr} {
		if no {
			continue
		}
		f, _ := inv.Descriptor([]int{1, 0, 2}[fd])
		if m, err := terms.Attr(f); err == nil {
			p.terminalMode = m
		}
	}
	if !p.noTTYErr {
		p.stderrTerminal, _ = inv.Descriptor(2)
	}
	p.originalMode = p.terminalMode
	p.hardTabs = p.terminalMode.Oflag&oflagTABDLY != oflagTAB3
	if p.noTTYOut {
		return
	}
	p.terminalMode.Lflag &^= lflagICANON | lflagECHO
	p.terminalMode.Cc[ccVMIN] = 1
	p.terminalMode.Cc[ccVTIME] = 0
	p.erasePrev = p.terminalMode.Cc[vErase] != 255
	p.eraseInputOK = p.terminalMode.Cc[vKill] != 255
	name := tinfo.Term(inv)
	if _, ok := inv.Env.Lookup("TERM"); !ok && name == "" {
		p.dumbTTY = true
	}
	ti, err := tinfo.Load(inv, name)
	if err != nil {
		p.dumbTTY = true
		return
	}
	p.ti = ti
	if ws, err := inv.TerminalSize(1); err != nil {
		p.linesPerPage, p.numColumns = p.num(terminfo.Lines, "LINES"), p.num(terminfo.Columns, "COLUMNS")
	} else {
		if p.linesPerPage = int(ws.Rows); p.linesPerPage == 0 {
			p.linesPerPage = p.num(terminfo.Lines, "LINES")
		}
		if p.numColumns = int(ws.Cols); p.numColumns == 0 {
			p.numColumns = p.num(terminfo.Columns, "COLUMNS")
		}
	}
	if p.linesPerPage <= 0 || ti.Bools[terminfo.HardCopy] {
		p.hardTTY = true
		p.linesPerPage = linesPerPage
	}
	p.eatNewline = ti.Bools[terminfo.EatNewlineGlitch]
	if p.numColumns <= 0 {
		p.numColumns = numColumns
	}
	p.wrapMargin = ti.Bools[terminfo.AutoRightMargin]
	p.badStdout = ti.Bools[terminfo.CeolStandoutGlitch]
	p.eraseLine = p.str(terminfo.ClrEol)
	p.clear = p.str(terminfo.ClearScreen)
	if p.enterStd = p.str(terminfo.EnterStandoutMode); p.enterStd != "" {
		p.exitStd = p.str(terminfo.ExitStandoutMode)
		if n, ok := ti.Nums[terminfo.MagicCookieGlitch]; ok && n > 0 {
			p.stdoutGlitch = true
		}
	}
	p.goHome = p.str(terminfo.CursorHome)
	if p.goHome == "" {
		if cup := ti.Strings[terminfo.CursorAddress]; len(cup) > 0 {
			p.goHome = terminfo.Printf(cup, 0, 0)
		}
	}
	if p.moveLineDown = p.str(terminfo.CursorDown); p.moveLineDown == "" {
		p.moveLineDown = "\b"
	}
	p.clearRest = p.str(terminfo.ClrEos)
	if p.backspace = p.str(terminfo.CursorLeft); p.backspace == "" {
		p.backspace = "\b"
	}
}

// num returns the number i of the terminal, as tigetnum(3) of ncurses
// gives it: the variable env when it holds a number above 0, and then the
// number of the entry, or -1 when the entry has none.
func (p *pager) num(i int, env string) int {
	if n, err := strconv.Atoi(p.inv.Env.Get(env)); err == nil && n > 0 {
		return n
	}
	if n, ok := p.ti.Nums[i]; ok {
		return n
	}
	return -1
}

// str returns the string i of the terminal, or "".
func (p *pager) str(i int) string {
	return string(p.ti.Strings[i])
}

// output is the standard output of more, buffered as the standard output
// of the C library buffers it: by lines on a terminal, and in blocks
// otherwise. It keeps the first error of a write.
type output struct {
	w    io.Writer
	buf  []byte
	line bool
	err  error
}

// blockSize is the size of the buffer of an output that is not a
// terminal.
const blockSize = 4096

// Write adds b to the buffer, and flushes it as the C library does.
func (o *output) Write(b []byte) (int, error) {
	o.write(b)
	return len(b), nil
}

// write adds b to the buffer. On a terminal, it writes the buffer up to
// the last newline of b.
func (o *output) write(b []byte) {
	if o.line {
		for i := len(b) - 1; i >= 0; i-- {
			if b[i] == '\n' {
				o.buf = append(o.buf, b[:i+1]...)
				o.flush()
				b = b[i+1:]
				break
			}
		}
	}
	o.buf = append(o.buf, b...)
	if len(o.buf) >= blockSize {
		o.flush()
	}
}

// writeString adds s to the buffer.
func (o *output) writeString(s string) {
	o.write([]byte(s))
}

// flush writes the buffer.
func (o *output) flush() {
	if len(o.buf) == 0 {
		return
	}
	if _, err := o.w.Write(o.buf); err != nil && o.err == nil {
		o.err = err
	}
	o.buf = o.buf[:0]
}

// source is the file that more reads, with the place in it, as a FILE of
// the C library gives them: a byte at a time, a byte put back, a sticky
// end of file, and a move for a file that can seek.
type source struct {
	r      io.Reader
	seeker io.Seeker
	closer io.Closer
	buf    []byte
	off    int
	base   int64
	eof    bool
}

// newSource returns a source that reads r. When file is true and r can
// seek, the source can move in r.
func newSource(r io.Reader, file bool) *source {
	s := &source{r: r, buf: make([]byte, 0, blockSize)}
	if file {
		s.closer, _ = r.(io.Closer)
		if sk, ok := r.(io.Seeker); ok {
			if pos, err := sk.Seek(0, io.SeekCurrent); err == nil {
				s.seeker, s.base = sk, pos
			}
		}
	}
	return s
}

// fill reads the next block, and reports whether it read anything.
func (s *source) fill() bool {
	s.base += int64(len(s.buf))
	s.buf, s.off = s.buf[:0], 0
	n, _ := s.r.Read(s.buf[:cap(s.buf)])
	if n <= 0 {
		return false
	}
	s.buf = s.buf[:n]
	return true
}

// getc returns the next byte, or -1 at the end of the file.
func (s *source) getc() int {
	if s.eof {
		return -1
	}
	if s.off >= len(s.buf) && !s.fill() {
		s.eof = true
		return -1
	}
	c := s.buf[s.off]
	s.off++
	return int(c)
}

// ungetc puts the byte c back, in place of the byte before the place.
func (s *source) ungetc(c int) {
	if c < 0 || s.off == 0 {
		return
	}
	s.off--
	s.buf[s.off] = byte(c)
	s.eof = false
}

// chunk returns the rest of the buffer, or the next block, for a copy. It
// returns false at the end of the file.
func (s *source) chunk() ([]byte, bool) {
	if s.eof {
		return nil, false
	}
	if s.off >= len(s.buf) && !s.fill() {
		s.eof = true
		return nil, false
	}
	b := s.buf[s.off:]
	s.off = len(s.buf)
	return b, true
}

// tell returns the place in the file, or -1 when the file cannot seek.
func (s *source) tell() int64 {
	if s.seeker == nil {
		return -1
	}
	return s.base + int64(s.off)
}

// seek moves to the place pos. A file that cannot seek stays where it is.
func (s *source) seek(pos int64) {
	if s.seeker == nil || pos < 0 {
		return
	}
	if _, err := s.seeker.Seek(pos, io.SeekStart); err != nil {
		return
	}
	s.base, s.buf, s.off, s.eof = pos, s.buf[:0], 0, false
}

// close closes the file.
func (s *source) close() {
	if s.closer != nil {
		_ = s.closer.Close()
	}
}

// magicLimit is the number of bytes in which libmagic looks for the
// encoding of a text.
const magicLimit = 64 << 10

// isText reports whether the start of the file r is text, as the encoding
// that libmagic gives util-linux is not "binary". It reads the start of r,
// and moves back to its start. A file that cannot seek is text.
func (p *pager) isText(r io.Reader) bool {
	sk, ok := r.(io.Seeker)
	if !ok {
		return true
	}
	buf := make([]byte, magicLimit)
	n, _ := io.ReadFull(r, buf)
	if _, err := sk.Seek(0, io.SeekStart); err != nil {
		return true
	}
	var opts []magic.Option
	for _, c := range []magic.Check{
		magic.CheckCompress, magic.CheckTar, magic.CheckRules, magic.CheckAppType,
		magic.CheckELF, magic.CheckText, magic.CheckCDF, magic.CheckCSV,
		magic.CheckTokens, magic.CheckJSON, magic.CheckSIMH,
	} {
		opts = append(opts, magic.WithoutCheck(c))
	}
	res, err := magic.Detect(context.WithoutCancel(p.ctx), buf[:n], opts...)
	return err != nil || res.Charset != "binary"
}
