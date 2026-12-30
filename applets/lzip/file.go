package lzip

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// This file runs the operations on the files of the command line.

// The suffixes of a compressed file, and those of the file in it.
var suffixes = [2][2]string{{".lz", ""}, {".tlz", ".tar"}}

// open opens the input file name. It reports a file that lzip does not take.
func (l *lzip) open(name string) (vfs.File, fs.FileInfo, bool) {
	fail := func(text string, err error) (vfs.File, fs.FileInfo, bool) {
		l.fileError(name, text, err)
		l.fail(exitError)
		return nil, nil, false
	}
	f, err := l.inv.Open(name)
	if err != nil {
		return fail("Can't open input file", err)
	}
	fi, err := f.Stat()
	if err == nil && regular(fi) {
		return f, fi, true
	}
	const text = "Input file is not a regular file"
	stream := l.o.stdout || l.o.output != "" || l.o.mode == modeTest
	switch {
	case err != nil:
		_ = f.Close()
		return fail("Can't stat input file", err)
	case fi.IsDir() || l.o.mode == modeList:
		_ = f.Close()
		return fail(text+".", nil)
	case !stream:
		_ = f.Close()
		return fail(text+",\n  and neither '-c' nor '-o' were specified.", nil)
	}
	return f, fi, true
}

// output is a file that lzip writes.
type output struct {
	name string
	f    vfs.File
	// done is that of [applet.Invocation.OpenUnfinished].
	done func()
}

// Write writes to the file.
func (o *output) Write(p []byte) (int, error) {
	return o.f.Write(p)
}

// create creates the output file name. Every parent directory that is
// missing is created too with parents.
func (l *lzip) create(name string, parents bool) (*output, bool) {
	fail := func(text string, err error) (*output, bool) {
		l.fileError(name, text, err)
		l.fail(exitError)
		return nil, false
	}
	if strings.HasSuffix(name, "/") {
		// The path of a file system of hail has no slash at its end.
		return fail("Can't create output file", syscall.EISDIR)
	}
	if parents {
		if err := l.mkdirs(name); err != nil {
			return fail("Error creating intermediate directory", err)
		}
	}
	flags := vfs.O_WRONLY | vfs.O_CREATE
	if l.o.force {
		flags |= vfs.O_TRUNC
	} else {
		flags |= vfs.O_EXCL
	}
	perm := fs.FileMode(0o600)
	if l.shared {
		perm = 0o666
	}
	f, done, err := l.inv.OpenUnfinished(name, flags, perm)
	switch {
	case errors.Is(err, fs.ErrExist):
		return fail("Output file already exists, skipping.", nil)
	case err != nil:
		return fail("Can't create output file", err)
	}
	return &output{name: name, f: f, done: done}, true
}

// mkdirs creates the missing parents of the file name.
func (l *lzip) mkdirs(name string) error {
	for i := 1; i < len(name); i++ {
		if name[i] != '/' || name[i-1] == '/' {
			continue
		}
		dir := name[:i]
		if fi, err := l.inv.Stat(dir); err == nil {
			if !fi.IsDir() {
				return syscall.ENOTDIR
			}
			continue
		}
		fsys, rel, err := l.inv.Resolve(dir)
		if err != nil {
			return err
		}
		if err := vfs.Mkdir(fsys, rel, 0o777&^l.inv.Umask); err != nil {
			return err
		}
	}
	return nil
}

// drop deletes the output file o after an error.
func (l *lzip) drop(o *output) {
	if o == nil {
		return
	}
	defer o.done()
	_ = o.f.Close()
	l.fileError(o.name, "Deleting output file, if it exists.", nil)
	if err := l.remove(o.name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		l.errorf("warning: deletion of output file failed: %s", applet.ErrorText(err))
	}
}

// remove deletes the file name.
func (l *lzip) remove(name string) error {
	fsys, rel, err := l.inv.Resolve(name)
	if err != nil {
		return err
	}
	return vfs.Remove(fsys, rel)
}

