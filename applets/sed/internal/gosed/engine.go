// Package gosed implements the classic UNIX sed language in pure Go.
// The interface is very simple: a user compiles a program into an
// execution engine by calling New. Then, the engine can Wrap() any
// io.Reader to lazily process the stream as you read from it.
//
// This package is a copy of the package sed of Go.Sed,
// github.com/rwtodd/Go.Sed, at commit ba712dc84b62, by Richard Todd,
// under the MIT license in the file LICENSE of this folder. That
// repository is not maintained, and the maintainer of hail decided on
// 2026-12-12 that hail keeps this copy and changes it here (W138). The
// changes of hail:
//
//   - The expressions are the POSIX expressions of the package regex of
//     hail, basic or extended, as in GNU sed. A replacement takes &, \1 to
//     \9, \n, \L, \U, \l, \u and \E. An empty expression is the last one
//     used. s and an address take the flags I and M.
//   - The lexer runs before the parser, and not on a goroutine. Before, it
//     blocked for ever when the parser stopped at an error with more than
//     128 tokens left.
//   - r and w reach their files through [Files], and not through the
//     package os. r reads its file at the end of the cycle, and w opens
//     its file once, as in GNU sed.
//   - A line keeps its carriage return. When the last line has no newline,
//     the output has none, as in GNU sed.
//   - The text of a, i and c follows GNU sed. q writes the text that a
//     queued. N on the last line prints the pattern space and ends.
//   - The hold space and the last expression stay from one input to the
//     next, for sed -s and sed -i.
//   - The commands Q and T, the exit status of q and Q, and the addresses
//     FIRST~STEP, ADDR,+N, ADDR,~N, 0,/RE/ and \cREc of GNU sed exist.
//   - Each input starts the ranges again. A range that ends at a line
//     number ends after one line when it starts at or after that line, and
//     a line after that line, which N read past, is not in the range. When
//     N read past the line number that starts a range, the range starts.
//   - c works in a block.
//   - The commands e, F, l, R, v, W and z, the flags e and w of s, the
//     lines that end with a NUL byte of sed -z, and the trace of sed
//     --debug, of GNU sed exist. A block can have no address. e runs its
//     command through [Options], and F asks the input for the name of a
//     file through [FileNamer].
package gosed

import (
	"bufio"
	"bytes"
	"io"
	"strings"

	"github.com/xo/hail/regex"
)

// Files gives the engine the files of the commands r, R, w and W.
type Files interface {
	// ReadFile returns the content of the file name for r or R. On an
	// error the engine writes nothing, as GNU sed does.
	ReadFile(name string) ([]byte, error)
	// Create opens the file name for w or W, empty, when the program
	// compiles. The caller closes it after the engine ends.
	Create(name string) (io.Writer, error)
}

// Options changes how New compiles a program.
type Options struct {
	// Quiet does not print the pattern space at the end of each cycle, as
	// sed -n.
	Quiet bool
	// Extended reads extended expressions, as sed -E. Without it, the
	// expressions are basic ones.
	Extended bool
	// BasicLines is the number of lines at the start of the program
	// whose expressions are basic ones even with Extended. GNU sed
	// compiles each -e and -f when it reads it, so -E holds only for the
	// expressions after it.
	BasicLines int
	// UTF8 reads the expressions and the text as UTF-8. Without it, each
	// byte is a character, as in the C locale.
	UTF8 bool
	// Files opens the files of r and w. Without it, r reads nothing and w
	// fails to compile.
	Files Files
	// Sandbox refuses e, r, R, w and W with a *SandboxError, as sed
	// --sandbox.
	Sandbox bool
	// LineLength is the length of the lines of l, as sed -l gives it. A
	// length of 0 or less does not wrap the lines.
	LineLength int
	// Run runs the command of e, as sh -c runs it, and returns what it
	// writes to its standard output. Without it, e fails when it runs.
	Run func(command string) ([]byte, error)
	// Version is the version of GNU sed that the engine follows, for v.
	// Without it, the version is DefaultVersion.
	Version string
	// Debug prints the program and a trace of each cycle, as sed --debug.
	// Program returns the program, and the trace goes to DebugOutput, or
	// to the output of the stream when DebugOutput is nil.
	Debug       bool
	DebugOutput io.Writer
	// NullData ends each line of the input and of the output with a NUL
	// byte in place of a newline, as sed -z. The commands that join or
	// split the lines of the pattern space and the hold space use the NUL
	// byte too, and M no longer anchors at a newline, as in GNU sed.
	NullData bool
}

