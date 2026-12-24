// Package sevenzip is the applet 7z, which follows 7-Zip 26.06 (D47, D51).
// It makes, changes, lists, tests and extracts archives of the format .7z,
// and works with the formats zip, tar, gzip, bzip2 and xz.
//
// The package internal/sz reads and writes the container .7z. The packages
// of Go and github.com/ulikunitz/xz read and write the other formats. The
// packed bytes can differ from those of 7-Zip, and each program reads what
// the other writes (D63).
//
// 7z never writes a member outside the folder of the extraction (D56). It
// removes a leading "/" and each ".." part of a name, and it makes a
// symbolic link of an archive only after the last archive of the command, so
// that no member is written through it. Until then an empty file holds the
// place of the link.
package sevenzip

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
)

// SevenZip is the applet 7z.
var SevenZip = &applet.Command{Name: "7z", Run: run}

// The exit statuses of 7-Zip.
const (
	statusWarning = 1
	statusFatal   = 2
	statusUsage   = 7
	statusBreak   = 255
)

// The errors that end 7z.
var (
	// errBreak is the end of the input at a question, or the answer that
	// quits.
	errBreak = errors.New("break signaled")
	// errInvalid and errNotImpl are the errors of Windows that 7-Zip shows
	// for a bad value and for a part that it does not have.
	errInvalid = errors.New("E_INVALIDARG : One or more arguments are invalid")
	errNotImpl = errors.New("E_NOTIMPL : Not implemented")
	errFail    = errors.New("E_FAIL : Unspecified error")
	errMemory  = errors.New("E_OUTOFMEMORY : Can't allocate required memory")
	// errReported ends 7z with the status of a fatal error, after its
	// message.
	errReported = errors.New("reported")
)

// usageError is an error of the command line.
type usageError struct {
	text, arg string
}

func (e *usageError) Error() string {
	return e.text + "\n" + e.arg
}

// typeError is an error of the archive that 7-Zip shows without a number.
type typeError string

func (t typeError) Error() string { return string(t) }

const (
	errType      typeError = "Unsupported archive type"
	errNoArchive typeError = "can't find archive"
)

// sevenZip runs one command line.
type sevenZip struct {
	ctx context.Context
	inv *applet.Invocation
	o   *options
	// out takes the messages and msg the errors, where -bso and -bse send
	// them.
	out, msg *bufio.Writer
	// in reads the answers and the password.
	in *bufio.Reader
	// password holds the password, once it is known.
	password    string
	hasPassword bool
	// links holds the symbolic links to make at the end.
	links []link
	// made holds the identity of each folder that the run made below a
	// folder of an extraction, by its path. Only such a folder gets the
	// mode and the time of a member.
	made map[string][2]uint64
	// warned is true after a warning, for the status.
	warned bool
	// failed is true after an error that does not end 7z at once.
	failed bool
}

// run runs 7z.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	if len(inv.Args) == 2 && inv.Args[1] == "--version" {
		inv.WriteVersion()
		return applet.Exit(0)
	}
	o, err := parse(inv.Args[1:])
	z := &sevenZip{ctx: ctx, inv: inv, o: o, in: bufio.NewReader(&input{ctx, inv})}
	z.out, z.msg = bufio.NewWriter(inv.Stdout), bufio.NewWriter(inv.Stderr)
	if err == nil {
		z.out = bufio.NewWriter(z.stream(o.bso, inv.Stdout))
		z.msg = bufio.NewWriter(z.stream(o.bse, inv.Stderr))
		z.password, z.hasPassword = o.password, o.password != ""
		if o.help {
			return z.help()
		}
		if !o.ba {
			z.banner()
		}
		err = z.command()
	}
	return z.finish(err)
}

// stream returns the output that the number n of -bs names, or def when it
// names none.
func (z *sevenZip) stream(n int, def io.Writer) io.Writer {
	switch n {
	case 0:
		return io.Discard
	case 1:
		return z.inv.Stdout
	case 2:
		return z.inv.Stderr
	}
	return def
}

