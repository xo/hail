package interp

// This file follows read.rs of brush-builtins: read, which reads a line
// from a descriptor and splits it into fields on the characters of IFS.
//
// read takes one byte at a time from the descriptor, so that it never
// takes input past the delimiter, which the next command reads, as in
// bash. -e reads a line with the line editor of an interactive shell, when
// the shell has one and the input is its terminal (Shell.SetLineEditor).
// The line in the editor starts with the text of -i. Otherwise read -e
// reads as read does, and -i does nothing. -s turns off the echo of a
// terminal, which hail does not do yet.

import (
	"errors"
	"io"
	"math"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/xo/hail/expand"
	"github.com/xo/hail/pattern"
)

// readUsage is the usage of read.
const readUsage = "read [-Eers] [-a array] [-d delim] [-i text] [-n nchars] [-N nchars] [-p prompt] [-t timeout] [-u fd] [name ...]"

// readOpts holds the options of one call of read.
type readOpts struct {
	raw     bool
	array   string
	delim   int
	nchars  int
	exact   bool
	prompt  string
	timeout time.Duration
	timed   bool
	fd      int
	// edit is -e: read with the line editor. text is -i: the text that
	// the line starts with in the editor.
	edit bool
	text string
}

// builtinRead is read.
func builtinRead(s *Shell, args []string) (int, error) {
	items, names, oe := parseOpts(args[1:], "Eera:d:i:n:N:p:st:u:")
	if oe != nil {
		return s.optFailed("read", oe, readUsage), nil
	}
	o := readOpts{delim: '\n', nchars: -1}
	for _, it := range items {
		switch it.c {
		case 'r':
			o.raw = true
		case 'e':
			o.edit = true
		case 'i':
			o.text = it.arg
		case 'a':
			o.array = it.arg
		case 'd':
			o.delim = 0
			if it.arg != "" {
				o.delim = int(it.arg[0])
			}
		case 'n', 'N':
			n, ok := parseNumber(it.arg)
			if !ok || n < 0 || n > math.MaxInt32 {
				s.errorf("read: %s: invalid number", it.arg)
				return 1, nil
			}
			o.nchars, o.exact = int(n), it.c == 'N'
		case 'p':
			o.prompt = it.arg
		case 't':
			d, ok := parseTimeout(it.arg)
			if !ok {
				s.errorf("read: %s: invalid timeout specification", it.arg)
				return 1, nil
			}
			o.timeout, o.timed = d, true
		case 'u':
			n, ok := parseNumber(it.arg)
			if !ok || n < 0 || n > math.MaxInt32 {
				s.errorf("read: %s: invalid file descriptor specification", it.arg)
				return 1, nil
			}
			if s.files.get(int(n)) == nil {
				s.errorf("read: %s: invalid file descriptor: Bad file descriptor", it.arg)
				return 1, nil
			}
			o.fd = int(n)
		}
	}
	if o.array != "" && !validName(o.array) {
		s.errorf("read: `%s': not a valid identifier", o.array)
		return 1, nil
	}
	in, err := s.files.reader(o.fd)
	if err != nil {
		s.errorf("read: %d: invalid file descriptor: Bad file descriptor", o.fd)
		return 1, nil
	}
	f := s.files.get(o.fd).f
	if o.edit && s.lineEditor != nil && f != nil && isTerminal(f) && !o.timed && o.nchars < 0 {
		// The line editor writes the prompt, and gives the line without
		// its new line. bash uses the text of -i only here.
		line, err := s.lineEditor(o.prompt, o.text)
		if err != nil {
			_, _ = s.readAssign(o, names, nil, nil)
			return 1, nil
		}
		o.delim = '\n'
		text, escaped, _ := s.readInput(&byteReader{r: strings.NewReader(line + "\n")}, o)
		return s.readAssign(o, names, text, escaped)
	}
	if o.prompt != "" && f != nil && isTerminal(f) {
		_, _ = io.WriteString(s.files.writer(2), o.prompt)
	}
	if o.timed && o.timeout == 0 {
		return boolStatus(inputReady(in, f)), nil
	}
	if o.nchars == 0 {
		return s.readAssign(o, names, nil, nil)
	}
	r := &byteReader{r: in, f: f}
	if o.timed {
		r.deadline = time.Now().Add(o.timeout)
		r.timed = true
	}
	stop := r.watchSignals(s)
	text, escaped, status := s.readInput(r, o)
	stop()
	if r.err != nil {
		return status, r.err
	}
	if r.status != 0 && r.status != 128+14 {
		// A signal stopped the read: the variables stay as they were.
		return status, nil
	}
	if st, err := s.readAssign(o, names, text, escaped); st != 0 || err != nil {
		return st, err
	}
	return status, nil
}

