package more

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/quotestyle"
	"github.com/xo/hail/applets/internal/width"
	"github.com/xo/hail/regex"
	"github.com/xo/terminfo"
)

// The defaults of util-linux, and the sizes of its buffers.
const (
	linesPerPage = 24
	numColumns   = 80
	scrollLen    = 11
	minLineSize  = 256
	commandBuf   = 80
	regerrBuf    = numColumns
)

// The keys of the arrows and of the pages, which more reads as one command.
const (
	arrowUp   = "\x1b[A"
	arrowDown = "\x1b[B"
	pageUp    = "\x1b[5~"
	pageDown  = "\x1b[6~"
)

// erase is the character DEL, which ttyin shows as ^?.
const erase = 0x7f

// key is a command of a key.
type key int

// The commands of the keys.
const (
	keyUnknown key = iota
	keyRepeatPrevious
	keyBackwards
	keyJumpLinesPerScreen
	keySetLinesPerScreen
	keySetScrollLen
	keyQuit
	keySkipForwardScreen
	keySkipForwardLine
	keyNextLine
	keyClearScreen
	keyPreviousSearchMatch
	keyDisplayLine
	keyDisplayFileAndLine
	keyRepeatSearch
	keySearch
	keyRunShell
	keyHelp
	keyNextFile
	keyPreviousFile
	keyRunEditor
)

// command is a key with the number typed before it.
type command struct {
	number int
	key    key
}

// place is a place in a file: its offset and its line.
type place struct {
	row  int64
	line int
}

// pager is one run of more.
type pager struct {
	ctx context.Context
	inv *applet.Invocation
	out *output
	ti  *terminfo.Terminfo

	// The files, and the current one.
	names     []string
	argvPos   int
	cur       *source
	filePos   int64
	fileSize  int64
	curLine   int
	nextJump  int
	context   place
	scrStart  place
	lineBuf   []byte
	lineSize  int
	utf8      bool
	colWrap   bool
	prevLen   int
	isEOF     bool
	isPaused  bool
	clearFst  bool
	firstFile bool

	// The size of the screen and the counts of lines.
	linesPerPage   int
	linesPerScreen int
	dScrollLen     int
	numColumns     int
	promptLen      int

	// The strings of the terminal, or "" when it has none.
	clear, eraseLine, enterStd, exitStd string
	backspace, goHome, moveLineDown     string
	clearRest                           string

	// The searches and the commands.
	nextSearch    string
	prevSearch    *string
	leadingNumber int
	readingNum    bool
	leadingColon  bool
	prevCommand   command
	prevCalled    bool
	searchCalled  bool
	searchAtStart bool
	reportErrors  bool
	noQuitDialog  bool
	editor        string
	keysClosed    bool
	// sess is the session of the terminal of the keys, or nil. keys
	// holds the bytes of its last read that more did not take yet.
	sess           *applet.Session
	keys           []byte
	terminalMode   applet.Termios
	originalMode   applet.Termios
	stderrTerminal any

	// The options and the kind of terminal.
	badStdout, clearLineEnds, dumbTTY   bool
	eatNewline, eraseInputOK, erasePrev bool
	exitOnEOF, foldLongLines, hardTabs  bool
	hardTTY, noScroll, noTTYIn          bool
	noTTYOut, noTTYErr, printBanner     bool
	squeezeSpaces, stdoutGlitch         bool
	stopAfterFormfeed, suppressBell     bool
	wrapMargin                          bool
}

// newPager returns a pager with the defaults of util-linux.
func newPager(ctx context.Context, inv *applet.Invocation) *pager {
	return &pager{
		ctx:               ctx,
		inv:               inv,
		firstFile:         true,
		foldLongLines:     true,
		noQuitDialog:      true,
		stopAfterFormfeed: true,
		wrapMargin:        true,
		linesPerPage:      linesPerPage,
		numColumns:        numColumns,
		dScrollLen:        scrollLen,
		prevLen:           1,
		utf8:              inv.UTF8(),
	}
}

// main pages the standard input and the files, as main of util-linux does
// after it read the arguments.
func (p *pager) main() applet.Result {
	p.initTerm()
	if p.noTTYErr {
		// more ends when it cannot read the keys of the user.
		p.exitOnEOF = true
	}
	p.prepareLineBuffer()
	p.dScrollLen = max(p.linesPerPage/2-1, 1)
	if p.clearLineEnds {
		if p.goHome == "" || p.eraseLine == "" || p.clearRest == "" {
			p.clearLineEnds = false
		} else {
			p.noScroll = true
		}
	}
	if p.linesPerScreen == 0 {
		p.linesPerScreen = p.linesPerPage - 1
	}
	if s, ok := p.inv.Env.Lookup("MORE_SHELL_LINES"); ok && digits(s) {
		if x, err := strconv.ParseUint(s, 10, 16); err == nil && x > 0 && int(x) < p.linesPerScreen {
			p.linesPerScreen -= int(x)
		}
	}
	left := p.linesPerScreen
	if len(p.names) > 1 {
		p.printBanner = true
	}
	if !p.noTTYIn && len(p.names) == 0 {
		quotestyle.Errorf(p.inv, "bad usage")
		return p.inv.Usage(1, "")
	}
	if !p.noTTYOut {
		p.setTerminal()
	}
	err := p.pageAll(left)
	return p.exit(err)
}

// pageAll pages the standard input when it is not a terminal, and then each
// file.
func (p *pager) pageAll(left int) error {
	if p.noTTYIn {
		p.cur = newSource(p.inv.Stdin, false)
		if p.noTTYOut {
			if err := p.copyFile(); err != nil {
				return err
			}
		} else if err := p.displayFile(left); err != nil {
			return err
		}
		p.noTTYIn = false
		p.printBanner = true
		p.firstFile = false
	}
	for p.argvPos < len(p.names) {
		if p.ctx.Err() != nil {
			return p.ctx.Err()
		}
		p.checkf(p.names[p.argvPos])
		if err := p.displayFile(left); err != nil {
			return err
		}
		p.firstFile = false
		p.argvPos++
	}
	p.clearLineEnds = false
	p.promptLen = 0
	return nil
}

