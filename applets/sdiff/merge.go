package sdiff

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"math"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/diff"
	"github.com/xo/hail/vfs"
)

// help is the list of commands that sdiff writes to the standard error
// after a command that it does not know.
const help = "ed:\tEdit then use both versions, each decorated with a header.\n" +
	"eb:\tEdit then use both versions.\n" +
	"el or e1:\tEdit then use the left version.\n" +
	"er or e2:\tEdit then use the right version.\n" +
	"e:\tDiscard both versions then edit a new one.\n" +
	"l or 1:\tUse the left version.\n" +
	"r or 2:\tUse the right version.\n" +
	"s:\tSilently include common lines.\n" +
	"v:\tVerbosely include common lines.\n" +
	"q:\tQuit.\n"

// headerMax is the length of the longest line of control that GNU sdiff
// reads from diff, such as "c1,2" or a message. A longer line ends the
// merge with the status 2 and no message.
const headerMax = 255

// eof is the byte that getc returns at the end of the input, as getchar
// returns EOF.
const eof = -1

// errQuit ends the merge with the status 2 and no message, after the
// command q, the end of the input, or a line of diff that is too long.
var errQuit = errors.New("quit")

// errReported ends the merge with the status 2 after a message that was
// written already.
var errReported = errors.New("reported")

// fatal is an error that ends the merge with a message and the status 2.
type fatal struct{ msg string }

func (f *fatal) Error() string { return f.msg }

// stdoutError is an error of a write to the standard output.
type stdoutError struct{ err error }

func (e *stdoutError) Error() string { return e.err.Error() }

// merger runs the interactive merge of -o.
type merger struct {
	ctx context.Context
	inv *applet.Invocation
	// diff is the output of diff --sdiff-merge-assist, and left and right
	// the two files.
	diff, left, right *lines
	lname, rname      string
	// stdout is the standard output, and out the file of -o.
	stdout, out *bufio.Writer
	// in reads the commands from the standard input. eof is true after
	// its end, which stays, as the end of a FILE of stdio stays.
	in    *bufio.Reader
	atEOF bool
	// suppress is true while the lines that do not change stay off the
	// standard output, after -s or the command s.
	suppress bool
	// editor is the program of the commands that start with e, and tmp
	// the name of the file that it edits, or "" before the first edit.
	editor, tmp string
	// tmpDone is the done of [applet.Invocation.OpenUnfinished] for tmp.
	tmpDone func()
}

// liveInput reads the standard input of inv as it is at each read. A
// runner can wrap that input to share it with a program (D48), and the
// commands after the program come through the wrapper.
type liveInput struct{ inv *applet.Invocation }

func (l liveInput) Read(p []byte) (int, error) {
	return l.inv.Stdin.Read(p)
}

// merge merges the files a and b into the file of -o, and asks the user
// at each change, as GNU sdiff does.
func merge(ctx context.Context, inv *applet.Invocation, o *options, a, b string) applet.Result {
	leftDir, rightDir := isDir(inv, a), isDir(inv, b)
	if leftDir && rightDir {
		inv.Errorf("both files to be compared are directories")
		return applet.Exit(2)
	}
	if a == "-" || b == "-" {
		inv.Errorf("cannot interactively merge standard input")
		return applet.Exit(2)
	}
	lname, rname := expand(a, leftDir, b), expand(b, rightDir, a)
	left, err := inv.Open(lname)
	if err != nil {
		inv.Error(err)
		return applet.Exit(2)
	}
	defer left.Close()
	right, err := inv.Open(rname)
	if err != nil {
		inv.Error(err)
		return applet.Exit(2)
	}
	defer right.Close()
	outFile, err := inv.OpenFile(o.output, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_TRUNC, 0o666)
	if err != nil {
		inv.Error(err)
		return applet.Exit(2)
	}
	var diffOut bytes.Buffer
	args := slices.Concat(o.diffArgs, []string{"--sdiff-merge-assist", "--", a, b})
	res, derr := o.compare(ctx, inv, args, &diffOut)
	editor, ok := inv.Env.Lookup("EDITOR")
	if !ok {
		editor = editorName
	}
	m := &merger{
		ctx: ctx, inv: inv,
		diff:  newLines(&diffOut),
		left:  newLines(left),
		right: newLines(right),
		lname: lname, rname: rname,
		stdout:   bufio.NewWriter(inv.Stdout),
		out:      bufio.NewWriter(outFile),
		in:       bufio.NewReaderSize(liveInput{inv}, 4096),
		suppress: o.suppress,
		editor:   editor,
	}
	if err = ctx.Err(); err == nil {
		err = m.interact()
	}
	if ferr := m.stdout.Flush(); ferr != nil && err == nil {
		err = &stdoutError{ferr}
	}
	if ferr := m.out.Flush(); ferr != nil && err == nil {
		err = &fatal{"write failed: " + applet.ErrorText(ferr)}
	}
	if cerr := outFile.Close(); cerr != nil && err == nil {
		err = &fatal{"fclose: " + applet.ErrorText(cerr)}
	}
	m.removeTemp()
	if ctx.Err() != nil {
		return applet.Canceled(ctx)
	}
	var se *stdoutError
	var fe *fatal
	switch {
	case errors.As(err, &se):
		return inv.WriteError(se.err)
	case errors.As(err, &fe):
		inv.Errorf("%s", fe.msg)
		return applet.Exit(2)
	case err != nil:
		return applet.Exit(2)
	}
	status := childStatus(res, derr)
	if status < 0 || status > 1 {
		childFailed(inv, o.program, status)
		return applet.Exit(2)
	}
	return applet.Exit(status)
}