// parseTimeout reads the timeout of read -t: a decimal number of seconds,
// with an optional fraction. A number too large to hold waits without
// end.
func parseTimeout(arg string) (time.Duration, bool) {
	whole, frac, _ := strings.Cut(arg, ".")
	if !digits(whole) || !digits(frac) {
		return 0, false
	}
	var d time.Duration
	if whole != "" {
		n, err := strconv.ParseInt(whole, 10, 64)
		if err != nil || n > math.MaxInt64/int64(time.Second) {
			return math.MaxInt64, true
		}
		d = time.Duration(n) * time.Second
	}
	if frac != "" {
		if len(frac) > 9 {
			frac = frac[:9]
		}
		n, _ := strconv.Atoi(frac + strings.Repeat("0", 9-len(frac)))
		d += time.Duration(n)
	}
	return d, true
}

// inputReady reports whether in has input to read now, for read -t 0.
func inputReady(in io.Reader, f *os.File) bool {
	if f != nil {
		return waitReadable(f, 0)
	}
	if lr, ok := in.(interface{ Len() int }); ok {
		if n := lr.Len(); n >= 0 {
			return n > 0
		}
	}
	return true
}

// byteReader reads one byte at a time, and can put one byte back.
type byteReader struct {
	r        io.Reader
	f        *os.File
	buf      [1]byte
	back     int
	hasBack  bool
	deadline time.Time
	timed    bool
	// timedOut is true after the time of read -t passed.
	timedOut bool

	// s is the shell that reads, when a signal can stop the read, and w
	// the waker that the signals of s wake. status is the status that a
	// signal gave the read, and err the error of a trap that ran during it.
	s      *Shell
	w      *waker
	status int
	err    error
	// borrowed is true while the read holds the terminal that a job of
	// the foreground holds otherwise.
	borrowed bool
	// atPrompt is true for the read of a command at the prompt
	// (Shell.ReadCommandLine), which a trap never stops.
	atPrompt bool
}

// watchSignals makes a signal that reaches the shell s stop or interrupt
// the reads of b from a file that can block, such as a pipe or a terminal.
// It returns the function that ends this.
func (b *byteReader) watchSignals(s *Shell) func() {
	if b.f == nil || s.fam.hub == nil && !s.opts.interactive {
		return func() {}
	}
	if info, err := b.f.Stat(); err != nil || info.Mode().IsRegular() {
		return func() {}
	}
	w, err := newWaker()
	if err != nil {
		return func() {}
	}
	b.s, b.w = s, w
	s.pending.addWaker(w)
	s.fam.top.addWaker(w)
	return func() {
		s.pending.removeWaker(w)
		s.fam.top.removeWaker(w)
		w.close()
		if b.borrowed {
			s.giveTerminal(s.job.pgid)
		}
	}
}

// borrow takes the terminal for a read of a subshell of a job of the
// foreground, whose process group holds the terminal: the subshell runs in
// hail, in the group of hail, and a read from the background fails. The
// terminal goes back to the job when the read ends. It reports whether the
// read can try again.
func (b *byteReader) borrow() bool {
	s := b.s
	if b.borrowed || s == nil || s.job == nil || s.job.kind != jobForeground || s.job.pgid == 0 || !IsTerminal(b.f) {
		return false
	}
	b.borrowed = true
	s.takeTerminal()
	return true
}