// exit ends more after the error err, as more_exit of util-linux does: it
// gives the terminal its settings back, and erases the prompt.
func (p *pager) exit(err error) applet.Result {
	if p.cur != nil {
		p.cur.close()
		p.cur = nil
	}
	if !p.noTTYOut {
		p.out.flush()
		p.resetTerminal()
	}
	if p.clearLineEnds {
		p.out.writeString("\r")
		p.putp(p.eraseLine)
	} else if p.promptLen > 0 {
		p.eraseToCol(0)
	}
	p.out.flush()
	if werr := p.out.err; werr != nil && applet.IsPipe(werr) && !p.inv.PipeIgnored {
		return applet.Killed(applet.SIGPIPE)
	}
	if err != nil && p.ctx.Err() != nil {
		var sc *applet.SignalCause
		if errors.As(context.Cause(p.ctx), &sc) && sc.Signal == sigint {
			// more ends with the status 0 on an interrupt.
			return applet.Exit(0)
		}
		return applet.Canceled(p.ctx)
	}
	return applet.Exit(0)
}

// sigint is the signal SIGINT, which Linux, macOS and the BSD systems
// number 2.
const sigint = 2

// prepareLineBuffer sizes the buffer of a line for the width of the
// screen.
func (p *pager) prepareLineBuffer() {
	sz := p.numColumns * 4
	if p.lineSize >= sz {
		return
	}
	p.lineSize = max(sz, minLineSize)
	p.lineBuf = make([]byte, 0, p.lineSize+2)
}

// putp writes the string s of the terminal.
func (p *pager) putp(s string) {
	if s == "" {
		return
	}
	if p.ti != nil {
		_, _ = p.ti.Puts(p.out, s, 1, 0)
		return
	}
	p.out.writeString(s)
}

// stderr writes s to the standard error, which is not buffered.
func (p *pager) stderr(s string) {
	writeAll(p.inv.Stderr, s)
}

// printSeparator writes n characters c and a newline.
func (p *pager) printSeparator(c byte, n int) {
	p.out.writeString(strings.Repeat(string(c), n) + "\n")
}

// getc reads the next byte of the current file, or -1 at its end.
func (p *pager) getc() int {
	c := p.cur.getc()
	p.filePos = p.cur.tell()
	return c
}

// ungetc puts the byte c back into the current file.
func (p *pager) ungetc(c int) {
	p.cur.ungetc(c)
	p.filePos = p.cur.tell()
}

// fseek moves in the current file to the offset pos.
func (p *pager) fseek(pos int64) {
	p.filePos = pos
	p.cur.seek(pos)
}

// shown returns the name s of a file as more writes it. On a terminal it
// holds no control character.
func (p *pager) shown(s string) string {
	return quotestyle.Terminal(p.inv, 1, s)
}

// checkf opens the file name, and checks that it is a text file.
func (p *pager) checkf(name string) {
	p.curLine = 0
	p.filePos = 0
	p.fileSize = 0
	p.out.flush()
	if p.cur != nil {
		p.cur.close()
		p.cur = nil
	}
	f, err := p.inv.Open(name)
	if err != nil {
		if p.clearLineEnds {
			p.putp(p.eraseLine)
		}
		quotestyle.Errorf(p.inv, "cannot open %s: %s", name, applet.ErrorText(err))
		return
	}
	fi, err := f.Stat()
	if err != nil {
		f.Close()
		quotestyle.Errorf(p.inv, "stat of %s failed: %s", name, applet.ErrorText(err))
		return
	}
	if fi.IsDir() {
		f.Close()
		p.out.writeString("\n*** " + p.shown(name) + ": directory ***\n\n")
		return
	}
	p.cur = newSource(f, true)
	p.fileSize = fi.Size()
	if p.fileSize > 0 && !p.isText(f) {
		p.out.writeString("\n******** " + p.shown(name) + ": Not a text file ********\n\n")
		p.cur.close()
		p.cur = nil
		return
	}
	c := p.getc()
	p.clearFst = c == '\f'
	p.ungetc(c)
}

// copyFile copies the rest of the current file to the standard output.
func (p *pager) copyFile() error {
	for {
		if p.ctx.Err() != nil {
			return p.ctx.Err()
		}
		b, ok := p.cur.chunk()
		if !ok {
			return nil
		}
		p.out.write(b)
		if p.out.err != nil {
			return errExit
		}
	}
}

// displayFile shows the current file, starting with left lines.
func (p *pager) displayFile(left int) error {
	if p.cur == nil {
		return nil
	}
	p.context = place{}
	p.curLine = 0
	if p.firstFile {
		p.firstFile = false
		if p.nextJump != 0 {
			p.skipLines()
		}
		if p.searchAtStart {
			s := p.nextSearch
			if err := p.search(&s, 1); err != nil {
				return err
			}
			if p.noScroll {
				left--
			}
		}
	} else if p.argvPos < len(p.names) && !p.noTTYOut {
		name := p.names[p.argvPos]
		n, err := p.keyCommand(&name)
		if err != nil {
			return err
		}
		left = n
	}
	if left != 0 {
		if (p.noScroll || p.clearFst) && p.fileSize > 0 {
			if p.clearLineEnds {
				p.putp(p.goHome)
			} else {
				p.clearScreen()
			}
		}
		if p.printBanner {
			if p.badStdout {
				p.eraseToCol(0)
			}
			if p.clearLineEnds {
				p.putp(p.eraseLine)
			}
			if p.promptLen > 14 {
				p.eraseToCol(14)
			}
			if p.clearLineEnds {
				p.putp(p.eraseLine)
			}
			p.printSeparator(':', 14)
			if p.clearLineEnds {
				p.putp(p.eraseLine)
			}
			p.out.writeString(p.shown(p.names[p.argvPos]) + "\n")
			if p.clearLineEnds {
				p.putp(p.eraseLine)
			}
			p.printSeparator(':', 14)
			if left > p.linesPerPage-4 {
				left = p.linesPerPage - 4
			}
		}
		var err error
		if p.noTTYOut {
			err = p.copyFile()
		} else {
			err = p.screen(left)
		}
		if err != nil {
			return err
		}
	}
	p.out.flush()
	p.cur.close()
	p.cur = nil
	p.scrStart = place{}
	p.context = place{}
	return nil
}

