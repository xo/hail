// Package brotli holds the applet brotli, which follows brotli 1.2.1 (D47,
// D51). It reads and writes the format of RFC 7932. Under the names brcat
// and unbrotli it decompresses, as the program does.
//
// The module github.com/andybalholm/brotli, a pure Go port of the library of
// brotli, codes the data. The compressed bytes can differ from those of the
// program, which D63 allows. The module has no dictionary, so -D is an
// error. It writes no window above 24 bits, so --large_window with a larger
// value gives a window of 24 bits, which each decoder reads. The applet
// reads a large window up to 28 bits.
//
// The command line and the messages follow the source of brotli, which is
// under the MIT license.
package brotli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"
	"syscall"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// Brotli is the applet brotli.
var Brotli = &applet.Command{Name: "brotli", Run: run}

// block is the size of the buffers of the program. It sets how much of the
// data of a corrupt file the program writes before it finds the fault.
const block = 512 << 10

// helpText is the help, after the line of usage.
const helpText = `
Compress or decompress files in the brotli format. With no FILE, or when FILE is
-, read the standard input.

Flags:
  -0 to -9                     the level of compression
  -c, --stdout                 write to the standard output
  -d, --decompress             decompress
  -f, --force                  overwrite files, and use a terminal for data
  -h, --help                   show this help and exit
  -j, --rm                     remove each input file
  -k, --keep                   keep the input files (default)
  -n, --no-copy-stat           do not copy the times, mode and owner of a file
  -o FILE, --output=FILE       write to FILE
  -q NUM, --quality=NUM        the level of compression, 0 to 11 (default 11)
  -s, --squash                 remove an output file that is not smaller
  -t, --test                   check the files, and write no data
  -v, --verbose                write the sizes, and the cause of an error
  -w NUM, --lgwin=NUM          a window of 2**NUM - 16 bytes, NUM from 10 to 24, or
                               0 to choose it by the size of the input
      --large_window=NUM       the same with NUM up to 30, but a file that the
                               applet writes has a window of at most 24
  -C B64, --comment=B64        write a comment of at most 80 bytes, in base64, or
                               check the comment of a file
  -K, --concatenated           read more than one stream in a file
  -S SUF, --suffix=SUF         the suffix of a compressed file (default .br)
  -V, --version                show the version and exit
  -Z, --best                   the best level, 11
  -D FILE, --dictionary=FILE   not supported by this applet

The program takes most flags only once.
`

// coder runs one command line.
type coder struct {
	params
	inv *applet.Invocation
	ctx context.Context
	// name is the input for the messages, and dest the output.
	name, dest string
	in, out    int64
	start      time.Time
}

// run runs brotli.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	c := &coder{inv: inv, ctx: ctx, params: params{quality: maxQuality, suffix: ".br"}}
	cmd := parse(inv, &c.params)
	switch cmd {
	case commandHelp, commandInvalid:
		// brotli writes the help of -h to the standard error, and that after
		// an error to the standard output.
		w, status := inv.Stderr, 0
		if cmd == commandInvalid {
			w, status = inv.Stdout, 1
		}
		_, _ = fmt.Fprintf(w, "Usage: %s [OPTION]... [FILE]...\n%s", fileName(inv.Name()), helpText)
		return applet.Exit(status)
	case commandVersion:
		inv.WriteVersion()
		return applet.Exit(0)
	}
	if c.dictionary != "" {
		f, err := inv.Open(c.dictionary)
		if err != nil {
			c.errorf("failed to open dictionary file [%s]: %s", c.dictionary, applet.ErrorText(err))
			return applet.Exit(1)
		}
		_ = f.Close()
		c.errorf("dictionary [%s]: this applet does not support dictionaries", c.dictionary)
		return applet.Exit(1)
	}
	names := c.names
	if len(names) == 0 {
		names = []string{"-"}
	}
	for _, name := range names {
		err := c.file(name)
		switch {
		case err == nil:
		case ctx.Err() != nil:
			return applet.Canceled(ctx)
		case errors.Is(err, errPipe):
			return applet.Killed(applet.SIGPIPE)
		default:
			return applet.Exit(1)
		}
	}
	return applet.Exit(0)
}

var (
	// errReported says that a message about the error was written.
	errReported = errors.New("reported")
	// errPipe says that no process reads the pipe of the standard output.
	errPipe = errors.New("no reader")
)

