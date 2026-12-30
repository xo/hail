// Package rar holds the applets rar and unrar, which follow RAR 7.30 of
// RARLAB (D47, D51). rar makes, changes, repairs, lists, tests and extracts
// archives, and unrar lists, tests and extracts them.
//
// The module github.com/xo/magic/compress/rar reads and writes the
// archives. The packed bytes can differ from those of RARLAB, and each
// program reads what the other writes (D63).
//
// Neither applet writes a member outside the folder of the extraction
// (D56). They remove a leading "/" and each ".." part of a name, and refuse
// a link that can lead out of that folder. They never write through a
// symbolic link below that folder: a folder takes the place of the link.
package rar

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

var (
	// Rar is the applet rar.
	Rar = &applet.Command{Name: "rar", Run: run}
	// Unrar is the applet unrar.
	Unrar = &applet.Command{Name: "unrar", Run: run}
)

// The exit statuses of RAR.
const (
	statusWarning  = 1
	statusFatal    = 2
	statusChecksum = 3
	statusLocked   = 4
	statusWrite    = 5
	statusOpen     = 6
	statusUsage    = 7
	statusMemory   = 8
	statusCreate   = 9
	statusNoFiles  = 10
	statusPassword = 11
	statusRead     = 12
	statusArchive  = 13
	statusLimit    = 15
	statusBreak    = 255
)

// errAbort ends the program after its messages. The status is already set.
var errAbort = errors.New("program aborted")

// usageError is an error of the command line.
type usageError string

func (e usageError) Error() string { return string(e) }

// program runs one command line.
type program struct {
	ctx context.Context
	inv *applet.Invocation
	o   *options
	// name is rar or unrar.
	name string
	// out takes the messages and msg the errors.
	out, msg *bufio.Writer
	// spoke is true after a message to out, which needs a newline at the
	// end of the program.
	spoke bool
	// asked is true after a question or an error.
	asked bool
	// in reads the answers and the passwords.
	in *bufio.Reader
	// password is the password that opens archives, once it is known.
	password    string
	hasPassword bool
	// keep is true when the user wants the password for every file.
	keep bool
	// overwrite is the answer to every question about a file that exists.
	overwrite byte
	status    int
	// errors counts the errors, for the last line.
	errors int
	// skipped is the size of the links that -ol- leaves out.
	skipped int64
	// temps holds the temporary files to remove.
	temps []tempFile
	// logs holds the open files of -log, by their names.
	logs map[string]vfs.File
	// started is when the program started, for -limt.
	started time.Time
	// written counts the bytes on the disk, for -limd, and overLimit is true
	// after its error.
	written   int64
	overLimit bool
}

// run runs rar or unrar.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	if len(inv.Args) == 2 && inv.Args[1] == "--version" {
		inv.WriteVersion()
		return applet.Exit(0)
	}
	p := &program{ctx: ctx, inv: inv, name: inv.Applet, in: bufio.NewReader(&input{ctx, inv})}
	p.out, p.msg = bufio.NewWriter(inv.Stdout), bufio.NewWriter(inv.Stderr)
	defer p.removeTemps()
	defer p.closeLogs()
	o, err := p.parse(inv.Args[1:])
	p.o = o
	if err != nil {
		return p.finish(err)
	}
	if o.errOut {
		p.out = p.msg
	}
	p.overwrite, p.password, p.hasPassword = o.overwrite, o.password, o.hasPassword
	if o.showVersion {
		fmt.Fprintln(p.out, strings.TrimPrefix(p.version(), strings.ToUpper(p.name)+" "))
		return p.finish(nil)
	}
	defer p.limitTime()()
	return p.finish(p.command())
}

// version returns the first line of the reference, such as "RAR 7.30".
func (p *program) version() string {
	return applet.Known(p.name).Line
}

// banner writes the line with the version, which RAR writes before most
// commands. RAR also writes its copyright and the state of its license.
func (p *program) banner() {
	if p.o.noBanner || p.o.quiet {
		return
	}
	fmt.Fprintf(p.out, "\n%s\n", p.version())
	p.spoke = true
}

// say writes a message, which starts with a newline.
func (p *program) say(format string, args ...any) {
	if p.o.quiet {
		return
	}
	p.spoke = true
	fmt.Fprintf(p.out, format, args...)
}