// getLine reads one line of the screen into the buffer of a line. It
// returns the columns that the line takes, or -1 at the end of the file,
// and the length of the line in bytes.
func (p *pager) getLine() (column, length int) {
	buf := p.lineBuf[:0]
	limit := p.lineSize - 1
	var mbc []byte
	useMBC := false
	posBak := p.filePos
	c := p.getc()
	if p.colWrap && c == '\n' {
		p.curLine++
		c = p.getc()
	}
	for len(buf) < limit {
		if p.foldLongLines && useMBC && p.utf8 {
			useMBC = false
			mbc = append(mbc, byte(c))
			stop := false
		process:
			switch r, n := decode(mbc); {
			case n == -2:
				useMBC = true
			case n == -1:
				if len(buf) >= limit {
					break
				}
				buf = append(buf, mbc[0])
				column++
				posBak++
				if column >= p.numColumns {
					p.fseek(posBak)
				} else {
					mbc = mbc[1:]
					if len(mbc) > 0 {
						goto process
					}
				}
			default:
				w := width.Rune(r)
				if column+w > p.numColumns {
					p.fseek(posBak)
					stop = true
				} else {
					for i := 0; len(buf) < limit && i < len(mbc); i++ {
						buf = append(buf, mbc[i])
					}
					if w > 0 {
						column += w
					}
				}
			}
			if stop || column >= p.numColumns {
				break
			}
			c = p.getc()
			continue
		}
		if c < 0 {
			if len(buf) > 0 {
				p.lineBuf = buf
				return column, len(buf)
			}
			p.lineBuf = buf
			return -1, 0
		}
		if c == '\n' {
			p.curLine++
			break
		}
		buf = append(buf, byte(c))
		switch {
		case c == '\t':
			if !p.hardTabs || column < p.promptLen && !p.hardTTY {
				if p.hardTabs && p.eraseLine != "" && !p.dumbTTY {
					column = 1 + (column | 7)
					p.putp(p.eraseLine)
					p.promptLen = 0
				} else {
					buf = buf[:len(buf)-1]
					for len(buf) < limit {
						buf = append(buf, ' ')
						column++
						if column&7 == 0 {
							break
						}
					}
					if column >= p.promptLen {
						p.promptLen = 0
					}
				}
			} else {
				column = 1 + (column | 7)
			}
		case c == '\b' && column > 0:
			column--
		case c == '\r':
			if next := p.getc(); next == '\n' {
				buf = buf[:len(buf)-1]
				p.curLine++
				p.lineBuf = buf
				return p.endLine(buf, column)
			}
			// util-linux puts the carriage return back in place of the
			// byte after it.
			p.ungetc(c)
			column = 0
		case c == '\f' && p.stopAfterFormfeed:
			buf[len(buf)-1] = '^'
			buf = append(buf, 'L')
			column += 2
			p.isPaused = true
		case p.foldLongLines && p.utf8:
			mbc = append(mbc[:0], byte(c))
			switch r, n := decode(mbc); n {
			case -2:
				buf = buf[:len(buf)-1]
				posBak = p.filePos - 1
				useMBC = true
			case -1:
				column++
			default:
				if w := width.Rune(r); w > 0 {
					column += w
				}
			}
		default:
			if c >= ' ' && c < 0x7f {
				column++
			}
		}
		if column >= p.numColumns && p.foldLongLines {
			break
		}
		if !useMBC && len(buf) >= limit-4 {
			break
		}
		c = p.getc()
	}
	p.lineBuf = buf
	return p.endLine(buf, column)
}

// endLine ends the line buf of column columns at the edge of the screen,
// as get_line of util-linux ends it.
func (p *pager) endLine(buf []byte, column int) (int, int) {
	if column >= p.numColumns && p.numColumns > 0 && !p.wrapMargin {
		buf = append(buf, '\n')
	}
	p.colWrap = column == p.numColumns && p.foldLongLines
	if p.colWrap && p.eatNewline && p.wrapMargin {
		buf = append(buf, '\n')
	}
	p.lineBuf = buf
	return column, len(buf)
}

// decode reads the character of UTF-8 at the start of b, as mbrtowc(3)
// reads it. n is the length of the character, -2 when b holds only its
// start, and -1 when b starts with no character.
func decode(b []byte) (r rune, n int) {
	if !utf8.FullRune(b) {
		return 0, -2
	}
	r, n = utf8.DecodeRune(b)
	if r == utf8.RuneError && n <= 1 {
		return 0, -1
	}
	return r, n
}

// eraseToCol erases the rest of the prompt from the column col.
func (p *pager) eraseToCol(col int) {
	if p.promptLen == 0 {
		return
	}
	switch {
	case col == 0 && p.clearLineEnds:
		p.out.writeString(p.eraseLine + "\n")
	case p.hardTTY:
		p.out.writeString("\n")
	default:
		if col == 0 {
			p.out.writeString("\r")
		}
		if !p.dumbTTY && p.eraseLine != "" {
			p.putp(p.eraseLine)
		} else {
			p.out.writeString(strings.Repeat(" ", max(p.promptLen-col, 0)))
			if col == 0 {
				p.out.writeString("\r")
			}
		}
	}
	p.promptLen = col
}

