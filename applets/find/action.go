package find

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/date"
	"github.com/xo/hail/vfs"
)

// printNode is -print, -print0, -fprint and -fprint0.
type printNode struct {
	f   *finder
	w   *bufio.Writer
	end string
}

func (n *printNode) eval(e *entry) bool {
	w := n.w
	if w == nil {
		w = n.f.out
	}
	w.WriteString(e.path)
	w.WriteString(n.end)
	return true
}

// action reads the actions.
func (p *parser) action(name string) (node, error) {
	f := p.f
	switch name {
	case "-print":
		p.hasAction = true
		return &printNode{f: f, end: "\n"}, nil
	case "-print0":
		p.hasAction = true
		return &printNode{f: f, end: "\x00"}, nil
	case "-fprint", "-fprint0":
		a, err := p.arg(name)
		if err != nil {
			return nil, err
		}
		p.hasAction = true
		w, err := f.create(a)
		if err != nil {
			return nil, err
		}
		end := "\n"
		if name == "-fprint0" {
			end = "\x00"
		}
		return &printNode{f: f, w: w, end: end}, nil
	case "-printf", "-fprintf":
		var w *bufio.Writer
		if name == "-fprintf" {
			a, err := p.arg(name)
			if err != nil {
				return nil, err
			}
			if w, err = f.create(a); err != nil {
				return nil, err
			}
		}
		format, err := p.arg(name)
		if err != nil {
			return nil, err
		}
		p.hasAction = true
		return funcNode(func(e *entry) bool {
			out := w
			if out == nil {
				out = f.out
			}
			f.printf(out, format, e)
			return true
		}), nil
	case "-ls", "-fls":
		var w *bufio.Writer
		if name == "-fls" {
			a, err := p.arg(name)
			if err != nil {
				return nil, err
			}
			if w, err = f.create(a); err != nil {
				return nil, err
			}
		}
		p.hasAction = true
		return funcNode(func(e *entry) bool {
			out := w
			if out == nil {
				out = f.out
			}
			f.ls(out, e)
			return true
		}), nil
	case "-delete":
		p.hasAction = true
		f.depth = true
		return funcNode(f.delete), nil
	case "-exec", "-execdir", "-ok", "-okdir":
		var argv []string
		plus := false
		for {
			if p.i >= len(p.args) {
				return nil, errorf("missing argument to `%s'", name)
			}
			a := p.args[p.i]
			p.i++
			if a == ";" {
				break
			}
			if a == "+" && len(argv) > 0 && argv[len(argv)-1] == "{}" && !strings.HasPrefix(name, "-ok") {
				plus = true
				argv = argv[:len(argv)-1]
				break
			}
			argv = append(argv, a)
		}
		if len(argv) == 0 {
			return nil, errorf("missing argument to `%s'", name)
		}
		p.hasAction = true
		dir := strings.HasSuffix(name, "dir")
		ok := strings.HasPrefix(name, "-ok")
		p.usesOk = p.usesOk || ok
		if plus {
			b := &batch{f: f, argv: argv, dir: dir}
			f.batches = append(f.batches, b)
			return funcNode(b.add), nil
		}
		return funcNode(func(e *entry) bool { return f.exec(argv, e, dir, ok) }), nil
	}
	if strings.HasPrefix(name, "-") {
		return nil, errorf("unknown predicate %s", quoteTick(name))
	}
	return nil, errorf("paths must precede expression: %s", quoteTick(name))
}

// create creates the file name for -fprint and its kin.
func (f *finder) create(name string) (*bufio.Writer, error) {
	file, err := f.inv.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o666)
	if err != nil {
		return nil, errorf("%s: %s", f.inv.Quote(name), applet.ErrorText(err))
	}
	w := bufio.NewWriter(file)
	f.files = append(f.files, closer(func() error {
		err := w.Flush()
		if cerr := file.Close(); err == nil {
			err = cerr
		}
		return err
	}))
	return w, nil
}

// closer is a func that is an io.Closer.
type closer func() error

func (c closer) Close() error { return c() }

// delete removes the file of e, for -delete.
func (f *finder) delete(e *entry) bool {
	if e.path == "." {
		return true
	}
	fsys, name, err := f.inv.Resolve(e.path)
	if err == nil {
		err = vfs.Remove(fsys, name)
	}
	if err != nil {
		f.status = 1
		f.flushOut()
		var pe *fs.PathError
		if errors.As(err, &pe) {
			err = pe.Err
		}
		f.inv.Errorf("cannot delete %s: %s", f.inv.Quote(e.path), applet.ErrorText(err))
		return false
	}
	return true
}

