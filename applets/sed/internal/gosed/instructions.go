package gosed

import (
	"errors"
	"fmt"
	"io"
	"strings"
)

var fullBuffer = errors.New("FullBuffer")

// writeString writes str to the output. Before it, it writes the end of
// line that the output of the last line of the input left out, if any, as
// GNU sed does.
func writeString(svm *vm, str string) error {
	if svm.missing {
		svm.missing = false
		str = svm.e.nl + str
	}
	return writeRaw(svm, str)
}

// writeRaw writes str to the output, and keeps what does not fit for the
// next Read.
func writeRaw(svm *vm, str string) error {
	var err error
	end := len(svm.output)
	src := str
	srclen := len(src)
	if end < srclen {
		src = src[:end]
		srclen = end
		svm.overflow += str[end:]
		err = fullBuffer
	}
	for i := 0; i < srclen; i++ {
		svm.output[i] = src[i]
	}

	svm.output = svm.output[srclen:]
	return err
}

// writeLine writes the line str, and its end of line unless nl is false.
// Then the next output writes the end of line first.
func writeLine(svm *vm, str string, nl bool) error {
	if nl {
		return writeString(svm, str+svm.e.nl)
	}
	err := writeString(svm, str)
	svm.missing = true
	return err
}

// cmd_newQuit returns the 'q' command: it prints the pattern space unless
// quiet is true, writes the text that 'a' and 'r' queued, and ends with
// the exit status status.
func cmd_newQuit(quiet bool, status int) instruction {
	return func(svm *vm) error {
		if !svm.quit {
			svm.quit, svm.status = true, status
			if !quiet {
				if err := writeLine(svm, svm.pat, svm.patnl); err != nil {
					return err
				}
			}
		}
		if len(svm.appl) > 0 {
			return writeQueued(svm)
		}
		return io.EOF
	}
}

// cmd_newQuitSilent returns the 'Q' command of GNU sed: it ends with the
// exit status status, without printing the pattern space and without the
// text that 'a' and 'r' queued.
func cmd_newQuitSilent(status int) instruction {
	return func(svm *vm) error {
		svm.quit, svm.status = true, status
		svm.appl = nil
		return io.EOF
	}
}

// ---------------------------------------------------
func cmd_swap(svm *vm) error {
	svm.pat, svm.e.hold = svm.e.hold, svm.pat
	svm.ip++
	return nil
}

// ---------------------------------------------------
func cmd_get(svm *vm) error {
	svm.pat = svm.e.hold
	svm.ip++
	return nil
}

// ---------------------------------------------------
func cmd_hold(svm *vm) error {
	svm.e.hold = svm.pat
	svm.ip++
	return nil
}

// ---------------------------------------------------
func cmd_getapp(svm *vm) error {
	svm.pat = svm.pat + svm.e.nl + svm.e.hold
	svm.ip++
	return nil
}

// ---------------------------------------------------
func cmd_holdapp(svm *vm) error {
	svm.e.hold = svm.e.hold + svm.e.nl + svm.pat
	svm.ip++
	return nil
}

// ---------------------------------------------------
// newBranch generates branch instructions with specific
// targets
func cmd_newBranch(target int) instruction {
	return func(svm *vm) error {
		svm.ip = target
		return nil
	}
}

// ---------------------------------------------------
// newChangedBranch generates branch instructions with specific
// targets that only trigger on modified pattern spaces
func cmd_newChangedBranch(target int) instruction {
	return func(svm *vm) error {
		if svm.modified {
			svm.ip = target
			svm.modified = false
		} else {
			svm.ip++
		}
		return nil
	}
}

// cmd_newUnchangedBranch returns the 'T' command of GNU sed: it branches
// to target when no substitution succeeded since the last input line or
// the last 't' or 'T'.
func cmd_newUnchangedBranch(target int) instruction {
	return func(svm *vm) error {
		if svm.modified {
			svm.ip++
			svm.modified = false
		} else {
			svm.ip = target
		}
		return nil
	}
}

// ---------------------------------------------------
func cmd_print(svm *vm) error {
	svm.ip++
	return writeLine(svm, svm.pat, svm.patnl)
}

// ---------------------------------------------------
func cmd_printFirstLine(svm *vm) error {
	svm.ip++

	idx := strings.IndexByte(svm.pat, svm.e.delim)

	if idx == -1 {
		return writeLine(svm, svm.pat, svm.patnl)
	}
	return writeString(svm, svm.pat[:idx+1])
}