// finish closes the output file o, and gives it the attributes of its input
// fi, if it has one.
func (l *lzip) finish(o *output, fi fs.FileInfo) bool {
	defer o.done()
	if err := o.f.Close(); err != nil {
		l.fileError(o.name, "Error closing output file", err)
		l.fail(exitError)
		return false
	}
	if fi == nil {
		return true
	}
	fsys, rel, err := l.inv.Resolve(o.name)
	if err != nil {
		return true
	}
	mode, atime := fi.Mode()&(fs.ModePerm|fs.ModeSetuid|fs.ModeSetgid|fs.ModeSticky), fi.ModTime()
	if st, ok := vfs.StatOf(fi); ok {
		if !st.Atime.IsZero() {
			atime = st.Atime
		}
		if err := vfs.Chown(fsys, rel, st.UID, st.GID); err != nil && !errors.Is(err, errors.ErrUnsupported) {
			// Another owner must not get the special rights.
			mode &= fs.ModePerm
		}
	}
	_ = vfs.Chmod(fsys, rel, mode)
	_ = vfs.Chtimes(fsys, rel, atime, fi.ModTime(), true)
	return true
}

// plainName returns the name of the file in the compressed file name.
func (l *lzip) plainName(name string) string {
	for _, s := range suffixes {
		if len(name) > len(s[0]) && strings.HasSuffix(name, s[0]) {
			return strings.TrimSuffix(name, s[0]) + s[1]
		}
	}
	if l.verbosity >= 1 {
		l.errorf("%s: Can't guess original name -- using '%s.out'", name, name)
	}
	return name + ".out"
}

// packed reports whether the file name is not to be compressed again, and
// writes the message.
func (l *lzip) packed(name string) bool {
	if l.o.recompress {
		return false
	}
	for _, s := range suffixes {
		if strings.HasSuffix(name, s[0]) {
			l.fileError(name, fmt.Sprintf("Input file already has '%s' suffix, ignored.", s[0]), nil)
			l.fail(exitError)
			return true
		}
	}
	return false
}

// files runs the operation on the files names. The error is that of the
// context, or errPipe.
func (l *lzip) files(ctx context.Context, names []string) error {
	compress := l.o.mode == modeCompress
	if l.o.stdout || l.o.mode == modeTest {
		l.o.output = ""
	}
	volumes := compress && l.o.volume > 0 && !l.o.stdout
	if volumes && l.o.output != "" && len(names) > 1 {
		l.usage("Only can compress one file when using '-o' and '-S'.")
		l.fail(exitError)
		return nil
	}
	for _, name := range names {
		if name == "-" {
			name = stdinName
		}
		if l.verbosity >= 1 {
			l.width = max(l.width, len(name))
		}
	}
	// one holds the output of -o, which has the data of each input.
	var one *output
	l.shared = l.o.output != "" && (len(names) > 1 || names[0] == "-")
	usedStdin, failed := false, 0
	var oneInfo fs.FileInfo
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			l.drop(one)
			return err
		}
		j := job{ctx: ctx, l: l}
		out := l.o.output
		if name == "-" {
			if usedStdin {
				continue
			}
			usedStdin = true
			j.in, name = l.inv.Stdin, stdinName
			// The manual says that lzip adds the suffix for an input from
			// the standard input alone.
			if compress && out != "" && len(names) == 1 && !volumes && !strings.HasSuffix(out, ".lz") && !strings.HasSuffix(out, ".tlz") {
				out += ".lz"
			}
		} else {
			if compress && l.packed(name) {
				continue
			}
			f, fi, ok := l.open(name)
			if !ok {
				continue
			}
			j.in, j.info, j.file = f, fi, f
			if out == "" && !l.o.stdout && l.o.mode != modeTest && !volumes {
				if compress {
					out = name + ".lz"
				} else {
					out = l.plainName(name)
				}
			}
			if volumes && out == "" {
				out = name
			}
		}
		l.name, l.first = name, true
		stdin := j.file == nil
		j.volumes = volumes && out != ""
		j.prefix = out
		switch {
		case l.o.mode == modeTest:
			j.out = io.Discard
		case out == "":
			j.out, j.stdout = l.inv.Stdout, true
		case j.volumes:
		case l.o.output != "":
			if one == nil {
				var ok bool
				if one, ok = l.create(out, true); !ok {
					j.close()
					return nil
				}
				if !l.shared {
					oneInfo = j.info
				}
			}
			j.dest, j.out = one, one
		default:
			o, ok := l.create(out, false)
			if !ok {
				j.close()
				continue
			}
			j.dest, j.out = o, o
		}
		if text := l.terminal(compress, stdin, j.stdout); text != "" {
			l.errorf("%s", text)
			j.close()
			if compress {
				l.fail(exitError)
				l.drop(one)
				return nil
			}
			l.fail(exitData)
			if l.o.mode == modeTest {
				failed++
				continue
			}
			l.drop(j.dest)
			return nil
		}
		status, err := j.run()
		j.close()
		if err != nil {
			l.drop(j.dest)
			return err
		}
		l.fail(status)
		if status != 0 {
			if l.o.mode == modeTest {
				failed++
				continue
			}
			l.drop(j.dest)
			return nil
		}
		if j.dest != nil && j.dest != one {
			if l.finish(j.dest, j.info) && !l.o.keep {
				if err := l.remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
					l.fileError(name, "Can't delete input file", err)
				}
			}
		}
	}
	if one != nil {
		l.finish(one, oneInfo)
	}
	if failed > 0 && l.verbosity >= 1 && len(names) > 1 {
		s := "s"
		if failed == 1 {
			s = ""
		}
		l.errorf("warning: %d file%s failed the test.", failed, s)
	}
	return nil
}