// compare runs diff with the arguments args, and writes its output to w.
func (o *options) compare(ctx context.Context, inv *applet.Invocation, args []string, w io.Writer) (applet.Result, error) {
	sub := *inv
	sub.Stdout = w
	if !o.programSet {
		sub.Args = append([]string{diffName}, args...)
		sub.Applet = diffName
		sub.Direct = true
		return diff.Diff.Run(ctx, &sub), nil
	}
	res, err := runProgram(ctx, &sub, append([]string{o.program}, args...))
	// The runner can wrap the standard input to share it with the
	// program. The commands of the user come after, through the wrapper.
	inv.Stdin = sub.Stdin
	return res, err
}

// isDir reports whether the path p names a directory, after each symbolic
// link.
func isDir(inv *applet.Invocation, p string) bool {
	fi, err := inv.Stat(p)
	return err == nil && fi.IsDir()
}

// expand returns the name of the file to merge for the operand name. For a
// directory it is the file in it with the last element of the name of the
// other operand, as diff compares a directory with a file.
func expand(name string, dir bool, other string) string {
	if !dir {
		return name
	}
	base := strings.TrimRight(other, "/")
	if base == "" {
		base = "/"
	} else if i := strings.LastIndexByte(base, '/'); i >= 0 {
		base = base[i+1:]
	}
	if !strings.HasSuffix(name, "/") {
		name += "/"
	}
	return name + base
}

// interact shows each run of lines of diff in turn. It copies the lines
// that do not change into the output, and asks what to do at each change.
func (m *merger) interact() error {
	lline, rline := int64(1), int64(1)
	for {
		if err := m.ctx.Err(); err != nil {
			return err
		}
		line, err := m.diff.control()
		if err != nil {
			return err
		}
		if line == nil {
			return nil
		}
		if len(line) > 0 && line[0] == ' ' {
			m.stdout.Write(line[1:])
			m.stdout.WriteByte('\n')
			continue
		}
		llen, rlen, ok := counts(line)
		if !ok {
			return &fatal{string(line)}
		}
		n := max(llen, rlen)
		switch line[0] {
		case 'i':
			w := io.Writer(m.stdout)
			if m.suppress {
				w = nil
			}
			if err := m.diff.copy(n, w); err != nil {
				return err
			}
			if err := m.left.copy(llen, m.out); err != nil {
				return err
			}
			if err := m.right.copy(rlen, nil); err != nil {
				return err
			}
		case 'c':
			if err := m.diff.copy(n, m.stdout); err != nil {
				return err
			}
			if err := m.edit(lline, llen, rline, rlen); err != nil {
				return err
			}
		default:
			return &fatal{string(line)}
		}
		lline += llen
		rline += rlen
	}
}

// counts reads the two counts of a line of control of diff, such as
// "c1,2", as strtoimax reads each: after white space and a sign. A count
// with no digits is 0.
func counts(line []byte) (llen, rlen int64, ok bool) {
	if len(line) == 0 {
		return 0, 0, false
	}
	llen, rest, ok := strtoi(line[1:])
	if !ok || len(rest) == 0 || rest[0] != ',' {
		return 0, 0, false
	}
	rlen, rest, ok = strtoi(rest[1:])
	if !ok || len(rest) != 0 {
		return 0, 0, false
	}
	return llen, rlen, true
}

// strtoi reads a number at the start of s as strtoimax reads it, and
// returns the rest of s. ok is false for a number below 0 or too large.
func strtoi(s []byte) (n int64, rest []byte, ok bool) {
	i := 0
	for i < len(s) && isSpace(int(s[i])) {
		i++
	}
	neg := false
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		neg = s[i] == '-'
		i++
	}
	start := i
	for ; i < len(s) && s[i] >= '0' && s[i] <= '9'; i++ {
		d := int64(s[i] - '0')
		if n > (math.MaxInt64-d)/10 {
			return 0, nil, false
		}
		n = n*10 + d
	}
	if i == start {
		// No digits: strtoimax gives 0 and leaves the whole of s.
		return 0, s, true
	}
	if neg && n != 0 {
		return 0, nil, false
	}
	return n, s[i:], true
}