// line writes a part of the line of a member, which -idn turns off.
func (p *program) line(format string, args ...any) {
	if !p.o.noNames {
		p.say(format, args...)
	}
}

// percent writes a percentage over the one before it.
func (p *program) percent(n int64) {
	if !p.o.noPercent {
		p.say("\b\b\b\b%3d%%", n)
	}
}

// done writes the last message of a command, which -idd turns off.
func (p *program) done(text string) {
	if !p.o.noDone {
		p.say("\n%s", text)
	}
}

// complain writes an error, and does not count it.
func (p *program) complain(format string, args ...any) {
	if p.o != nil && p.o.silent {
		return
	}
	p.asked = true
	_ = p.out.Flush()
	fmt.Fprintf(p.msg, format, args...)
	_ = p.msg.Flush()
}

// count counts an error with the status s. As in RAR, a warning does not
// hide a worse status, and a wrong password stays.
func (p *program) count(s int) {
	p.errors++
	p.setStatus(s)
}

// setStatus sets the status of the program after an error.
func (p *program) setStatus(s int) {
	switch {
	case s == statusWarning && p.status != 0,
		s == statusChecksum && p.status == statusPassword,
		s == statusNoFiles && p.status != 0,
		s == statusFatal && p.status > statusWarning:
		return
	}
	p.status = s
}

// abort sets the status s and returns the error that ends the program.
func (p *program) abort(s int) error {
	p.count(s)
	return errAbort
}

// fail writes and counts the error err of an operation on a file, such as
// "Cannot open x".
func (p *program) fail(status int, what, name string, err error) {
	p.complain("\n%s %s\n%s", what, shown(name), applet.ErrorText(applet.Unwrap(err)))
	p.count(status)
}

// finish writes the message of err, and returns the result.
func (p *program) finish(err error) applet.Result {
	p.closeLogs()
	if p.ctx.Err() != nil && p.overTime() {
		err = errAbort
	} else if p.ctx.Err() != nil {
		_, _ = p.out.Flush(), p.msg.Flush()
		return applet.Canceled(p.ctx)
	}
	var usage usageError
	switch {
	case err == nil:
	case errors.As(err, &usage):
		if text := string(usage); text != "" {
			fmt.Fprintf(p.out, "\nERROR: %s\n", text)
			p.setStatus(statusUsage)
			break
		}
		p.help(p.out)
		p.setStatus(statusUsage)
	case errors.Is(err, errAbort):
		p.say("\nProgram aborted")
	case errors.Is(err, syscall.EPIPE) && !p.inv.PipeIgnored:
		return applet.Killed(applet.SIGPIPE)
	default:
		p.complain("\n%s", applet.ErrorText(err))
		p.setStatus(statusFatal)
		p.say("\nProgram aborted")
	}
	if p.spoke {
		fmt.Fprintln(p.out)
	} else if p.asked && p.o != nil && (p.o.command == "p" || p.o.quiet) {
		fmt.Fprintln(p.msg)
	}
	ferr := p.out.Flush()
	_ = p.msg.Flush()
	if ferr != nil {
		if errors.Is(ferr, syscall.EPIPE) && !p.inv.PipeIgnored {
			return applet.Killed(applet.SIGPIPE)
		}
		p.setStatus(statusWrite)
	}
	return applet.Exit(p.status)
}

// command runs the command.
func (p *program) command() error {
	o := p.o
	switch o.command {
	case "":
		p.help(p.out)
		return nil
	}
	if err := p.readLists(); err != nil {
		return err
	}
	switch o.command {
	case "p":
	case "lb", "vb":
	case "a", "u", "f", "m", "mf":
		if o.identical != identicalNames {
			p.banner()
		}
	default:
		p.banner()
	}
	switch o.command {
	case "a", "u", "f", "m", "mf":
		return p.add()
	case "d":
		return p.remove()
	case "i":
		return p.findText()
	case "e", "x", "t", "p":
		return p.extract()
	case "l", "lt", "lb", "v", "vt", "vb":
		return p.list()
	case "c", "ch", "k", "rr", "rn", "cw", "s", "r", "rv", "rc":
		return p.eachArchive()
	}
	return usageError("")
}

