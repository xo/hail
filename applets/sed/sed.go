// Package sed is the applet sed, on the engine of the module Go.Sed
// (github.com/rwtodd/Go.Sed). The maintainer decided on 2026-12-12 that
// sed is an applet on that module, which need not match GNU sed in every
// case (W138). The command line, the messages and the statuses follow GNU
// sed 4.10 (D51).
//
// Go.Sed reads the regular expressions of Go, not POSIX ones, and writes $1
// for a group in a replacement, where GNU sed writes \1. It has no command
// e, l, F, z, Q, R, T, W or v. The applet refuses the commands r and w,
// because Go.Sed reads and writes their files with the package os, outside
// the invocation (D49). So the applet always runs as GNU sed --sandbox
// runs. docs/APPLETS.md lists the other differences.
package sed

import (
	"bufio"
	"context"
	"errors"
	"io"
	"io/fs"
	"math/rand/v2"
	"path"
	"strings"
	"syscall"

	gosed "github.com/rwtodd/Go.Sed/sed"
	"github.com/xo/ox"

	"github.com/xo/hail/applet"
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

	quiet, separate, unbuffered, follow bool
	inPlace                             bool
	suffix                              string

	status int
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
	c := &cmd{inv: inv}
	var s script
	var refused string
	ops, res, ok := inv.Parse(applet.Spec{
		Usage:    "edit each line of the input files with a script, on the engine of Go.Sed",
		Operands: "{SCRIPT-IF-NO-OTHER-SCRIPT} [FILE]...",
		Synopsis: synopsis,
		LongOptions: []string{"binary", "regexp-extended", "debug", "in-place", "expression", "file",
			"line-length", "null-data", "zero-terminated", "quiet", "posix", "silent", "sandbox",
			"separate", "unbuffered", "version", "help", "follow-symlinks"},
		Flags: ox.Flags().
			Bool("quiet", "do not print the pattern space at the end of each cycle", ox.Short("n"), ox.Aliases("silent"), ox.Bind(&c.quiet)).
			Hook("debug", "not supported", func(*ox.Context) { refused = "--debug" }).
			Var("expression", "add SCRIPT to the commands", ox.HookT, ox.Short("e"), ox.Spec("SCRIPT"),
				ox.Default(func(_ *ox.Context, text string) { s.addExpr(text) })).
			Var("file", "add the commands in SCRIPT-FILE, or of the standard input for -", ox.HookT, ox.Short("f"), ox.Spec("SCRIPT-FILE"),
				ox.Default(func(_ *ox.Context, name string) error { return c.addFile(&s, name) })).
			Bool("follow-symlinks", "edit the file that a symbolic link names, with -i", ox.Bind(&c.follow)).
			Var("in-place", "edit the files in place, and keep each file before as a backup with the SUFFIX", ox.HookT, ox.Short("i"), ox.OptionalValue("SUFFIX"),
				ox.Default(func(_ *ox.Context, suffix string) { c.inPlace, c.separate, c.suffix = true, true, suffix })).
			String("line-length", "accepted, for the command l, which Go.Sed does not have", ox.Short("l"), ox.Spec("N")).
			Bool("posix", "accepted, and ignored").
			Hook("regexp-extended", "accepted: the expressions are those of the package regexp of Go", func(*ox.Context) {}, ox.Short("E"), ox.Aliases("r")).
			Bool("separate", "read the files one at a time, and not as one stream", ox.Short("s"), ox.Bind(&c.separate)).
			Bool("sandbox", "refuse the commands r and w, which the applet always does").
			Bool("unbuffered", "read as little as it can, and write each line at once", ox.Short("u"), ox.Bind(&c.unbuffered)).
			Hook("null-data", "not supported", func(*ox.Context) { refused = "--null-data" }, ox.Short("z"), ox.Aliases("zero-terminated")).
			Bool("binary", "accepted, and ignored", ox.Short("b"), ox.Hidden(true)),
	})
	if !ok {
		return res
	}
	if refused != "" {
		inv.Errorf("the option %s is not supported", refused)
		return applet.Exit(statusBad)
	}
	if len(s.pieces) == 0 {
		if len(ops) == 0 {
			return inv.Usage(statusBad, "")
		}
		s.addExpr(ops[0])
		ops = ops[1:]
	}
	if res, ok := c.compile(&s); !ok {
		return res
	}
	if c.inPlace && len(ops) == 0 {
		inv.Errorf("no input files")
		return applet.Exit(statusFatal)
	}
	if len(ops) == 0 {
		ops = []string{"-"}
	}
	c.unbuffered = c.unbuffered || inv.IsTerminal(1)
	var err error
	switch {
	case c.inPlace:
		err = c.editAll(ctx, ops)
	case c.separate:
		out := bufio.NewWriterSize(inv.Stdout, 32*1024)
		for _, name := range ops {
			if err = c.stream(ctx, []string{name}, out); err != nil {
				break
			}
		}
		if err == nil {
			err = flush(out)
		}
	default:
		out := bufio.NewWriterSize(inv.Stdout, 32*1024)
		if err = c.stream(ctx, ops, out); err == nil {
			err = flush(out)
		}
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
		return applet.Exit(statusFatal)
	}
	return applet.Exit(c.status)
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
	text := string(b)
	// a newline ends the last line of the file, and the join of the
	// pieces adds one
	s.addFile(name, strings.TrimSuffix(text, "\n"))
	return nil
}

