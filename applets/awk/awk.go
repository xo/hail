// Package awk is the applet awk. It runs a copy of the interpreter of
// GoAWK, under the MIT license, in internal/goawk, and takes the flags of
// GNU awk that POSIX names (W137). The maintainer decided on 2026-12-12 that
// awk wraps GoAWK and need not give every answer of GNU awk, which is its
// reference (D51). The maintainer decided on 2026-12-18 that hail keeps the
// copy (D60).
//
// GoAWK reaches the files through the invocation. It runs the commands of
// system() and of a pipe through the runner of the invocation, with
// /bin/sh -c (W146).
package awk

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"runtime"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/awk/internal/goawk/interp"
	"github.com/xo/hail/applets/awk/internal/goawk/lexer"
	"github.com/xo/hail/applets/awk/internal/goawk/parser"
	"github.com/xo/hail/internal/numeric"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// Awk is the applet awk.
var Awk = &applet.Command{Name: "awk", Run: run}

// cmdLine names a program from the command line in a message, as GNU awk
// names it.
const cmdLine = "cmd. line"

// source is one part of the program: the text of -e or of the operand, or
// the content of a file of -f.
type source struct {
	name string
	text string
}

// options holds what the flags of awk ask for.
type options struct {
	fs      string
	fsSet   bool
	assigns []string
	sources []source
	csv     bool
	sandbox bool
}

// run runs awk.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	var o options
	// The order of -f and -e is the order of the parts of the program, so
	// a file of -f is read after the parse of the flags.
	var parts []source
	ops, res, ok := inv.Parse(applet.Spec{
		Usage:         "scan files for patterns and run the actions of an AWK program on them",
		Operands:      "[PROGRAM] [FILE]...",
		StopAtOperand: true,
		HelpShort:     "h",
		VersionShort:  "V",
		Flags: ox.Flags().
			Var("file", "read the program from FILE", ox.HookT, ox.Default(func(_ *ox.Context, s string) error {
				parts = append(parts, source{name: s})
				return nil
			}), ox.Short("f"), ox.Spec("FILE")).
			Var("field-separator", "split the fields of each record with FS", ox.HookT, ox.Default(func(_ *ox.Context, s string) error {
				o.fs, o.fsSet = s, true
				return nil
			}), ox.Short("F"), ox.Spec("FS")).
			Var("assign", "set the variable VAR to VALUE before the program runs", ox.HookT, ox.Default(func(_ *ox.Context, s string) error {
				o.assigns = append(o.assigns, s)
				return nil
			}), ox.Short("v"), ox.Spec("VAR=VALUE")).
			Var("source", "use PROGRAM-TEXT as a part of the program", ox.HookT, ox.Default(func(_ *ox.Context, s string) error {
				parts = append(parts, source{name: cmdLine, text: s})
				return nil
			}), ox.Short("e"), ox.Spec("PROGRAM-TEXT")).
			Bool("sandbox", "keep the program from running commands, and from every file but the operands", ox.Short("S"), ox.Bind(&o.sandbox)).
			Bool("csv", "read the input as comma-separated values", ox.Short("k"), ox.Bind(&o.csv)),
	})
	if !ok {
		return res
	}
	if len(parts) == 0 {
		if len(ops) == 0 {
			inv.Errorf("no program: give the program as the first operand, or with -f or -e")
			_, _ = fmt.Fprintf(inv.Stderr, "Try '%s --help' for more information.\n", inv.Name())
			return applet.Exit(1)
		}
		parts = []source{{name: cmdLine, text: ops[0]}}
		ops = ops[1:]
	}
	for i, p := range parts {
		if p.name == cmdLine {
			continue
		}
		text, err := readSource(inv, p.name)
		if err != nil {
			inv.Errorf("fatal: cannot open source file %s for reading: %s", gnuQuote(p.name), applet.ErrorText(err))
			return applet.Exit(2)
		}
		parts[i].text = text
	}
	o.sources = parts
	return execute(ctx, inv, &o, ops)
}