// terminal returns the message for compressed data that would come from a
// terminal or go to one, or "".
func (l *lzip) terminal(compress, stdin, stdout bool) string {
	switch {
	case compress && stdout && l.inv.IsTerminal(1):
		return stdoutName + ": I won't write compressed data to a terminal."
	case !compress && stdin && l.inv.IsTerminal(0):
		return stdinName + ": I won't read compressed data from a terminal."
	}
	return ""
}

// job is the work on one input.
type job struct {
	ctx  context.Context
	l    *lzip
	in   io.Reader
	info fs.FileInfo
	// file is the input when it is not the standard input.
	file vfs.File
	// out is the output, and dest its file, if it has one.
	out    io.Writer
	dest   *output
	stdout bool
	// volumes says that the output is a number of files, whose names start
	// with prefix.
	volumes bool
	prefix  string
}

// close closes the input.
func (j *job) close() {
	if j.file != nil {
		_ = j.file.Close()
		j.file = nil
	}
}

// run codes the input. It returns the exit status, or an error that ends
// lzip.
func (j *job) run() (int, error) {
	var err error
	if j.l.o.mode == modeCompress {
		err = j.compress()
	} else {
		err = j.decompress()
	}
	return j.report(err)
}

// report writes the message of the error err.
func (j *job) report(err error) (int, error) {
	l := j.l
	var (
		fe formatError
		he fileError
		re *readError
		we *writeError
	)
	system := func(text string, err error) (int, error) {
		l.start(0)
		l.errorf("%s: %s", text, applet.ErrorText(err))
		return exitError, nil
	}
	switch {
	case err == nil:
		return 0, nil
	case errors.Is(err, errReported):
		return exitError, nil
	case errors.As(err, &we):
		if l.pipe(we.err, j.stdout) {
			return 0, errPipe
		}
		return system("Write error", we.err)
	case errors.As(err, &re):
		return system("Read error", re.err)
	case errors.As(err, &fe):
		l.message(string(fe))
		return exitData, nil
	case errors.As(err, &he):
		l.fileError(l.name, string(he), nil)
		return exitData, nil
	case j.ctx.Err() != nil:
		return 0, j.ctx.Err()
	}
	// The encoder of the module found a fault of its own.
	return system("Compression failed", err)
}

// errReported says that a message about the error was written.
var errReported = errors.New("reported")

// maxVolumes is the largest number that the name of a volume holds.
const maxVolumes = 99999

// compress compresses the input.
func (j *job) compress() error {
	l := j.l
	l.start(1)
	size := int64(-1)
	if j.info != nil && regular(j.info) {
		size = j.info.Size()
	}
	e := &encoder{ctx: j.ctx, r: j.in, size: size, dict: l.o.dict}
	limit := l.o.member
	if l.o.volume > 0 {
		limit = min(limit, l.o.volume)
	}
	if !j.volumes {
		for first := true; ; first = false {
			if done, err := e.done(); err != nil {
				return err
			} else if done && !first {
				break
			}
			if err := e.write(j.out, limit); err != nil {
				return err
			}
		}
	} else if err := j.split(e); err != nil {
		return err
	}
	if e.read == 0 {
		l.info(1, " 0 in, %s out.\n", number(e.written))
	} else {
		l.info(1, "%s%s in, %s out.\n", ratioText(e.read, e.written), number(e.read), number(e.written))
	}
	return nil
}

