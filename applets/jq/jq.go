// Package jq is the applet jq. It runs the programs of jq with gojq, a jq
// in pure Go under the MIT license, and takes the flags, the messages and
// the exit statuses of jq 1.8, which is its reference (D51, D62). Where
// gojq gives another answer than jq, the applet gives the answer of gojq.
//
// The program reaches the environment, the files, the clock and the time
// zone through the invocation (D49). The options of gojq give it the
// environment, the modules and the input. A module of the start hides the
// functions of gojq that read the clock and the zone of the process, as
// clock.go says.
package jq

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/itchyny/gojq"
	"github.com/xo/hail/applet"
)

// Jq is the applet jq.
var Jq = &applet.Command{Name: "jq", Run: run}

// The exit statuses of jq. statusNullKind and statusNoOutput are the
// results of a run whose last value was false or null, or that gave no
// value. Without -e they end jq with the status 0.
const (
	statusOK       = 0
	statusNullKind = -1
	statusSystem   = 2
	statusCompile  = 3
	statusNoOutput = -4
	statusUnknown  = 5
)

// jq holds one run of jq.
type jq struct {
	inv  *applet.Invocation
	opts *options
	src  *source
	out  *bufio.Writer
	// werr is the first error of a write to the standard output.
	werr    error
	printer *printer
	// debug writes the values of debug, in the color of the output.
	debug *printer
	// vars holds the values of the variables of the command line.
	vars []any
}

// run runs jq.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	j := &jq{inv: inv}
	o, err := j.parse(inv.Args[1:])
	var ue *usageError
	var st *stop
	switch {
	case errors.As(err, &st):
		return st.res
	case errors.As(err, &ue):
		if ue.msg != "" {
			fmt.Fprintf(inv.Stderr, "jq: %s\n", ue.msg)
		}
		_, _ = io.WriteString(inv.Stderr, "Use jq --help for help with command-line options,\nor see the jq manpage, or online docs at https://jqlang.org\n")
		return applet.Exit(statusSystem)
	}
	j.opts = o
	return j.main(ctx)
}

// main runs the program of the options of j, after the parse of the
// command line. It follows main of jq.
func (j *jq) main(ctx context.Context) applet.Result {
	inv, o := j.inv, j.opts
	color := inv.IsTerminal(1) && inv.Env.Get("NO_COLOR") == ""
	if o.color {
		color = true
	}
	if o.noColor {
		color = false
	}
	env, set := inv.Env.Lookup("JQ_COLORS")
	colors, ok := newPalette(env, set)
	if !ok {
		_, _ = io.WriteString(inv.Stderr, "Failed to set $JQ_COLORS\n")
	}
	j.printer = &printer{pretty: o.pretty, tab: o.tab, indent: o.indent, ascii: o.ascii}
	j.debug = &printer{ascii: o.ascii}
	if color {
		j.printer.colors = &colors
		j.debug.colors = &colors
	}
	if !o.hasProg && !o.fromFile && (!inv.IsTerminal(1) || !inv.IsTerminal(0)) {
		o.program, o.hasProg = ".", true
	}
	if !o.hasProg {
		shortUsage(inv.Stderr)
		return applet.Exit(statusSystem)
	}
	program := o.program
	origin := inv.Dir
	if o.fromFile {
		text, msg := j.loadFile(o.program, true)
		if msg != "" {
			fmt.Fprintf(inv.Stderr, "jq: %s\n", msg)
			return applet.Exit(statusSystem)
		}
		program = text.(string)
		if strings.IndexByte(program, 0) >= 0 {
			_, _ = io.WriteString(inv.Stderr, "jq: program file contains NUL bytes\n")
			return applet.Exit(statusSystem)
		}
		origin = inv.Abs(dirOf(o.program))
	}
	j.src = newSource(inv, o.files, o.seq)
	vals, err := j.values()
	if err != nil {
		inv.Errorf("%s", err)
		return applet.Exit(statusSystem)
	}
	code, res, ok := j.compile(program, origin, vals)
	if !ok {
		return res
	}
	if inv.IsTerminal(1) {
		j.out = bufio.NewWriterSize(&writer{j: j}, 512)
	} else {
		j.out = bufio.NewWriterSize(&writer{j: j}, 64<<10)
	}
	ret, lastResult := statusNoOutput, -1
	var halted bool
	if o.nullInput {
		ret, halted = j.process(ctx, code, nil)
	} else {
		for !halted && j.src.failures == 0 {
			v, err := vals.next()
			if err == io.EOF {
				break
			}
			if err != nil {
				if o.seq {
					// jq goes on after an error of --seq. The decoder
					// cannot, so the input ends here.
					fmt.Fprintf(inv.Stderr, "jq: ignoring parse error: %s\n", err)
					break
				}
				ret = statusUnknown
				fmt.Fprintf(inv.Stderr, "jq: parse error: %s\n", err)
				break
			}
			ret, halted = j.process(ctx, code, v)
			if ret <= 0 && ret != statusNoOutput {
				lastResult = 0
				if ret != statusNullKind {
					lastResult = 1
				}
			}
			if ctx.Err() != nil {
				break
			}
		}
	}
	if j.src.failures != 0 {
		ret = statusSystem
	}
	_ = j.out.Flush()
	switch {
	case ctx.Err() != nil:
		return applet.Canceled(ctx)
	case j.werr != nil && applet.IsPipe(j.werr):
		return inv.WriteError(j.werr)
	case j.werr != nil:
		fmt.Fprintf(inv.Stderr, "jq: error: writing output failed: %s\n", applet.ErrorText(j.werr))
		ret = statusSystem
	}
	if o.exitStatus {
		if ret == statusNoOutput {
			switch lastResult {
			case -1:
				ret = statusNoOutput
			case 0:
				ret = statusNullKind
			default:
				ret = statusOK
			}
		}
		return applet.Exit(abs(ret) & 0xff)
	}
	return applet.Exit(max(ret, 0) & 0xff)
}

