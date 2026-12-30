// Package compress holds the applets compress and uncompress, which follow
// ncompress 5.0 (D47, D51). They read and write the format .Z, LZW with
// codes of 9 to 16 bits. The compressed bytes are those of ncompress,
// except with -b 9, where ncompress writes a file that nothing reads.
//
// ncompress reads its flags by hand, among the names and in any order, and
// so do the applets. A long flag, such as --help, is not a flag of
// ncompress.
package compress

import (
	"bytes"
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

// The applets.
var (
	// Compress is the applet compress.
	Compress = &applet.Command{Name: "compress", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
		return run(ctx, inv, false)
	}}
	// Uncompress is the applet uncompress, which is compress -d.
	Uncompress = &applet.Command{Name: "uncompress", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
		return run(ctx, inv, true)
	}}
)

// suffix ends the name of a compressed file.
const suffix = ".Z"

// The exit statuses.
const (
	exitError = 1
	// exitNoGain says that the compressed file was not smaller.
	exitNoGain = 2
	// exitBits says that the codes of a file are too wide.
	exitBits = 4
)

// comp runs one command line.
type comp struct {
	inv *applet.Invocation

	decompress, stdout, force, keep, recursive, verbose bool
	// bits is the largest width of a code of a new file.
	bits int

	// status is the exit status, or -1 while no file was processed.
	status int
	dec    *decoder
}

// errStop ends ncompress with the status 1, after its message.
var errStop = errors.New("stop")

// helpText is the help, after the line of usage. ncompress has no long flag,
// so ox, which adds --help and --version, does not write it.
const helpText = `
Compress or decompress each FILE, or the standard input, in the format .Z.
A file that does not get smaller stays as it is.

Flags:
  --        take each word after it as a name
  -d        decompress
  -c        write to the standard output, and keep the files
  -k        keep the input files
  -b BITS   use codes of at most BITS bits, from 9 to 16
  -f        overwrite files, and compress a file that does not get smaller
  -h        show this help and exit
  -v        write the name and the ratio of each file
  -V        show the version and exit
  -r        process the files in each directory, and below it
`

// help writes the help to w.
func help(inv *applet.Invocation, w io.Writer) {
	_, _ = fmt.Fprintf(w, "Usage: %s [OPTION]... [FILE]...\n%s", inv.ShortName(), helpText)
}

// run runs compress, or uncompress with decompress.
func run(ctx context.Context, inv *applet.Invocation, decompress bool) applet.Result {
	c := &comp{inv: inv, decompress: decompress, bits: maxBits, status: -1}
	names, res, ok := c.parse(inv.Args[1:])
	if !ok {
		return res
	}
	var err error
	if len(names) == 0 {
		c.status = 0
		err = c.stream(ctx)
	}
	for _, name := range names {
		if err = c.file(ctx, name); err != nil {
			break
		}
	}
	var we *writeError
	switch {
	case ctx.Err() != nil:
		return applet.Canceled(ctx)
	case errors.As(err, &we):
		// No process reads the pipe of the standard output.
		return inv.WriteError(we.err)
	case err != nil:
		return applet.Exit(exitError)
	}
	if c.status < 0 {
		if c.recursive {
			_, _ = fmt.Fprintln(inv.Stderr, "no files processed after recursive search")
		}
		return applet.Exit(exitError)
	}
	return applet.Exit(c.status)
}

