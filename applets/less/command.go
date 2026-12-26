package less

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/regex"
)

// action is a command of less.
type action int

// The commands.
const (
	aNone action = iota
	aFwdLine
	aBackLine
	aFwdLineForce
	aBackLineForce
	aFwdScreen
	aBackScreen
	aFwdScreenForce
	aBackScreenForce
	aFwdWindow
	aBackWindow
	aFwdHalf
	aBackHalf
	aRight
	aLeft
	aLeftEnd
	aFollow
	aRepaint
	aGoto
	aGotoEnd
	aPercent
	aSearchFwd
	aSearchBack
	aAgain
	aAgainRev
	aHiliteToggle
	aHiliteClear
	aInfo
	aNext
	aPrev
	aFirst
	aHelp
	aQuit
	aVersion
	aToggle
	aShowOpt
	aMark
	aGotoMark
	// aLog is s, which writes a pipe to a log file.
	aLog
	// aSecure is a command that runs a program or writes a file. less
	// in its secure mode does not have it, and neither does hail (D56).
	aSecure
)

// commands returns the keys of each command.
func (p *pager) commands() map[string]action {
	m := map[string]action{}
	add := func(a action, keys ...string) {
		for _, k := range keys {
			m[k] = a
		}
	}
	add(aFwdLine, "j", "e", "\x05", "\x0e", "\r", "\n")
	add(aBackLine, "k", "y", "\x19", "\x0b", "\x10")
	add(aFwdLineForce, "J")
	add(aBackLineForce, "K", "Y")
	add(aFwdScreen, "f", "\x06", "\x16", " ")
	add(aFwdScreenForce, "\x1b ")
	add(aBackScreen, "b", "\x02", "\x1bv")
	add(aBackScreenForce, "\x1bb")
	add(aFwdWindow, "z")
	add(aBackWindow, "w")
	add(aFwdHalf, "d", "\x04")
	add(aBackHalf, "u", "\x15")
	add(aRight, "\x1b)")
	add(aLeft, "\x1b(")
	add(aLeftEnd, "\x1b{")
	add(aFollow, "F")
	add(aRepaint, "r", "\x12", "\x0c", "R")
	add(aGoto, "g", "<", "\x1b<")
	add(aGotoEnd, "G", ">", "\x1b>")
	add(aPercent, "p", "%")
	add(aSearchFwd, "/")
	add(aSearchBack, "?")
	add(aAgain, "n", "\x1bn")
	add(aAgainRev, "N", "\x1bN")
	add(aHiliteToggle, "\x1bu")
	add(aHiliteClear, "\x1bU")
	add(aInfo, "=", "\x07", ":f")
	add(aNext, ":n")
	add(aPrev, ":p")
	add(aFirst, ":x")
	add(aHelp, "h", "H")
	add(aQuit, "q", "Q", ":q", ":Q", "ZZ")
	add(aVersion, "V")
	add(aToggle, "-")
	add(aShowOpt, "_")
	add(aMark, "m")
	add(aGotoMark, "'")
	add(aSecure, "!", "|", "v", "#", ":e", "\x18\x16", "\x0f\x0f")
	add(aLog, "s")
	// The keys of the arrows and of the pages are those of the terminfo
	// entry, as in less.
	names := map[string]action{
		"up": aBackLine, "down": aFwdLine, "right": aRight, "left": aLeft,
		"home": aGoto, "end": aGotoEnd, "pgup": aBackScreen, "pgdn": aFwdScreen,
	}
	for k, name := range p.tc.keys {
		add(names[name], k)
	}
	return m
}

// isPrefix reports whether seq starts a longer command.
func isPrefix(cmds map[string]action, seq string) bool {
	for k := range cmds {
		if len(k) > len(seq) && strings.HasPrefix(k, seq) {
			return true
		}
	}
	return false
}

// keyText returns how less writes the key c on the command line.
func keyText(c byte) string {
	switch {
	case c == 0x1b:
		return "ESC"
	case c < 0x20:
		return "^" + string(rune(c+'@'))
	case c == 0x7f:
		return "^?"
	}
	return string(c)
}