// values returns the values of the input, as the options of j read them.
func (j *jq) values() (values, error) {
	o := j.opts
	var vals values
	switch {
	case o.rawInput && o.slurp:
		return &slurpRaw{src: j.src}, nil
	case o.rawInput:
		return &rawValues{src: j.src}, nil
	default:
		vals = newJSONValues(j.src)
	}
	if o.stream {
		s, err := newStreamValues(vals)
		if err != nil {
			return nil, err
		}
		vals = s
	}
	if o.slurp {
		vals = &slurpValues{vals: vals}
	}
	return vals, nil
}

// compile compiles the program text, with the variables of the command
// line. origin is the folder against which a relative folder of modules is
// read. When the program does not compile, ok is false and res is the
// result of jq.
func (j *jq) compile(text, origin string, vals values) (code *gojq.Code, res applet.Result, ok bool) {
	inv, o := j.inv, j.opts
	q, err := gojq.Parse(expandLoc(text))
	if err != nil {
		j.syntaxError(text, err)
		return nil, applet.Exit(statusCompile), false
	}
	clockQuery, err := gojq.Parse(clockModule)
	if err != nil {
		panic(fmt.Sprintf("jq: the module of the clock: %v", err))
	}
	paths := o.libPaths
	if paths == nil {
		paths = defaultLibPaths
	}
	c := &clock{now: inv.Now, zone: inv.Zone}
	names, vars := j.variables()
	opts := []gojq.CompilerOption{
		gojq.WithModuleLoader(&modules{inv: inv, paths: paths, origin: origin, clock: clockQuery}),
		gojq.WithEnvironLoader(func() []string { return []string(inv.Env) }),
		gojq.WithVariables(names),
		gojq.WithInputIter(&inputIter{vals: vals}),
		gojq.WithFunction("debug", 0, 0, j.funcDebug),
		gojq.WithFunction("stderr", 0, 0, j.funcStderr),
		gojq.WithFunction("input_filename", 0, 0, func(any, []any) any {
			return j.src.filename()
		}),
		gojq.WithFunction("input_line_number", 0, 0, func(any, []any) any {
			return j.src.line
		}),
		gojq.WithFunction("get_search_list", 0, 0, func(any, []any) any {
			list := make([]any, len(paths))
			for i, p := range paths {
				list[i] = p
			}
			return list
		}),
		gojq.WithFunction("have_literal_numbers", 0, 0, func(any, []any) any {
			return true
		}),
		gojq.WithFunction("have_decnum", 0, 0, func(any, []any) any {
			return false
		}),
	}
	opts = append(opts, c.options()...)
	code, err = gojq.Compile(q, opts...)
	if err != nil {
		j.compileError(err)
		return nil, applet.Exit(statusCompile), false
	}
	j.vars = vars
	return code, applet.Result{}, true
}