// parse reads the flags, as main of ncompress does. It returns the names of
// the files, or false with the result of a flag that ends the run.
func (c *comp) parse(args []string) ([]string, applet.Result, bool) {
	var names []string
	flags := true
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			flags = false
			continue
		}
		if !flags || !strings.HasPrefix(a, "-") {
			names = append(names, a)
			continue
		}
	letters:
		for j := 1; j < len(a); j++ {
			switch a[j] {
			case 'V':
				c.inv.WriteVersion()
				return nil, applet.Exit(0), false
			case 's', 'q':
				c.verbose = false
			case 'v':
				c.verbose = true
			case 'd':
				c.decompress = true
			case 'k':
				c.keep = true
			case 'f', 'F':
				c.force = true
			case 'n':
				// It is for files without a header, and ncompress takes
				// it and does nothing.
			case 'b':
				v := a[j+1:]
				if v == "" {
					if i++; i == len(args) {
						_, _ = io.WriteString(c.inv.Stderr, "Missing maxbits\n")
						help(c.inv, c.inv.Stderr)
						return nil, applet.Exit(exitError), false
					}
					v = args[i]
				}
				c.bits = min(max(atoi(v), minBits), maxBits)
				break letters
			case 'c':
				c.stdout = true
			case 'r', 'R':
				c.recursive = true
			case 'h':
				help(c.inv, c.inv.Stdout)
				return nil, applet.Exit(0), false
			default:
				_, _ = fmt.Fprintf(c.inv.Stderr, "Unknown flag: '%s'; ", a[j:j+1])
				help(c.inv, c.inv.Stderr)
				return nil, applet.Exit(exitError), false
			}
		}
	}
	return names, applet.Result{}, true
}

// atoi reads the number at the start of s, as atoi of C does. A number that
// is out of range is far below or above every width of a code.
func atoi(s string) int {
	s = strings.TrimLeft(s, " \t\n\v\f\r")
	neg := strings.HasPrefix(s, "-")
	if neg || strings.HasPrefix(s, "+") {
		s = s[1:]
	}
	n := 0
	for i := 0; i < len(s) && s[i] >= '0' && s[i] <= '9'; i++ {
		n = min(n*10+int(s[i]-'0'), 1<<20)
	}
	if neg {
		return -n
	}
	return n
}

// printf writes to the standard error.
func (c *comp) printf(format string, args ...any) {
	_, _ = fmt.Fprintf(c.inv.Stderr, format, args...)
}

// perror writes the error err after name, as perror of C does.
func (c *comp) perror(name string, err error) {
	if name != "" {
		name += ": "
	}
	c.printf("%s%s\n", name, applet.ErrorText(err))
}

// ratio returns the part of den that is num in percent, in the form of
// ncompress.
func ratio(num, den int64) string {
	q := int64(10000)
	switch {
	case den <= 0:
	case num > 214748:
		q = num / max(den/10000, 1)
	default:
		q = 10000 * num / den
	}
	sign := ""
	if q < 0 {
		sign, q = "-", -q
	}
	return fmt.Sprintf("%s%d.%02d%%", sign, q/100, q%100)
}

// stream compresses or decompresses the standard input to the standard
// output.
func (c *comp) stream(ctx context.Context) error {
	if c.decompress {
		_, err := c.decode(ctx, c.inv.Stdout, c.inv.Stdin, "")
		return c.stop(err, "", "")
	}
	in, out, err := encode(ctx, c.inv.Stdout, c.inv.Stdin, c.bits)
	if err != nil {
		return c.stop(err, "", "")
	}
	if !c.stdout && c.verbose {
		c.printf("Compression: %s\n", ratio(in-out, in))
	}
	if out >= in && !c.force {
		c.status = exitNoGain
	}
	return nil
}

// decode decompresses r into w. in names the input, or is "" for the
// standard input. A file in another format is not an error, but sets the
// status. It returns whether r is a compressed file.
func (c *comp) decode(ctx context.Context, w io.Writer, r io.Reader, in string) (bool, error) {
	if c.dec == nil {
		c.dec = new(decoder)
	}
	if in == "" {
		in = "stdin"
	}
	started, err := c.dec.decode(ctx, w, r)
	var be bitsError
	switch {
	case errors.Is(err, errFormat):
		c.printf("%s: %v\n", in, err)
		c.status = exitError
	case errors.As(err, &be):
		c.printf("%s: %v\n", in, err)
		c.status = exitBits
	default:
		return started, err
	}
	return false, nil
}