// ---------------------------------------------------
func cmd_deleteFirstLine(svm *vm) (err error) {
	idx := strings.IndexByte(svm.pat, svm.e.delim)

	if idx == -1 {
		svm.pat = ""
		svm.ip = 0 // go back and fillNext
	} else {
		svm.pat = svm.pat[idx+1:]
		svm.ip = 1 // restart, but skip filling
	}

	return nil
}

// ---------------------------------------------------
func cmd_lineno(svm *vm) error {
	svm.ip++
	var lineno = fmt.Sprintf("%d%s", svm.lineno, svm.e.nl)
	return writeString(svm, lineno)
}

// writeQueued writes the first text that 'a' or 'r' queued, and drops it.
// The file of 'r' is read now, and a file that cannot be read gives
// nothing, as in GNU sed.
func writeQueued(svm *vm) error {
	q := svm.appl[0]
	svm.appl = svm.appl[1:]
	if len(svm.appl) == 0 {
		svm.appl = nil
	}
	if !q.file {
		return writeString(svm, q.text)
	}
	if svm.e.files == nil {
		return nil
	}
	b, err := svm.e.files.ReadFile(q.text)
	if errors.Is(err, ErrRead) {
		return err
	}
	if err != nil || len(b) == 0 {
		return nil
	}
	return writeString(svm, string(b))
}

// ---------------------------------------------------
func cmd_fillNext(svm *vm) error {
	var err error

	// first, put out any stored-up 'a\'ppended text:
	for len(svm.appl) > 0 {
		if err = writeQueued(svm); err != nil {
			return err // ok, since IP unchanged
		}
	}

	// just return if we're at EOF
	if svm.lastl {
		return io.EOF
	}

	// otherwise, copy nxtl to the pattern space and
	// refill.
	svm.ip++

	svm.pat, svm.patnl = svm.nxtl, svm.nxtnl
	svm.curOff = svm.nxtOff
	svm.lineno++
	svm.modified = false

	line, err := svm.input.ReadString(svm.e.delim)
	svm.nxtOff = svm.readOff
	svm.readOff += int64(len(line))
	svm.nxtnl = strings.HasSuffix(line, svm.e.nl)
	svm.nxtl = strings.TrimSuffix(line, svm.e.nl)

	if err == io.EOF {
		if len(line) == 0 {
			svm.lastl = true
		}
		err = nil
	}

	return err
}

// cmd_newFillNextAppend returns the 'N' command. On the last line it
// prints the pattern space unless quiet is true, and ends, as GNU sed does.
func cmd_newFillNextAppend(quiet bool) instruction {
	return func(svm *vm) error {
		if svm.lastl {
			if svm.e.debug {
				endCycle(svm)
			}
			// the last instruction branches to the start, which ends
			svm.ip = len(svm.ins) - 1
			if quiet {
				return nil
			}
			return writeLine(svm, svm.pat, svm.patnl)
		}
		var lines = make([]string, 2)
		lines[0] = svm.pat
		err := cmd_fillNext(svm) // usually increments ip for us...
		if err == nil {
			lines[1] = svm.pat
			svm.pat = strings.Join(lines, svm.e.nl)
		}
		return err
	}
}

// --------------------------------------------------

type cmd_simplecond struct {
	cond     condition // the condition to check
	metloc   int       // where to jump if the condition is met
	unmetloc int       // where to jump if the condition is not met
}

func (c *cmd_simplecond) run(svm *vm) error {
	if c.cond.isMet(svm) {
		svm.ip = c.metloc
	} else {
		svm.ip = c.unmetloc
	}
	return svm.fault
}

// --------------------------------------------------
type cmd_twocond struct {
	start    condition // the condition that begines the block
	end      condition // the condition that ends the block
	metloc   int       // where to jump if the condition is met
	unmetloc int       // where to jump if the condition is not met
	isOn     bool      // are we active already?
	offFrom  int       // if we saw the end condition, what line was it on?
	from     int       // the line that started the range
	ended    bool      // did a range end before?
	zero     bool      // is the range 0,/RE/, which is on before line 1?
}

// newTwoCond returns a range from c1 to c2, which the engine e starts
// again at each input.
func newTwoCond(e *Engine, c1 condition, c2 condition, metloc int, unmetloc int) *cmd_twocond {
	c := &cmd_twocond{start: c1, end: c2, metloc: metloc, unmetloc: unmetloc, zero: isLineZero(c1)}
	c.reset()
	e.ranges = append(e.ranges, c)
	return c
}

// reset starts the range again, before the first line of an input. A
// range 0,/RE/ is on, so that RE can end it at line 1.
func (c *cmd_twocond) reset() {
	c.isOn, c.offFrom, c.from, c.ended = c.zero, 0, 0, false
}