// eachArchive runs a command that works on each archive that the first
// name takes.
func (p *program) eachArchive() error {
	files := p.archiveNames()
	if len(files) == 0 {
		return nil
	}
	if p.o.command == "s" && !p.o.sfxOff {
		p.say("\nConvert archives to SFX")
	}
	for _, f := range files {
		if err := p.ctx.Err(); err != nil {
			return err
		}
		var err error
		switch p.o.command {
		case "cw":
			err = p.writeComment(f)
			if err == nil {
				return nil
			}
		case "s":
			err = p.convert(f)
		case "r":
			err = p.repair(f)
		case "rv":
			err = p.makeRecovery(f)
		case "rc":
			err = p.reconstruct(f)
		default:
			err = p.change(f)
		}
		if err == errDone {
			return nil
		}
		if err != nil {
			return err
		}
	}
	p.done("Done")
	return nil
}

// input reads the standard input, until the context ends.
type input struct {
	ctx context.Context
	inv *applet.Invocation
}

func (i *input) Read(b []byte) (int, error) {
	n, stopped, err := i.inv.ReadInput(b, i.ctx.Done())
	if stopped {
		return 0, i.ctx.Err()
	}
	return n, err
}

// readLine reads a line of the standard input. The end of the input ends
// the program.
func (p *program) readLine() (string, error) {
	line, err := p.in.ReadString('\n')
	if err != nil && line == "" {
		if err := p.ctx.Err(); err != nil {
			return "", err
		}
		if err == io.EOF {
			// RAR shows the last error of the system, which is that of
			// its test for a terminal.
			err = syscall.ENOTTY
		}
		p.complain("Read error in the file stdin\n%s", applet.ErrorText(applet.Unwrap(err)))
		p.say("\n")
		return "", p.abort(statusRead)
	}
	return strings.TrimRight(line, "\r\n"), nil
}

// readPassword asks for the password of name, which is "" for a new
// archive. It reads the password without its echo on a terminal.
func (p *program) readPassword(name string) (string, error) {
	text := "\nEnter password (will not be echoed)"
	if name != "" {
		text += " for " + shown(name)
	}
	p.ask(text + ": ")
	if p.inv.IsTerminal(0) {
		if sess, err := p.inv.OpenSession(nil, p.inv.Stdin); err == nil {
			defer func() { _ = sess.Close() }()
			_ = sess.SetMode(applet.Mode{Lines: true, Signals: true, Newline: true, Flow: true})
		}
	}
	return p.readLine()
}

// ask writes a question, which -idq does not turn off.
func (p *program) ask(text string) {
	_ = p.out.Flush()
	fmt.Fprint(p.msg, text)
	_ = p.msg.Flush()
	p.asked = true
}

// choose asks a question whose answers are the letters in keys, and
// returns the letter of the answer.
func (p *program) choose(text, keys string) (byte, error) {
	p.ask(text)
	// The bound holds when the input never ends.
	for range 1000 {
		line, err := p.readLine()
		if err != nil {
			return 0, err
		}
		if a := strings.ToLower(strings.TrimSpace(line)); a != "" && strings.IndexByte(keys, a[0]) >= 0 {
			return a[0], nil
		}
		p.ask(question)
	}
	return 0, p.abort(statusRead)
}

// shown returns the name s for a message: each control character is an
// escape, so that a name of an archive cannot control the terminal.
func shown(s string) string {
	if strings.IndexFunc(s, isControl) < 0 && utf8.ValidString(s) {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		switch {
		case !isControl(r):
			b.WriteRune(r)
		case r < 0x100:
			fmt.Fprintf(&b, `\x%02x`, r)
		default:
			fmt.Fprintf(&b, `\u%04x`, r)
		}
	}
	return b.String()
}

// isControl reports whether r can control a terminal or change the order
// of the text around it.
func isControl(r rune) bool {
	return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r)
}

// shownText returns the comment s for the terminal. It keeps the newlines
// and the tabs.
func shownText(s string) string {
	lines := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	for i, l := range lines {
		fields := strings.Split(l, "\t")
		for j, f := range fields {
			fields[j] = shown(f)
		}
		lines[i] = strings.Join(fields, "\t")
	}
	return strings.Join(lines, "\n")
}

// pad returns the name s for the line of a member, with spaces up to width
// characters.
func pad(s string, width int) string {
	return shown(s) + strings.Repeat(" ", max(width-utf8.RuneCountInString(s), 0))
}