// stop reports the error err of the coding of the input in to the output
// out, which are "" for the standard input and output, and returns errStop.
// It returns an error of a pipe that no process reads as it is.
func (c *comp) stop(err error, in, out string) error {
	var (
		ce corruptError
		re *readError
		we *writeError
	)
	if in == "" {
		in = "stdin"
	}
	if out == "" {
		out = "stdout"
	}
	switch {
	case err == nil:
		return nil
	case errors.As(err, &ce):
		c.printf("%s", string(ce))
	case errors.As(err, &re):
		c.printf("\nread error on")
		c.perror(in, re.err)
	case errors.As(err, &we):
		if applet.IsPipe(we.err) && !c.inv.PipeIgnored {
			return err
		}
		c.printf("\nwrite error on")
		c.perror(out, we.err)
	default:
		return err
	}
	return errStop
}

// remove deletes the file name.
func (c *comp) remove(name string) error {
	fsys, rel, err := c.inv.Resolve(name)
	if err != nil {
		return err
	}
	return vfs.Remove(fsys, rel)
}

// fail sets the status of an error in one file.
func (c *comp) fail() error {
	c.status = exitError
	return nil
}

// file compresses or decompresses the file name, as comprexx of ncompress
// does. It returns an error only when the run must end.
func (c *comp) file(ctx context.Context, name string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	fi, err := c.inv.Lstat(name)
	if err != nil && c.decompress && errors.Is(err, fs.ErrNotExist) && !strings.HasSuffix(name, suffix) {
		name += suffix
		if fi, err = c.inv.Lstat(name); err == nil && !fi.Mode().IsRegular() {
			c.printf("%s: Not a regular file.\n", name)
			return c.fail()
		}
	}
	switch {
	case err != nil:
		c.perror(name, err)
		return c.fail()
	case fi.IsDir() && c.recursive:
		return c.directory(ctx, name)
	case fi.IsDir():
		if c.verbose {
			c.printf("%s is a directory -- ignored\n", name)
		}
		return nil
	case !fi.Mode().IsRegular():
		c.printf("%s is not a directory or a regular file - ignored\n", name)
		return nil
	}
	out := name + suffix
	has := strings.HasSuffix(name, suffix)
	switch {
	case c.decompress:
		if !has && !c.stdout {
			if c.recursive {
				// A search goes on over the files that are done.
				return nil
			}
			if c.verbose {
				c.printf("%s - no .Z suffix\n", name)
			}
			return c.fail()
		}
		out = strings.TrimSuffix(name, suffix)
	case c.stdout:
	case has:
		if !c.recursive {
			c.printf("%s: already has .Z suffix -- no change\n", name)
		}
		return nil
	case !c.force:
		if st, ok := vfs.StatOf(fi); ok && st.Nlink > 1 {
			c.printf("%s has %d other links: unchanged\n", name, st.Nlink-1)
			return c.fail()
		}
	}
	r, err := c.inv.Open(name)
	if err != nil {
		c.perror(name, err)
		return c.fail()
	}
	defer func() { _ = r.Close() }()
	if c.stdout {
		if c.decompress {
			_, err = c.decode(ctx, c.inv.Stdout, r, name)
		} else {
			_, _, err = encode(ctx, c.inv.Stdout, r, c.bits)
		}
		if c.status < 0 {
			c.status = 0
		}
		return c.stop(err, name, out)
	}
	return c.replace(ctx, name, out, r, fi)
}