// isSpace reports whether c is white space in the C locale.
func isSpace(c int) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\v' || c == '\f' || c == '\r'
}

// getc reads one byte of a command. It returns eof at the end of the
// input, and from then on.
func (m *merger) getc() (int, error) {
	if m.atEOF {
		return eof, nil
	}
	c, err := m.in.ReadByte()
	switch {
	case err == io.EOF:
		m.atEOF = true
		return eof, nil
	case err != nil:
		return 0, &fatal{"read failed: " + applet.ErrorText(err)}
	}
	return int(c), nil
}

// skipWhite skips the white space of a command up to its newline, and
// returns the byte after it.
func (m *merger) skipWhite() (int, error) {
	for {
		c, err := m.getc()
		if err != nil || !isSpace(c) || c == '\n' {
			return c, err
		}
	}
}

// flushLine skips the rest of the line of a command.
func (m *merger) flushLine() error {
	for {
		c, err := m.getc()
		if err != nil || c == '\n' || c == eof {
			return err
		}
	}
}

// giveHelp writes the list of commands.
func (m *merger) giveHelp() {
	_, _ = io.WriteString(m.inv.Stderr, help)
}

// command asks for a command, and returns its two letters, until one is
// right. The end of the input is the command q.
func (m *merger) command() (cmd0, cmd1 int, err error) {
	for {
		m.stdout.WriteByte('%')
		if err := m.stdout.Flush(); err != nil {
			return 0, 0, &stdoutError{err}
		}
		cmd0, err = m.skipWhite()
		if err != nil {
			return 0, 0, err
		}
		switch cmd0 {
		case '1', '2', 'l', 'r', 's', 'v', 'q':
			c, err := m.skipWhite()
			if err != nil {
				return 0, 0, err
			}
			if c == '\n' {
				return cmd0, 0, nil
			}
		case 'e':
			cmd1, err = m.skipWhite()
			if err != nil {
				return 0, 0, err
			}
			switch cmd1 {
			case '\n':
				return cmd0, cmd1, nil
			case '1', '2', 'b', 'd', 'l', 'r':
				c, err := m.skipWhite()
				if err != nil {
					return 0, 0, err
				}
				if c == '\n' {
					return cmd0, cmd1, nil
				}
			}
		case eof:
			return 'q', 0, nil
		case '\n':
			m.giveHelp()
			continue
		}
		if err := m.flushLine(); err != nil {
			return 0, 0, err
		}
		m.giveHelp()
	}
}

// edit asks what to do with the change of llen lines of the left file
// from the line lline, and rlen lines of the right file from the line
// rline, and does it.
func (m *merger) edit(lline, llen, rline, rlen int64) error {
	for {
		cmd0, cmd1, err := m.command()
		if err != nil {
			return err
		}
		switch cmd0 {
		case '1', 'l':
			if err := m.left.copy(llen, m.out); err != nil {
				return err
			}
			return m.right.copy(rlen, nil)
		case '2', 'r':
			if err := m.right.copy(rlen, m.out); err != nil {
				return err
			}
			return m.left.copy(llen, nil)
		case 's':
			m.suppress = true
		case 'v':
			m.suppress = false
		case 'q':
			return errQuit
		case 'e':
			return m.editChange(cmd1, lline, llen, rline, rlen)
		}
	}
}

// editChange writes the lines that the command e, ed, eb, el or er keeps
// into a temporary file, runs the editor on it, and copies the result into
// the output. cmd1 is the second letter of the command, or a newline.
func (m *merger) editChange(cmd1 int, lline, llen, rline, rlen int64) error {
	f, err := m.openTemp()
	if err != nil {
		return err
	}
	w := bufio.NewWriter(f)
	var lw, rw io.Writer
	switch cmd1 {
	case 'd':
		if llen > 0 {
			w.WriteString(rangeHeader("---", m.lname, lline, llen))
		}
		lw = w
	case '1', 'b', 'l':
		lw = w
	}
	err = m.left.copy(llen, lw)
	if err == nil && cmd1 == 'd' && rlen > 0 {
		w.WriteString(rangeHeader("+++", m.rname, rline, rlen))
	}
	switch cmd1 {
	case 'd', '2', 'b', 'r':
		rw = w
	}
	if err == nil {
		err = m.right.copy(rlen, rw)
	}
	if ferr := w.Flush(); ferr != nil && err == nil {
		err = &fatal{"write failed: " + applet.ErrorText(ferr)}
	}
	if cerr := f.Close(); cerr != nil && err == nil {
		err = &fatal{"fclose: " + applet.ErrorText(cerr)}
	}
	if err != nil {
		return err
	}
	if err := m.ctx.Err(); err != nil {
		return err
	}
	res, rerr := runProgram(m.ctx, m.inv, []string{m.editor, m.tmp})
	if err := m.ctx.Err(); err != nil {
		return err
	}
	if status := childStatus(res, rerr); status != 0 {
		childFailed(m.inv, m.editor, status)
		return errReported
	}
	r, err := m.inv.OpenFile(m.tmp, vfs.O_RDONLY|vfs.O_SHARE_DELETE, 0)
	if err != nil {
		return &fatal{m.inv.QuoteFile(m.tmp) + ": " + applet.ErrorText(err)}
	}
	defer r.Close()
	if _, err := m.out.ReadFrom(r); err != nil {
		return &fatal{"read failed: " + applet.ErrorText(err)}
	}
	return nil
}