// split writes the output of the encoder e to volumes.
func (j *job) split(e *encoder) error {
	l := j.l
	for n := 1; ; n++ {
		if n > maxVolumes {
			l.start(0)
			l.errorf("Too many volume files.")
			return errReported
		}
		// lzip looks for a file in the way only for the first volume.
		force := l.o.force
		l.o.force = force || n > 1
		o, ok := l.create(fmt.Sprintf("%s%05d.lz", j.prefix, n), l.o.output != "")
		l.o.force = force
		if !ok {
			return errReported
		}
		start, done := e.written, false
		for !done {
			limit := min(l.o.member, l.o.volume-(e.written-start))
			if e.written > start && limit < smallest {
				break
			}
			err := e.write(o, limit)
			if err == nil {
				done, err = e.done()
			}
			if err != nil {
				if status, stop := j.report(err); stop == nil && status != 0 {
					err = errReported
				}
				l.drop(o)
				return err
			}
		}
		info := j.info
		if l.shared {
			info = nil
		}
		if !l.finish(o, info) {
			return errReported
		}
		if done {
			return nil
		}
	}
}

// decompress decompresses or tests the input.
func (j *job) decompress() error {
	l := j.l
	d := newDecoder(j.ctx, j.out, j.in)
	count, empty := 0, false
	for {
		var h header
		n := d.read(h[:])
		switch {
		case d.err != nil:
			return d.err
		case n < headerSize || !d.more():
			// The file ends in the header, or at its end.
			switch {
			case count == 0:
				return fileError("File ends unexpectedly at member header.")
			case isPrefix(h[:n]):
				return formatError("Truncated header in multimember file.\n" + trailingText(h[:n], false))
			case n > 0:
				if err := l.trailing(h[:n], false); err != nil {
					return err
				}
			}
		case !h.goodMagic():
			switch {
			case count == 0:
				return fileError(errMagic)
			case !l.o.loose && h.isCorrupt():
				return formatError("Corrupt header in multimember file.\n" + trailingText(h[:], true))
			}
			if err := l.trailing(h[:], true); err != nil {
				return err
			}
		default:
			if err := h.check(); err != nil {
				return err
			}
			l.start(1)
			m, err := d.member(&h)
			if err != nil {
				return err
			}
			count++
			empty = empty || m.data == 0
			l.member(&m)
			continue
		}
		break
	}
	if l.verbosity == 1 {
		l.message(l.done())
	}
	if empty && count > 1 && j.file != nil {
		return fileError(emptyMember)
	}
	return nil
}

// fileError is an error in the data of a file whose message starts with the
// name of the program.
type fileError string

func (e fileError) Error() string {
	return string(e)
}

// done returns the word for a file without an error.
func (l *lzip) done() string {
	if l.o.mode == modeTest {
		return "ok"
	}
	return "done"
}

// member writes the line of a member for -vv and above.
func (l *lzip) member(m *member) {
	if l.verbosity < 2 {
		return
	}
	l.info(4, "dict %s, ", dictText(m.dict))
	if m.data > 0 {
		l.info(3, "%s", ratioText(m.data, m.size))
	}
	l.info(4, "CRC %08X, ", m.crc)
	l.info(2, "%11s out, %10s in. %s\n", number(m.data), number(m.size), l.done())
	l.first = true
}

// trailing writes the data p after the last member for -vvvv, or for -a,
// which makes it an error. more says that the file has more of it.
func (l *lzip) trailing(p []byte, more bool) error {
	if l.o.strict || l.verbosity >= 4 {
		l.message(trailingText(p, more))
	}
	if l.o.strict {
		return fileError("Trailing data not allowed.")
	}
	return nil
}

// trailingText shows the bytes p, which follow the last member. more says
// that the file has more of them.
func trailingText(p []byte, more bool) string {
	var b strings.Builder
	if more {
		b.WriteString("first bytes of ")
	}
	b.WriteString("trailing data = ")
	for _, c := range p {
		fmt.Fprintf(&b, "%02X ", c)
	}
	b.WriteByte('\'')
	for _, c := range p {
		if c < ' ' || c > '~' {
			c = '.'
		}
		b.WriteByte(c)
	}
	b.WriteByte('\'')
	return b.String()
}