// DefaultVersion is the version of GNU sed that the engine follows, for v.
const DefaultVersion = "4.10"

// ScriptError is an error of the program at a place, as SandboxError.
// Line and Pos give the place in the program, both from 1.
type ScriptError struct {
	Line, Pos int
	Text      string
}

func (e *ScriptError) Error() string {
	return e.Text
}

// FileNamer is an input of several files, for F. FileName returns the
// name of the file that holds the byte at the offset off of the input, or
// "-" for the standard input. The engine gives F "-" for an input that is
// not a FileNamer.
type FileNamer interface {
	FileName(off int64) string
}

// SandboxError is the error of e, r, R, w, W and the flag w of s under
// Options.Sandbox. Line and Pos
// give the place of the command in the program, both from 1.
type SandboxError struct {
	Line, Pos int
}

func (e *SandboxError) Error() string {
	return "e/r/w commands disabled in sandbox mode"
}

// Engine is the compiled instruction stream for a sed program.
// It is the main type that users of the go-sed library will
// interact with.
type Engine struct {
	ins []instruction // the instruction stream

	files   Files                // the files of r
	writers map[string]io.Writer // the files of w, by name
	hold    string               // the hold buffer, which stays from one input to the next
	lastRE  *regex.Regexp        // the last expression used, for an empty one
	flags   regex.Flags          // the flags of every expression
	// basicLines is the number of lines at the start of the program
	// whose expressions are basic ones, as Options.BasicLines.
	basicLines int
	// basicAddrs holds each address that is a basic expression when the
	// others are extended ones. An empty expression of s compiles it
	// again as an extended one, which then replaces it, as in GNU sed.
	basicAddrs map[*regex.Regexp]*basicAddr
	sandbox    bool // refuse r and w
	// ranges holds the ranges of the program, which start again at
	// each input, as with sed -s in GNU sed.
	ranges []*cmd_twocond
	// lines holds what is left of each file of R.
	lines map[string]string
	// lineLen is the length of the lines of l.
	lineLen int
	// run runs the command of e.
	run func(command string) ([]byte, error)
	// version is the version of GNU sed for v.
	version string
	// delim ends a line, and nl holds it as a string: a newline, or a NUL
	// byte for Options.NullData.
	delim byte
	nl    string
	// debug writes the trace of --debug to dbgOut, or to the output when
	// dbgOut is nil. listing holds the lines of the program, and depth is
	// the depth of the blocks in the trace, which stays from one input to
	// the next.
	debug   bool
	dbgOut  io.Writer
	listing []string
	depth   int
}

// vm is the virtual machine state for a running sed program.
type vm struct {
	e        *Engine       // the engine
	nxtl     string        // the next line
	nxtnl    bool          // does the next line end with a newline?
	pat      string        // the pattern space, possibly nil
	patnl    bool          // did the last line read end with a newline?
	appl     []queued      // the text that 'a' and 'r' queued, usually nil
	overflow string        // any overflow we might have accumulated
	missing  bool          // did the last output leave out its newline?
	lastl    bool          // true if it's the last line
	ins      []instruction // the instruction stream
	ip       int           // the current locaiton in the instruction stream
	input    *bufio.Reader // the input stream
	output   []byte        // the output buffer
	lineno   int           // current line number
	modified bool          // have we modified the pattern space?
	quit     bool          // did 'q' end the program?
	status   int           // the exit status of 'q' or 'Q'
	namer    FileNamer     // the names of the files of the input, or nil
	readOff  int64         // the offset of the input after the next line
	nxtOff   int64         // the offset of the next line in the input
	curOff   int64         // the offset of the line of the pattern space
	cycle    bool          // is a cycle open in the trace of --debug?
}