// outputPrompt writes the prompt, with the name of the next file when
// filename is not nil.
func (p *pager) outputPrompt(filename *string) {
	if p.clearLineEnds {
		p.putp(p.eraseLine)
	} else if p.promptLen > 0 {
		p.eraseToCol(0)
	}
	if p.hardTTY {
		p.stderr("\a")
		p.out.flush()
		return
	}
	p.promptLen = 0
	if p.enterStd != "" {
		p.putp(p.enterStd)
		if p.stdoutGlitch {
			p.promptLen += 2
		}
	}
	if p.clearLineEnds {
		p.putp(p.eraseLine)
	}
	p.printPrompt("--More--")
	switch {
	case filename != nil:
		p.printPrompt("(Next file: " + p.shown(*filename) + ")")
	case !p.noTTYIn && p.fileSize > 0:
		if pos := p.filePos * 100 / p.fileSize; pos == 100 {
			p.eraseToCol(0)
			p.printPrompt("(END)")
		} else {
			p.printPrompt(fmt.Sprintf("(%d%%)", pos))
		}
	case p.isEOF:
		p.eraseToCol(0)
		p.printPrompt("(END)")
	}
	if p.suppressBell {
		p.printPrompt("[Press space to continue, 'q' to quit.]")
	}
	if p.exitStd != "" {
		p.putp(p.exitStd)
	}
	if p.clearLineEnds {
		p.putp(p.clearRest)
	}
	p.out.flush()
}

// printPrompt writes s, a part of the prompt, and counts its bytes.
func (p *pager) printPrompt(s string) {
	p.out.writeString(s)
	p.promptLen += len(s)
}

// setTerminal puts the terminal in the mode in which more reads its keys,
// as set_tty of util-linux does. It opens a session of the terminal on the
// standard error, so that more follows a resize of the window, gives the
// terminal back its mode at a stop, and stops waiting for a key when its
// context ends (W128). Without a session, it sets the settings of the
// standard error.
func (p *pager) setTerminal() {
	if !p.noTTYErr {
		var out any
		if !p.noTTYOut {
			out, _ = p.inv.Descriptor(1)
		}
		if sess, err := p.inv.OpenSession(p.stderrTerminal, out); err == nil {
			p.sess = sess
			// util-linux turns off ICANON and ECHO, and keeps the rest.
			if p.sess.SetMode(applet.Mode{Signals: true, Newline: true, Flow: true}) == nil {
				return
			}
		}
	}
	_ = p.inv.Host.Terms.SetAttr(p.stderrTerminal, applet.SetNow, p.terminalMode)
}

// resetTerminal gives the terminal back its mode, as reset_tty of
// util-linux does.
func (p *pager) resetTerminal() {
	if p.sess != nil {
		_ = p.sess.Close()
		p.sess = nil
		return
	}
	_ = p.inv.Host.Terms.SetAttr(p.stderrTerminal, applet.SetNow, p.originalMode)
}

// readTerminal reads the keys of the user from the standard error, into b.
// It fails at the end of the keys, and when the context of the applet
// ends.
func (p *pager) readTerminal(b []byte) (int, error) {
	if p.keysClosed {
		return 0, io.EOF
	}
	if p.sess != nil {
		return p.readSession(b)
	}
	r, ok := p.inv.Stderr.(io.Reader)
	if !ok {
		return 0, io.EOF
	}
	// Without a session, the read runs on a task of its own, so that the
	// end of the context ends the wait. The read itself can still wait
	// for a key after the applet ends.
	buf := make([]byte, len(b))
	var n int
	var err error
	task := applet.Go(func() { n, err = r.Read(buf) })
	select {
	case <-task.Done():
		if perr := task.Wait(); perr != nil {
			panic(perr)
		}
	case <-p.ctx.Done():
		p.keysClosed = true
		return 0, p.ctx.Err()
	}
	if n <= 0 {
		p.keysClosed = true
		if err == nil {
			err = io.EOF
		}
		return 0, err
	}
	return copy(b, buf[:n]), nil
}

// readSession reads the keys through the session, into b. It takes a
// resize as the handler of SIGWINCH of util-linux does, and writes the
// output before a stop.
func (p *pager) readSession(b []byte) (int, error) {
	for range 1 << 20 {
		if len(p.keys) > 0 {
			n := copy(b, p.keys)
			p.keys = p.keys[n:]
			return n, nil
		}
		ev, err := p.sess.Next(p.ctx, -1)
		if err != nil {
			p.keysClosed = true
			return 0, err
		}
		switch ev.Kind {
		case applet.EventInput:
			p.keys = append(p.keys[:0], ev.Input...)
		case applet.EventResize:
			p.resize(ev.Size)
		case applet.EventStop:
			p.out.flush()
		case applet.EventHangup:
			p.keysClosed = true
			return 0, io.EOF
		}
	}
	p.keysClosed = true
	return 0, io.EOF
}

// resize takes the size ws of the window, as sigwinch_handler of
// util-linux does.
func (p *pager) resize(ws applet.WinSize) {
	if ws.Rows != 0 {
		p.linesPerPage = int(ws.Rows)
		p.dScrollLen = max(p.linesPerPage/2-1, 1)
		p.linesPerScreen = p.linesPerPage - 1
	}
	if ws.Cols != 0 {
		p.numColumns = int(ws.Cols)
	}
	p.prepareLineBuffer()
}