// signaled acts on the signals that woke a read. It returns false when the
// read stops: a signal ends the shell, Ctrl-C abandons the command, or, in
// POSIX mode, a trapped signal stops the read. Otherwise the traps run,
// and the read goes on.
func (b *byteReader) signaled() bool {
	s := b.s
	if st := s.checkSignals(); st != 0 {
		b.status = st
		return false
	}
	if t := s.traps[sigINT]; b.atPrompt && t != nil && !t.inherited {
		// At the prompt, Ctrl-C runs its trap, or does nothing when the
		// shell ignores it, and the read goes on, as in bash.
		s.fam.interrupted.Store(false)
	}
	if s.fam.interrupted.Load() && (s.job == nil || s.job.kind == jobForeground) {
		if s.opts.interactive && IsTerminal(b.f) {
			// Ctrl-C ends the line on the screen, as in bash.
			_, _ = io.WriteString(s.files.writer(2), "\n")
		}
		s.fam.dropInterrupt()
		b.status = 130
		return false
	}
	for _, n := range s.pending.peek() {
		if !b.atPrompt && s.opts.on("posix") && s.interrupts(n) {
			b.status = 128 + n
			return false
		}
	}
	if err := s.runPending(); err != nil {
		b.err, b.status = err, 1
		return false
	}
	return true
}

// readByte returns the next byte, or false at the end of the input, after
// the timeout, or when a signal stops the read.
func (b *byteReader) readByte() (byte, bool) {
	if b.hasBack {
		b.hasBack = false
		return byte(b.back), true
	}
	for b.w != nil {
		d := time.Duration(-1)
		if b.timed {
			if d = time.Until(b.deadline); d < 0 {
				b.timedOut = true
				return 0, false
			}
		}
		ready, woken := pollInput(b.f, d, b.w)
		if woken && !b.signaled() {
			return 0, false
		}
		if ready {
			break
		}
		if !woken {
			b.timedOut = true
			return 0, false
		}
	}
	if b.timed && b.f != nil && b.w == nil {
		left := time.Until(b.deadline)
		if left < 0 || !waitReadable(b.f, left) {
			b.timedOut = true
			return 0, false
		}
	}
	for {
		n, err := b.r.Read(b.buf[:])
		if n > 0 {
			return b.buf[0], true
		}
		if errors.Is(err, syscall.EIO) && b.borrow() {
			continue
		}
		if err != nil {
			return 0, false
		}
	}
}

// unread puts the byte c back, for the next readByte.
func (b *byteReader) unread(c byte) {
	b.back, b.hasBack = int(c), true
}

// readInput reads the input of read up to the delimiter. Without -r, a
// backslash escapes the byte after it, which no field splitting splits,
// and a backslash and a new line join two lines. It returns the text, a
// flag for each byte that an escape protects, and the status: 0 after the
// delimiter, 1 at the end of the input, and 142 after the timeout.
func (s *Shell) readInput(r *byteReader, o readOpts) ([]byte, []bool, int) {
	var text []byte
	var escaped []bool
	utf8Chars := s.utf8Locale()
	big5Chars := !utf8Chars && s.big5Locale()
	count := 0
	pass := false
	for {
		c, ok := r.readByte()
		if !ok {
			switch {
			case r.timedOut:
				return text, escaped, 128 + 14
			case r.status != 0:
				return text, escaped, r.status
			}
			return text, escaped, 1
		}
		if pass {
			pass = false
			if c == '\n' || c == 0 {
				// A backslash before a NUL byte drops both, as before a
				// new line.
				continue
			}
			text, escaped = append(text, c), append(escaped, true)
		} else {
			if !o.raw && c == '\\' {
				pass = true
				continue
			}
			if !o.exact && int(c) == o.delim {
				return text, escaped, 0
			}
			if c == 0 {
				// bash drops a NUL byte that is not the delimiter, and
				// does not count it as a character.
				continue
			}
			text, escaped = append(text, c), append(escaped, false)
		}
		if utf8Chars && c >= 0xc2 && c <= 0xf4 {
			// A character of UTF-8 counts once, with all of its bytes. A
			// byte that cannot start one is a character by itself.
			need := 1
			switch {
			case c >= 0xf0:
				need = 3
			case c >= 0xe0:
				need = 2
			}
			for range need {
				d, ok := r.readByte()
				if !ok {
					break
				}
				if d&0xc0 != 0x80 {
					r.unread(d)
					break
				}
				text, escaped = append(text, d), append(escaped, escaped[len(escaped)-1])
			}
		}
		if big5Chars && c >= 0xa1 && c <= 0xf9 {
			// A character of Big5 counts once, with its trail byte, which
			// can be a backslash that escapes nothing.
			if d, ok := r.readByte(); ok {
				if _, size := pattern.DecodeRune(string([]byte{c, d}), pattern.Big5); size == 2 {
					text, escaped = append(text, d), append(escaped, escaped[len(escaped)-1])
				} else {
					r.unread(d)
				}
			}
		}
		count++
		if o.nchars > 0 && count >= o.nchars {
			return text, escaped, 0
		}
	}
}