// variables returns the names and the values of the variables of the
// command line: each named variable, and $ARGS.
func (j *jq) variables() ([]string, []any) {
	o := j.opts
	named := make(map[string]any, len(o.named))
	var names []string
	var vars []any
	for _, n := range o.named {
		named[n.name] = n.value
		names = append(names, "$"+n.name)
		vars = append(vars, n.value)
	}
	positional := o.positional
	if positional == nil {
		positional = []any{}
	}
	names = append(names, "$ARGS")
	vars = append(vars, map[string]any{"positional": positional, "named": named})
	return names, vars
}

// process runs the program on the value v, and writes its values, as
// process of jq does. It returns the status of the run, and whether the
// program called halt or halt_error.
func (j *jq) process(ctx context.Context, code *gojq.Code, v any) (int, bool) {
	o := j.opts
	ret := statusNoOutput
	iter := code.RunWithContext(ctx, v, j.vars...)
	for {
		x, ok := iter.Next()
		if !ok {
			return ret, false
		}
		if err, ok := x.(error); ok {
			var he *gojq.HaltError
			if errors.As(err, &he) {
				return j.halt(he), true
			}
			if ctx.Err() != nil {
				return statusUnknown, false
			}
			j.runError(err)
			return statusUnknown, false
		}
		if s, ok := x.(string); ok && o.rawOutput {
			switch {
			case o.ascii:
				j.write(appendString(nil, s, true))
			case o.rawOutput0 && strings.IndexByte(s, 0) >= 0:
				j.runError(errors.New("Cannot dump a string containing NUL with --raw-output0 option"))
				return statusUnknown, false
			default:
				_, _ = j.out.WriteString(s)
			}
			ret = statusOK
		} else {
			ret = statusOK
			if x == nil || x == false {
				ret = statusNullKind
			}
			if o.seq {
				_ = j.out.WriteByte(0x1e)
			}
			j.write(j.printer.write(nil, x))
		}
		if !o.rawNoLF {
			_ = j.out.WriteByte('\n')
		}
		if o.rawOutput0 {
			_ = j.out.WriteByte(0)
		}
		if o.unbuffered {
			_ = j.out.Flush()
		}
	}
}

// write writes b to the standard output.
func (j *jq) write(b []byte) {
	_, _ = j.out.Write(b)
}

// halt ends the run after halt or halt_error, and returns the exit status
// of the error he. A string goes to the standard error as it is, and
// another value as JSON on a line.
func (j *jq) halt(he *gojq.HaltError) int {
	switch v := he.Value().(type) {
	case nil:
	case string:
		_ = j.out.Flush()
		_, _ = io.WriteString(j.inv.Stderr, v)
	default:
		_ = j.out.Flush()
		_, _ = j.inv.Stderr.Write(append((&printer{}).write(nil, v), '\n'))
	}
	return he.ExitCode()
}

// runError writes the error err of the program, with the place of the
// input, as jq writes an error that the program did not catch.
func (j *jq) runError(err error) {
	at := j.src.position()
	var ve gojq.ValueError
	if errors.As(err, &ve) {
		v := ve.Value()
		if s, ok := v.(string); ok {
			fmt.Fprintf(j.inv.Stderr, "jq: error (at %s): %s\n", at, s)
			return
		}
		fmt.Fprintf(j.inv.Stderr, "jq: error (at %s) (not a string): %s\n", at, (&printer{}).write(nil, v))
		return
	}
	fmt.Fprintf(j.inv.Stderr, "jq: error (at %s): %s\n", at, err)
}