// command returns the invocation of a program for -exec, in the directory
// dir, or in the working directory of find when dir is "".
func (f *finder) command(dir string) *applet.Invocation {
	child := *f.inv
	if dir != "" {
		child.Dir = f.inv.Abs(dir)
	}
	return &child
}

// run runs argv, and reports whether it exited with the status 0.
func (f *finder) run(child *applet.Invocation, argv []string) bool {
	f.flushOut()
	if f.inv.Runner == nil {
		f.fail(argv[0], errors.ErrUnsupported)
		return false
	}
	res, err := f.inv.Runner.Run(f.ctx, child, argv)
	if err != nil {
		var pe *fs.PathError
		if errors.As(err, &pe) {
			err = pe.Err
		}
		// GNU find reports a program that does not start, as its child
		// does, and its own status stays.
		f.flushOut()
		f.inv.Errorf("%s: %s", f.inv.Quote(argv[0]), applet.ErrorText(err))
		return false
	}
	return res.Status == 0 && res.Signal == 0
}

// exec runs the program of -exec, -execdir, -ok or -okdir for e.
func (f *finder) exec(argv []string, e *entry, inDir, ask bool) bool {
	name, dir := e.path, ""
	if inDir {
		dir = dirName(e.path)
		name = "./" + baseName(e.path)
		if strings.HasPrefix(e.path, "/") && dir == "/" {
			name = "/" + baseName(e.path)
		}
	}
	args := make([]string, len(argv))
	for i, a := range argv {
		args[i] = strings.ReplaceAll(a, "{}", name)
	}
	child := f.command(dir)
	if ask {
		f.flushOut()
		_, _ = io.WriteString(f.inv.Stderr, "< "+args[0]+" ... "+name+" > ? ")
		line, _ := bufio.NewReader(f.inv.Stdin).ReadString('\n')
		if !strings.HasPrefix(line, "y") && !strings.HasPrefix(line, "Y") {
			return false
		}
		child.Stdin = strings.NewReader("")
	}
	return f.run(child, args)
}

// batch is a command of -exec ... + that collects the names of files.
type batch struct {
	f     *finder
	argv  []string
	dir   bool
	names []string
	size  int
	// where is the directory of the names, for -execdir.
	where string
}

// maxBatch bounds the size of the names of one command.
const maxBatch = 128 * 1024

// add adds the file of e to the batch.
func (b *batch) add(e *entry) bool {
	name, where := e.path, ""
	if b.dir {
		where, name = dirName(e.path), "./"+baseName(e.path)
	}
	if len(b.names) > 0 && (b.size+len(name)+1 > maxBatch || where != b.where) {
		b.flush()
	}
	b.where = where
	b.names = append(b.names, name)
	b.size += len(name) + 1
	return true
}

// flush runs the command with the names it holds.
func (b *batch) flush() {
	if len(b.names) == 0 {
		return
	}
	argv := append(append([]string(nil), b.argv...), b.names...)
	b.names, b.size = nil, 0
	if !b.f.run(b.f.command(b.where), argv) {
		b.f.status = 1
	}
}