// errorf writes a message, and returns errReported.
func (c *coder) errorf(format string, args ...any) error {
	_, _ = fmt.Fprintf(c.inv.Stderr, format+"\n", args...)
	return errReported
}

// printable returns the name of a file for a message. The standard input and
// output have the name "con".
func printable(name string) string {
	if name == "" {
		return "con"
	}
	return name
}

// file runs the operation on the file name.
func (c *coder) file(name string) error {
	if err := c.ctx.Err(); err != nil {
		return err
	}
	c.name, c.dest, c.in, c.out = name, c.output, 0, 0
	if name == "-" {
		c.name = ""
	}
	if c.name != "" && c.output == "" && !c.stdout {
		if err := c.destName(); err != nil {
			return err
		}
	}
	var (
		in   = c.inv.Stdin
		info fs.FileInfo
	)
	if c.name != "" {
		f, err := c.inv.Open(c.name)
		if err != nil {
			return c.errorf("failed to open input file [%s]: %s", c.name, applet.ErrorText(err))
		}
		closed := false
		closeInput := func() {
			if !closed {
				closed = true
				_ = f.Close()
			}
		}
		defer closeInput()
		in = f
		if fi, err := f.Stat(); err == nil {
			info = fi
		}
		if err := c.write(in, info, closeInput); err != nil {
			return err
		}
		if c.junk {
			closeInput()
			_ = c.remove(c.name)
		}
		return nil
	}
	return c.write(in, nil, func() {})
}

// errSquash says that the output is not kept, because it is not smaller.
var errSquash = errors.New("not smaller")

// write opens the output and codes the input in. closeInput closes the
// input, which Windows needs before a file can be removed.
func (c *coder) write(in io.Reader, info fs.FileInfo, closeInput func()) error {
	out, dest := c.inv.Stdout, vfs.File(nil)
	switch {
	case c.test:
		out = io.Discard
	case c.dest != "":
		flags := vfs.O_WRONLY | vfs.O_CREATE | vfs.O_TRUNC
		if !c.force {
			flags |= vfs.O_EXCL
		}
		f, err := c.inv.OpenFile(c.dest, flags, 0o600)
		if err != nil {
			return c.errorf("failed to open output file [%s]: %s", c.dest, applet.ErrorText(err))
		}
		out, dest = f, f
	}
	err := c.code(in, out, info)
	if dest == nil {
		if errors.Is(err, errSquash) {
			return nil
		}
		return err
	}
	if cerr := dest.Close(); cerr != nil && err == nil {
		err = c.errorf("fclose failed [%s]: %s", c.dest, applet.ErrorText(cerr))
	}
	if err != nil {
		_ = c.remove(c.dest)
		if errors.Is(err, errSquash) {
			// The input stays, also with -j.
			c.junk, err = false, nil
		}
		return err
	}
	if info != nil && !c.noStat {
		c.copyStat(info)
	}
	closeInput()
	return nil
}

// code compresses or decompresses in to out.
func (c *coder) code(in io.Reader, out io.Writer, info fs.FileInfo) error {
	c.start = c.inv.Now()
	src := &source{ctx: c.ctx, r: in}
	compress := !c.decompress && !c.test
	switch {
	case compress && c.dest == "" && !c.force && c.inv.IsTerminal(1):
		return c.errorf("Use -h help. Use -f to force output to a terminal.")
	case !compress && c.name == "" && !c.force && c.inv.IsTerminal(0):
		return c.errorf("Use -h help. Use -f to force input from a terminal.")
	}
	w := &sink{w: out}
	var err error
	if compress {
		size := int64(-1)
		if info != nil && info.Mode().IsRegular() {
			size = info.Size()
		}
		err = c.encode(w, src, size)
	} else {
		err = c.decode(w, src)
	}
	c.in, c.out = src.n, w.n
	switch {
	case c.ctx.Err() != nil:
		return c.ctx.Err()
	case src.err != nil:
		return c.errorf("failed to read input [%s]: %s", printable(c.name), applet.ErrorText(src.err))
	case w.err != nil:
		if c.dest == "" && applet.IsPipe(w.err) && !c.inv.PipeIgnored {
			return errPipe
		}
		// The C library holds less than 4096 bytes until the file closes.
		text := "failed to write output"
		if w.n < 4096 {
			text = "fclose failed"
		}
		return c.errorf("%s [%s]: %s", text, printable(c.dest), applet.ErrorText(w.err))
	case err != nil && compress:
		return c.errorf("failed to compress data [%s]", printable(c.name))
	case err != nil:
		_ = c.errorf("corrupt input [%s]", printable(c.name))
		if c.verbose {
			_ = c.errorf("reason: %s", err)
		}
		return errReported
	}
	if compress {
		c.progress("Compressed")
		if c.squash && c.out >= c.in {
			if c.verbose {
				_ = c.errorf("Output is larger than input")
			}
			return errSquash
		}
	}
	return nil
}

