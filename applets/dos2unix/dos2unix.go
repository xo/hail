// Package dos2unix holds the applets dos2unix and unix2dos, which follow
// dos2unix 7.5.7 (D47, D51). dos2unix turns the line breaks of DOS (CR LF)
// into the line breaks of Unix (LF), and unix2dos does the reverse. Both
// rewrite each file in place through a temporary file in its folder, and
// keep its mode, its owner and, with -k, its time.
//
// dos2unix reads its arguments by hand, in order, and not with getopt. An
// option acts on the files after it, so the parse and the work are one
// loop.
package dos2unix

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"runtime"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
)

// Dos2unix is the applet dos2unix.
var Dos2unix = &applet.Command{Name: "dos2unix", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
	return run(ctx, inv, false)
}}

// Unix2dos is the applet unix2dos.
var Unix2dos = &applet.Command{Name: "unix2dos", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
	return run(ctx, inv, true)
}}

// The conversion modes of -c.
const (
	modeASCII = iota
	mode7bit
	modeISO
)

// The handling of the byte order mark.
const (
	bomRemove = iota
	bomKeep
	bomAdd
)

// The handling of symbolic links.
const (
	linkSkip = iota
	linkFollow
	linkReplace
)

// The assumed encoding of input without a byte order mark.
const (
	assumeNone = iota
	assumeLE
	assumeBE
)

// options holds what the options ask for at one point of the command line.
type options struct {
	toDOS bool
	// mode is the mode of -c for the characters, and mac is true after
	// -c mac, which no other mode turns off.
	mode       int
	mac        bool
	codePage   int
	bom        int
	link       int
	assume     int
	keepUTF16  bool
	addEOL     bool
	errBinary  bool
	force      bool
	keepDate   bool
	newline    bool
	quiet      bool
	verbose    bool
	allowChown bool
	toStdout   bool
	// info is true for -i, and infoFlags holds its letters.
	info      bool
	infoFlags string
	// newFile is true after -n and false after -o.
	newFile bool
}

// cmd is one run of dos2unix or unix2dos.
type cmd struct {
	ctx context.Context
	inv *applet.Invocation
	o   options
	// status is the status of the run: the errno of the last error.
	status int
	// header is true once -i printed its header.
	header bool
	// queried is true once the code page of the system was asked for.
	queried bool
}

// run runs dos2unix, or unix2dos when toDOS is true.
func run(ctx context.Context, inv *applet.Invocation, toDOS bool) applet.Result {
	c := &cmd{ctx: ctx, inv: inv}
	c.o.toDOS = toDOS
	if toDOS {
		c.o.bom = bomKeep
	}
	args := inv.Args[1:]
	files := 0
	ended := false
	// pending is true in new-file mode after an input file, before its
	// output file.
	pending := false
	for i := 0; i < len(args); i++ {
		if err := ctx.Err(); err != nil {
			return applet.Canceled(ctx)
		}
		a := args[i]
		if !ended && strings.HasPrefix(a, "-") {
			if a == "--" {
				ended = true
				continue
			}
			n, res, stop := c.option(args, i)
			if stop {
				return res
			}
			i += n
			continue
		}
		files++
		switch {
		case c.o.info:
			c.infoFile(a)
		case c.o.newFile && !pending:
			pending = true
		case c.o.newFile:
			// The output file pairs with the argument before it, as in
			// dos2unix, even when that argument was an option.
			pending = false
			c.newFile(args[i-1], a)
		case c.o.toStdout:
			c.stdoutFile(a)
		default:
			c.oldFile(a)
		}
	}
	if files == 0 {
		if c.o.info {
			c.infoStdin()
		} else {
			c.filter()
		}
	}
	if c.o.quiet {
		return applet.Exit(0)
	}
	return applet.Exit(c.status)
}

