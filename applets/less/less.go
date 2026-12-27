// Package less is the applet less, which follows less 710 (D47, D51), with
// the scope of the less of BusyBox and the options that people use most.
//
// When its standard output is not a terminal, less copies its files to it,
// as cat does. On a terminal it shows one screen at a time, and reads its
// keys from /dev/tty, or from the standard error when it cannot open
// /dev/tty. On Windows it reads them from the console. It keeps what it
// read of a pipe, so that it can go back through it. It searches with the
// regular expressions of POSIX of the package regex of hail (W93), where
// less 710 of Arch Linux uses PCRE2.
//
// less acts as less does with LESSSECURE=1 (D56): it never runs a program
// and never writes a file. It has no shell command !, no pipe command |,
// no editor command v, no command s that saves the input, no command :e,
// no log file of -o and -O, no lesskey file, no tags file, and no input
// preprocessor of LESSOPEN and LESSCLOSE. Ctrl-Z does not stop it, as a
// secure less does not stop.
package less

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/ox"
)

// Less is the applet less.
var Less = &applet.Command{Name: "less", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
	return Run(ctx, inv, nil)
}}

// Filter opens the file name, or the standard input for "-", through a
// program that writes what less shows for it, as the command of LESSOPEN
// does.
type Filter func(name string) Filtered

// Filtered is the output of a program that a [Filter] started.
type Filtered interface {
	io.Reader
	// Close ends the program and returns its exit status. A second Close
	// returns the same status.
	Close() int
}

// Run runs less. With a filter, each file goes through it, as for zless.
func Run(ctx context.Context, inv *applet.Invocation, filter Filter) applet.Result {
	o := defaults()
	ps := &parser{o: o, opts: table(), fatal: -1, warn: func(format string, args ...any) {
		_, _ = io.WriteString(inv.Stderr, fmt.Sprintf(format, args...)+"\n")
	}}
	if v, ok := inv.Env.Lookup("LESS"); ok {
		if !ps.parseEnv(v) {
			return applet.Exit(ps.fatal)
		}
	}
	if !ps.parseArgs(inv.Args[1:]) {
		return applet.Exit(ps.fatal)
	}
	switch {
	case o.help:
		return help(inv)
	case o.version:
		inv.WriteVersion()
		return applet.Exit(0)
	}
	// A name that comes twice is one file, as in less.
	seen := map[string]bool{}
	o.files = slices.DeleteFunc(o.files, func(name string) bool {
		dup := seen[name]
		seen[name] = true
		return dup
	})
	if len(o.files) == 0 && inv.IsTerminal(0) {
		_, _ = io.WriteString(inv.Stderr, "Missing filename (\"less --help\" for help)\n")
		return applet.Exit(1)
	}
	if !inv.IsTerminal(1) {
		return cat(inv, o.files, filter)
	}
	return page(ctx, inv, o, filter)
}

// help writes the help of ox, with the options of less.
func help(inv *applet.Invocation) applet.Result {
	flags := ox.Flags()
	for _, o := range table() {
		if o.letter == '?' || o.letter == 'V' {
			continue
		}
		var opts []ox.Option
		if o.letter != 0 {
			opts = append(opts, ox.Short(string(o.letter)))
		}
		if o.kind == kindFlag {
			flags = flags.Bool(o.names[0], o.help, opts...)
		} else {
			flags = flags.String(o.names[0], o.help, append(opts, ox.Spec(o.spec))...)
		}
	}
	sub := *inv
	sub.Args = []string{inv.Args[0], "--help"}
	_, res, _ := sub.Parse(applet.Spec{
		Usage:        "show files one screen at a time",
		Operands:     "[FILE]...",
		HelpShort:    "?",
		VersionShort: "V",
		Flags:        flags,
	})
	return res
}

// fileError returns the message of less for the error err of a file.
func fileError(err error) string {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		if errors.Is(pe.Err, syscall.EISDIR) {
			return pe.Path + " is a directory"
		}
		return pe.Path + ": " + applet.ErrorText(pe.Err)
	}
	return applet.ErrorText(err)
}

// filtered returns the output of filter for the file name, or nil when the
// program of the filter failed without an output. Then less shows the file
// itself.
func filtered(filter Filter, name string) *doc {
	in := filter(name)
	b := make([]byte, 1)
	if _, err := io.ReadFull(in, b); err != nil {
		b = nil
		if in.Close() != 0 {
			return nil
		}
	}
	if name == "-" {
		name = ""
	}
	d := newDoc(name, io.MultiReader(bytes.NewReader(b), in), nil, true)
	d.filtered = in
	return d
}