// syntaxError writes the syntax error err of the program text, as jq
// writes a compile error: the message, the line of the error, and a caret
// under it.
func (j *jq) syntaxError(text string, err error) {
	var pe *gojq.ParseError
	if !errors.As(err, &pe) {
		fmt.Fprintf(j.inv.Stderr, "jq: error: %s\njq: 1 compile error\n", err)
		return
	}
	start := min(max(pe.Offset-len(pe.Token), 0), len(text))
	lineStart := strings.LastIndexByte(text[:start], '\n') + 1
	lineEnd := strings.IndexByte(text[lineStart:], '\n')
	if lineEnd < 0 {
		lineEnd = len(text)
	} else {
		lineEnd += lineStart
	}
	line := strings.Count(text[:start], "\n") + 1
	col := start - lineStart
	carets := max(len(pe.Token), 1)
	fmt.Fprintf(j.inv.Stderr, "jq: error: syntax error, %s at <top-level>, line %d, column %d:\n    %s\n    %s%s\njq: 1 compile error\n",
		err, line, col+1, text[lineStart:lineEnd], strings.Repeat(" ", col), strings.Repeat("^", carets))
}

// compileError writes the error err of the compiler of gojq, as jq writes
// a compile error.
func (j *jq) compileError(err error) {
	var me *moduleError
	if errors.As(err, &me) {
		fmt.Fprintf(j.inv.Stderr, "jq: error: syntax error, %s in %s\njq: 1 compile error\n", me.err, me.path)
		return
	}
	fmt.Fprintf(j.inv.Stderr, "jq: error: %s\njq: 1 compile error\n", err)
}

// funcDebug is debug: it writes the input as ["DEBUG:",value] on a line to
// the standard error, and gives the input.
func (j *jq) funcDebug(v any, _ []any) any {
	b := j.debug.write([]byte(nil), []any{"DEBUG:", v})
	_, _ = j.inv.Stderr.Write(append(b, '\n'))
	return v
}

// funcStderr is stderr: it writes a string as it is, and another value as
// JSON, to the standard error, and gives the input.
func (j *jq) funcStderr(v any, _ []any) any {
	if s, ok := v.(string); ok {
		_, _ = io.WriteString(j.inv.Stderr, s)
		return v
	}
	_, _ = j.inv.Stderr.Write((&printer{}).write(nil, v))
	return v
}

// loadFile reads the file name for -f, --rawfile and --slurpfile, as
// jv_load_file of jq: its text when raw is true, and the array of its JSON
// texts otherwise. msg is the message of an error, or "".
func (j *jq) loadFile(name string, raw bool) (any, string) {
	f, err := j.inv.Open(name)
	if err != nil {
		return nil, fmt.Sprintf("Could not open %s: %s", name, applet.ErrorText(err))
	}
	defer f.Close()
	data, err := io.ReadAll(f)
	if err != nil {
		return nil, fmt.Sprintf("Could not read %s: %s", name, applet.ErrorText(err))
	}
	if raw {
		return strings.ToValidUTF8(string(data), "\uFFFD"), ""
	}
	src := &source{inv: j.inv, files: nil}
	src.name = name
	vals := newJSONValues(src)
	vals.r.rest = data
	all := []any{}
	for {
		v, err := vals.next()
		if err == io.EOF {
			return all, ""
		}
		if err != nil {
			return nil, err.Error()
		}
		all = append(all, v)
	}
}

// shortUsage writes the short help of jq, which it writes when it has no
// program.
func shortUsage(w io.Writer) {
	_, _ = io.WriteString(w, "Usage:\tjq [OPTION]... FILTER [FILE]...\n\tjq [OPTION]... --args FILTER [STRING]...\n\tjq [OPTION]... --jsonargs FILTER [JSON_TEXT]...\n\nFor the options, use jq --help.\n")
}

// dirOf returns the folder of the path p.
func dirOf(p string) string {
	i := strings.LastIndexByte(p, '/')
	switch {
	case i < 0:
		return "."
	case i == 0:
		return "/"
	}
	return p[:i]
}

// abs returns the absolute value of n.
func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// writer is the standard output under the buffer of jq. It keeps the first
// error of a write.
type writer struct {
	j *jq
}

func (w *writer) Write(p []byte) (int, error) {
	if w.j.werr != nil {
		return 0, w.j.werr
	}
	n, err := w.j.inv.Stdout.Write(p)
	if err != nil {
		w.j.werr = err
	}
	return n, err
}