// rangeHeader returns the line that the command ed writes before the n
// lines of the file name from the line first, after the mark mark.
func rangeHeader(mark, name string, first, n int64) string {
	r := strconv.FormatInt(first, 10)
	if n > 1 {
		r += "," + strconv.FormatInt(first+n-1, 10)
	}
	return mark + " " + name + " " + r + "\n"
}

// openTemp opens the temporary file for the editor, empty. The first edit
// makes it, with a name that starts with sdiff, in TMPDIR or in /tmp.
// The later edits use the same file.
func (m *merger) openTemp() (vfs.File, error) {
	if m.tmp != "" {
		f, err := m.inv.OpenFile(m.tmp, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_TRUNC, 0o666)
		if err != nil {
			return nil, &fatal{m.inv.QuoteFile(m.tmp) + ": " + applet.ErrorText(err)}
		}
		return f, nil
	}
	dir, ok := m.inv.Env.Lookup("TMPDIR")
	if !ok {
		dir = "/tmp"
	}
	var err error
	for range 100 {
		name := dir + "/sdiff" + randomName(6)
		var f vfs.File
		f, m.tmpDone, err = m.inv.OpenUnfinished(name, vfs.O_RDWR|vfs.O_CREATE|vfs.O_EXCL, 0o600)
		if err == nil {
			m.tmp = name
			return f, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			break
		}
	}
	return nil, &fatal{"mkstemp: " + applet.ErrorText(err)}
}

// removeTemp removes the temporary file.
func (m *merger) removeTemp() {
	if m.tmp == "" {
		return
	}
	if fsys, name, err := m.inv.Resolve(m.tmp); err == nil {
		_ = vfs.Remove(fsys, name)
	}
	m.tmpDone()
	m.tmp = ""
}

// randomName returns n random letters and digits, as mkstemp puts in
// place of XXXXXX.
func randomName(n int) string {
	const letters = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	b := make([]byte, n)
	for i := range b {
		b[i] = letters[rand.IntN(len(letters))]
	}
	return string(b)
}

// lines reads the lines of a file or of the output of diff.
type lines struct {
	r *bufio.Reader
}

// newLines returns the lines of r.
func newLines(r io.Reader) *lines {
	return &lines{r: bufio.NewReaderSize(r, 64*1024)}
}

// copy copies the next n lines to w, or skips them when w is nil. At the
// end of the input it copies what is left and stops.
func (l *lines) copy(n int64, w io.Writer) error {
	for ; n > 0; n-- {
		for {
			chunk, err := l.r.ReadSlice('\n')
			if w != nil && len(chunk) > 0 {
				if _, werr := w.Write(chunk); werr != nil {
					return &fatal{"write failed: " + applet.ErrorText(werr)}
				}
			}
			switch {
			case err == nil:
			case errors.Is(err, bufio.ErrBufferFull):
				continue
			case err == io.EOF:
				return nil
			default:
				return &fatal{"read failed: " + applet.ErrorText(err)}
			}
			break
		}
	}
	return nil
}

// control returns the next line of control of diff, without its newline,
// or nil at the end of the output. A line that is too long, or that has
// no newline, ends the merge as GNU sdiff ends it.
func (l *lines) control() ([]byte, error) {
	line, err := l.r.ReadSlice('\n')
	switch {
	case err == io.EOF && len(line) == 0:
		return nil, nil
	case err == io.EOF, errors.Is(err, bufio.ErrBufferFull):
		return nil, errQuit
	case err != nil:
		return nil, &fatal{"read failed: " + applet.ErrorText(err)}
	}
	line = line[:len(line)-1]
	if len(line) > headerMax {
		return nil, errQuit
	}
	return line, nil
}