// echo writes the key c on the command line, as less writes it.
func (p *pager) echo(c byte) {
	t := keyText(c)
	p.clearEOL()
	p.puts(t + strings.Repeat("\b", len(t)) + t)
}

// getKey returns the next key, and false when less must end: at the end
// of the keys, or when the context ends.
func (p *pager) getKey() (byte, bool) {
	c, r := p.readKey(false)
	return c, r == keyByte
}

// readKey returns the next key with keyByte. It returns keyEnded or
// keyCanceled when less must end, and keyRedraw, with redraw, when the
// screen needs to be drawn again after a resize or a resume.
func (p *pager) readKey(redraw bool) (byte, int) {
	if len(p.pending) > 0 {
		c := p.pending[0]
		p.pending = p.pending[1:]
		return c, keyByte
	}
	if !p.flush() {
		return 0, keyEnded
	}
	c, r := p.nextKey(p.ctx, -1, redraw)
	switch r {
	case keyEnded:
		p.stop, p.res = true, applet.Exit(p.kb.status)
	case keyCanceled:
		p.stop, p.res = true, applet.Canceled(p.ctx)
	}
	return c, r
}

// flush writes the output to the terminal, and ends less when it cannot.
func (p *pager) flush() bool {
	if err := p.out.Flush(); err != nil {
		p.stop, p.res = true, p.inv.WriteError(err)
		return false
	}
	return true
}

// command reads one command, with the number before it, and runs it.
func (p *pager) command(cmds map[string]action) {
	c, r := p.readKey(true)
	if r != keyByte {
		// The loop draws the screen again after a resize or a resume.
		return
	}
	ok := true
	n := -1
	if c >= '0' && c <= '9' {
		p.clearBot()
		p.puts(":")
		var digits []byte
		for c >= '0' && c <= '9' || c == '\b' || c == 0x7f {
			if c == '\b' || c == 0x7f {
				if len(digits) == 0 {
					return
				}
				digits = digits[:len(digits)-1]
				p.puts("\b" + p.tc.el)
			} else {
				digits = append(digits, c)
				p.echo(c)
			}
			if c, ok = p.getKey(); !ok {
				return
			}
		}
		if len(digits) == 0 {
			return
		}
		n, _ = strconv.Atoi(string(digits))
	}
	if c == interrupt {
		// less rings the bell for an interrupt and draws the screen
		// again, or ends with -K.
		p.bell()
		if p.o.quitOnIntr {
			p.stop, p.res = true, applet.Exit(2)
			return
		}
		p.trashed = true
		return
	}
	seq := string(c)
	if a, ok := cmds[seq]; ok && !isPrefix(cmds, seq) {
		p.run(a, n)
		return
	}
	if !isPrefix(cmds, seq) {
		p.bell()
		return
	}
	// less shows an ESC only with the key after it.
	late := c == 0x1b
	if !late {
		p.clearBot()
		p.puts(" ")
		p.echo(c)
	}
	for range 16 {
		if c, ok = p.getKey(); !ok {
			return
		}
		if late {
			p.clearBot()
			p.puts(" ")
			p.echo(0x1b)
			late = false
		}
		seq += string(c)
		p.echo(c)
		if a, ok := cmds[seq]; ok && !isPrefix(cmds, seq) {
			p.run(a, n)
			return
		}
		if !isPrefix(cmds, seq) {
			break
		}
	}
	p.bell()
}

// count returns the number n of a command, or def without one.
func count(n, def int) int {
	if n <= 0 {
		return def
	}
	return n
}