// queued is a text that 'a' queued, or the name of a file that 'r' queued.
type queued struct {
	text string
	file bool
}

// a sed instruction is mostly a function transforming an engine
type instruction func(*vm) error

// New creates a new sed engine from a program. The program is executed
// via the Wrap method. If the provided program has any errors, the
// returned engine will be 'nil' and the error will be returned.
func New(program io.Reader, opts Options) (*Engine, error) {
	e := &Engine{files: opts.Files, writers: make(map[string]io.Writer), lines: make(map[string]string),
		sandbox: opts.Sandbox, lineLen: opts.LineLength, run: opts.Run, version: opts.Version,
		delim: '\n', nl: "\n", debug: opts.Debug, dbgOut: opts.DebugOutput}
	if opts.NullData {
		e.delim, e.nl = 0, "\x00"
	}
	if e.version == "" {
		e.version = DefaultVersion
	}
	if opts.Extended {
		e.flags |= regex.Extended
		e.basicLines = opts.BasicLines
	}
	if opts.UTF8 {
		e.flags |= regex.UTF8
	}
	toks, lexErr := lex(bufio.NewReader(program))
	instructions, parseErr := parse(e, toks, opts.Quiet)
	// look for lexing errors first...
	if lexErr != nil {
		return nil, lexErr
	}
	if parseErr != nil {
		return nil, parseErr
	}
	e.ins = instructions
	return e, nil
}

// Stream applies an Engine to one input.
type Stream struct {
	v *vm
}

// Wrap supplies an io.Reader that applies the sed Engine to the given
// input.  The sed program is run lazily against the input as the user
// asks for bytes.  If you'd prefer to run all at once from string to
// string, use RunString instead.
func (e *Engine) Wrap(input io.Reader) *Stream {
	bufin := bufio.NewReader(input)
	for _, r := range e.ranges {
		r.reset()
	}

	// prime the engine by resetting the internal flags and filling nxtl...
	v := &vm{e: e, ins: e.ins, input: bufin, lineno: -1, ip: -1}
	v.namer, _ = input.(FileNamer)
	return &Stream{v}
}

// Quit reports whether the command q or Q ended the program.
func (s *Stream) Quit() bool {
	return s.v.quit
}

// Status returns the exit status that q or Q gave, or 0.
func (s *Stream) Status() int {
	return s.v.status
}

// Read applies the program to the input.
func (s *Stream) Read(p []byte) (int, error) {
	v := s.v
	var err error
	v.output = p

	if v.lineno == -1 {
		// we have an uninitialized stream
		err = cmd_fillNext(v)
		v.ip = 0
	} else if len(v.overflow) > 0 {
		// we have overflow to work on
		o := v.overflow
		v.overflow = ""
		err = writeRaw(v, o)
	}

	// run the program
	for err == nil {
		err = v.ins[v.ip](v)
	}

	var n int = len(p) - len(v.output)

	if ((err == fullBuffer) || (err == io.EOF)) && (n > 0) {
		err = nil
	}

	return n, err
}

// RunString executes the program embodied by the Engine on the
// given string as input, returning the output string and any
// errors that occured.
func (e *Engine) RunString(input string) (string, error) {
	inbuf := strings.NewReader(input)
	var outbytes bytes.Buffer

	_, err := io.Copy(&outbytes, e.Wrap(inbuf))

	if err == io.EOF {
		err = nil
	}

	return outbytes.String(), err
}