// option reads the option at args[i]. It returns the number of the
// arguments after it that it took, and stop with a result when the run
// ends there.
func (c *cmd) option(args []string, i int) (n int, res applet.Result, stop bool) {
	o := &c.o
	a := args[i]
	switch a {
	case "-h", "--help":
		c.help(c.inv.Stdout)
		return 0, applet.Exit(0), true
	case "-V", "--version":
		c.inv.WriteVersion()
		return 0, applet.Exit(0), true
	case "-L", "--license":
		c.license()
		return 0, applet.Exit(0), true
	case "-k", "--keepdate":
		o.keepDate = true
	case "-f", "--force":
		o.force = true
	case "-s", "--safe":
		o.force = false
	case "-q", "--quiet":
		o.quiet = true
	case "-v", "--verbose":
		o.verbose = true
	case "-l", "--newline":
		o.newline = true
	case "-e", "--add-eol":
		o.addEOL = true
	case "--no-add-eol":
		o.addEOL = false
	case "--error-binary":
		o.errBinary = true
	case "--no-error-binary":
		o.errBinary = false
	case "--allow-chown":
		o.allowChown = true
	case "--no-allow-chown":
		o.allowChown = false
	case "-b", "--keep-bom":
		o.bom = bomKeep
	case "-r", "--remove-bom":
		o.bom = bomRemove
	case "-m", "--add-bom":
		o.bom = bomAdd
	case "-u", "--keep-utf16":
		o.keepUTF16 = true
	case "-ul", "--assume-utf16le":
		o.assume = assumeLE
	case "-ub", "--assume-utf16be":
		o.assume = assumeBE
	case "-S", "--skip-symlink":
		o.link = linkSkip
	case "-F", "--follow-symlink":
		o.link = linkFollow
	case "-R", "--replace-symlink":
		o.link = linkReplace
	case "-O", "--to-stdout":
		o.toStdout, o.newFile, o.info = true, false, false
	case "-o", "--oldfile":
		o.newFile, o.toStdout, o.info = false, false, false
	case "-n", "--newfile":
		o.newFile, o.toStdout, o.info = true, false, false
	case "-ascii":
		o.mode = modeASCII
	case "-7":
		o.mode = mode7bit
	case "-iso":
		o.mode, o.codePage = modeISO, 0
	case "-437", "-850", "-860", "-863", "-865", "-1252":
		o.mode = modeISO
		_, _ = fmt.Sscanf(a[1:], "%d", &o.codePage)
	case "-c", "--convmode":
		if i+1 >= len(args) {
			c.inv.Errorf("option '%s' requires an argument", a)
			return 0, applet.Exit(1), true
		}
		switch v := args[i+1]; v {
		case "ascii":
			o.mode = modeASCII
		case "7bit":
			o.mode = mode7bit
		case "iso":
			o.mode, o.codePage = modeISO, 0
		case "mac":
			o.mac = true
		default:
			c.inv.Errorf("invalid %s conversion mode specified", v)
			return 0, applet.Exit(1), true
		}
		return 1, applet.Result{}, false
	default:
		flags, ok := infoOption(a)
		if !ok {
			// dos2unix answers an unknown option with its help, on the
			// standard output.
			c.help(c.inv.Stdout)
			return 0, applet.Exit(1), true
		}
		for _, f := range flags {
			if !strings.ContainsRune(infoLetters, f) {
				c.inv.Errorf("wrong flag '%c' for option -i or --info", f)
				return 0, applet.Exit(1), true
			}
		}
		o.info, o.newFile, o.toStdout = true, false, false
		o.infoFlags += flags
	}
	return 0, applet.Result{}, false
}

// infoOption returns the letters of the option a when it is -i or --info,
// as in -idu and --info=du.
func infoOption(a string) (string, bool) {
	if a == "--info" {
		return "", true
	}
	if f, ok := strings.CutPrefix(a, "--info="); ok {
		return f, true
	}
	if f, ok := strings.CutPrefix(a, "-i"); ok {
		return f, true
	}
	return "", false
}

// name returns the name of the applet, as dos2unix prints it at the start
// of a message.
func (c *cmd) name() string {
	return c.inv.ShortName()
}

// warn writes a message to the standard error, unless -q is given.
func (c *cmd) warn(format string, args ...any) {
	if c.o.quiet {
		return
	}
	c.inv.Errorf(format, args...)
}