// utf8Locale reports whether the locale of the shell uses UTF-8, as
// LC_ALL, LC_CTYPE and LANG name it, in that order.
func (s *Shell) utf8Locale() bool {
	for _, name := range []string{"LC_ALL", "LC_CTYPE", "LANG"} {
		if v, ok := s.vars.get(name); ok && v != "" {
			v = strings.ToLower(v)
			return strings.Contains(v, "utf-8") || strings.Contains(v, "utf8")
		}
	}
	return false
}

// readAssign assigns the text that read read: to REPLY with no name, to
// the elements of an array with -a, or to the names, one field each and
// the rest of the line to the last one. The status is 1 when an
// assignment fails.
func (s *Shell) readAssign(o readOpts, names []string, text []byte, escaped []bool) (int, error) {
	ifs := expand.DefaultIFS
	if v, ok := s.vars.get("IFS"); ok {
		ifs = v
	}
	if o.exact {
		// read -N splits no field.
		ifs = ""
	}
	if o.array != "" {
		fields := splitRead(text, escaped, ifs, s.charMode())
		if !s.arrayRef(o.array) {
			return 1, nil
		}
		v := s.vars.declare(o.array)
		if v.readonly {
			s.errorf("%s: readonly variable", o.array)
			return 1, nil
		}
		if v.kind == expand.Associative {
			s.errorf("read: %s: not an indexed array", o.array)
			return 1, nil
		}
		values := make([]arrayValue, len(fields))
		for i, f := range fields {
			values[i] = arrayValue{value: f}
		}
		v.kind, v.set, v.value = expand.Scalar, false, ""
		if err := s.setArray(v, o.array, values, false); err != nil {
			return s.assignFailed(err)
		}
		return 0, nil
	}
	if len(names) == 0 {
		if err := s.assignVar("REPLY", string(text), false); err != nil {
			return readFailed(s.assignFailed(err))
		}
		return 0, nil
	}
	rest := readText{text: text, escaped: escaped, chars: s.charMode()}
	for i, name := range names {
		if !s.validTarget(name) {
			s.errorf("read: `%s': not a valid identifier", name)
			return 1, nil
		}
		var value string
		if i == len(names)-1 {
			value = rest.last(ifs)
		} else {
			value = rest.word(ifs)
		}
		if err := s.assignVar(name, value, false); err != nil {
			if i == len(names)-1 {
				return s.assignFailed(err)
			}
			return readFailed(s.assignFailed(err))
		}
	}
	return 0, nil
}

// readFailed turns the status 1 of an assignment that failed into 2, as
// bash fails when it cannot assign REPLY or a name before the last one.
// The last name and the array of -a fail with status 1.
func readFailed(status int, err error) (int, error) {
	if err == nil && status == 1 {
		return 2, nil
	}
	return status, err
}

// readText is the rest of the input of read, as its fields are taken.
type readText struct {
	text    []byte
	escaped []bool
	// chars is the mode of the characters of the locale, or 0 for bytes.
	chars pattern.Mode
}

// size returns the length of the character at i: one byte, or a
// character of the locale.
func (t *readText) size(i int) int {
	if t.chars == 0 || t.text[i] < 0x80 {
		return 1
	}
	_, size := pattern.DecodeRune(string(t.text[i:min(i+4, len(t.text))]), t.chars)
	return size
}

