// Package sed is the applet sed. Its engine is a copy of Go.Sed
// (github.com/rwtodd/Go.Sed) in applets/sed/internal/gosed, which hail
// keeps and changes, with the POSIX expressions of the package regex of
// hail. The maintainer decided on 2026-12-12 that sed is an applet on
// Go.Sed, which need not match GNU sed in every case, and then that hail
// keeps a copy of it (W138). The command line, the messages and the
// statuses follow GNU sed 4.10 (D51). docs/APPLETS.md lists the
// differences.
package sed

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"math"
	"math/rand/v2"
	"path"
	"strings"
	"syscall"

	"github.com/xo/ox"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/sed/internal/gosed"
	"github.com/xo/hail/regex"
	"github.com/xo/hail/vfs"
)

// Sed is the applet sed.
var Sed = &applet.Command{Name: "sed", Run: run}

// The statuses of GNU sed.
const (
	// statusBad is the status of a bad command line or script.
	statusBad = 1
	// statusMissing is the status when an input file cannot be read.
	statusMissing = 2
	// statusFatal is the status of an error of input or output, after
	// which GNU sed stops.
	statusFatal = 4
)

// synopsis is the line of usage of GNU sed.
const synopsis = "Usage: sed [OPTION]... {script-only-if-no-other-script} [input-file]..."

// cmd is one run of sed.
type cmd struct {
	inv    *applet.Invocation
	engine *gosed.Engine

	quiet, extended, separate, unbuffered bool
	// posix refuses the extensions of GNU, as sed --posix.
	posix bool
	// script is the script, for the places in the messages.
	script                   *script
	follow, sandbox, inPlace bool
	suffix                   string
	// lineLen is the length of the lines of the command l.
	lineLen int
	// nullData separates the lines with NUL bytes, as sed -z.
	nullData bool
	// debug prints the program and a trace of each cycle, as sed --debug.
	debug bool

	// outputs holds the files of w, which close at the end.
	outputs []*output
	status  int
	// quitStatus is the exit status of q or Q, which a status of an error
	// replaces, as in GNU sed.
	quitStatus int
}

// output is a file of w.
type output struct {
	name string
	w    *bufio.Writer
	f    io.Closer
}

// writeError is an error of a write to the output.
type writeError struct {
	err error
}

func (e *writeError) Error() string {
	return e.err.Error()
}

func (e *writeError) Unwrap() error {
	return e.err
}