// openDoc opens the file name, or the standard input for "-", which
// *stdin keeps, because it cannot be read again.
func openDoc(inv *applet.Invocation, name string, stdin **doc, filter Filter) (*doc, error) {
	if name == "-" {
		if *stdin == nil && filter != nil {
			*stdin = filtered(filter, name)
		}
		if *stdin == nil {
			*stdin = newDoc("", inv.Stdin, nil, true)
		}
		return *stdin, nil
	}
	fi, err := inv.Stat(name)
	if filter != nil && (err != nil || !fi.IsDir()) {
		if d := filtered(filter, name); d != nil {
			return d, nil
		}
	}
	if err != nil {
		return nil, err
	}
	if fi.IsDir() {
		return nil, &fs.PathError{Op: "open", Path: name, Err: syscall.EISDIR}
	}
	f, err := inv.Open(name)
	if err != nil {
		return nil, err
	}
	regular := fi.Mode().IsRegular()
	d := newDoc(name, f, f, !regular)
	if regular {
		d.known = fi.Size()
	}
	return d, nil
}

// cat copies the files to the standard output, as less does when its
// output is not a terminal. Until a file opens, a message goes to the
// standard error, and after it to the standard output, as less writes it.
// The status is 1 when no file opens.
func cat(inv *applet.Invocation, files []string, filter Filter) applet.Result {
	if len(files) == 0 {
		files = []string{"-"}
	}
	out := bufio.NewWriter(inv.Stdout)
	var stdin *doc
	opened := false
	for _, name := range files {
		d, err := openDoc(inv, name, &stdin, filter)
		if err != nil {
			w := inv.Stderr
			if opened {
				w = out
			}
			_, _ = io.WriteString(w, fileError(err)+"\n")
			continue
		}
		opened = true
		var rerr error
		if d.pipe && len(d.data) > 0 {
			_, rerr = out.Write(d.data)
		}
		if rerr == nil {
			_, rerr = io.Copy(out, d.r)
		}
		if st := d.close(); st != 0 {
			// The message comes after the output of the program.
			fmt.Fprintf(out, "Input preprocessor failed (status %d)\n", st)
		}
		var pe *fs.PathError
		if rerr != nil && !errors.As(rerr, &pe) && (applet.IsPipe(rerr) || out.Buffered() > 0) {
			return inv.WriteError(rerr)
		}
	}
	if err := out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	if !opened {
		return applet.Exit(1)
	}
	return applet.Exit(0)
}

// page shows the files on the terminal.
func page(ctx context.Context, inv *applet.Invocation, o *options, filter Filter) applet.Result {
	p := &pager{
		ctx: ctx, inv: inv, o: o, filter: filter, crlf: &crlf{w: inv.Stdout},
		tc:   loadCaps(inv),
		mode: lineMode{raw: o.raw, utf8: inv.LocaleUTF8("LC_CTYPE"), tabs: o.tabs},
		rows: 24, cols: 80,
		firstTime: true, newFile: true, lastMark: null,
	}
	p.out = bufio.NewWriter(p.crlf)
	// The size of the terminal wins over LINES and COLUMNS, as in less.
	ws, _ := inv.TerminalSize(1)
	if ws.Rows > 0 {
		p.rows = int(ws.Rows)
	} else if n, err := strconv.Atoi(inv.Env.Get("LINES")); err == nil && n > 0 {
		p.rows = n
	}
	if ws.Cols > 0 {
		p.cols = int(ws.Cols)
	} else if n, err := strconv.Atoi(inv.Env.Get("COLUMNS")); err == nil && n > 0 {
		p.cols = n
	}
	p.rows = max(p.rows, 2)
	p.table = make([]int64, p.rows)
	p.posClear()
	p.setWindow()
	p.names = o.files
	if len(p.names) == 0 {
		p.names = []string{"-"}
	}
	p.docs = make([]*doc, len(p.names))
	defer func() {
		for _, d := range p.docs {
			if d != nil {
				d.close()
				d.endRead()
			}
		}
	}()
	// The first file that opens is the first one shown. The files before
	// it that cannot be opened leave the list, and less says why on the
	// terminal.
	p.kb = openKeyboard(inv)
	defer p.kb.close()
	if (p.tc.cup == "" || p.tc.el == "") && !o.dumb {
		_, _ = io.WriteString(p.out, "WARNING: terminal is not fully functional\n")
		if !p.getReturn() {
			_ = p.out.Flush()
			return p.res
		}
	}
	failed := false
	for len(p.names) > 0 && !p.stop {
		d, err := p.open(0)
		switch {
		case err == nil:
			p.d, p.cur = d, 0
		case errors.Is(err, errDeclined):
			continue
		default:
			_, _ = io.WriteString(p.out, fileError(err)+"\n")
			failed = true
			continue
		}
		break
	}
	if p.d == nil {
		_ = p.out.Flush()
		if p.stop {
			return p.res
		}
		return applet.Exit(1)
	}
	if failed && !p.getReturn() {
		_ = p.out.Flush()
		return p.res
	}
	for _, c := range o.commands {
		p.pending = append(p.pending, plusCommand(c)...)
	}
	p.plusOption = len(p.pending) > 0
	res := p.loop()
	if err := p.out.Flush(); err != nil && res.Status == 0 {
		return inv.WriteError(err)
	}
	return res
}