// run runs the command a with the number n, or -1.
func (p *pager) run(a action, n int) {
	switch a {
	case aFwdLine, aFwdLineForce:
		p.clearBot()
		p.forward(count(n, 1), a == aFwdLineForce, false)
	case aBackLine, aBackLineForce:
		p.clearBot()
		p.backward(count(n, 1), a == aBackLineForce, false)
	case aFwdScreen, aFwdScreenForce, aFwdWindow:
		p.clearBot()
		if a == aFwdWindow && n > 0 {
			p.window = n
			n = -1
		}
		p.forward(count(n, p.window), a == aFwdScreenForce, true)
	case aBackScreen, aBackScreenForce, aBackWindow:
		p.clearBot()
		if a == aBackWindow && n > 0 {
			p.window = n
			n = -1
		}
		p.backward(count(n, p.window), a == aBackScreenForce, true)
	case aFwdHalf:
		p.clearBot()
		p.half = count(n, p.half)
		p.forward(p.half, false, false)
	case aBackHalf:
		p.clearBot()
		p.half = count(n, p.half)
		p.backward(p.half, false, false)
	case aRight, aLeft, aLeftEnd:
		p.clearBot()
		p.horizontal(a, n)
	case aFollow:
		p.clearBot()
		p.follow()
	case aRepaint:
		p.clearBot()
		p.trashed = true
	case aGoto:
		p.clearBot()
		p.lastMark = p.table[0]
		p.jumpLine(count(n, 1))
	case aGotoEnd:
		p.clearBot()
		p.lastMark = p.table[0]
		if n > 0 {
			p.jumpLine(n)
		} else {
			p.jumpForw()
		}
	case aPercent:
		p.clearBot()
		p.lastMark = p.table[0]
		p.jumpPercent(max(n, 0))
	case aSearchFwd, aSearchBack:
		p.searchCommand(a == aSearchFwd, n)
	case aAgain, aAgainRev:
		p.again(a == aAgain, n)
	case aHiliteToggle:
		p.clearBot()
		p.hiliteOff = !p.hiliteOff
		p.hilitePass()
	case aHiliteClear:
		p.clearBot()
		p.re, p.reText = nil, ""
		p.hilitePass()
	case aInfo:
		p.clearBot()
		p.info()
	case aNext:
		p.clearBot()
		if !p.editNext(count(n, 1)) {
			p.message("No next file")
		}
	case aPrev:
		p.clearBot()
		if !p.editNext(-count(n, 1)) {
			p.message("No previous file")
		}
	case aFirst:
		p.clearBot()
		p.edit(count(n, 1) - 1)
	case aHelp:
		p.clearBot()
		p.showHelp()
	case aQuit:
		p.clearBot()
		if p.help != nil {
			p.endHelp()
			return
		}
		p.quit(0)
	case aVersion:
		p.clearBot()
		p.message(versionText(p.inv))
	case aToggle, aShowOpt:
		p.option(a == aToggle)
	case aMark, aGotoMark:
		p.mark(a == aMark)
	case aLog:
		// s is the option -o of less, which a secure less takes but
		// cannot use.
		p.clearBot()
		p.puts("-")
		if !p.d.pipe {
			p.message("Input is not a pipe")
			return
		}
		p.clearBot()
		p.puts("log file: ")
		if _, ok := p.readText(); ok {
			// less says it twice.
			p.clearBot()
			p.message("log file support is not available")
			p.message("log file support is not available")
		}
	case aSecure:
		p.message("Command not available")
	}
}

// horizontal moves the screen right or left.
func (p *pager) horizontal(a action, n int) {
	// A number sets the step of the later moves too, as in less.
	if n > 0 {
		p.o.shift = n
	}
	step := p.o.shift
	if step <= 0 {
		step = p.cols / 2
	}
	switch a {
	case aRight:
		p.shift += step
	case aLeft:
		if p.shift == 0 {
			p.eofBell()
			return
		}
		p.shift = max(p.shift-step, 0)
	case aLeftEnd:
		p.shift = 0
	}
	p.cache.ok = false
	p.trashed = true
}

// option runs the command - with toggle, or _ without: it reads a letter,
// changes its option with toggle, and says the setting.
func (p *pager) option(toggleIt bool) {
	p.clearBot()
	if toggleIt {
		p.puts("-")
	} else {
		p.puts("_")
	}
	c, ok := p.getKey()
	if !ok {
		return
	}
	if c == '\r' || c == '\n' || c == interrupt {
		return
	}
	text := describe(p.o, c)
	if text == "" {
		for _, o := range table() {
			if o.letter == c && c != 0 {
				p.message(fmt.Sprintf("Cannot change the -%c (--%s) option", c, o.names[0]))
				return
			}
		}
		p.message(fmt.Sprintf("There is no -%c option", c))
		return
	}
	if toggleIt {
		toggle(p.o, c)
		p.mode.raw = p.o.raw
		p.cache.ok = false
		switch c {
		case 'i', 'I':
			p.recompile()
			p.hilitePass()
			p.hilitePass()
		case 'g', 'G':
			p.hilitePass()
		}
		text = describe(p.o, c)
	}
	p.message(text)
}