// run runs sed.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	c := &cmd{inv: inv, lineLen: 70}
	var s script
	ops, res, ok := inv.Parse(applet.Spec{
		Usage:    "edit each line of the input files with a script",
		Operands: "{SCRIPT-IF-NO-OTHER-SCRIPT} [FILE]...",
		Synopsis: synopsis,
		LongOptions: []string{"binary", "regexp-extended", "debug", "in-place", "expression", "file",
			"line-length", "null-data", "zero-terminated", "quiet", "posix", "silent", "sandbox",
			"separate", "unbuffered", "version", "help", "follow-symlinks"},
		Flags: ox.Flags().
			Bool("quiet", "do not print the pattern space at the end of each cycle", ox.Short("n"), ox.Aliases("silent"), ox.Bind(&c.quiet)).
			Bool("debug", "print the program, and a trace of each cycle", ox.Bind(&c.debug)).
			Var("expression", "add SCRIPT to the commands", ox.HookT, ox.Short("e"), ox.Spec("SCRIPT"),
				ox.Default(func(_ *ox.Context, text string) { s.addExpr(text, c.extended, c.posix) })).
			Var("file", "add the commands in SCRIPT-FILE, or of the standard input for -", ox.HookT, ox.Short("f"), ox.Spec("SCRIPT-FILE"),
				ox.Default(func(_ *ox.Context, name string) error { return c.addFile(&s, name) })).
			Bool("follow-symlinks", "edit the file that a symbolic link names, with -i", ox.Bind(&c.follow)).
			Var("in-place", "edit the files in place, and keep each file before as a backup with the SUFFIX", ox.HookT, ox.Short("i"), ox.OptionalValue("SUFFIX"),
				ox.Default(func(_ *ox.Context, suffix string) { c.inPlace, c.separate, c.suffix = true, true, suffix })).
			Var("line-length", "wrap the lines of the command l at the length N, or never for 0", ox.HookT, ox.Short("l"), ox.Spec("N"),
				ox.Default(func(_ *ox.Context, n string) { c.lineLen = gosed.Atoi(n) })).
			Bool("posix", "refuse the extensions of GNU sed", ox.Bind(&c.posix)).
			Bool("regexp-extended", "read extended regular expressions", ox.Short("E"), ox.Aliases("r"), ox.Bind(&c.extended)).
			Bool("separate", "read the files one at a time, and not as one stream", ox.Short("s"), ox.Bind(&c.separate)).
			Bool("sandbox", "refuse the commands e, r, R, w and W", ox.Bind(&c.sandbox)).
			Bool("unbuffered", "read as little as it can, and write each line at once", ox.Short("u"), ox.Bind(&c.unbuffered)).
			Bool("null-data", "separate the lines with NUL bytes", ox.Bind(&c.nullData), ox.Short("z"), ox.Aliases("zero-terminated")).
			Bool("binary", "accepted, and ignored", ox.Short("b"), ox.Hidden(true)),
	})
	if !ok {
		return res
	}
	if len(s.pieces) == 0 {
		if len(ops) == 0 {
			return inv.Usage(statusBad, "")
		}
		// the operand comes after every option, as in GNU sed
		s.addExpr(ops[0], c.extended, c.posix)
		ops = ops[1:]
	}
	if res, ok := c.compile(ctx, &s); !ok {
		c.closeOutputs()
		return res
	}
	if c.debug {
		if _, err := io.WriteString(inv.Stdout, c.engine.Program()); err != nil {
			c.closeOutputs()
			return inv.WriteError(err)
		}
	}
	err := c.runAll(ctx, ops)
	if cerr := c.closeOutputs(); err == nil {
		err = cerr
	}
	var we *writeError
	switch {
	case err == nil:
	case ctx.Err() != nil:
		return applet.Canceled(ctx)
	case errors.As(err, &we):
		if res := inv.WriteError(we.err); res.Signal != 0 {
			return res
		}
		return applet.Exit(statusFatal)
	default:
		// the error is written already
		return applet.Exit(c.status)
	}
	if c.status == 0 {
		return applet.Exit(c.quitStatus)
	}
	return applet.Exit(c.status)
}

// runAll runs the engine on the files ops, as the flags say.
func (c *cmd) runAll(ctx context.Context, ops []string) error {
	if c.inPlace && len(ops) == 0 {
		c.inv.Errorf("no input files")
		c.status = statusFatal
		return errRead
	}
	if len(ops) == 0 {
		ops = []string{"-"}
	}
	c.unbuffered = c.unbuffered || c.inv.IsTerminal(1)
	if c.inPlace {
		return c.editAll(ctx, ops)
	}
	out := bufio.NewWriterSize(c.inv.Stdout, 32*1024)
	if !c.separate {
		if _, err := c.stream(ctx, ops, out); err != nil {
			return err
		}
		return flush(out)
	}
	for _, name := range ops {
		quit, err := c.stream(ctx, []string{name}, out)
		if err != nil {
			return err
		}
		if quit {
			break
		}
	}
	return flush(out)
}

// addFile adds the commands of the file name of -f to the script s.
func (c *cmd) addFile(s *script, name string) error {
	var r io.Reader = c.inv.Stdin
	if name != "-" {
		f, err := c.inv.Open(name)
		if err != nil {
			c.inv.Errorf("couldn't open file %s: %s", name, applet.ErrorText(err))
			return &applet.Stop{Status: statusFatal}
		}
		defer f.Close()
		r = f
	}
	b, err := io.ReadAll(r)
	if err != nil {
		c.inv.Errorf("read error on %s: %s", name, applet.ErrorText(err))
		return &applet.Stop{Status: statusFatal}
	}
	s.addFile(name, string(b), c.extended, c.posix)
	return nil
}