// help writes the help of hail (D53). A switch of 7-Zip has a name of more
// than one letter after a single "-", so the help is not made by Parse.
func (z *sevenZip) help() applet.Result {
	fmt.Fprint(z.out, "7z makes, changes, lists and extracts archives.\n\n"+
		"Usage:\n  7z COMMAND [SWITCH]... ARCHIVE [NAME]... [@LISTFILE]\n\nCommands:\n")
	for _, c := range [][2]string{
		{"a", "add files to the archive"},
		{"d", "delete files from the archive"},
		{"e", "extract files into one folder, without their paths"},
		{"h", "calculate checksums of files"},
		{"i", "show the formats, the methods and the checksums"},
		{"l", "list the archive"},
		{"rn", "rename files in the archive"},
		{"t", "test the archive"},
		{"u", "add the files that are newer than those in the archive"},
		{"x", "extract files with their paths"},
	} {
		fmt.Fprintf(z.out, "  %-12s  %s\n", c[0], c[1])
	}
	fmt.Fprint(z.out, "\nSwitches:\n")
	for _, f := range [][3]string{
		{"ai", "SPEC", "add the archives that SPEC names"},
		{"ax", "SPEC", "leave out the archives that SPEC names"},
		{"an", "", "take no name of an archive from the command line"},
		{"ao", "MODE", "for a file that exists: a overwrite, s skip, t rename the old, u rename the new"},
		{"ba", "", "leave out the first lines of the output"},
		{"bb", "LEVEL", "list the files, from 0 to 3"},
		{"bd", "", "show no progress, as always"},
		{"bs", "STREAM", "send the output (o), the errors (e) or the progress (p) to 0 nowhere, 1 the standard output or 2 the standard error"},
		{"i", "SPEC", "take the files that SPEC names, such as -i!*.txt or -ir!*.txt"},
		{"m", "NAME=VALUE", "set the compression, such as -mx=9, -m0=LZMA, -ms=off or -mhe"},
		{"o", "DIR", "extract into the folder DIR"},
		{"p", "PASSWORD", "encrypt or decrypt with PASSWORD, or ask for it"},
		{"r", "", "find the names in each folder below"},
		{"sa", "MODE", "add the extension to the name of a new archive: a always, e never, s when it has none"},
		{"scrc", "METHOD", "calculate the checksum METHOD"},
		{"sdel", "", "delete the files after they are in the archive"},
		{"si", "NAME", "read the data from the standard input"},
		{"slt", "", "list every property"},
		{"snl", "", "store the symbolic links as links"},
		{"so", "", "write the data to the standard output"},
		{"spd", "", "read * and ? in a name as they are"},
		{"spe", "", "leave out the first folder when -o has the same name"},
		{"spf", "", "store the full paths"},
		{"ssc", "", "compare the case of the names, or not with -ssc-"},
		{"stl", "", "give the archive the time of its newest file"},
		{"t", "TYPE", "set the type: 7z, zip, tar, gzip, bzip2 or xz"},
		{"x", "SPEC", "leave out the files that SPEC names, as -i takes them"},
		{"y", "", "answer yes to each question"},
	} {
		fmt.Fprintf(z.out, "  -%-12s %s\n", f[0]+f[1], f[2])
	}
	return z.finish(nil)
}

// banner writes the lines that 7-Zip writes first: its version and the
// locale. 7-Zip also writes its copyright and facts of the machine there.
func (z *sevenZip) banner() {
	line := applet.Known("7z").Line
	fmt.Fprintf(z.out, "\n%s\n locale=%s\n\n", line, z.locale())
}

// locale returns the locale that 7-Zip uses, which always reads UTF-8.
func (z *sevenZip) locale() string {
	switch l := z.inv.Locale(applet.LCCtype); l {
	case "", "C", "POSIX":
		return "C.UTF-8"
	default:
		return l
	}
}

// finish writes the message of err, and returns the result.
func (z *sevenZip) finish(err error) applet.Result {
	if z.ctx.Err() != nil {
		_, _ = z.out.Flush(), z.msg.Flush()
		return applet.Canceled(z.ctx)
	}
	if ferr := z.out.Flush(); ferr != nil && err == nil {
		if errors.Is(ferr, syscall.EPIPE) && !z.inv.PipeIgnored {
			return applet.Killed(applet.SIGPIPE)
		}
		err = ferr
	}
	status := 0
	var usage *usageError
	switch {
	case err == nil && z.failed, errors.Is(err, errReported):
		status = statusFatal
	case err == nil && z.warned:
		status = statusWarning
	case err == nil:
	case errors.Is(err, errBreak):
		status = statusBreak
		fmt.Fprint(z.msg, "\n\nBreak signaled\n")
	case errors.As(err, &usage):
		status = statusUsage
		fmt.Fprintf(z.msg, "\n\nCommand Line Error:\n%s\n", usage.text)
		if usage.arg != "" {
			fmt.Fprintln(z.msg, usage.arg)
		}
	case errors.As(err, new(typeError)):
		status = statusFatal
		fmt.Fprintf(z.msg, "\n\nERROR:\n%s\n", err)
	case errors.Is(err, syscall.EPIPE) && !z.inv.PipeIgnored:
		return applet.Killed(applet.SIGPIPE)
	default:
		status = statusFatal
		fmt.Fprintf(z.msg, "\n\nSystem ERROR:\n%s\n", errText(err))
	}
	_ = z.msg.Flush()
	return applet.Exit(status)
}