// readUserInput reads one key, for ttyin. more ends when it cannot read.
func (p *pager) readUserInput() (byte, error) {
	var b [1]byte
	if _, err := p.readTerminal(b[:]); err != nil {
		return 0, errExit
	}
	return b[0], nil
}

// readCommand reads a number and a command from the terminal.
func (p *pager) readCommand() (command, error) {
	cmd := command{key: keyUnknown}
	var input [8]byte
	n, err := p.readTerminal(input[:])
	if err != nil {
		return cmd, errExit
	}
	if n > 2 {
		// util-linux compares the bytes of the key and the NUL after
		// them, so that a key matches only alone.
		is := func(k string) bool {
			return string(input[:len(k)+1]) == k+"\x00"
		}
		switch {
		case is(arrowUp), is(pageUp):
			cmd.key = keyBackwards
			return cmd, nil
		case is(arrowDown), is(pageDown):
			cmd.key = keyJumpLinesPerScreen
			return cmd, nil
		}
	}
	for i := range n {
		c := input[i]
		if c >= '0' && c <= '9' {
			if p.readingNum {
				p.leadingNumber = p.leadingNumber*10 + int(c-'0')
			} else {
				p.leadingNumber = int(c - '0')
			}
			p.readingNum = true
			continue
		}
		cmd.number = p.leadingNumber
		p.readingNum = false
		p.leadingNumber = 0
		if p.leadingColon {
			p.leadingColon = false
			switch c {
			case 'f':
				cmd.key = keyDisplayFileAndLine
			case 'n':
				cmd.key = keyNextFile
			case 'p':
				cmd.key = keyPreviousFile
			case '!':
				cmd.key = keyRunShell
			default:
				cmd.key = keyUnknown
			}
			return cmd, nil
		}
		switch c {
		case '.':
			cmd.key = keyRepeatPrevious
		case ':':
			p.leadingColon = true
		case 'b', ctrl('B'):
			cmd.key = keyBackwards
		case ' ':
			cmd.key = keyJumpLinesPerScreen
		case 'z':
			cmd.key = keySetLinesPerScreen
		case 'd', ctrl('D'):
			cmd.key = keySetScrollLen
		case 'q', 'Q':
			cmd.key = keyQuit
			return cmd, nil
		case 'f', ctrl('F'):
			cmd.key = keySkipForwardScreen
		case 's':
			cmd.key = keySkipForwardLine
		case '\n':
			cmd.key = keyNextLine
		case '\f':
			cmd.key = keyClearScreen
		case '\'':
			cmd.key = keyPreviousSearchMatch
		case '=':
			cmd.key = keyDisplayLine
		case 'n':
			cmd.key = keyRepeatSearch
		case '/':
			cmd.key = keySearch
		case '!':
			cmd.key = keyRunShell
		case '?', 'h':
			cmd.key = keyHelp
		case 'v':
			cmd.key = keyRunEditor
		}
	}
	return cmd, nil
}

// ctrl returns the control character of the letter c.
func ctrl(c byte) byte {
	return c & 0x1f
}

// changeFile moves nskip files forward or back, and says so.
func (p *pager) changeFile(nskip int) {
	if nskip == 0 {
		return
	}
	if nskip > 0 && p.argvPos+nskip > len(p.names)-1 {
		nskip = len(p.names) - p.argvPos - 1
	}
	p.argvPos += nskip
	if p.argvPos < 0 {
		p.argvPos = 0
	}
	p.out.writeString("\n...Skipping \n")
	if p.clearLineEnds {
		p.putp(p.eraseLine)
	}
	if nskip > 0 {
		p.out.writeString("...Skipping to file ")
	} else {
		p.out.writeString("...Skipping back to file ")
	}
	p.out.writeString(p.shown(p.names[p.argvPos]) + "\n")
	if p.clearLineEnds {
		p.putp(p.eraseLine)
	}
	p.out.writeString("\n")
	p.argvPos--
}

// show writes the character c that the user typed to the standard error,
// with ^ before a control character.
func (p *pager) show(c byte) {
	if c < ' ' && c != '\n' && c != 0x1b || c == erase {
		if c == erase {
			c -= 0o100
		} else {
			c += 0o100
		}
		p.stderr("^")
		p.promptLen++
	}
	p.stderr(string([]byte{c}))
	p.promptLen++
}

// moreError writes the message mess in place of the prompt.
func (p *pager) moreError(mess string) {
	if p.clearLineEnds {
		p.putp(p.eraseLine)
	} else {
		p.eraseToCol(0)
	}
	p.promptLen += len(mess)
	if p.enterStd != "" {
		p.putp(p.enterStd)
	}
	p.out.writeString(mess)
	if p.exitStd != "" {
		p.putp(p.exitStd)
	}
	p.out.flush()
	p.reportErrors = true
}

// eraseOneColumn erases the character before the cursor on the terminal.
func (p *pager) eraseOneColumn() {
	if p.erasePrev {
		p.stderr(p.backspace + " ")
	}
	p.stderr(p.backspace)
}