// compile compiles the script s. ok is false when sed must end with res.
// The command e runs under ctx.
func (c *cmd) compile(ctx context.Context, s *script) (res applet.Result, ok bool) {
	c.script = s
	src := s.String()
	// GNU sed reads "#n" on the first line alone of the first piece as -n
	first := s.pieces[0].text
	quiet := c.quiet || first == "#n" || strings.HasPrefix(first, "#n\n")
	_, posixlyCorrect := c.inv.Env.Lookup("POSIXLY_CORRECT")
	engine, err := gosed.New(strings.NewReader(src), gosed.Options{
		Quiet:          quiet,
		Extended:       c.extended,
		Posix:          c.posix,
		PosixlyCorrect: posixlyCorrect,
		Pieces:         s.enginePieces(),
		Warn:           func(text string) { c.inv.Errorf("warning: %s", text) },
		UTF8:           c.inv.LocaleUTF8("LC_CTYPE"),
		Files:          c,
		Sandbox:        c.sandbox,
		LineLength:     c.lineLen,
		Version:        applet.Known("sed").Release,
		NullData:       c.nullData,
		Debug:          c.debug,
		// with -i the output goes to the files, and the trace to the
		// standard output, as in GNU sed
		DebugOutput: c.debugOutput(),
		Run: func(command string) ([]byte, error) {
			return c.runShell(ctx, command)
		},
	})
	var se *gosed.SandboxError
	var pe *gosed.ScriptError
	var fe *gosed.FileError
	var le *gosed.LabelError
	switch {
	case errors.As(err, &se):
		c.inv.Errorf("%s: %s", s.where(se.Off, false), se.Error())
		return applet.Exit(statusBad), false
	case errors.As(err, &pe):
		c.inv.Errorf("%s: %s", s.where(pe.Off, pe.End), pe.Error())
		return applet.Exit(statusBad), false
	case errors.As(err, &le):
		c.inv.Errorf("%s", le.Error())
		return applet.Exit(statusFatal), false
	case errors.As(err, &fe):
		c.inv.Errorf("couldn't open file %s: %s", fe.Name, applet.ErrorText(fe.Err))
		return applet.Exit(statusFatal), false
	case err != nil:
		c.inv.Errorf("%s", err.Error())
		return applet.Exit(statusBad), false
	}
	c.engine = engine
	return applet.Result{}, true
}

// debugOutput returns where the trace of --debug goes: the standard output
// with -i, and nil, for the output of the stream, without it.
func (c *cmd) debugOutput() io.Writer {
	if c.inPlace {
		return c.inv.Stdout
	}
	return nil
}

// delim returns the byte that ends a line: a newline, or a NUL byte for
// -z.
func (c *cmd) delim() byte {
	if c.nullData {
		return 0
	}
	return '\n'
}

// runShell runs the command command of e as sh -c, through the runner of
// the invocation, as GNU sed runs it through popen. The command reads the
// standard input of sed, and writes its errors to the standard error of
// sed. runShell returns what the command writes to its standard output.
// Its exit status does not matter, as in GNU sed.
func (c *cmd) runShell(ctx context.Context, command string) ([]byte, error) {
	if c.inv.Runner == nil {
		return nil, errSubprocess
	}
	var out bytes.Buffer
	child := *c.inv
	child.Stdout = &out
	if _, err := c.inv.Runner.Run(ctx, &child, []string{"sh", "-c", command}); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errSubprocess
	}
	return out.Bytes(), nil
}

// errSubprocess is the error of e when its command does not run, with the
// message of GNU sed.
var errSubprocess = errors.New("error in subprocess")

// ReadFile reads the file name of the command r or R, through the
// invocation.
// /dev/stdin is the standard input.
func (c *cmd) ReadFile(name string) ([]byte, error) {
	if name == "/dev/stdin" {
		return io.ReadAll(c.inv.Stdin)
	}
	f, err := c.inv.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(f)
	if err != nil {
		c.inv.Errorf("read error on %s: %s", name, applet.ErrorText(err))
		return nil, errRead
	}
	return b, nil
}