// errText returns the text of the error err as 7-Zip writes it, such as
// "errno=2 : No such file or directory".
func errText(err error) string {
	for _, e := range []error{errInvalid, errNotImpl, errFail, errMemory} {
		if errors.Is(err, e) {
			return e.Error()
		}
	}
	var n syscall.Errno
	if !errors.As(applet.Unwrap(err), &n) {
		return applet.ErrorText(err)
	}
	return fmt.Sprintf("errno=%d : %s", linuxErrno(n), applet.ErrorText(n))
}

// linuxErrno returns the number that Linux gives the error n, or the
// number of the system for an error that is not in its list.
func linuxErrno(n syscall.Errno) int {
	for _, e := range []struct {
		n     syscall.Errno
		linux int
	}{
		{syscall.EPERM, 1},
		{syscall.ENOENT, 2},
		{syscall.EIO, 5},
		{syscall.EACCES, 13},
		{syscall.EEXIST, 17},
		{syscall.EXDEV, 18},
		{syscall.ENOTDIR, 20},
		{syscall.EISDIR, 21},
		{syscall.EINVAL, 22},
		{syscall.ENOSPC, 28},
		{syscall.EROFS, 30},
		{syscall.EPIPE, 32},
		{syscall.ENAMETOOLONG, 36},
		{syscall.ENOTEMPTY, 39},
		{syscall.ELOOP, 40},
	} {
		if n == e.n {
			return e.linux
		}
	}
	return int(n)
}

// writeErr writes an error to the standard error, after the messages
// before it.
func (z *sevenZip) writeErr(format string, args ...any) {
	_ = z.out.Flush()
	fmt.Fprintf(z.msg, format, args...)
	_ = z.msg.Flush()
}

// command runs the command.
func (z *sevenZip) command() error {
	o := z.o
	if o.command == "" {
		return &usageError{"The command must be specified", ""}
	}
	switch o.command {
	case "a", "u", "d", "rn":
		return z.withNames(z.update)
	case "x", "e", "t":
		return z.withNames(z.extract)
	case "l":
		return z.withNames(z.list)
	case "h":
		return z.hash()
	case "i":
		return z.info()
	}
	return &usageError{"Unsupported command:", o.command}
}

// withNames reads the names of the command line and runs f.
func (z *sevenZip) withNames(f func() error) error {
	if err := z.readNames(true); err != nil {
		return err
	}
	if z.o.typ != "" && !knownType(z.o.typ) {
		return errType
	}
	return f()
}

// askPassword returns the password, which it asks for when -p gives none.
func (z *sevenZip) askPassword() (string, error) {
	if z.hasPassword {
		return z.password, nil
	}
	fmt.Fprint(z.out, "\nEnter password:")
	_ = z.out.Flush()
	line, err := z.readSecret()
	if err != nil {
		fmt.Fprintln(z.out)
		return "", err
	}
	fmt.Fprintln(z.out)
	z.password, z.hasPassword = line, true
	return line, nil
}

// readSecret reads a line, without its echo on a terminal.
func (z *sevenZip) readSecret() (string, error) {
	if z.inv.IsTerminal(0) {
		if sess, err := z.inv.OpenSession(nil, z.inv.Stdin); err == nil {
			defer func() { _ = sess.Close() }()
			_ = sess.SetMode(applet.Mode{Lines: true, Signals: true, Newline: true, Flow: true})
		}
	}
	return z.readLine()
}

// input reads the standard input, until the context ends.
type input struct {
	ctx context.Context
	inv *applet.Invocation
}

func (i *input) Read(p []byte) (int, error) {
	n, stopped, err := i.inv.ReadInput(p, i.ctx.Done())
	if stopped {
		return 0, i.ctx.Err()
	}
	return n, err
}

// readLine reads a line of the standard input. The end of the input is
// errBreak.
func (z *sevenZip) readLine() (string, error) {
	line, err := z.in.ReadString('\n')
	if err != nil && line == "" {
		return "", errBreak
	}
	return strings.TrimRight(line, "\r\n"), nil
}