// ttyin reads a line of the user, such as a pattern, with its echo, up to
// nmax bytes. pchar is the character of the prompt.
func (p *pager) ttyin(nmax int, pchar byte) (string, error) {
	buf := make([]byte, nmax+1)
	sp := 0
	slash := false
	maxlen := 0
	verase, vkill := p.terminalMode.Cc[vErase], p.terminalMode.Cc[vKill]
	for sp < nmax {
		maxlen = max(maxlen, p.promptLen)
		c, err := p.readUserInput()
		if err != nil {
			return "", err
		}
		if c == '\\' {
			slash = true
		} else if c == verase && !slash {
			if sp > 0 {
				p.eraseLast(buf, &sp)
				if b := buf[sp]; b < ' ' && b != '\n' || b == erase {
					p.promptLen--
					p.eraseOneColumn()
				}
				continue
			}
			if p.eraseLine == "" {
				p.promptLen = maxlen
			}
		} else if c == vkill && !slash {
			if p.hardTTY {
				p.show(c)
				p.out.writeString("\n" + string([]byte{pchar}))
			} else {
				p.out.writeString("\r" + string([]byte{pchar}))
				if p.eraseLine != "" {
					p.eraseToCol(1)
				} else if p.eraseInputOK {
					for ; p.promptLen > 1; p.promptLen-- {
						p.stderr(p.backspace + " " + p.backspace)
					}
				}
				p.promptLen = 1
			}
			sp = 0
			p.out.flush()
			continue
		}
		if slash && (c == vkill || c == verase) {
			p.eraseOneColumn()
			sp--
		}
		if c != '\\' {
			slash = false
		}
		buf[sp] = c
		sp++
		if c < ' ' && c != '\n' && c != 0x1b || c == erase {
			if c == erase {
				c -= 0o100
			} else {
				c += 0o100
			}
			p.stderr("^")
			p.promptLen++
		}
		if c != '\n' && c != 0x1b {
			p.stderr(string([]byte{c}))
			p.promptLen++
		} else {
			break
		}
	}
	sp--
	line := string(buf[:max(sp, 0)])
	if p.eraseLine == "" {
		p.promptLen = maxlen
	}
	if sp >= nmax-1 {
		p.moreError("Line too long")
	}
	return line, nil
}

// eraseLast erases the last character of the line buf[:*sp] that ttyin
// reads, on the terminal and in buf.
func (p *pager) eraseLast(buf []byte, sp *int) {
	if !p.utf8 {
		p.promptLen--
		p.eraseOneColumn()
		*sp--
		return
	}
	// Find the last character, as util-linux finds it with mbrtowc.
	pos, n := 0, 1
	var r rune
	for {
		var size int
		r, size = decode(buf[pos:*sp])
		if size <= 0 {
			size = 1
		}
		n = size
		if pos+n >= *sp {
			break
		}
		pos += n
	}
	if n == 1 {
		p.eraseOneColumn()
	} else {
		for range max(width.Rune(r), 1) {
			p.eraseOneColumn()
		}
	}
	for range n {
		p.promptLen--
		*sp--
	}
}

// The places of the control characters VERASE and VKILL in the settings of
// a terminal of Linux.
const (
	vErase = 2
	vKill  = 3
)

// skipLines skips the lines that +NUM or a move back asks for.
func (p *pager) skipLines() {
	for p.nextJump > 0 {
		for {
			c := p.getc()
			if c == '\n' {
				break
			}
			if c < 0 {
				return
			}
		}
		p.nextJump--
		p.curLine++
	}
}

// clearScreen clears the screen.
func (p *pager) clearScreen() {
	if p.clear != "" && !p.hardTTY {
		p.putp(p.clear)
		p.out.writeString("\r")
		p.promptLen = 0
	}
}

// readLine reads one line of the file into the buffer of a line, for a
// search.
func (p *pager) readLine() {
	buf := p.lineBuf[:0]
	c := p.getc()
	for c != '\n' && c >= 0 && len(buf) != p.lineSize-1 {
		buf = append(buf, byte(c))
		c = p.getc()
	}
	if c == '\n' {
		p.curLine++
	}
	p.lineBuf = buf
}

// search finds the nth line that matches the pattern buf, and moves there.
func (p *pager) search(buf *string, n int) error {
	startline := p.filePos
	line1, line2 := startline, startline
	var line3 int64
	p.prevSearch = buf
	p.searchCalled = true
	saveln := p.curLine
	p.context = place{row: startline, line: saveln}
	lncount := 0
	if buf == nil {
		p.moreError("Pattern not found")
		return nil
	}
	flags := regex.Flags(0)
	if p.utf8 {
		flags |= regex.UTF8
	}
	re, err := regex.Compile(*buf, flags)
	if err != nil {
		msg := err.Error()
		var rerr *regex.Error
		if errors.As(err, &rerr) {
			msg = rerr.Msg
		}
		if len(msg) > regerrBuf-1 {
			msg = msg[:regerrBuf-1]
		}
		p.moreError(msg)
		return nil
	}
	for !p.cur.eof {
		if p.ctx.Err() != nil {
			return p.ctx.Err()
		}
		line3 = line2
		line2 = line1
		line1 = p.filePos
		p.readLine()
		lncount++
		text := p.lineBuf
		if i := indexNUL(text); i >= 0 {
			text = text[:i]
		}
		match, err := re.MatchBytes(text)
		if err != nil {
			p.moreError(err.Error())
			return nil
		}
		if !match {
			continue
		}
		if n--; n != 0 {
			continue
		}
		if 1 < lncount && p.noTTYIn || 3 < lncount {
			p.out.writeString("\n")
			if p.clearLineEnds {
				p.putp(p.eraseLine)
			}
			p.out.writeString("...skipping\n")
		}
		if !p.noTTYIn {
			p.curLine -= min(lncount, 3)
			p.fseek(line3)
			if p.noScroll {
				if p.clearLineEnds {
					p.putp(p.goHome)
					p.putp(p.eraseLine)
				} else {
					p.clearScreen()
				}
			}
		} else {
			p.eraseToCol(0)
			if p.noScroll {
				if p.clearLineEnds {
					p.putp(p.goHome)
					p.putp(p.eraseLine)
				} else {
					p.clearScreen()
				}
			}
			p.out.write(text)
			p.out.writeString("\n")
		}
		break
	}
	if p.cur.eof {
		if !p.noTTYIn {
			p.curLine = saveln
			p.fseek(startline)
		} else {
			p.out.writeString("\nPattern not found\n")
			return errExit
		}
		p.moreError("Pattern not found")
	}
	return nil
}

