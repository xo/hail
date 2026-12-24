package scp

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/mode"
	"github.com/xo/hail/applets/internal/sftp"
	"github.com/xo/hail/applets/internal/sshrun"
	"github.com/xo/hail/vfs"
)

const (
	// copyBuffer is the size of a read or a write of a file.
	copyBuffer = 32768
	// maxRecord is the longest control record or message.
	maxRecord = 2047
	// maxDepth is the depth of the directories that a sink enters.
	maxDepth = 512
	// maxPatterns is the most patterns that the braces of an argument
	// give.
	maxPatterns = 65536
)

// rcp is one side of the old protocol, which is the protocol of rcp of
// BSD. The source sends a control record for each file, and the sink
// answers each one with a byte.
type rcp struct {
	*scp
	r *bufio.Reader
	w io.Writer
	// remote is true for the side that ssh started, with -t or -f. The
	// other side then writes the messages.
	remote bool
	proc   *sshrun.Proc
	// noted is the first error of the file that a sink receives.
	noted string
}

// input reads the standard input until the context ends.
type input struct {
	ctx context.Context
	inv *applet.Invocation
}

func (i *input) Read(p []byte) (int, error) {
	n, stopped, err := i.inv.ReadInput(p, i.ctx.Done())
	if stopped {
		return 0, io.EOF
	}
	return n, err
}

// serve runs the side of scp that ssh starts on the other host.
func (s *scp) serve(args []string) {
	r := &rcp{scp: s, w: s.inv.Stdout, r: bufio.NewReader(&input{ctx: s.ctx, inv: s.inv}), remote: true}
	if s.from {
		r.response()
		for _, name := range args {
			if s.over() {
				return
			}
			r.source(name)
		}
		return
	}
	if len(args) != 1 {
		r.fail("ambiguous target")
		s.stop(1)
		return
	}
	r.receive(args[0], nil)
}

// remoteCommand returns the command for the side side, "f" or "t", of the
// other host with the path p.
func (s *scp) remoteCommand(side, p string) string {
	if strings.HasPrefix(p, "-") {
		p = "-- " + p
	}
	return s.command() + " -" + side + " " + p
}

// oldLink starts scp on the host of t.
func (s *scp) oldLink(t sshrun.Target, side string) *rcp {
	cmd := s.remoteCommand(side, t.Path)
	p := s.start(s.sshArgs(t, cmd), t, cmd)
	return &rcp{scp: s, r: bufio.NewReader(p.R), w: p.W, proc: p}
}

// end ends the connection, and reports whether ssh ended with status 0.
func (r *rcp) end() bool {
	if r.over() {
		r.proc.Kill()
	}
	return r.proc.Wait()
}

// oldStart starts a sink on the host of to, or returns nil after an error.
func (s *scp) oldStart(to sshrun.Target) *rcp {
	r := s.oldLink(to, "t")
	if !r.response() {
		s.stop(1)
		r.end()
		return nil
	}
	return r
}

// oldToLocal copies the files that from names to the local file target.
func (s *scp) oldToLocal(from sshrun.Target, target string) bool {
	// OpenSSH does not check the names with -r, so a hostile server can
	// then add files that nobody asked for to the target. This applet
	// checks the first name of each tree too, unless the shell of the
	// other host changes the name. -T turns the check off.
	var names []string
	if !s.noCheck {
		var err error
		if names, err = expected(from.Path); err != nil {
			s.fatal("%s", err)
			return true
		}
		if s.recursive && slices.ContainsFunc(names, needsShell) {
			names = nil
		}
	}
	r := s.oldLink(from, "f")
	r.receive(target, names)
	return r.end()
}

// oldRelay copies the files that from names to the host of to, through two
// programs ssh.
func (s *scp) oldRelay(from, to sshrun.Target) bool {
	r := s.oldLink(from, "f")
	cmd := s.remoteCommand("t", to.Path)
	s.executing("2nd program", s.program, to, cmd)
	argv := s.sshArgs(to, cmd, "-oBatchMode=yes")
	child := *s.inv
	child.Stdin, child.Stdout = r.proc.R, r.proc.W
	if _, err := sshrun.Run(s.ctx, &child, argv); err != nil {
		s.noProgram(argv[0], err)
	}
	return r.end()
}

// checkDir returns an error unless p is a directory.
func (s *scp) checkDir(p string) error {
	fi, err := s.files.Stat(p)
	if err == nil && !fi.IsDir() {
		err = syscall.ENOTDIR
	}
	return err
}