// mark runs m, which sets a mark at the top row, or ', which goes to a
// mark.
func (p *pager) mark(set bool) {
	p.clearBot()
	if set {
		p.puts("set mark: ")
	} else {
		p.puts("goto mark: ")
	}
	c, ok := p.getKey()
	if !ok {
		return
	}
	if p.marks == nil {
		p.marks = map[byte]int64{}
	}
	if set {
		if !unicode.IsLetter(rune(c)) {
			p.bell()
			return
		}
		p.marks[c] = p.table[0]
		p.clearBot()
		p.repaint()
		return
	}
	p.clearBot()
	var pos int64
	switch c {
	case '\'':
		pos = p.lastMark
	case '^':
		pos = 0
	case '$':
		p.lastMark = p.table[0]
		p.jumpForw()
		return
	default:
		m, ok := p.marks[c]
		if !ok {
			p.message("Mark not set")
			return
		}
		pos = m
	}
	if pos == null {
		pos = 0
	}
	p.lastMark = p.table[0]
	p.jumpLoc(pos, p.o.jumpTarget, false)
}

// searchFlags holds the modifiers of a search, which the keys at the start
// of its pattern turn on and off.
type searchFlags struct {
	first, pastEOF, keep, literal, wrap, invert bool
}

// prompt returns the prompt of a search with the flags f.
func (f searchFlags) prompt(forward bool) string {
	var b strings.Builder
	for _, w := range []struct {
		on   bool
		name string
	}{
		{f.first, "First-file "}, {f.pastEOF, "EOF-ignore "}, {f.keep, "Keep-pos "},
		{f.literal, "Regex-off "}, {f.wrap, "Wrap "}, {f.invert, "Non-match "},
	} {
		if w.on {
			b.WriteString(w.name)
		}
	}
	if forward {
		b.WriteByte('/')
	} else {
		b.WriteByte('?')
	}
	return b.String()
}

// modify changes the flags for the key c at the start of a pattern, and
// reports whether c is a modifier.
func (f *searchFlags) modify(c byte) bool {
	switch c {
	case '!', 0x0e:
		f.invert = !f.invert
	case 0x12:
		f.literal = !f.literal
	case 0x0b:
		f.keep = !f.keep
	case '@', 0x06:
		f.first = !f.first
	case 0x17:
		f.wrap, f.pastEOF = !f.wrap, false
	case '*', 0x05:
		f.pastEOF, f.wrap = !f.pastEOF, false
	default:
		return false
	}
	return true
}

// readSearch reads the pattern of a search and its modifiers. It returns
// false when the user takes the command back.
func (p *pager) readSearch(forward bool) (string, searchFlags, bool) {
	var f searchFlags
	p.clearBot()
	p.puts(f.prompt(forward))
	var buf []byte
	for range 4096 {
		c, ok := p.getKey()
		if !ok {
			return "", f, false
		}
		switch {
		case c == '\r' || c == '\n':
			return string(buf), f, true
		case c == '\b' || c == 0x7f:
			if len(buf) == 0 {
				return "", f, false
			}
			w := len(keyText(buf[len(buf)-1]))
			buf = buf[:len(buf)-1]
			p.puts(strings.Repeat("\b", w) + p.tc.el)
		case c == interrupt || c == 0x07:
			return "", f, false
		case len(buf) == 0 && f.modify(c):
			p.puts(p.tc.cr + p.tc.el + f.prompt(forward))
		default:
			buf = append(buf, c)
			p.echo(c)
		}
	}
	return string(buf), f, true
}

// readText reads a line of text after a prompt. It returns false when
// the user takes the command back.
func (p *pager) readText() (string, bool) {
	var buf []byte
	for range 4096 {
		c, ok := p.getKey()
		if !ok {
			return "", false
		}
		switch c {
		case '\r', '\n':
			return string(buf), true
		case '\b', 0x7f:
			if len(buf) == 0 {
				return "", false
			}
			w := len(keyText(buf[len(buf)-1]))
			buf = buf[:len(buf)-1]
			p.puts(strings.Repeat("\b", w) + p.tc.el)
		case interrupt, 0x07:
			return "", false
		default:
			buf = append(buf, c)
			p.echo(c)
		}
	}
	return string(buf), true
}