// isLastLine is here to support multi-line "c\" commands.
// The command needs to know when it's the end of the
// section so it can do the replacement.
func (c *cmd_twocond) isLastLine(svm *vm) bool {
	return c.isOn && (c.offFrom == svm.lineno)
}

// run runs the range, and gives the error of an address that has no
// expression to match.
func (c *cmd_twocond) run(svm *vm) error {
	c.step(svm)
	return svm.fault
}

// step moves the range to the line of the pattern space.
func (c *cmd_twocond) step(svm *vm) {
	if c.isOn && (c.offFrom > 0) && (c.offFrom < svm.lineno) {
		c.isOn = false
		c.offFrom = 0
		c.ended = true
	}

	if !c.isOn {
		if c.start.isMet(svm) || c.passedStart(svm) {
			svm.ip = c.metloc
			c.isOn, c.from = true, svm.lineno
			// a line number ends the range on its first line too
			if e, ok := c.end.(rangeEnd); ok {
				if end, _ := e.endsRange(svm, c.from); end {
					c.offFrom = svm.lineno
				}
			}
		} else {
			svm.ip = c.unmetloc
		}
		return
	}
	e, ok := c.end.(rangeEnd)
	if !ok {
		if c.end.isMet(svm) {
			c.offFrom = svm.lineno
		}
		svm.ip = c.metloc
		return
	}
	end, past := e.endsRange(svm, c.from)
	if past {
		// N read past the line that ends the range, so the range ended
		// before this line
		c.isOn, c.offFrom, c.ended = false, 0, true
		svm.ip = c.unmetloc
		return
	}
	if end {
		c.offFrom = svm.lineno
	}
	svm.ip = c.metloc
}

// passedStart reports whether N read past the line number that starts the
// range, before the range ever started. GNU sed then starts the range at
// this line, unless the range ends at a line number before it.
func (c *cmd_twocond) passedStart(svm *vm) bool {
	n, ok := c.start.(numbercond)
	if !ok || c.ended || svm.lineno <= int(n) {
		return false
	}
	switch end := c.end.(type) {
	case numbercond:
		return svm.lineno <= int(end)
	case stepcond:
		return end.step > 0 || svm.lineno <= end.first
	}
	return true
}

// --------------------------------------------------
func cmd_newChanger(text string, guard *cmd_twocond) instruction {
	return func(svm *vm) error {
		svm.ip = 0 // go to the the next cycle

		var err error
		if (guard == nil) || guard.isLastLine(svm) {
			err = writeString(svm, text)
		}
		return err
	}
}

// --------------------------------------------------
func cmd_newAppender(text string) instruction {
	return func(svm *vm) error {
		svm.ip++
		svm.appl = append(svm.appl, queued{text: text})
		return nil
	}
}

// --------------------------------------------------
func cmd_newInserter(text string) instruction {
	return func(svm *vm) error {
		svm.ip++
		return writeString(svm, text)
	}
}

// --------------------------------------------------
// The 'r' command queues the file name, as 'a\' queues its
// text. The file is read when the queue is written.
func cmd_newReader(filename string) instruction {
	return func(svm *vm) error {
		svm.ip++
		svm.appl = append(svm.appl, queued{text: filename, file: true})
		return nil
	}
}

// --------------------------------------------------
// The 'w' command writes the pattern space to the
// named file, which opens once, empty, when the program
// compiles, as in GNU sed. /dev/stdout is the output.
// cmd_newWriter returns the 'w' command, or the 'W' command of GNU sed
// when first is true, which writes the first line of the pattern space.
func cmd_newWriter(e *Engine, filename string, first bool) (instruction, error) {
	// line returns the text to write, and whether it ends with a newline
	line := func(svm *vm) (string, bool) {
		if first {
			if i := strings.IndexByte(svm.pat, svm.e.delim); i >= 0 {
				return svm.pat[:i], true
			}
		}
		return svm.pat, svm.patnl
	}
	if filename == "/dev/stdout" {
		return func(svm *vm) error {
			svm.ip++
			text, nl := line(svm)
			return writeLine(svm, text, nl)
		}, nil
	}
	w, ok := e.writers[filename]
	if !ok {
		if e.files == nil {
			return nil, &FileError{Name: filename, Err: errors.ErrUnsupported}
		}
		var err error
		if w, err = e.files.Create(filename); err != nil {
			return nil, &FileError{Name: filename, Err: err}
		}
		e.writers[filename] = w
	}
	return func(svm *vm) error {
		svm.ip++
		text, nl := line(svm)
		if nl {
			text += svm.e.nl
		}
		_, err := io.WriteString(w, text)
		return err
	}, nil
}