// verbose writes a message to the standard error with -v.
func (c *cmd) verbose(format string, args ...any) {
	if c.o.verbose && !c.o.quiet {
		c.inv.Errorf(format, args...)
	}
}

// fail records the error err as the status of the run.
func (c *cmd) fail(err error) {
	c.status = errnoOf(err)
}

// The numbers of ENOENT, EACCES and EEXIST in glibc. Cygwin, and so
// dos2unix on Windows, uses the same numbers.
const (
	enoent = 2
	eacces = 13
	eexist = 17
)

// errnoOf returns the number of the errno in err, as dos2unix returns it
// as its status, or 1. An error of Windows has a number of Windows, and
// not an errno, so there only the three errors that dos2unix gives most
// have a number.
func errnoOf(err error) int {
	var errno syscall.Errno
	switch {
	case runtime.GOOS != "windows" && errors.As(err, &errno) && errno != 0 && int(errno) < 256:
		return int(errno)
	case errors.Is(err, fs.ErrNotExist):
		return enoent
	case errors.Is(err, fs.ErrPermission):
		return eacces
	case errors.Is(err, fs.ErrExist):
		return eexist
	}
	return 1
}

// format returns the name of the format that the run writes.
func (c *cmd) format() string {
	switch {
	case !c.o.toDOS:
		return "Unix"
	case c.o.mac:
		return "Mac"
	}
	return "DOS"
}

// help writes the help to w.
func (c *cmd) help(w io.Writer) {
	from, to, bom := "DOS (CR LF)", "Unix (LF)", "remove"
	if c.o.toDOS {
		from, to, bom = "Unix (LF)", "DOS (CR LF)", "keep"
	}
	fmt.Fprintf(w, `Usage: %[1]s [OPTION]... [FILE]... [-n INFILE OUTFILE]...
Change the line breaks of text files from %[2]s to %[3]s.
Each FILE is changed in place. Without a FILE, read the standard input and
write the standard output. An option acts on the files after it.

 -ascii                change only the line breaks (the default)
 -iso                  also change the characters between a code page of DOS
                       and ISO-8859-1
   -437, -850, -860, -863, -865, -1252
                       use this code page (437 is the default)
 -7                    change each 8-bit character to a space
 -c, --convmode MODE   ascii, 7bit, iso or mac
 -b, --keep-bom        keep a byte order mark
 -r, --remove-bom      remove a byte order mark
 -m, --add-bom         write a byte order mark
                       (%[4]s a byte order mark by default)
 -e, --add-eol         add a line break after the last line
 --no-add-eol          do not add a line break after the last line
 --error-binary        give the status 1 when a binary file is skipped
 --no-error-binary     give the status 0 when a binary file is skipped
 -f, --force           change binary files too
 -s, --safe            skip binary files (the default)
 -i, --info[=FLAGS]    show the line breaks of each file, and change nothing
                       FLAGS: d u m b t e c h p 0
 -k, --keepdate        keep the time of each file
 -l, --newline         write two line breaks for each line break changed
 -n, --newfile         write each INFILE to OUTFILE
 -o, --oldfile         change each FILE in place (the default)
 -O, --to-stdout       write to the standard output
 -q, --quiet           write no warnings, and give the status 0
 -u, --keep-utf16      keep UTF-16 as UTF-16
 -ul, --assume-utf16le read input without a byte order mark as UTF-16LE
 -ub, --assume-utf16be read input without a byte order mark as UTF-16BE
 -v, --verbose         say more
 -F, --follow-symlink  change the target of a symbolic link
 -R, --replace-symlink replace a symbolic link with the changed file
 -S, --skip-symlink    skip symbolic links (the default)
 --allow-chown         change a file even when its owner cannot be kept
 --no-allow-chown      skip a file whose owner cannot be kept (the default)
 -L, --license         show the license
 -h, --help            show this help and exit
 -V, --version         show the version and exit
`, c.name(), from, to, bom)
}

// license writes the license of the applet.
func (c *cmd) license() {
	_, _ = fmt.Fprintf(c.inv.Stdout, "This %s is an applet of hail, under the MIT license.\nIt follows dos2unix 7.5.7, which is under the FreeBSD license.\n", c.name())
}