// searchCommand runs / or ?.
func (p *pager) searchCommand(forward bool, n int) {
	text, f, ok := p.readSearch(forward)
	if !ok {
		return
	}
	p.clearBot()
	if text == "" {
		if p.re == nil {
			p.message("No previous regular expression")
			return
		}
	} else {
		re, err := p.compile(text, f.literal)
		if err != nil {
			p.message(err.Error())
			return
		}
		if p.screenEmpty() {
			p.lowerLeft()
		} else if p.o.hilite != 2 {
			p.re = nil
			p.hilitePass()
		}
		p.re, p.reText, p.invert, p.literal = re, text, f.invert, f.literal
		if !p.screenEmpty() && p.o.hilite != 2 {
			p.hilitePass()
		}
	}
	p.forwardSearch = forward
	p.find(forward, count(n, 1), false, f.keep, f.first, f.wrap)
}

// again runs n and N, which search again for the last pattern.
func (p *pager) again(same bool, n int) {
	forward := p.forwardSearch == same
	p.clearBot()
	if forward {
		p.puts("/")
	} else {
		p.puts("?")
	}
	p.clearBot()
	if p.re == nil {
		p.message("No previous regular expression")
		return
	}
	p.find(forward, count(n, 1), true, false, false, false)
}

// compile compiles the pattern text, as a string with literal.
func (p *pager) compile(text string, literal bool) (*regex.Regexp, error) {
	flags := regex.Extended
	if p.mode.utf8 {
		flags |= regex.UTF8
	}
	if literal {
		flags |= regex.Fixed
	}
	hasUpper := strings.IndexFunc(text, unicode.IsUpper) >= 0
	if p.o.ignoreCase == 2 || p.o.ignoreCase == 1 && !hasUpper {
		flags |= regex.ICase
	}
	return regex.Compile(text, flags)
}

// recompile compiles the last pattern again, after a change of -i or -I.
func (p *pager) recompile() {
	if p.re == nil {
		return
	}
	if re, err := p.compile(p.reText, p.literal); err == nil {
		p.re = re
	}
}

// screenEmpty reports whether the screen shows no line yet.
func (p *pager) screenEmpty() bool {
	return p.emptyLines(0, p.rows-1)
}

// hilitePass draws each row of the screen again in its place, with the
// marks of the matches of the current pattern.
func (p *pager) hilitePass() {
	for i := 0; i < p.rows-1; i++ {
		pos := p.table[i]
		if pos == null || p.d.atEnd(pos) {
			continue
		}
		p.puts(p.tc.goTo(i, 0))
		p.clearEOL()
		_, r := p.forwLine(pos)
		p.putRow(r)
	}
	p.lowerLeft()
}

// matches reports whether the line that starts at start matches the
// pattern, and returns the match.
func (p *pager) matches(start int64) (bool, [2]int64) {
	end, _ := p.d.lineEnd(start)
	text, idx := p.mode.plain(p.d.data[start:end])
	m, err := p.re.Find(string(text))
	if err != nil {
		p.reErr = err
		return false, [2]int64{}
	}
	if p.invert {
		return m == nil, [2]int64{start, start}
	}
	if m == nil {
		return false, [2]int64{}
	}
	var r [2]int64
	if m[1] > m[0] {
		r = [2]int64{start + int64(idx[m[0]]), start + int64(idx[m[1]-1]) + 1}
	}
	return true, r
}