// indexNUL returns the place of the first NUL byte of b, or -1.
func indexNUL(b []byte) int {
	for i, c := range b {
		if c == 0 {
			return i
		}
	}
	return -1
}

// runtimeUsage writes the help of the keys.
func (p *pager) runtimeUsage() {
	p.printSeparator('-', 79)
	p.out.writeString(keysHeader)
	p.printSeparator('-', 79)
	p.out.writeString(fmt.Sprintf(keysHelp, p.findEditor()))
	p.printSeparator('-', 79)
}

// findEditor returns the editor that the help names: VISUAL, EDITOR or vi.
func (p *pager) findEditor() string {
	if e := p.inv.Env.Get("VISUAL"); e != "" {
		return e
	}
	if e := p.inv.Env.Get("EDITOR"); e != "" {
		return e
	}
	return "/usr/bin/vi"
}

// skipBackwards moves back nlines screens.
func (p *pager) skipBackwards(nlines int) int {
	if nlines == 0 {
		nlines++
	}
	p.eraseToCol(0)
	if nlines == 1 {
		p.out.writeString("...back 1 page")
	} else {
		p.out.writeString(fmt.Sprintf("...back %d pages", nlines))
	}
	p.out.writeString("\n")
	p.nextJump = max(p.curLine-p.linesPerScreen*(nlines+1)-1, 0)
	p.fseek(0)
	p.curLine = 0
	p.skipLines()
	return p.linesPerScreen
}

// skipForwards skips nlines lines, or nlines screens for f. It returns
// false at the end of the file.
func (p *pager) skipForwards(nlines int, comchar byte) bool {
	if nlines == 0 {
		nlines++
	}
	if comchar == 'f' {
		nlines *= p.linesPerScreen
	}
	p.out.writeString("\r")
	p.eraseToCol(0)
	p.out.writeString("\n")
	if p.clearLineEnds {
		p.putp(p.eraseLine)
	}
	if nlines == 1 {
		p.out.writeString("...skipping 1 line")
	} else {
		p.out.writeString(fmt.Sprintf("...skipping %d lines", nlines))
	}
	if p.clearLineEnds {
		p.putp(p.eraseLine)
	}
	p.out.writeString("\n")
	for ; nlines > 0; nlines-- {
		for {
			c := p.getc()
			if c == '\n' {
				break
			}
			if c < 0 {
				return false
			}
		}
		p.curLine++
	}
	return true
}

// secureText is the message of util-linux in its secure mode, which more
// gives for each command that would run a program.
const secureText = "Command not available in secure mode"

// keyCommand reads a command and does it. It returns the number of lines
// to show next, or 0 when nothing more of the current file is to show.
func (p *pager) keyCommand(filename *string) (int, error) {
	retval := 0
	done := false
	searchAgain := false
	if !p.reportErrors {
		p.outputPrompt(filename)
	} else {
		p.reportErrors = false
	}
	p.searchCalled = false
	p.prevCalled = false
	for !done {
		cmd, err := p.readCommand()
		if err != nil {
			return 0, err
		}
		if cmd.key == keyUnknown {
			continue
		}
		if cmd.key == keyRepeatPrevious {
			cmd = p.prevCommand
			p.prevCalled = true
		} else {
			p.prevCommand = cmd
		}
		switch cmd.key {
		case keyBackwards:
			if p.noTTYIn {
				p.stderr("\a")
				return -1, nil
			}
			retval = p.skipBackwards(cmd.number)
			done = true
		case keyJumpLinesPerScreen, keySetLinesPerScreen:
			if cmd.number == 0 {
				cmd.number = p.linesPerScreen
			} else if cmd.key == keySetLinesPerScreen {
				p.linesPerScreen = cmd.number
			}
			retval = cmd.number
			done = true
		case keySetScrollLen:
			if cmd.number != 0 {
				p.dScrollLen = cmd.number
			}
			retval = p.dScrollLen
			done = true
		case keyQuit:
			return 0, errExit
		case keySkipForwardScreen:
			if p.skipForwards(cmd.number, 'f') {
				retval = p.linesPerScreen
			}
			done = true
		case keySkipForwardLine:
			if p.skipForwards(cmd.number, 's') {
				retval = p.linesPerScreen
			}
			done = true
		case keyNextLine:
			if cmd.number != 0 {
				p.linesPerScreen = cmd.number
			} else {
				cmd.number = 1
			}
			retval = cmd.number
			done = true
		case keyClearScreen:
			if p.noTTYIn {
				p.out.flush()
				p.stderr("\a")
				break
			}
			p.clearScreen()
			p.fseek(p.scrStart.row)
			p.curLine = p.scrStart.line
			retval = p.linesPerScreen
			done = true
		case keyPreviousSearchMatch:
			if p.noTTYIn {
				p.out.flush()
				p.stderr("\a")
				break
			}
			p.eraseToCol(0)
			p.out.writeString("\n***Back***\n\n")
			p.fseek(p.context.row)
			p.curLine = p.context.line
			retval = p.linesPerScreen
			done = true
		case keyDisplayLine:
			p.eraseToCol(0)
			s := strconv.Itoa(p.curLine)
			p.out.writeString(s)
			p.promptLen = len(s)
			p.out.flush()
		case keyDisplayFileAndLine:
			p.eraseToCol(0)
			var s string
			if !p.noTTYIn {
				s = fmt.Sprintf("\"%s\" line %d", p.shown(p.names[p.argvPos]), p.curLine)
			} else {
				s = fmt.Sprintf("[Not a file] line %d", p.curLine)
			}
			p.out.writeString(s)
			p.promptLen = len(s)
			p.out.flush()
		case keyRepeatSearch, keySearch:
			if cmd.key == keyRepeatSearch {
				if p.prevSearch == nil {
					p.moreError("No previous regular expression")
					break
				}
				searchAgain = true
			}
			if cmd.number == 0 {
				cmd.number++
			}
			p.eraseToCol(0)
			p.out.writeString("/")
			p.promptLen = 1
			p.out.flush()
			if searchAgain {
				p.stderr("\r")
				if err := p.search(p.prevSearch, cmd.number); err != nil {
					return 0, err
				}
				searchAgain = false
			} else {
				line, err := p.ttyin(commandBuf-2, '/')
				if err != nil {
					return 0, err
				}
				p.stderr("\r")
				p.nextSearch = line
				s := line
				if err := p.search(&s, cmd.number); err != nil {
					return 0, err
				}
			}
			retval = p.linesPerScreen - 1
			done = true
		case keyRunShell:
			// more never runs a shell (D56).
			p.moreError(secureText)
		case keyHelp:
			if p.noScroll {
				p.clearScreen()
			}
			p.eraseToCol(0)
			p.runtimeUsage()
			p.outputPrompt(filename)
		case keyNextFile:
			p.out.writeString("\r")
			p.eraseToCol(0)
			if cmd.number == 0 {
				cmd.number = 1
			}
			if p.argvPos+cmd.number >= len(p.names) {
				return 0, errExit
			}
			p.changeFile(cmd.number)
			done = true
		case keyPreviousFile:
			if p.noTTYIn {
				p.out.flush()
				p.stderr("\a")
				break
			}
			p.out.writeString("\r")
			p.eraseToCol(0)
			if cmd.number == 0 {
				cmd.number = 1
			}
			p.changeFile(-cmd.number)
			done = true
		case keyRunEditor:
			// more never runs an editor (D56).
			p.moreError(secureText)
		default:
			if p.suppressBell {
				p.eraseToCol(0)
				if p.enterStd != "" {
					p.putp(p.enterStd)
				}
				s := "[Press 'h' for instructions.]"
				p.out.writeString(s)
				p.promptLen = len(s)
				if p.stdoutGlitch {
					p.promptLen += 2
				}
				if p.exitStd != "" {
					p.putp(p.exitStd)
				}
			} else {
				p.stderr("\a")
			}
			p.out.flush()
		}
	}
	p.out.writeString("\r")
	p.noQuitDialog = true
	return retval, nil
}