// lost ends the run after the end of the connection.
func (r *rcp) lost() bool {
	if !r.over() && !r.remote {
		_, _ = io.WriteString(r.inv.Stderr, "lost connection\n")
	}
	return r.stop(1)
}

// write sends s to the other side.
func (r *rcp) write(s string) bool { return r.send([]byte(s)) }

// send sends b to the other side.
func (r *rcp) send(b []byte) bool {
	if r.over() {
		return false
	}
	if _, err := r.w.Write(b); err != nil {
		return r.lost()
	}
	return true
}

// ok answers the other side that all is well.
func (r *rcp) ok() bool { return r.write("\x00") }

// message writes a message of the other side, or one for the user.
func (r *rcp) message(text string) {
	if !r.remote {
		r.err.Printf("%s", text)
	}
}

// fail notes an error, and tells it to the other side and to the user.
func (r *rcp) fail(format string, args ...any) {
	text := fmt.Sprintf(format, args...)
	r.errs = true
	if r.w != nil && !r.over() {
		// After the end of the connection only the user gets the message
		_, _ = io.WriteString(r.w, "\x01scp: "+text+"\n")
	}
	r.message(text + "\n")
}

// note keeps the first error of a file. The sink tells it when the source
// waits for the answer after the file.
func (r *rcp) note(format string, args ...any) {
	r.errs = true
	if r.noted == "" {
		r.noted = fmt.Sprintf(format, args...)
	}
}

// response reads the answer of the other side, and reports whether it is
// well.
func (r *rcp) response() bool {
	if r.over() {
		return false
	}
	c, err := r.r.ReadByte()
	if err != nil {
		return r.lost()
	}
	if c == 0 {
		return true
	}
	var b []byte
	if c != 1 && c != 2 {
		b = append(b, c)
	}
	for len(b) < maxRecord {
		c, err := r.r.ReadByte()
		if err != nil {
			return r.lost()
		}
		if b = append(b, c); c == '\n' {
			break
		}
	}
	text, _, _ := strings.Cut(string(b[:len(b)-1]), "\x00")
	r.message(text + "\n")
	r.errs = true
	if c != 1 {
		return r.stop(1)
	}
	return false
}

// showNewline returns the name name in a form with no newline, as strnvis
// with VIS_NL gives it: a newline would end the control record.
func showNewline(name string) string {
	if !strings.Contains(name, "\n") {
		return name
	}
	var b strings.Builder
	for i := range len(name) {
		c := name[i]
		switch {
		case c == '\\':
			b.WriteString(`\\`)
			continue
		case c >= ' ' && c < 0x7f, c == '\t':
			b.WriteByte(c)
			continue
		}
		b.WriteByte('\\')
		if c >= 0x80 {
			b.WriteByte('M')
			c &= 0x7f
		}
		switch {
		case c == 0x7f:
			b.WriteString("^?")
		case c < ' ':
			b.WriteString("^" + string(rune(c+'@')))
		default:
			b.WriteString("-" + string(rune(c)))
		}
	}
	return b.String()
}

// last returns the last element of name.
func last(name string) string { return name[strings.LastIndexByte(name, '/')+1:] }

// times sends the times of a file.
func (r *rcp) times(a *sftp.Attr) bool {
	rec := fmt.Sprintf("T%d 0 %d 0\n", a.Mtime, a.Atime)
	if r.verbose {
		_, _ = fmt.Fprintf(r.inv.Stderr, "File mtime %d atime %d\nSending file timestamps: %s", a.Mtime, a.Atime, rec)
	}
	return r.write(rec) && r.response()
}