// Create opens the file name of the command w or W, empty, through the
// invocation. /dev/stderr is the standard error. The engine writes
// /dev/stdout itself.
func (c *cmd) Create(name string) (io.Writer, error) {
	o := &output{name: name}
	if name == "/dev/stderr" {
		o.w = bufio.NewWriter(c.inv.Stderr)
	} else {
		f, err := c.inv.OpenFile(name, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_TRUNC, 0o666)
		if err != nil {
			return nil, err
		}
		o.w, o.f = bufio.NewWriter(f), f
	}
	c.outputs = append(c.outputs, o)
	return o.w, nil
}

// closeOutputs writes and closes the files of w, and returns the first
// error, after it reports it.
func (c *cmd) closeOutputs() error {
	var first error
	for _, o := range c.outputs {
		err := o.w.Flush()
		if o.f != nil {
			if cerr := o.f.Close(); err == nil {
				err = cerr
			}
		}
		if err != nil && first == nil {
			c.inv.Errorf("couldn't write to %s: %s", o.name, applet.ErrorText(err))
			c.status = statusFatal
			first = errRead
		}
	}
	c.outputs = nil
	return first
}

// stream runs the engine once on the files names, read as one stream, and
// writes to out. quit is true when the command q ended the script.
func (c *cmd) stream(ctx context.Context, names []string, out *bufio.Writer) (quit bool, err error) {
	src := &source{c: c, names: names}
	// q ends the stream with the file still open. sed -i then renames
	// over it, which Windows refuses while it is open.
	defer src.close()
	size := 32 * 1024
	if c.unbuffered {
		// The engine writes into the buffer of each Read until the buffer
		// is full. With a buffer of one byte, every byte that it writes
		// comes back to the applet before the engine reads more input,
		// and the source writes it out before it waits for input.
		size = 1
		src.flush = func() error { return flush(out) }
	}
	r := c.engine.Wrap(src)
	defer func() {
		off := int64(math.MaxInt64)
		if quit {
			off = r.Offset()
		}
		src.report(off)
	}()
	buf := make([]byte, size)
	for i := 0; ; i++ {
		if i%1024 == 0 && ctx.Err() != nil {
			return false, ctx.Err()
		}
		n, err := r.Read(buf)
		if n > 0 {
			if _, werr := out.Write(buf[:n]); werr != nil {
				return false, &writeError{werr}
			}
		}
		var we *writeError
		var pe *gosed.ScriptError
		switch {
		case err == io.EOF:
			if r.Quit() {
				c.quitStatus = r.Status()
			}
			return r.Quit(), nil
		case errors.Is(err, errRead):
			c.status = statusFatal
			if ferr := flush(out); ferr != nil {
				return false, ferr
			}
			return false, err
		case errors.As(err, &we):
			return false, err
		case err != nil && ctx.Err() != nil:
			return false, ctx.Err()
		case errors.As(err, &pe):
			// an error of the script that GNU sed finds as it runs, as
			// an empty expression with none before it. GNU sed writes
			// the output that it holds after the message.
			c.inv.Errorf("%s: %s", c.script.where(pe.Off, pe.End), pe.Error())
			c.status = statusBad
			if ferr := flush(out); ferr != nil {
				return false, ferr
			}
			return false, errRead
		case err != nil:
			c.inv.Errorf("%s", err.Error())
			c.status = statusFatal
			if ferr := flush(out); errors.Is(err, regex.ErrLimit) && ferr != nil {
				return false, ferr
			}
			return false, errRead
		}
	}
}

// flush writes what out holds.
func flush(out *bufio.Writer) error {
	if err := out.Flush(); err != nil {
		return &writeError{err}
	}
	return nil
}

// editAll edits each file of names in place, for -i, up to the command q.
func (c *cmd) editAll(ctx context.Context, names []string) error {
	for _, name := range names {
		quit, err := c.edit(ctx, name)
		if err != nil || quit {
			return err
		}
	}
	return nil
}