// find finds the n-th line that matches the pattern, forward or backward,
// and puts it on the target row. A repeated search starts after the target
// line, and a new one at the top row, or at the bottom row backward. keep
// does not move the screen, first starts at the first line of the input,
// and wrap goes on at the other end of the input.
func (p *pager) find(forward bool, n int, repeat, keep, first, wrap bool) {
	target := p.table[p.sindex(p.o.jumpTarget)]
	if target == null || p.d.atEnd(target) {
		target = p.table[0]
	}
	var pos int64
	switch {
	case first && forward:
		pos = 0
	case first:
		last, _ := p.d.lastLine()
		pos = last
	case forward && repeat && target != null:
		pos = p.nextLine(p.d.lineStart(target))
	case forward:
		pos = 0
		if target := p.table[0]; target != null {
			pos = p.d.lineStart(target)
		}
	case repeat && target != null:
		pos = p.d.lineStart(target)
		if pos == 0 {
			pos = null
		} else {
			pos = p.d.lineStart(pos - 1)
		}
	default:
		pos = null
		for i := p.rows - 2; i >= 0; i-- {
			if q := p.table[i]; q != null && !p.d.atEnd(q) {
				pos = p.d.lineStart(q)
				break
			}
		}
		if pos == null {
			pos = 0
		}
	}
	p.reErr = nil
	found, at := p.scan(pos, forward, n)
	if !found && wrap && p.reErr == nil {
		if forward {
			found, at = p.scan(0, true, n)
		} else if last, ok := p.d.lastLine(); ok {
			found, at = p.scan(last, false, n)
		}
	}
	if p.reErr != nil {
		p.message(p.reErr.Error())
		return
	}
	if !found {
		p.message("Pattern not found: " + p.reText)
		return
	}
	p.found = at
	if keep {
		return
	}
	p.lastMark = p.table[0]
	p.jumpLoc(p.d.lineStart(at[0]), p.o.jumpTarget, false)
}

// scan looks for the n-th matching line from the line at pos, and returns
// its match.
func (p *pager) scan(pos int64, forward bool, n int) (bool, [2]int64) {
	if pos == null {
		return false, [2]int64{}
	}
	for {
		if forward && p.d.atEnd(pos) {
			return false, [2]int64{}
		}
		ok, m := p.matches(pos)
		if p.reErr != nil {
			return false, [2]int64{}
		}
		if ok {
			if !p.invert && m == ([2]int64{}) {
				m = [2]int64{pos, pos}
			}
			n--
			if n == 0 {
				return true, m
			}
		}
		if forward {
			_, pos = p.d.lineEnd(pos)
			continue
		}
		if pos == 0 {
			return false, [2]int64{}
		}
		pos = p.d.lineStart(pos - 1)
	}
}

// open opens the file i of the command line, or returns the doc that is
// open for it. A file that cannot be opened leaves the list, as in less,
// and open returns its error.
func (p *pager) open(i int) (*doc, error) {
	if p.docs[i] != nil {
		return p.docs[i], nil
	}
	d, err := openDoc(p.inv, p.names[i], &p.stdin, p.filter)
	if err == nil && !d.pipe && p.isBinary(d) {
		c := p.query(fmt.Sprintf("%q may be a binary file.  See it anyway? ", p.names[i]))
		if c != 'y' && c != 'Y' {
			d.close()
			d, err = nil, errDeclined
		}
	}
	if err == nil {
		d.wait = p.waitRead
	} else {
		p.names = slices.Delete(p.names, i, i+1)
		p.docs = slices.Delete(p.docs, i, i+1)
		if p.cur > i {
			p.cur--
		}
		return nil, err
	}
	p.docs[i] = d
	return d, nil
}

// errDeclined is the error of a binary file that the user chose not to
// see.
var errDeclined = errors.New("declined")

// binaryLimit is the count of binary characters in the first 256 bytes of
// a file above which less asks before it shows the file.
const binaryLimit = 5

// isBinary reports whether the first 256 bytes of d hold more than five
// binary characters, as less counts them.
func (p *pager) isBinary(d *doc) bool {
	d.fill(256)
	data := d.data[:min(len(d.data), 256)]
	count := 0
	for i := 0; i < len(data); {
		if p.mode.raw == 'R' {
			if n := sgrLen(data[i:]); n > 0 {
				i += n
				continue
			}
		}
		c, n := rune(data[i]), 1
		if c >= 0x80 && p.mode.utf8 {
			c, n = utf8.DecodeRune(data[i:])
			if c == utf8.RuneError && n <= 1 {
				// An invalid sequence counts once, up to the next byte
				// that can start a character.
				count++
				i++
				for i < len(data) && data[i]&0xc0 == 0x80 {
					i++
				}
				continue
			}
		}
		if binaryChar(c, p.mode.utf8) {
			count++
		}
		i += n
	}
	return count > binaryLimit
}