// source sends the file name.
func (r *rcp) source(name string) {
	for len(name) > 1 && strings.HasSuffix(name, "/") {
		name = name[:len(name)-1]
	}
	shown := showNewline(name)
	// The type of the file comes first, because an open of a FIFO waits.
	fi, err := r.files.Stat(name)
	switch {
	case err != nil:
		r.fail("%s: %s", shown, applet.ErrorText(err))
		return
	case fi.IsDir() && r.recursive:
		r.sourceDir(name, shown, fi)
		return
	case !fi.Mode().IsRegular():
		r.fail("%s: not a regular file", shown)
		return
	}
	file, err := r.files.Open(name)
	if err != nil {
		r.fail("%s: %s", shown, applet.ErrorText(err))
		return
	}
	defer func() { _ = file.Close() }()
	if fi, err = file.Stat(); err != nil {
		r.fail("%s: %s", shown, applet.ErrorText(err))
		return
	}
	a := sftp.AttrOf(fi)
	if r.preserve && !r.times(&a) {
		return
	}
	size := max(fi.Size(), 0)
	rec := fmt.Sprintf("C%04o %d %s\n", a.Perm&0o7777, size, last(shown))
	if r.verbose {
		r.err.Printf("Sending file modes: %s", rec)
	}
	if !r.write(rec) || !r.response() {
		return
	}
	r.meter.Start(last(shown), size, 0)
	var failed error
	buf := make([]byte, copyBuffer)
	for left := size; left > 0; {
		b := buf[:min(left, copyBuffer)]
		if failed == nil {
			n, err := io.ReadFull(file, b)
			if err != nil {
				failed = err
				if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
					// The file became shorter. OpenSSH shows the error
					// that atomicio gives for it.
					failed = syscall.EPIPE
				}
				clear(b[n:])
			}
		} else {
			// The sink waits for the size that the record gave.
			clear(b)
		}
		if !r.send(b) {
			return
		}
		left -= int64(len(b))
		if failed == nil {
			r.meter.Add(len(b))
			if r.limit != nil {
				r.limit.Wait(r.ctx, len(b))
			}
		}
	}
	if failed == nil {
		r.ok()
	} else {
		r.fail("%s: %s", shown, applet.ErrorText(failed))
	}
	r.response()
	r.meter.Stop()
}

// sourceDir sends the directory name and what it holds.
func (r *rcp) sourceDir(name, shown string, fi fs.FileInfo) {
	fsys, p, err := r.files.Resolve(name)
	var ents []fs.DirEntry
	if err == nil {
		ents, err = fs.ReadDir(fsys, p)
	}
	if err != nil {
		r.fail("%s: %s", shown, applet.ErrorText(err))
		return
	}
	a := sftp.AttrOf(fi)
	if r.preserve && !r.times(&a) {
		return
	}
	base := last(shown)
	rec := fmt.Sprintf("D%04o 0 %s\n", a.Perm&0o7777, base[:min(len(base), 1024)])
	if r.verbose {
		r.err.Printf("Entering directory: %s", rec)
	}
	if !r.write(rec) || !r.response() {
		return
	}
	for _, e := range ents {
		if r.over() {
			return
		}
		// a path that is too long also ends a loop of links
		const longest = 4095
		if len(name)+1+len(e.Name()) >= longest {
			r.fail("%s/%s: name too long", name, e.Name())
			continue
		}
		r.source(name + "/" + e.Name())
	}
	r.write("E\n")
	r.response()
}

// expected returns the patterns that match the name of a file that the
// argument src asks for, one for each choice of the braces in src.
func expected(src string) ([]string, error) {
	src = strings.TrimRight(src, "/")
	var done []string
	active := []string{src}
	for len(active) > 0 {
		p := active[len(active)-1]
		active = active[:len(active)-1]
		more, ok := expandBrace(p)
		if !ok {
			return nil, fmt.Errorf("brace_expand: invalid brace pattern \"%s\"", p)
		}
		if more != nil {
			if active = append(active, more...); len(active) > maxPatterns {
				return nil, errors.New("brace_expand: too many patterns")
			}
			continue
		}
		if done = append(done, last(p)); len(done) > maxPatterns {
			return nil, errors.New("brace_expand: too many patterns")
		}
	}
	return done, nil
}

// needsShell reports whether the shell of the other host makes another name
// of the pattern p, as for "~", so that this side cannot know the name.
func needsShell(p string) bool {
	return strings.HasPrefix(p, "~") || strings.ContainsAny(p, "$`'\" \t\n;&|<>()")
}

// expandBrace replaces the first braces of the pattern p with each choice
// in them. It returns nil when p has none, and false when they do not
// match.
func expandBrace(p string) (out []string, ok bool) {
	open, end, depth, set := -1, -1, 0, false
	var commas []int
	for i := 0; i < len(p) && end < 0; i++ {
		switch c := p[i]; {
		case c == '\\':
			i++
		case c == '[':
			set = true
		case c == ']':
			set = false
		case set:
		case c == '{' && i+1 < len(p) && p[i+1] == '}':
			i++
		case c == '{':
			if depth++; open < 0 {
				open = i
			}
		case c == ',' && depth == 1:
			commas = append(commas, i)
		case c == '}':
			if open < 0 {
				return nil, false
			}
			if depth--; depth == 0 {
				end = i
			}
		}
	}
	if end < 0 {
		return nil, open < 0 && !set
	}
	from := open + 1
	for _, to := range append(commas, end) {
		out = append(out, p[:open]+p[from:to]+p[end+1:])
		from = to + 1
	}
	return out, true
}

// matches reports whether one of the patterns names gives name.
func matches(names []string, name string) bool {
	for _, p := range names {
		if p == name || sftp.MatchPattern(p, name) {
			return true
		}
	}
	return false
}