// compile refuses the commands r and w in the script s, and compiles it
// with Go.Sed. ok is false when sed must end with res.
func (c *cmd) compile(s *script) (res applet.Result, ok bool) {
	src := s.String()
	toks := scan(src)
	if toks.file >= 0 {
		c.inv.Errorf("%s: e/r/w commands disabled in sandbox mode", s.where(toks.file))
		return applet.Exit(statusBad), false
	}
	if err := checkParts(src, toks.ends); err != nil {
		c.inv.Errorf("%s", err.Error())
		return applet.Exit(statusBad), false
	}
	// GNU sed reads "#n" on the first line alone as -n
	quiet := c.quiet || src == "#n" || strings.HasPrefix(src, "#n\n")
	newEngine := gosed.New
	if quiet {
		newEngine = gosed.NewQuiet
	}
	engine, err := newEngine(strings.NewReader(src))
	if err != nil {
		c.inv.Errorf("%s", err.Error())
		return applet.Exit(statusBad), false
	}
	c.engine = engine
	return applet.Result{}, true
}

// partTokens is the number of tokens between two parts that checkParts
// compiles. The lexer of Go.Sed sends its tokens to the parser through a
// channel that holds 128 tokens.
const partTokens = 120

// checkParts compiles the parts of the script src that end at each
// partTokens tokens, with ends from scan. It returns the first error of
// the parser of Go.Sed that is not about the end of a part.
//
// The lexer of Go.Sed runs on a goroutine of its own, and sends tokens
// through a channel that holds 128. The parser stops at its first error,
// and New waits for the lexer to end. So when more than 128 tokens come
// after an error, the lexer blocks for ever, and so does New. The parser
// reads the tokens of a part as it reads them in the whole script, so an
// error in a part is the error of the whole script. Each part ends at most
// partTokens tokens after the part before it, which the parser read to its
// end. So the parser of each part, and then of the whole script, reads all
// but partTokens tokens at least, and the lexer cannot block.
func checkParts(src string, ends []int) error {
	runes := []rune(src)
	for i := partTokens; i < len(ends); i += partTokens {
		_, err := gosed.New(strings.NewReader(string(runes[:ends[i-1]])))
		if err != nil && !partEnd(err) {
			return err
		}
	}
	return nil
}

// partEnd reports whether the error err of the parser of Go.Sed comes from
// the end of a part, and so is no error of the whole script: the end of
// the tokens, a block that the part does not close, or a label that comes
// after the part.
func partEnd(err error) bool {
	msg := err.Error()
	return msg == "Unexpected end of script!" ||
		msg == "It looks like you are missing a closing brace!" ||
		strings.HasPrefix(msg, "unknown label ")
}

// stream runs the engine once on the files names, read as one stream, and
// writes to out.
func (c *cmd) stream(ctx context.Context, names []string, out *bufio.Writer) error {
	src := &source{c: c, names: names}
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
	buf := make([]byte, size)
	for i := 0; ; i++ {
		if i%1024 == 0 && ctx.Err() != nil {
			return ctx.Err()
		}
		n, err := r.Read(buf)
		if n > 0 {
			if _, werr := out.Write(buf[:n]); werr != nil {
				return &writeError{werr}
			}
		}
		switch {
		case err == io.EOF:
			return nil
		case errors.Is(err, errRead):
			return err
		case err != nil:
			var we *writeError
			if errors.As(err, &we) {
				return err
			}
			c.inv.Errorf("%s", err.Error())
			return errRead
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

// editAll edits each file of names in place, for -i.
func (c *cmd) editAll(ctx context.Context, names []string) error {
	for _, name := range names {
		if err := c.edit(ctx, name); err != nil {
			return err
		}
	}
	return nil
}

// edit edits the file name in place. It writes the output to a new file in
// the same folder, and renames that file over name, as GNU sed does. With
// a suffix, the file before is renamed first to the name of its backup.
func (c *cmd) edit(ctx context.Context, name string) error {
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
		return nil
	}
	if !fi.Mode().IsRegular() {
		c.inv.Errorf("couldn't edit %s: not a regular file", name)
		return errRead
	}
	dir := path.Dir(target)
	tmp, f, err := c.createTemp(dir)
	if err != nil {
		c.inv.Errorf("couldn't open temporary file %s/sedXXXXXX: %s", dir, applet.ErrorText(err))
		return errRead
	}
	remove := func() {
		if fsys, rel, err := c.inv.Resolve(tmp); err == nil {
			_ = vfs.Remove(fsys, rel)
		}
	}
	c.keepAttrs(tmp, fi)
	out := bufio.NewWriterSize(f, 32*1024)
	err = c.stream(ctx, []string{target}, out)
	if err == nil {
		err = flush(out)
	}
	if cerr := f.Close(); err == nil && cerr != nil {
		err = &writeError{cerr}
	}
	var we *writeError
	if errors.As(err, &we) {
		c.inv.Errorf("couldn't write to %s: %s", tmp, applet.ErrorText(we.err))
		err = errRead
	}
	if err != nil {
		remove()
		return err
	}
	if c.suffix != "" {
		if err := c.rename(target, backupName(target, c.suffix)); err != nil {
			remove()
			c.inv.Errorf("cannot rename %s: %s", target, applet.ErrorText(err))
			return errRead
		}
	}
	if err := c.rename(tmp, target); err != nil {
		remove()
		c.inv.Errorf("cannot rename %s: %s", tmp, applet.ErrorText(err))
		return errRead
	}
	return nil
}

// createTemp creates a new file in the folder dir, with a name such as
// GNU sed gives it, and returns its name and the file.
func (c *cmd) createTemp(dir string) (string, vfs.File, error) {
	const letters = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
	var err error
	for range 100 {
		b := make([]byte, 6)
		for i := range b {
			b[i] = letters[rand.IntN(len(letters))]
		}
		name := dir + "/sed" + string(b)
		var f vfs.File
		f, err = c.inv.OpenFile(name, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_EXCL, 0o600)
		if err == nil {
			return name, f, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			break
		}
	}
	return "", nil, err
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