// cmd_newLineReader returns the 'R' command of GNU sed: it queues the next
// line of the file filename, as 'a' queues its text. Every 'R' of one file
// reads from one place in it. The engine reads the file through [Files]
// the first time an 'R' runs. A file that does not open, or that has no
// line left, gives nothing, as in GNU sed.
func cmd_newLineReader(filename string) instruction {
	return func(svm *vm) error {
		svm.ip++
		rest, ok := svm.e.lines[filename]
		if !ok {
			if svm.e.files != nil {
				b, err := svm.e.files.ReadFile(filename)
				if errors.Is(err, ErrRead) {
					return err
				}
				if err == nil {
					rest = string(b)
				}
			}
		}
		line := rest
		if i := strings.IndexByte(rest, svm.e.delim); i >= 0 {
			line = rest[:i+1]
		}
		svm.e.lines[filename] = rest[len(line):]
		if line != "" {
			svm.appl = append(svm.appl, queued{text: line})
		}
		return nil
	}
}

// errSubprocess is the error of e when its command does not run. GNU sed
// gives the same message.
var errSubprocess = errors.New("error in subprocess")

// cmd_newExec returns the 'e' command of GNU sed. With a command, it runs
// the command and writes what the command writes, at once. Without one,
// it runs the pattern space as a command, and puts what the command
// writes, without its last end of line, in the pattern space.
func cmd_newExec(command string) instruction {
	return func(svm *vm) error {
		if command == "" {
			if err := execPattern(svm); err != nil {
				return err
			}
			svm.ip++
			return nil
		}
		if svm.e.run == nil {
			return errSubprocess
		}
		out, err := svm.e.run(command)
		if err != nil {
			return err
		}
		svm.ip++
		if len(out) == 0 {
			return nil
		}
		return writeString(svm, string(out))
	}
}

// execPattern runs the pattern space as a command, for e and the flag e of
// s, and puts what the command writes, without its last end of line, in
// the pattern space.
func execPattern(svm *vm) error {
	if svm.e.run == nil {
		return errSubprocess
	}
	out, err := svm.e.run(svm.pat)
	if err != nil {
		return err
	}
	svm.pat = strings.TrimSuffix(string(out), svm.e.nl)
	return nil
}

// cmd_fileName is the 'F' command of GNU sed: it writes the name of the
// file of the line of the pattern space, or "-" for the standard input.
func cmd_fileName(svm *vm) error {
	svm.ip++
	name := "-"
	if svm.namer != nil {
		name = svm.namer.FileName(svm.curOff)
	}
	return writeString(svm, name+svm.e.nl)
}

// cmd_newList returns the 'l' command of GNU sed: it writes the pattern
// space with each character that does not print as an escape, in lines of
// the length width, or of the length of [Options] when width is -1.
func cmd_newList(width int) instruction {
	return func(svm *vm) error {
		svm.ip++
		w := width
		if w < 0 {
			w = svm.e.lineLen
		}
		return writeString(svm, listText(svm.pat, w, svm.e.nl))
	}
}

// listText returns the text of l for the pattern space pat and the length
// width, as GNU sed writes it. Each byte that is not a printable ASCII
// character is an escape, as \t or \303, even in a UTF-8 locale. A line
// ends with a backslash before the next escape would make it width bytes
// or longer, and the text ends with $. A width of 0 or less does not wrap
// the lines. nl ends each line of the text.
func listText(pat string, width int, nl string) string {
	var b strings.Builder
	n := 0
	for i := 0; i < len(pat); i++ {
		c := pat[i]
		var esc string
		switch c {
		case '\\':
			esc = `\\`
		case '\a':
			esc = `\a`
		case '\b':
			esc = `\b`
		case '\f':
			esc = `\f`
		case '\n':
			esc = `\n`
		case '\r':
			esc = `\r`
		case '\t':
			esc = `\t`
		case '\v':
			esc = `\v`
		default:
			if c < ' ' || c > '~' {
				esc = fmt.Sprintf("\\%03o", c)
			} else {
				esc = string(c)
			}
		}
		if width > 0 && n+len(esc) > width-1 {
			b.WriteString("\\" + nl)
			n = 0
		}
		b.WriteString(esc)
		n += len(esc)
	}
	b.WriteString("$" + nl)
	return b.String()
}

// cmd_zap is the 'z' command of GNU sed: it empties the pattern space.
func cmd_zap(svm *vm) error {
	svm.pat = ""
	svm.ip++
	return nil
}

// FileError is the error of a file of w that does not open.
type FileError struct {
	Name string
	Err  error
}

func (e *FileError) Error() string {
	return "couldn't open file " + e.Name + ": " + e.Err.Error()
}

func (e *FileError) Unwrap() error {
	return e.Err
}