// replace writes the file out from the file name, which r reads, and then
// removes the file name.
func (c *comp) replace(ctx context.Context, name, out string, r vfs.File, fi fs.FileInfo) error {
	if _, err := c.inv.Stat(out); err == nil {
		if !c.force && !c.overwrite(out) {
			c.printf("%s not overwritten\n", out)
			return c.fail()
		}
		if err := c.unlink(out); err != nil {
			c.printf("Can't remove old output file\n")
			c.perror(out, err)
			return c.fail()
		}
	}
	w, done, err := c.inv.OpenUnfinished(out, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_EXCL, 0o600)
	if err != nil {
		// ncompress names the input here.
		c.perror(name, err)
		return c.fail()
	}
	defer done()
	if c.verbose {
		c.printf("%s: ", name)
	}
	var (
		good      bool
		sizeIn    int64
		sizeOut   int64
		compacted = ""
	)
	if c.decompress {
		good, err = c.decode(ctx, w, r, name)
	} else {
		sizeIn, sizeOut, err = encode(ctx, w, r, c.bits)
		good = c.force || sizeOut < sizeIn
		compacted = " Compression: " + ratio(sizeIn-sizeOut, sizeIn)
	}
	// Windows refuses to remove a file that is open.
	_ = r.Close()
	if cerr := w.Close(); err == nil && cerr != nil {
		err = &writeError{cerr}
	}
	if err != nil {
		_ = c.remove(out)
		return c.stop(err, name, out)
	}
	if !good {
		if c.verbose {
			c.printf("No compression -- %s unchanged\n", name)
		}
		if err := c.remove(out); err != nil {
			c.printf("unlink error (ignored) ")
			c.perror(out, err)
		}
		c.status = exitNoGain
		return nil
	}
	if c.verbose {
		c.printf(" -- replaced with %s%s\n", out, compacted)
	}
	c.copyAttrs(out, fi)
	done()
	if !c.keep {
		if err := c.remove(name); err != nil {
			c.printf("\nunlink error (ignored) ")
			c.perror(name, err)
		}
	}
	if c.status < 0 {
		c.status = 0
	}
	return nil
}

// unlink deletes the file name, and refuses a directory, as unlink(2) does.
func (c *comp) unlink(name string) error {
	if fi, err := c.inv.Lstat(name); err == nil && fi.IsDir() {
		return syscall.EISDIR
	}
	return c.remove(name)
}

// overwrite reports whether to write over the file out, which exists. It
// asks when the standard input is a terminal.
func (c *comp) overwrite(out string) bool {
	c.printf("%s already exists.\n", out)
	if !c.inv.IsTerminal(0) {
		return false
	}
	c.printf("Do you wish to overwrite %s (y or n)? ", out)
	var line bytes.Buffer
	var b [1]byte
	for {
		n, err := c.inv.Stdin.Read(b[:])
		if n == 0 {
			if err == nil {
				continue
			}
			if errors.Is(err, io.EOF) {
				err = nil
			}
			text := "Success"
			if err != nil {
				text = applet.ErrorText(err)
			}
			c.printf("stdin: %s\n", text)
			break
		}
		if b[0] == '\n' {
			break
		}
		if line.Len() == 0 {
			line.WriteByte(b[0])
		}
	}
	return line.String() == "y"
}

// copyAttrs gives the file out the times, the mode and the owner of the
// input fi. An error does not stop ncompress.
func (c *comp) copyAttrs(out string, fi fs.FileInfo) {
	fsys, rel, err := c.inv.Resolve(out)
	if err != nil {
		return
	}
	ignored := func(call string, err error) {
		if err != nil && !errors.Is(err, errors.ErrUnsupported) {
			c.printf("\n%s error (ignored) ", call)
			c.perror(out, err)
		}
	}
	atime := fi.ModTime()
	st, ok := vfs.StatOf(fi)
	if ok && !st.Atime.IsZero() {
		atime = st.Atime
	}
	ignored("utime", vfs.Chtimes(fsys, rel, atime, fi.ModTime(), true))
	ignored("chmod", vfs.Chmod(fsys, rel, fi.Mode()&(fs.ModePerm|fs.ModeSetuid|fs.ModeSetgid|fs.ModeSticky)))
	if ok {
		ignored("chown", vfs.Chown(fsys, rel, st.UID, st.GID))
	}
}

// directory processes each file in the directory name, for -r.
func (c *comp) directory(ctx context.Context, name string) error {
	fsys, rel, err := c.inv.Resolve(name)
	if err != nil {
		return nil
	}
	entries, err := fs.ReadDir(fsys, rel)
	if err != nil && len(entries) == 0 {
		// ncompress writes this message to the standard output.
		if _, err := fmt.Fprintf(c.inv.Stdout, "%s unreadable\n", name); err != nil {
			return &writeError{err}
		}
		return nil
	}
	for _, e := range entries {
		if err := c.file(ctx, name+"/"+e.Name()); err != nil {
			return err
		}
	}
	return nil
}