// binaryChar reports whether less counts c as a binary character: a
// control character other than backspace, tab, newline, form feed and
// carriage return, and in the C locale a byte above 127.
func binaryChar(c rune, utf8Mode bool) bool {
	switch {
	case c == '\b' || c == '\t' || c == '\n' || c == '\f' || c == '\r':
		return false
	case c < 0x20 || c == 0x7f:
		return true
	case c >= 0x80 && c < 0xa0:
		return true
	}
	return c >= 0x80 && !utf8Mode
}

// query asks the question text and returns the key of the answer. Before
// the first screen it asks on the line where the cursor is, and after it
// on the last row.
func (p *pager) query(text string) byte {
	if p.initDone {
		p.clearBot()
	}
	p.puts(text)
	c, ok := p.getKey()
	if !ok {
		return 0
	}
	if p.initDone {
		p.lowerLeft()
	} else {
		p.puts("\n")
	}
	return c
}

// slowRead is how long a read of a pipe takes before less reads keys
// while it waits, so that Ctrl-C can stop the wait.
const slowRead = 200 * time.Millisecond

// waitRead waits for the read t of a pipe. A read that takes long can be
// stopped with Ctrl-C, and other keys that come meanwhile wait for their
// turn. The end of the context stops the wait too.
func (p *pager) waitRead(t *readTask) bool {
	select {
	case <-t.task.Done():
		return true
	default:
	}
	sctx, cancel := context.WithCancel(p.ctx)
	slow := applet.Go(func() { _ = p.inv.Sleep(sctx, slowRead) })
	defer func() {
		cancel()
		if err := slow.Wait(); err != nil {
			panic(err)
		}
	}()
	select {
	case <-t.task.Done():
		return true
	case <-slow.Done():
	}
	if p.kb.ended {
		select {
		case <-t.task.Done():
			return true
		case <-p.ctx.Done():
			return false
		}
	}
	// The end of the read ends the wait for a key.
	wctx, wcancel := context.WithCancel(p.ctx)
	watch := applet.Go(func() {
		select {
		case <-t.task.Done():
			wcancel()
		case <-wctx.Done():
		}
	})
	defer func() {
		wcancel()
		if err := watch.Wait(); err != nil {
			panic(err)
		}
	}()
	for range 1 << 30 {
		c, r := p.nextKey(wctx, -1, false)
		switch {
		case r == keyByte && c == interrupt:
			return false
		case r == keyByte:
			p.pending = append(p.pending, c)
		case r == keyEnded:
			select {
			case <-t.task.Done():
				return true
			case <-p.ctx.Done():
				return false
			}
		case r == keyCanceled:
			return p.ctx.Err() == nil
		}
	}
	return false
}

// edit shows the file i of the command line, or says why it cannot.
func (p *pager) edit(i int) {
	if i < 0 || i >= len(p.names) {
		p.message("No such file")
		return
	}
	if i == p.cur && p.help == nil {
		return
	}
	d, err := p.open(i)
	if err != nil {
		p.message(fileError(err))
		return
	}
	p.d.top = p.table[0]
	p.d, p.cur = d, i
	p.switchTo()
}

// switchTo draws the screen of the new current doc.
func (p *pager) switchTo() {
	p.newFile = true
	p.cache.ok = false
	p.squished = false
	p.posClear()
	if len(p.pending) > 0 {
		// A key that ended a message waits. less runs it before it draws
		// the new file.
		p.deferred = true
		return
	}
	p.drawNew()
}

// drawNew draws the screen of a doc that less just switched to.
func (p *pager) drawNew() {
	p.deferred = false
	top := p.d.top
	if top == null {
		top = 0
	}
	p.jumpLoc(top, 1, false)
}