// printf writes the format of -printf for e.
func (f *finder) printf(w *bufio.Writer, format string, e *entry) {
	for i := 0; i < len(format); i++ {
		c := format[i]
		switch {
		case c == '\\' && i+1 < len(format):
			i++
			switch d := format[i]; d {
			case 'a':
				w.WriteByte('\a')
			case 'b':
				w.WriteByte('\b')
			case 'c':
				return
			case 'f':
				w.WriteByte('\f')
			case 'n':
				w.WriteByte('\n')
			case 'r':
				w.WriteByte('\r')
			case 't':
				w.WriteByte('\t')
			case 'v':
				w.WriteByte('\v')
			case '0':
				w.WriteByte(0)
			case '\\':
				w.WriteByte('\\')
			default:
				if d >= '0' && d <= '7' {
					n, j := 0, i
					for j < len(format) && j < i+3 && format[j] >= '0' && format[j] <= '7' {
						n = n*8 + int(format[j]-'0')
						j++
					}
					w.WriteByte(byte(n))
					i = j - 1
					continue
				}
				w.WriteByte('\\')
				w.WriteByte(d)
			}
		case c == '%' && i+1 < len(format):
			j := i + 1
			for j < len(format) && strings.IndexByte("-+ #0", format[j]) >= 0 {
				j++
			}
			for j < len(format) && (format[j] >= '0' && format[j] <= '9' || format[j] == '.') {
				j++
			}
			if j >= len(format) {
				w.WriteString(format[i:])
				return
			}
			spec := format[i+1 : j]
			d := format[j]
			var text string
			if (d == 'A' || d == 'C' || d == 'T') && j+1 < len(format) {
				j++
				text = f.timeText(fileTime(e.info, map[byte]byte{'A': 'a', 'C': 'c', 'T': 'm'}[d]), format[j])
			} else if d == '%' {
				text = "%"
			} else if d == 'S' {
				w.WriteString(sparseness(spec, e))
				i = j
				continue
			} else if d == 'Z' {
				// hail reads no contexts of SELinux, as GNU find on a
				// file system without them.
				f.status = 1
				f.flushOut()
				f.inv.Errorf("getfilecon failed: %s: %s", f.inv.Quote(e.path), applet.ErrorText(syscall.ENOTSUP))
			} else {
				text = f.directive(d, e)
			}
			w.WriteString(pad(spec, text))
			i = j
		default:
			w.WriteByte(c)
		}
	}
}

// sparseness returns the blocks of e over its size, for %S, in the form
// %g of printf with the flags and the width of spec.
func sparseness(spec string, e *entry) string {
	st := e.stat()
	v := 1.0
	switch size := e.info.Size(); {
	case size != 0:
		v = 512 * float64(st.Blocks) / float64(size)
	case st.Blocks != 0:
		v = math.Inf(1)
	}
	if math.IsInf(v, 0) {
		// a precision would cut the text
		width, _, _ := strings.Cut(spec, ".")
		return pad(width, "inf")
	}
	if !strings.Contains(spec, ".") {
		// printf of C writes %g with 6 digits, and Go with as many as
		// it needs.
		spec += ".6"
	}
	return fmt.Sprintf("%"+spec+"g", v)
}

// pad applies the flags and the width of a directive to text.
func pad(spec, text string) string {
	left := strings.Contains(spec, "-")
	width := strings.TrimLeft(spec, "-+ #0")
	if dot := strings.IndexByte(width, '.'); dot >= 0 {
		if prec, err := strconv.Atoi(width[dot+1:]); err == nil && prec < len(text) {
			text = text[:prec]
		}
		width = width[:dot]
	}
	n, err := strconv.Atoi(width)
	if err != nil || n <= len(text) {
		return text
	}
	if left {
		return text + strings.Repeat(" ", n-len(text))
	}
	return strings.Repeat(" ", n-len(text)) + text
}

// directive returns the text of the directive d of -printf.
func (f *finder) directive(d byte, e *entry) string {
	st := e.stat()
	switch d {
	case 'p':
		return e.path
	case 'f':
		return baseName(e.path)
	case 'h':
		return dirName(e.path)
	case 'P':
		rest := strings.TrimPrefix(e.path, e.start)
		return strings.TrimPrefix(rest, "/")
	case 'H':
		return e.start
	case 'd':
		return strconv.Itoa(e.depth)
	case 's':
		return strconv.FormatInt(e.info.Size(), 10)
	case 'm':
		return strconv.FormatUint(uint64(modeBits(e.info.Mode())), 8)
	case 'M':
		return modeString(e.info.Mode())
	case 'y':
		return string(typeLetter(e.info.Mode()))
	case 'Y':
		if e.linfo.Mode()&fs.ModeSymlink != 0 {
			if e.broken {
				return "N"
			}
			if info, err := f.inv.Stat(e.path); err == nil {
				return string(typeLetter(info.Mode()))
			}
			return "N"
		}
		return string(typeLetter(e.info.Mode()))
	case 'F':
		return f.fsType(e)
	case 'l':
		if e.linfo.Mode()&fs.ModeSymlink != 0 {
			t, _ := f.readLink(e.path)
			return t
		}
		return ""
	case 'u':
		if f.inv.Host.Users != nil {
			if u, err := f.inv.Host.Users.LookupUser("", st.UID, true); err == nil {
				return u.Name
			}
		}
		return strconv.Itoa(st.UID)
	case 'g':
		if f.inv.Host.Users != nil {
			if g, err := f.inv.Host.Users.LookupGroup("", st.GID, true); err == nil {
				return g.Name
			}
		}
		return strconv.Itoa(st.GID)
	case 'U':
		return strconv.Itoa(st.UID)
	case 'G':
		return strconv.Itoa(st.GID)
	case 'i':
		return strconv.FormatUint(st.Ino, 10)
	case 'n':
		return strconv.FormatUint(st.Nlink, 10)
	case 'D':
		return strconv.FormatUint(st.Dev, 10)
	case 'k':
		return strconv.FormatInt((st.Blocks+1)/2, 10)
	case 'b':
		return strconv.FormatInt(st.Blocks, 10)
	case 't', 'a', 'c':
		which := map[byte]byte{'t': 'm', 'a': 'a', 'c': 'c'}[d]
		t := fileTime(e.info, which).In(f.loc)
		return fmt.Sprintf("%s %s %2d %02d:%02d:%02d.%09d0 %d", t.Weekday().String()[:3], t.Month().String()[:3], t.Day(), t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), t.Year())
	}
	return "%" + string(d)
}