// receive runs a sink for the target target. names holds the patterns for
// the files that the user asked for, or is nil.
func (r *rcp) receive(target string, names []string) {
	if r.preserve {
		// the modes come from the source, without the umask
		r.files.Umask = 0
	}
	if r.dirTarget {
		if err := r.checkDir(target); err != nil {
			r.fail("%s: %s", target, applet.ErrorText(err))
			r.stop(1)
			return
		}
	}
	r.sink(target, names, 0)
}

// screw ends the run after a record that breaks the protocol.
func (r *rcp) screw(why string) bool {
	if !r.over() {
		r.fail("protocol error: %s", why)
	}
	return r.stop(1)
}

// record is a control record for a file or a directory.
type record struct {
	mode uint32
	size int64
	name string
}

// digits cuts a decimal number and the character end from s. A number that
// is too large gives the largest one.
func digits(s string, end byte) (n uint64, rest string, ok bool) {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == 0 || i == len(s) && end != 0 || i < len(s) && s[i] != end {
		return 0, "", false
	}
	n, err := strconv.ParseUint(s[:i], 10, 64)
	if err != nil {
		n = math.MaxUint64
	}
	return n, s[min(i+1, len(s)):], true
}

// parseTimes reads the times of a "T" record without its letter.
func parseTimes(s string) (mtime, atime time.Time, why string) {
	for i, t := range []*time.Time{&mtime, &atime} {
		what, end := "mtime", byte(' ')
		if i == 1 {
			what, end = "atime", 0
		}
		if s == "" || s[0] < '0' || s[0] > '9' {
			return mtime, atime, what + ".sec not present"
		}
		sec, rest, ok := digits(s, ' ')
		if !ok {
			return mtime, atime, what + ".sec not delimited"
		}
		usec, rest, ok := digits(rest, end)
		if !ok || usec > 999999 {
			return mtime, atime, what + ".usec not delimited"
		}
		s = rest
		if sec > math.MaxInt64 {
			// a time that is out of range counts as no time
			return time.Time{}, time.Time{}, ""
		}
		*t = time.Unix(int64(sec), int64(usec)*1000)
	}
	return mtime, atime, ""
}

// parseRecord reads a "C" or a "D" record without its letter.
func parseRecord(s string) (c record, why string) {
	for range 4 {
		if s == "" || s[0] < '0' || s[0] > '7' {
			return c, "bad mode"
		}
		c.mode = c.mode<<3 | uint32(s[0]-'0')
		s = s[1:]
	}
	if s == "" || s[0] != ' ' {
		return c, "mode not delimited"
	}
	if s = s[1:]; s == "" || s[0] < '0' || s[0] > '9' {
		return c, "size not present"
	}
	size, rest, ok := digits(s, ' ')
	switch {
	case !ok:
		return c, "size not delimited"
	case size > math.MaxInt64:
		return c, "size out of range"
	}
	c.size, c.name = int64(size), rest
	return c, ""
}

// line reads a control record. more is false at the end of the
// connection and after an error.
func (r *rcp) line() (text string, more bool) {
	if r.over() {
		return "", false
	}
	c, err := r.r.ReadByte()
	if err != nil {
		return "", false
	}
	if c == '\n' {
		return "", r.screw("unexpected <newline>")
	}
	b := []byte{c}
	for len(b) < maxRecord && c != '\n' {
		if c, err = r.r.ReadByte(); err != nil {
			return "", r.screw("lost connection")
		}
		if c == 0 {
			return "", r.screw("nul byte in filename")
		}
		b = append(b, c)
	}
	return string(b), true
}