// readSource reads the file of -f name, or the standard input for "-".
func readSource(inv *applet.Invocation, name string) (string, error) {
	var r io.Reader = inv.Stdin
	if name != "-" {
		f, err := inv.Open(name)
		if err != nil {
			return "", err
		}
		defer f.Close()
		r = f
	}
	b, err := io.ReadAll(r)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// execute parses the program of o and runs it on the operands args.
func execute(ctx context.Context, inv *applet.Invocation, o *options, args []string) applet.Result {
	text, lines := join(o.sources)
	funcs := gawkFuncs(inv)
	prog, err := parser.ParseProgram([]byte(text), &parser.ParserConfig{Funcs: funcs})
	if err == nil {
		// GNU awk does not let a function of the program take the name
		// of one of its functions.
		for _, f := range prog.Functions {
			if _, ok := funcs[f.Name]; ok {
				err = &parser.ParseError{Position: f.Pos, Message: fmt.Sprintf("%s is a built-in function, it cannot be redefined", gnuQuote(f.Name))}
				break
			}
		}
	}
	if err != nil {
		var pe *parser.ParseError
		if !errors.As(err, &pe) {
			inv.Errorf("%s", err)
			return applet.Exit(1)
		}
		parseError(inv, text, lines, pe)
		return applet.Exit(1)
	}
	vars := []string{}
	if o.fsSet {
		vars = append(vars, "FS", o.fs)
	}
	for _, a := range o.assigns {
		name, value, ok := strings.Cut(a, "=")
		if !ok || name == "" {
			inv.Errorf("%s argument to %s not in %s form", gnuQuote(a), gnuQuote("-v"), gnuQuote("var=value"))
			return applet.Exit(1)
		}
		// awk reads the escapes of a value of -v, as in a string of
		// the program.
		if s, err := lexer.Unescape(value); err == nil {
			value = s
		}
		vars = append(vars, name, value)
	}
	out := &writer{w: inv.Stdout}
	var output io.Writer = out
	var buf *bufio.Writer
	if !inv.IsTerminal(1) {
		buf = bufio.NewWriterSize(out, 64*1024)
		output = buf
	}
	fsys := &files{inv: inv}
	cfg := &interp.Config{
		Numbers:    func() numeric.Locale { return inv.Numbers() },
		Stdin:      inv.Stdin,
		Output:     output,
		Error:      inv.Stderr,
		Argv0:      inv.ShortName(),
		Args:       args,
		Vars:       vars,
		Environ:    environ(inv.Env),
		FileSystem: fsys,
		Funcs:      funcs,
		Now:        inv.Now,
		Warning: func(n int, msg string) {
			if buf != nil {
				_ = buf.Flush()
			}
			inv.Errorf("%swarning: %s", where(lines, n), msg)
		},
		// GNU awk warns about a directory operand and skips it.
		SkipOperand: func(name string, err error) bool {
			if !errors.Is(err, syscall.EISDIR) {
				return false
			}
			if buf != nil {
				_ = buf.Flush()
			}
			inv.Errorf("warning: command line argument %s is a directory: skipped", gnuQuote(name))
			return true
		},
		// GoAWK writes CRLF on Windows by default. An applet writes what
		// it writes on Linux on every system (D51).
		NewlineOutput: interp.RawNewlineMode,
	}
	if inv.Runner != nil {
		cfg.Exec = func(ctx context.Context, cmdline string, stdin io.Reader, stdout, _ io.Writer) (int, error) {
			return runCommand(ctx, inv, cmdline, stdin, stdout)
		}
	}
	if o.sandbox {
		cfg.NoExec, cfg.NoFileWrites, cfg.NoGetline = true, true, true
	}
	if o.csv {
		cfg.InputMode = interp.CSVMode
	}
	it, err := interp.New(prog)
	if err != nil {
		inv.Errorf("fatal: %s", err)
		return applet.Exit(2)
	}
	if runtime.Compiler == "tinygo" && !inv.PipeIgnored {
		// A command can end before it reads the output of the program. The
		// write to its pipe then gives EPIPE under Go, and raises SIGPIPE
		// under TinyGo, which would end awk without a message.
		_, stop := inv.WatchSignals(applet.SIGPIPE)
		defer stop()
	}
	status, err := it.ExecuteContext(ctx, cfg)
	if buf != nil {
		_ = buf.Flush()
	}
	switch {
	case ctx.Err() != nil:
		return applet.Canceled(ctx)
	case out.err != nil:
		return inv.WriteError(out.err)
	case err != nil:
		runError(inv, fsys, lines, err, o.sandbox)
		return applet.Exit(2)
	}
	return applet.Exit(status & 0xff)
}

// join joins the parts of the program, each on lines of its own, and
// returns the text with the part of each line.
func join(parts []source) (string, []line) {
	var b strings.Builder
	var lines []line
	for _, p := range parts {
		text := p.text
		if !strings.HasSuffix(text, "\n") {
			text += "\n"
		}
		n := strings.Count(text, "\n")
		for i := range n {
			lines = append(lines, line{name: p.name, n: i + 1})
		}
		b.WriteString(text)
	}
	return b.String(), lines
}

// line is the place of a line of the joined program: its part and its
// number in that part.
type line struct {
	name string
	n    int
}

// parseError writes the error pe of the parse of the program text, as GNU
// awk writes a syntax error: the line, and a caret under the column.
func parseError(inv *applet.Invocation, text string, lines []line, pe *parser.ParseError) {
	n, col := pe.Position.Line, max(pe.Position.Column-1, 0)
	if n > len(lines) {
		// An error at the end of the text points past the last line.
		n, col = len(lines), -1
	}
	n = max(n, 1)
	where := fmt.Sprintf("%s:%d", lines[n-1].name, lines[n-1].n)
	src := strings.Split(text, "\n")[n-1]
	if col < 0 {
		col = len(src)
	}
	inv.Errorf("%s: %s", where, src)
	inv.Errorf("%s: %s^ %s", where, strings.Repeat(" ", col), pe.Message)
}

// pipeName is the name of the end of os.Pipe that writes, which GoAWK joins
// to a command.
const pipeName = "|1"

// runError writes the error err that ended the program, which used the
// files fsys. lines holds the place of each line of the program.
func runError(inv *applet.Invocation, fsys *files, lines []line, err error, sandbox bool) {
	// GNU awk names the line of the statement that failed, as in
	// "cmd. line:1: ", and the input after the first record, as in
	// "(FILENAME=- FNR=1) ".
	at := ""
	var ie *interp.Error
	if errors.As(err, &ie) {
		at = where(lines, ie.Line())
		if name, fnr := ie.Input(); fnr > 0 {
			at += fmt.Sprintf("(FILENAME=%s FNR=%d) ", name, fnr)
		}
	}
	var pe *fs.PathError
	switch {
	case errors.As(err, &pe) && pe.Op == "write":
		// A write to a file or a command failed.
		to := "a command"
		if pe.Path != pipeName {
			to = `"` + pe.Path + `"`
		}
		inv.Errorf("%sfatal: print to %s failed: %s", at, to, applet.ErrorText(pe.Err))
		return
	case errors.As(err, &pe):
		// A file operand that does not open.
		inv.Errorf("%sfatal: cannot open file %s for reading: %s", at, gnuQuote(pe.Path), applet.ErrorText(pe.Err))
		return
	case fsys.failed != nil:
		// GoAWK ends the program when print > FILE does not open, and
		// keeps only the text of the error.
		inv.Errorf("%sfatal: cannot redirect to %s: %s", at, gnuQuote(fsys.failed.Path), applet.ErrorText(fsys.failed.Err))
		return
	}
	inv.Errorf("%sfatal: %s", at, gnuMessage(err.Error(), sandbox))
}

// where returns the place of the line n of the joined program, as GNU awk
// names it in a message, as in "cmd. line:1: ", or "" when n is 0.
func where(lines []line, n int) string {
	if n < 1 || n > len(lines) {
		return ""
	}
	return fmt.Sprintf("%s:%d: ", lines[n-1].name, lines[n-1].n)
}

// gnuMessage returns the message msg of GoAWK in the words of GNU awk, where
// they differ. sandbox is true for a run with --sandbox.
func gnuMessage(msg string, sandbox bool) string {
	switch {
	case sandbox && msg == "can't call system() due to NoExec":
		return "'system' function not allowed in sandbox mode"
	case sandbox && strings.Contains(msg, " due to No"):
		return "redirection not allowed in sandbox mode"
	case msg == "division by zero":
		return "division by zero attempted"
	case msg == "division by zero in mod":
		return "division by zero attempted in `%'"
	case strings.HasPrefix(msg, "NF set to negative value: "):
		return "NF set to negative value"
	}
	if m, ok := strings.CutSuffix(msg, " due to NoExec"); ok {
		// system(), cmd | getline and print | cmd, where the invocation
		// has no runner.
		return m + ": the applet awk does not run commands"
	}
	return msg
}

// runCommand runs the command line cmdline for system(), cmd | getline and
// print | cmd, with /bin/sh -c through the runner of the invocation, as GNU
// awk runs it. It returns the status that GNU awk gives: the exit status, or
// 256 plus the signal that ended the command.
//
// stdin and stdout are a pipe to the program, or what GoAWK made of the files
// of the invocation: a buffer, or a reader or writer with a lock. The command
// gets the pipe, and else the files of the invocation themselves, as a child
// does that inherits them. GoAWK flushed its buffers before the call.
func runCommand(ctx context.Context, inv *applet.Invocation, cmdline string, stdin io.Reader, stdout io.Writer) (int, error) {
	child := *inv
	if isPipe(stdin) && stdin != inv.Stdin {
		child.Stdin = stdin
	}
	if isPipe(stdout) && stdout != inv.Stdout {
		child.Stdout = stdout
	}
	res, err := inv.Runner.Run(ctx, &child, []string{"/bin/sh", "-c", cmdline})
	if err != nil {
		return -1, err
	}
	if res.Signal != 0 {
		return 256 + int(res.Signal), nil
	}
	return res.Status, nil
}

// isPipe reports whether f, which GoAWK gave a command, has the type of its
// pipes to a command. GoAWK gives an *os.File of the invocation as it is, so
// that a caller compares f with the file of the invocation too.
func isPipe(f any) bool {
	switch f.(type) {
	case *os.File, *io.PipeReader, *io.PipeWriter:
		return true
	}
	return false
}

// gnuQuote quotes s as the messages of GNU awk do, as in `x'.
func gnuQuote(s string) string {
	return "`" + s + "'"
}

// environ returns the variables env as the pairs of name and value that
// GoAWK puts in ENVIRON.
func environ(env applet.Environ) []string {
	pairs := make([]string, 0, 2*len(env))
	for _, kv := range env {
		if name, value, ok := strings.Cut(kv, "="); ok {
			pairs = append(pairs, name, value)
		}
	}
	return pairs
}

// writer is the standard output. It keeps the first error of a write, so
// that awk ends as a program ends on an error of its output (D49).
type writer struct {
	w   io.Writer
	err error
}

func (w *writer) Write(p []byte) (int, error) {
	if w.err != nil {
		return 0, w.err
	}
	n, err := w.w.Write(p)
	if err != nil {
		w.err = err
	}
	return n, err
}

// files gives GoAWK the files of the invocation, for the file operands,
// getline < FILE, print > FILE and print >> FILE. GoAWK cleans a relative
// name, as in "./x" to "x", and the invocation makes it relative to its
// working directory.
type files struct {
	inv *applet.Invocation
	// failed is the error of the last file that did not open to write.
	failed *fs.PathError
}

// Open opens the file name to read. A directory does not open, so that
// getline < DIR returns -1, as in GNU awk.
func (f *files) Open(name string) (fs.File, error) {
	file, err := f.inv.Open(name)
	if err != nil {
		return nil, err
	}
	if fi, err := file.Stat(); err == nil && fi.IsDir() {
		_ = file.Close()
		return nil, &fs.PathError{Op: "open", Path: name, Err: syscall.EISDIR}
	}
	return file, nil
}

// Create creates the file name, or empties it, to write.
func (f *files) Create(name string) (io.WriteCloser, error) {
	return f.write(name, vfs.O_TRUNC)
}

// Append opens the file name to write at its end, and creates it.
func (f *files) Append(name string) (io.WriteCloser, error) {
	return f.write(name, vfs.O_APPEND)
}

// write opens the file name to write, with the flag flag, and keeps the
// error.
func (f *files) write(name string, flag int) (io.WriteCloser, error) {
	file, err := f.inv.OpenFile(name, vfs.O_WRONLY|vfs.O_CREATE|flag, 0o666)
	if err != nil {
		f.failed = nil
		_ = errors.As(err, &f.failed)
		return nil, err
	}
	return file, nil
}

// The interface of GoAWK for a file system that it can write.
var _ interp.WriteFS = (*files)(nil)