// timeText returns the time t as the letter k of %T asks.
func (f *finder) timeText(t time.Time, k byte) string {
	t = t.In(f.loc)
	frac := fmt.Sprintf(".%09d0", t.Nanosecond())
	switch k {
	case '@':
		return strconv.FormatInt(t.Unix(), 10) + frac
	case 'S':
		return fmt.Sprintf("%02d", t.Second()) + frac
	case 'T':
		return fmt.Sprintf("%02d:%02d:%02d", t.Hour(), t.Minute(), t.Second()) + frac
	case '+':
		return fmt.Sprintf("%04d-%02d-%02d+%02d:%02d:%02d", t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second()) + frac
	}
	s, err := date.String(t, "%"+string(k))
	if err != nil {
		return ""
	}
	return s
}

// modeBits returns the permission bits of m with the bits of set-user-ID,
// set-group-ID and sticky, as stat gives them.
func modeBits(m fs.FileMode) uint32 {
	bits := uint32(m.Perm())
	if m&fs.ModeSetuid != 0 {
		bits |= 0o4000
	}
	if m&fs.ModeSetgid != 0 {
		bits |= 0o2000
	}
	if m&fs.ModeSticky != 0 {
		bits |= 0o1000
	}
	return bits
}

// modeString returns m as ls -l writes it, such as "-rw-r--r--".
func modeString(m fs.FileMode) string {
	b := []byte("----------")
	switch typeLetter(m) {
	case 'd':
		b[0] = 'd'
	case 'l':
		b[0] = 'l'
	case 'p':
		b[0] = 'p'
	case 's':
		b[0] = 's'
	case 'c':
		b[0] = 'c'
	case 'b':
		b[0] = 'b'
	}
	const rwx = "rwxrwxrwx"
	for i := 0; i < 9; i++ {
		if m&(1<<uint(8-i)) != 0 {
			b[i+1] = rwx[i]
		}
	}
	special := func(i int, on bool, set, unset byte) {
		if !on {
			return
		}
		if b[i] == 'x' || b[i] == 't' || b[i] == 's' {
			b[i] = set
		} else {
			b[i] = unset
		}
	}
	special(3, m&fs.ModeSetuid != 0, 's', 'S')
	special(6, m&fs.ModeSetgid != 0, 's', 'S')
	special(9, m&fs.ModeSticky != 0, 't', 'T')
	return string(b)
}

// ls writes the line of -ls for e, as GNU find writes it.
func (f *finder) ls(w *bufio.Writer, e *entry) {
	st := e.stat()
	user := f.directive('u', e)
	group := f.directive('g', e)
	t := fileTime(e.info, 'm').In(f.loc)
	when := t.Format("Jan _2 15:04")
	if d := f.now.Sub(t); d > 182*24*time.Hour || d < -time.Hour {
		when = t.Format("Jan _2  2006")
	}
	fmt.Fprintf(w, "%9d %6d %s %3d %-8s %-8s %8d %s %s", st.Ino, (st.Blocks+1)/2, modeString(e.info.Mode()), st.Nlink, user, group, e.info.Size(), when, e.path)
	if e.linfo.Mode()&fs.ModeSymlink != 0 {
		t, _ := f.readLink(e.path)
		w.WriteString(" -> " + t)
	}
	w.WriteByte('\n')
}