// isIFS reports whether the character at i is a character of ifs that
// splits.
func (t *readText) isIFS(i int, ifs string) bool {
	if t.escaped[i] {
		return false
	}
	size := t.size(i)
	if size == 1 {
		return strings.IndexByte(ifs, t.text[i]) >= 0
	}
	ch := string(t.text[i : i+size])
	for j := 0; j < len(ifs); {
		n := 1
		if ifs[j] >= 0x80 {
			_, n = pattern.DecodeRune(ifs[j:], t.chars)
		}
		if ifs[j:j+n] == ch {
			return true
		}
		j += n
	}
	return false
}

// isIFSSpace reports whether the byte at i is white space of ifs.
func (t *readText) isIFSSpace(i int, ifs string) bool {
	return t.isIFS(i, ifs) && isIFSWhite(t.text[i])
}

// isIFSWhite reports whether c is white space, as IFS treats it.
func isIFSWhite(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n'
}

// isSpace reports whether c is white space for isspace of C: a blank, a
// new line, or \v, \f or \r.
func isSpace(c byte) bool {
	return isIFSWhite(c) || c == '\v' || c == '\f' || c == '\r'
}

// ifsWhite returns the test of white space that splits a field of read,
// as get_word_from_string of bash has it: a blank or a new line when ifs
// is " \t\n", and any white space of isspace otherwise.
func ifsWhite(ifs string) func(byte) bool {
	if ifs == " \t\n" {
		return isIFSWhite
	}
	return isSpace
}

// skipSpace drops the white space of ifs at the start.
func (t *readText) skipSpace(ifs string) {
	i := 0
	for i < len(t.text) && t.isIFSSpace(i, ifs) {
		i += t.size(i)
	}
	t.text, t.escaped = t.text[i:], t.escaped[i:]
}

// word takes the next field, and the delimiter after it: white space of
// ifs, or one other character of ifs with white space around it, as
// get_word_from_string of bash does.
func (t *readText) word(ifs string) string {
	white := ifsWhite(ifs)
	i := 0
	for i < len(t.text) && t.isIFS(i, ifs) && white(t.text[i]) {
		i += t.size(i)
	}
	t.text, t.escaped = t.text[i:], t.escaped[i:]
	i = 0
	for i < len(t.text) && !t.isIFS(i, ifs) {
		i += t.size(i)
	}
	w := string(t.text[:i])
	whiteSep := i < len(t.text) && white(t.text[i])
	if i < len(t.text) {
		i += t.size(i)
	}
	for i < len(t.text) && t.isIFSSpace(i, ifs) {
		i += t.size(i)
	}
	if i < len(t.text) && whiteSep && t.isIFS(i, ifs) && !white(t.text[i]) {
		i += t.size(i)
		for i < len(t.text) && t.isIFS(i, ifs) && white(t.text[i]) {
			i += t.size(i)
		}
	}
	t.text, t.escaped = t.text[i:], t.escaped[i:]
	return w
}

// last takes the rest of the text, for the last name. When the rest is
// one field and its delimiter, it is the field. Otherwise it is the rest,
// without the white space of ifs at its ends. Escaped white space at the
// end goes too, as strip_trailing_ifs_whitespace of bash drops it, and so
// does any white space of isspace in ifs.
func (t *readText) last(ifs string) string {
	t.skipSpace(ifs)
	whole := *t
	w := t.word(ifs)
	if len(t.text) == 0 {
		return w
	}
	end := len(whole.text)
	for end > 0 {
		c := whole.text[end-1]
		if !(whole.isIFS(end-1, ifs) && isSpace(c) || whole.escaped[end-1] && isIFSWhite(c)) {
			break
		}
		end--
	}
	return string(whole.text[:end])
}

// splitRead splits the text of read -a into fields on the characters of
// ifs, as field splitting does. A byte that an escape protects never
// splits.
func splitRead(text []byte, escaped []bool, ifs string, chars pattern.Mode) []string {
	t := readText{text: text, escaped: escaped, chars: chars}
	var fields []string
	t.skipSpace(ifs)
	for len(t.text) > 0 {
		fields = append(fields, t.word(ifs))
	}
	return fields
}