// screen shows the current file, num lines at a time, and reads the keys
// between the screens.
func (p *pager) screen(num int) error {
	for {
		for num > 0 && !p.isPaused {
			if p.ctx.Err() != nil {
				return p.ctx.Err()
			}
			nchars, length := p.getLine()
			p.isEOF = nchars == -1
			if p.isEOF && p.exitOnEOF {
				if p.clearLineEnds {
					p.putp(p.clearRest)
				}
				return nil
			}
			if p.squeezeSpaces && length == 0 && p.prevLen == 0 && !p.isEOF {
				continue
			}
			p.prevLen = length
			if p.badStdout || strings.HasPrefix(p.enterStd, " ") && p.promptLen > 0 {
				p.eraseToCol(0)
			}
			if p.clearLineEnds {
				p.putp(p.eraseLine)
			}
			p.out.write(p.lineBuf[:length])
			if nchars < p.promptLen {
				p.eraseToCol(nchars)
			}
			p.promptLen = 0
			if nchars < p.numColumns || !p.foldLongLines {
				p.out.writeString("\n")
			}
			num--
		}
		p.out.flush()
		c := p.getc()
		p.isEOF = c < 0
		if p.isEOF && p.exitOnEOF {
			if p.clearLineEnds {
				p.putp(p.clearRest)
			}
			return nil
		}
		if p.isPaused && p.clearLineEnds {
			p.putp(p.clearRest)
		}
		p.ungetc(c)
		p.isPaused = false
		for {
			n, err := p.keyCommand(nil)
			if err != nil {
				return err
			}
			if num = n; num == 0 {
				return nil
			}
			if !p.searchCalled || p.prevSearch != nil {
				break
			}
		}
		if p.hardTTY && p.promptLen > 0 {
			p.eraseToCol(0)
		}
		if p.noScroll && num >= p.linesPerScreen {
			if p.clearLineEnds {
				p.putp(p.goHome)
			} else {
				p.clearScreen()
			}
		}
		p.scrStart = place{row: p.filePos, line: p.curLine}
	}
}

// keysHeader and keysHelp are the help of the keys of util-linux, which h
// writes. keysHelp names the editor with %s.
const (
	keysHeader = "Most commands optionally preceded by integer argument k.  Defaults in brackets.\n" +
		"Star (*) indicates argument becomes new default.\n"
	keysHelp = "<space>                 Display next k lines of text [current screen size]\n" +
		"z                       Display next k lines of text [current screen size]*\n" +
		"<return>                Display next k lines of text [1]*\n" +
		"d or ctrl-D             Scroll k lines [current scroll size, initially 11]*\n" +
		"q or Q or <interrupt>   Exit from more\n" +
		"s                       Skip forward k lines of text [1]\n" +
		"f                       Skip forward k screenfuls of text [1]\n" +
		"b or ctrl-B             Skip backwards k screenfuls of text [1]\n" +
		"'                       Go to place where previous search started\n" +
		"=                       Display current line number\n" +
		"/<regular expression>   Search for kth occurrence of regular expression [1]\n" +
		"n                       Search for kth occurrence of last r.e [1]\n" +
		"!<cmd> or :!<cmd>       Execute <cmd> in a subshell\n" +
		"v                       Start up '%s' at current line\n" +
		"ctrl-L                  Redraw screen\n" +
		":n                      Go to kth next file [1]\n" +
		":p                      Go to kth previous file [1]\n" +
		":f                      Display current file name and line number\n" +
		".                       Repeat previous command\n"
)