// progress writes the line of -v for the current file.
func (c *coder) progress(verb string) {
	if c.verbose {
		_ = c.errorf("%s [%s]: %s -> %s in %1.2f sec", verb, printable(c.name),
			sizeText(c.in), sizeText(c.out), c.inv.Now().Sub(c.start).Seconds())
	}
}

// sizeText returns the size n with a unit.
func sizeText(n int64) string {
	switch {
	case n < 1<<10:
		return fmt.Sprintf("%d B", n)
	case n < 1<<20:
		return fmt.Sprintf("%0.3f KiB", float64(n)/(1<<10))
	case n < 1<<30:
		return fmt.Sprintf("%0.3f MiB", float64(n)/(1<<20))
	}
	return fmt.Sprintf("%0.3f GiB", float64(n)/(1<<30))
}

// destName sets the name of the output file from that of the input.
func (c *coder) destName() error {
	if c.test {
		// brotli checks the suffix only for -d.
		return nil
	}
	if !c.decompress {
		c.dest = c.name + c.suffix
		return nil
	}
	base := fileName(c.name)
	switch {
	case len(base) < len(c.suffix)+1:
		return c.errorf("empty output file name for [%s] input file", c.name)
	case !strings.HasSuffix(base, c.suffix):
		return c.errorf("input file [%s] suffix mismatch", c.name)
	}
	c.dest = strings.TrimSuffix(c.name, c.suffix)
	return nil
}

// remove deletes the file name, and no directory, as unlink(2) does.
func (c *coder) remove(name string) error {
	if fi, err := c.inv.Lstat(name); err == nil && fi.IsDir() {
		return syscall.EISDIR
	}
	fsys, rel, err := c.inv.Resolve(name)
	if err != nil {
		return err
	}
	return vfs.Remove(fsys, rel)
}

// copyStat gives the output the times, the mode and the owner of the input
// fi, as CopyStat of brotli does.
func (c *coder) copyStat(fi fs.FileInfo) {
	fsys, rel, err := c.inv.Resolve(c.dest)
	if err != nil {
		return
	}
	check := func(what string, err error) {
		if err != nil && !errors.Is(err, errors.ErrUnsupported) {
			_ = c.errorf("setting %s failed for [%s]: %s", what, c.dest, applet.ErrorText(err))
		}
	}
	st, ok := vfs.StatOf(fi)
	atime := fi.ModTime()
	if ok && !st.Atime.IsZero() {
		atime = st.Atime
	}
	_ = vfs.Chtimes(fsys, rel, atime, fi.ModTime(), false)
	check("access bits", vfs.Chmod(fsys, rel, fi.Mode()&fs.ModePerm))
	if ok {
		check("group", vfs.Chown(fsys, rel, -1, st.GID))
		check("user", vfs.Chown(fsys, rel, st.UID, -1))
	}
}

// source reads the input, counts the bytes and keeps an error.
type source struct {
	ctx context.Context
	r   io.Reader
	n   int64
	err error
}

func (s *source) Read(p []byte) (int, error) {
	if err := s.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := s.r.Read(p)
	s.n += int64(n)
	if err != nil && !errors.Is(err, io.EOF) {
		s.err = err
	}
	return n, err
}

// sink writes the output, counts the bytes and keeps an error.
type sink struct {
	w   io.Writer
	n   int64
	err error
}

func (s *sink) Write(p []byte) (int, error) {
	if s.err != nil {
		return 0, s.err
	}
	n, err := s.w.Write(p)
	s.n += int64(len(p))
	s.err = err
	return n, err
}

// corruptError is an error in the data. Its text is the reason that -v
// shows.
type corruptError string

func (e corruptError) Error() string {
	return string(e)
}