// edit edits the file name in place. It writes the output to a new file in
// the same folder, and renames that file over name, as GNU sed does. With
// a suffix, the file before is renamed first to the name of its backup.
// quit is true when the command q ended the script.
func (c *cmd) edit(ctx context.Context, name string) (quit bool, err error) {
	target := name
	if c.follow {
		if p, err := c.inv.PhysicalPath(name, true); err == nil {
			target = p
		}
	}
	fi, err := c.inv.Stat(target)
	if err != nil {
		c.inv.Errorf("can't read %s: %s", name, applet.ErrorText(err))
		c.status = max(c.status, statusMissing)
		return false, nil
	}
	if !fi.Mode().IsRegular() {
		c.inv.Errorf("couldn't edit %s: not a regular file", name)
		c.status = statusFatal
		return false, errRead
	}
	dir := path.Dir(target)
	tmp, f, done, err := c.createTemp(dir)
	if err != nil {
		c.inv.Errorf("couldn't open temporary file %s/sedXXXXXX: %s", dir, applet.ErrorText(err))
		c.status = statusFatal
		return false, errRead
	}
	defer done()
	remove := func() {
		if fsys, rel, err := c.inv.Resolve(tmp); err == nil {
			_ = vfs.Remove(fsys, rel)
		}
	}
	c.keepAttrs(tmp, fi)
	out := bufio.NewWriterSize(f, 32*1024)
	quit, err = c.stream(ctx, []string{target}, out)
	if err == nil {
		err = flush(out)
	}
	if cerr := f.Close(); err == nil && cerr != nil {
		err = &writeError{cerr}
	}
	var we *writeError
	if errors.As(err, &we) {
		c.inv.Errorf("couldn't write to %s: %s", tmp, applet.ErrorText(we.err))
		c.status = statusFatal
		err = errRead
	}
	if err != nil {
		remove()
		return false, err
	}
	if c.suffix != "" {
		if err := c.rename(target, backupName(target, c.suffix)); err != nil {
			remove()
			c.inv.Errorf("cannot rename %s: %s", target, applet.ErrorText(err))
			c.status = statusFatal
			return false, errRead
		}
	}
	err = c.rename(tmp, target)
	done()
	if err != nil {
		remove()
		c.inv.Errorf("cannot rename %s: %s", tmp, applet.ErrorText(err))
		c.status = statusFatal
		return false, errRead
	}
	return quit, nil
}

// createTemp creates a new file in the folder dir, with a name such as
// GNU sed gives it, and returns its name and the file. done is that of
// [applet.Invocation.OpenUnfinished].
func (c *cmd) createTemp(dir string) (name string, f vfs.File, done func(), err error) {
	const letters = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
	for range 100 {
		b := make([]byte, 6)
		for i := range b {
			b[i] = letters[rand.IntN(len(letters))]
		}
		name = dir + "/sed" + string(b)
		f, done, err = c.inv.OpenUnfinished(name, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_EXCL, 0o600)
		if err == nil {
			return name, f, done, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			break
		}
	}
	return "", nil, nil, err
}

// keepAttrs gives the new file tmp the mode of the file that fi describes,
// and its owner where it can, as GNU sed does.
func (c *cmd) keepAttrs(tmp string, fi fs.FileInfo) {
	fsys, rel, err := c.inv.Resolve(tmp)
	if err != nil {
		return
	}
	_ = vfs.Chmod(fsys, rel, fi.Mode()&(fs.ModePerm|fs.ModeSetuid|fs.ModeSetgid|fs.ModeSticky))
	if st, ok := vfs.StatOf(fi); ok {
		_ = vfs.Chown(fsys, rel, st.UID, st.GID)
	}
}

// rename renames the file from to the name to.
func (c *cmd) rename(from, to string) error {
	ffs, frel, err := c.inv.Resolve(from)
	if err != nil {
		return err
	}
	tfs, trel, err := c.inv.Resolve(to)
	if err != nil {
		return err
	}
	if ffs != tfs {
		return &fs.PathError{Op: "rename", Path: to, Err: syscall.EXDEV}
	}
	return vfs.Rename(ffs, frel, trel)
}

// backupName returns the name of the backup of the file name for the
// suffix suffix. As in GNU sed, each * in the suffix stands for the base
// name of the file, and a suffix with a / names a path of its own.
// Otherwise the suffix goes after the name.
func backupName(name, suffix string) string {
	if !strings.Contains(suffix, "*") {
		return name + suffix
	}
	dir, base := path.Split(name)
	b := strings.ReplaceAll(suffix, "*", base)
	if strings.Contains(b, "/") {
		return b
	}
	return dir + b
}