// sink receives files for the target target until the end of the
// directory or of the connection.
func (r *rcp) sink(target string, names []string, depth int) {
	if depth > maxDepth {
		r.screw("too many directories")
		return
	}
	if !r.ok() {
		return
	}
	isDir := r.files.IsDir(target)
	mask := uint32(r.files.Umask.Perm())
	if !r.preserve {
		mask |= 0o7000
	}
	var atime, mtime time.Time
	setTimes := false
	for first := true; ; first = false {
		line, more := r.line()
		if !more {
			return
		}
		if r.verbose {
			r.err.Printf("Sink: %s", line)
		}
		switch line[0] {
		case 1, 2:
			r.message(line[1:])
			r.errs = true
			if line[0] == 2 {
				r.stop(1)
				return
			}
			continue
		case 'E':
			r.ok()
			return
		}
		line = strings.TrimSuffix(line, "\n")
		switch line[0] {
		case 'T':
			var why string
			if mtime, atime, why = parseTimes(line[1:]); why != "" {
				r.screw(why)
				return
			}
			setTimes = !mtime.IsZero()
			if !r.ok() {
				return
			}
			continue
		case 'C', 'D':
		default:
			if first {
				// a shell on the other host can write a message, such as
				// "No match.", before scp starts there
				r.fail("%s", line)
				r.stop(1)
			} else {
				r.screw("expected control record")
			}
			return
		}
		c, why := parseRecord(line[1:])
		switch {
		case why != "":
			r.screw(why)
			return
		case !sftp.PlainName(c.name):
			r.fail("error: unexpected filename: %s", c.name)
			r.stop(1)
			return
		case names != nil && !matches(names, c.name):
			r.log.Printf(sftp.LevelDebug2, "sink: incoming filename \"%s\" does not match any of %d expected patterns", c.name, len(names))
			r.screw("filename does not match request")
			return
		}
		if !r.preserve {
			c.mode &^= mask
		}
		p := target
		if isDir {
			p = sftp.Join(target, c.name)
		}
		fi, err := r.files.Stat(p)
		exists := err == nil
		if line[0] == 'C' {
			if !r.sinkFile(p, c, exists, exists && !fi.Mode().IsRegular()) {
				continue
			}
			if setTimes {
				setTimes = false
				if err := r.files.Chtimes(p, atime, mtime, true); err != nil {
					r.note("%s: set times: %s", p, applet.ErrorText(err))
				}
			}
			r.answer()
			continue
		}
		if !r.recursive {
			r.screw("received directory without -r")
			return
		}
		chmod := r.preserve
		switch {
		case exists && !fi.IsDir():
			r.fail("%s: %s", p, applet.ErrorText(syscall.ENOTDIR))
			continue
		case exists && r.preserve:
			_ = r.files.Chmod(p, c.mode)
		case !exists:
			// The directory can be written to while the copy runs.
			chmod = true
			if err := r.files.Mkdir(p, mode.ToFileMode(c.mode|0o700)); err != nil {
				r.fail("%s: %s", p, applet.ErrorText(err))
				continue
			}
		}
		r.sink(p, nil, depth+1)
		if setTimes {
			setTimes = false
			_ = r.files.Chtimes(p, atime, mtime, true)
		}
		if chmod {
			_ = r.files.Chmod(p, c.mode)
		}
	}
}

// answer answers the source after a file.
func (r *rcp) answer() {
	if text := r.noted; text != "" {
		r.noted = ""
		r.fail("%s", text)
		return
	}
	r.ok()
}

// sinkFile receives the bytes of the file p. special is true for an old
// file that is not regular, which has no size to set. It returns true when
// every byte is in the file. Otherwise it already answered the source.
func (r *rcp) sinkFile(p string, c record, exists, special bool) bool {
	perm := c.mode | 0o200
	file, err := r.files.OpenFile(p, vfs.O_WRONLY|vfs.O_CREATE, mode.ToFileMode(perm))
	if err != nil {
		r.fail("%s: %s", p, applet.ErrorText(err))
		return false
	}
	if !r.ok() {
		_ = file.Close()
		return false
	}
	r.meter.Start(c.name, c.size, 0)
	var failed error
	buf := make([]byte, copyBuffer)
	for left := c.size; left > 0; {
		n, err := r.r.Read(buf[:min(left, copyBuffer)])
		if n > 0 && failed == nil {
			// after an error, the bytes still leave the connection
			if _, failed = file.Write(buf[:n]); failed != nil {
				r.note("%s: %s", p, applet.ErrorText(failed))
			}
		}
		left -= int64(n)
		r.meter.Add(n)
		if r.limit != nil && n > 0 {
			r.limit.Wait(r.ctx, n)
		}
		if err != nil && left > 0 {
			_ = file.Close()
			if !r.over() {
				r.fail("dropped connection")
			}
			r.stop(1)
			return false
		}
	}
	if failed == nil && !special {
		if err := sftp.Truncate(file, uint64(c.size)); err != nil {
			r.note("%s: truncate: %s", p, applet.ErrorText(err))
		}
	}
	if (exists && r.preserve || perm != c.mode) && (r.preserve || !exists) {
		if err := r.files.ChmodFile(file, p, c.mode); err != nil {
			r.note("%s: set mode: %s", p, applet.ErrorText(err))
		}
	}
	if err := file.Close(); err != nil {
		r.note("%s: close: %s", p, applet.ErrorText(err))
	}
	r.response()
	r.meter.Stop()
	if failed != nil {
		r.answer()
		return false
	}
	return true
}