// getReturn asks for RETURN after a message before the first screen, as
// less does, and reports whether a key came. A key other than RETURN or
// space is a command.
func (p *pager) getReturn() bool {
	p.puts("Press RETURN to continue ")
	c, ok := p.getKey()
	if !ok {
		return false
	}
	if c != '\r' && c != '\n' && c != ' ' {
		p.pending = append([]byte{c}, p.pending...)
	}
	p.puts("\n")
	return true
}

// plusCommand returns the keys of the command cmd of +cmd: a number goes to
// its line, and a search ends with RETURN.
func plusCommand(cmd string) []byte {
	switch {
	case cmd == "":
		return nil
	case strings.Trim(cmd, "0123456789") == "":
		return []byte(cmd + "g")
	case (cmd[0] == '/' || cmd[0] == '?') && !strings.HasSuffix(cmd, "\n"):
		return []byte(cmd + "\r")
	}
	return []byte(cmd)
}

// loop shows the first screen and runs the commands until less ends.
func (p *pager) loop() applet.Result {
	p.kb.setRaw()
	if err := p.out.Flush(); err != nil {
		return p.inv.WriteError(err)
	}
	p.crlf.on = true
	if p.o.quitOneScreen && len(p.names) == 1 && !p.plusOption && p.fits() {
		if p.o.noInit && !p.o.noKeypad {
			p.puts(p.tc.ks)
			p.ksSent = true
		}
		p.puts(p.tc.cr)
		pos := int64(0)
		for range p.rows - 1 {
			next, r := p.forwLine(pos)
			if r == nil {
				break
			}
			p.putRow(r)
			pos = next
		}
		p.deinit()
		return applet.Exit(0)
	}
	if !p.o.noInit {
		p.puts(p.tc.ti)
		p.tiSent = true
		p.lowerLeft()
	}
	if !p.o.noKeypad {
		p.puts(p.tc.ks)
		p.ksSent = true
	}
	p.initDone = true
	if p.o.clearScreen {
		// less with -c moves the screen up, as it does before it draws
		// from the top.
		p.puts(strings.Repeat("\n", p.rows-1))
	} else {
		p.puts(p.tc.cr)
	}
	if !p.plusOption {
		p.forw(p.rows-1, 0, false, false, 0)
	}
	cmds := p.commands()
	for !p.stop {
		if len(p.pending) == 0 {
			switch {
			case p.deferred:
				p.trashed = false
				p.drawNew()
			case p.trashed:
				p.repaintTrashed()
			}
			if p.o.quitAtEOF == 2 && p.eofDisplayed() && p.help == nil {
				if !p.editNext(1) {
					p.quit(0)
					break
				}
				continue
			}
			p.prompt()
		}
		p.command(cmds)
	}
	if p.stop && p.res.Signal == 0 {
		p.deinit()
	}
	return p.res
}

// fits reports whether the whole input fits on the first screen.
func (p *pager) fits() bool {
	pos := int64(0)
	for range p.rows - 1 {
		next, r := p.forwLine(pos)
		if r == nil {
			return true
		}
		pos = next
	}
	return p.d.atEnd(pos)
}

// crlf writes each newline as CR LF, as a terminal in the mode that less
// sets shows it. less writes the CR itself, so that the bytes are the same
// on a terminal that does not add it, such as the terminal of a test.
// Before that mode, the terminal shows a newline as it is set to.
type crlf struct {
	w io.Writer
	// on says that the terminal is in the raw mode of less.
	on bool
}

// Write writes p with CR LF for each newline, when on.
func (c *crlf) Write(p []byte) (int, error) {
	if !c.on {
		return c.w.Write(p)
	}
	n := 0
	for len(p) > 0 {
		i := bytes.IndexByte(p, '\n')
		if i < 0 {
			m, err := c.w.Write(p)
			return n + m, err
		}
		if i > 0 {
			m, err := c.w.Write(p[:i])
			n += m
			if err != nil {
				return n, err
			}
		}
		if _, err := c.w.Write([]byte("\r\n")); err != nil {
			return n, err
		}
		n++
		p = p[i+1:]
	}
	return n, nil
}