// editNext shows the file n after the current one, or before it when n is
// negative. It returns false when there is no such file. It says why a file
// cannot be opened, and goes on to the next one.
func (p *pager) editNext(n int) bool {
	i := p.cur + n
	for range len(p.names) + 1 {
		if i < 0 || i >= len(p.names) {
			return false
		}
		d, err := p.open(i)
		if err != nil {
			// The file left the list, and less goes on to the next one,
			// after it says why.
			if !errors.Is(err, errDeclined) {
				p.message(fileError(err))
			}
			if n < 0 {
				i--
			}
			continue
		}
		p.d.top = p.table[0]
		p.d, p.cur = d, i
		p.switchTo()
		return true
	}
	return false
}

// showHelp shows the help as a file of its own.
func (p *pager) showHelp() {
	if p.help != nil {
		return
	}
	p.d.top = p.table[0]
	p.help = p.d
	p.d = newDoc("", strings.NewReader(helpText), nil, false)
	p.switchTo()
}

// endHelp goes back from the help to the file that showed before it.
func (p *pager) endHelp() {
	p.d, p.help = p.help, nil
	p.switchTo()
}

// The texts of follow mode.
const waiting = "Waiting for data... (^X or interrupt to abort)"

// follow runs F: it shows the end of the input, and goes on to show what
// comes after it until ^X or Ctrl-C.
func (p *pager) follow() {
	p.lastMark = p.table[0]
	p.jumpForwBuffered()
	for !p.stop {
		p.clearBot()
		p.standout(waiting)
		if !p.flush() {
			return
		}
		c, key, more := p.waitData()
		if p.stop {
			return
		}
		if key && (c == interrupt || c == 0x18) {
			p.clearBot()
			p.bell()
			p.trashed = true
			return
		}
		if more {
			for range 1 << 20 {
				if p.eofDisplayed() || p.stop {
					break
				}
				p.clearBot()
				pos := p.table[p.bottomPlus()]
				if pos == null {
					break
				}
				p.forw(p.rows-1, pos, false, false, 0)
			}
		}
	}
}

// pollInterval is how long follow mode waits before it reads a file again.
const pollInterval = time.Second

// waitData waits for a key or for more input. It returns the key with key
// true, or more true when the input grew.
func (p *pager) waitData() (c byte, key, more bool) {
	d := p.d
	if d.pipe && !d.eof {
		if d.pending == nil {
			d.startRead()
		}
		task := d.pending.task
		select {
		case <-task.Done():
			return 0, false, d.finishRead()
		default:
		}
		// The end of the read ends the wait for a key.
		wctx, wcancel := context.WithCancel(p.ctx)
		watch := applet.Go(func() {
			select {
			case <-task.Done():
				wcancel()
			case <-wctx.Done():
			}
		})
		b, r := p.nextKey(wctx, -1, false)
		wcancel()
		if err := watch.Wait(); err != nil {
			panic(err)
		}
		if r == keyCanceled && p.ctx.Err() == nil {
			return 0, false, d.finishRead()
		}
		if r == keyEnded {
			// The keys ended. The read still ends the wait.
			select {
			case <-task.Done():
				return 0, false, d.finishRead()
			case <-p.ctx.Done():
				r = keyCanceled
			}
		}
		return p.takeKey(b, r)
	}
	// A file can grow after its end, so it is read again.
	n := len(d.data)
	if !d.pipe {
		d.eof = false
		for d.readMore() {
		}
	}
	if len(d.data) > n {
		return 0, false, true
	}
	return p.waitKey(pollInterval)
}

// takeKey takes the result r of a wait for the key b: the key with key
// true, the end of less at the end of the keys or of the context, or
// nothing.
func (p *pager) takeKey(b byte, r int) (c byte, key, more bool) {
	switch r {
	case keyByte:
		return b, true, false
	case keyEnded:
		p.stop, p.res = true, applet.Exit(p.kb.status)
	case keyCanceled:
		p.stop, p.res = true, applet.Canceled(p.ctx)
	}
	return 0, false, false
}

// waitKey waits for a key for at most t, and returns it with key true.
func (p *pager) waitKey(t time.Duration) (c byte, key, more bool) {
	b, r := p.nextKey(p.ctx, t, false)
	return p.takeKey(b, r)
}

// versionText returns the version of the command V.
func versionText(inv *applet.Invocation) string {
	if line := applet.Known(inv.Applet).Line; line != "" {
		return line
	}
	return "hail " + applet.Version() + ", applet less"
}
