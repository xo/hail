package syntax

// This file is not a port. brush-parser reads a whole program before the
// shell runs it. bash reads one complete command, runs it, and then reads
// the next one (W28). Reader reads as bash does, through the tokenizer and
// the parser of the port.

import (
	"bytes"
	"errors"
	"io"
	"slices"
	"strings"
	"unicode/utf8"
)

// InputUnit is one complete command that a Reader read, as the inputunit
// of the grammar of bash: the commands of one line, or of the lines that a
// compound command, a quote or a here-document joins.
type InputUnit struct {
	// Program holds the commands. It is nil when the text does not parse.
	Program *Program
	// Text is the text that the Reader read for the command, as written,
	// with its new line.
	Text string
	// Expanded is the text that the offsets of the tree count: Text with
	// each alias replaced by its text. It is Text when no alias expanded.
	Expanded string
	// Line is the line of the input where the command starts, from the
	// line that SetLine gave. The lines of the positions in the tree count
	// from 1 at that line.
	Line int
	// HereDocCuts holds the here-documents in command substitutions whose
	// bodies ended at the ")" of the command substitution, for which bash
	// warns. Their lines count as the lines of the tree do.
	HereDocCuts []HereDocCut
	// HereDocsLeft holds the command substitutions that ended before the
	// bodies of their here-documents, as in $(cat <<EOF), for which bash
	// warns. Their lines count as the lines of the tree do.
	HereDocsLeft []HereDocLeft
}

// Reader reads a program one complete command at a time, as bash does. It
// reads its input one byte at a time, and never past the new line that
// ends a command, so that a command that reads the same input, such as
// read, finds the next line. The input is not read before ReadCommand
// asks for it.
type Reader struct {
	in    *inputReader
	t     *tokenizer
	alias *aliasExpander
	// line and column are the position in the input where the next
	// command starts.
	line, column int
	eof          bool
	// cutShort counts the new lines where the parser found the command
	// cut short although the expander did not find it open. Each one costs
	// a parse of the command so far. The tests read it.
	cutShort int
	// tokens holds the array of the tokens of the last command, for the
	// next one.
	tokens []Token
	// verify, when a test sets it, gets the answer of the expander and
	// the result of a parse at each new line where a command can end.
	verify func(open bool, err error)
}

// NewReader returns a Reader that reads the program from r. The first
// line of r is line 1.
func NewReader(r io.Reader) *Reader {
	in := &inputReader{r: r}
	t := newTokenizer(in, DefaultTokenizerOptions())
	t.recording = true
	t.lineAtATime = true
	return &Reader{in: in, t: t, line: 1, column: 1}
}

// SetLine sets the line of the input where the next command starts.
func (r *Reader) SetLine(line int) {
	r.line = line
}

// Line returns the line of the input where the next command starts.
func (r *Reader) Line() int {
	return r.line
}

// ReadCommand reads the next complete command, with the options, and
// parses it. The options can change from one command to the next, as shopt
// extglob and the aliases do. It returns io.EOF at the end of the input.
//
// The command ends at the first new line where the text read so far
// parses. A text that cannot parse whatever comes after it is a syntax
// error, which ReadCommand returns with the unit. An InputUnit is returned
// with every other error too. The error is a ParseError, and the Reader
// reads no more after it.
func (r *Reader) ReadCommand(options ParserOptions) (*InputUnit, error) {
	return r.read(options, false)
}

// ReadAll reads the rest of the input as one program, with the options,
// and parses it, as the text of a command substitution is read. It returns
// io.EOF when no text is left.
func (r *Reader) ReadAll(options ParserOptions) (*InputUnit, error) {
	return r.read(options, true)
}

// read reads one complete command, or with all the rest of the input.
func (r *Reader) read(options ParserOptions, all bool) (*InputUnit, error) {
	if r.eof {
		return nil, io.EOF
	}
	t := r.t
	t.options = options.TokenizerOptions()
	t.charReader.big5 = t.options.Big5
	checkOptions := options
	checkOptions.Aliases = nil
	t.checkSubst = &checkOptions
	r.setAliases(options)
	// The positions in the tree count from the start of the command. The
	// text of an alias with a new line in it can end a command in the
	// middle of a line of the input, and the next command goes on from
	// that column.
	t.crossState.cursor = Position{Offset: 0, Line: 1, Column: r.column}
	t.recorded = t.recorded[:0]
	t.hereCuts = nil
	t.hereLeft = nil
	r.in.text = r.in.text[:0]

	// The tokens of each command go in the same array. The tree of a
	// command keeps no slice of it.
	tokens := r.tokens[:0]
	defer func() {
		clear(tokens)
		r.tokens = tokens[:0]
	}()
	var (
		prog     *Program
		err      error
		parsed   bool
		newlines int
	)
	for {
		result, terr := t.nextToken()
		if terr != nil {
			// Every error of the tokenizer is a TokenizerError. The check
			// keeps an error of another type from causing a panic.
			inner, ok := terr.(TokenizerError)
			if !ok {
				inner = ErrRead{Err: terr}
			}
			pos := t.currentLocation()
			err = ErrTokenizing{Inner: inner, Position: &pos}
			r.eof = true
			if _, subst := inner.(ErrSubstSyntax); subst {
				// bash prints the whole line of the error.
				r.readRestOfLine()
			}
			break
		}
		if result.token != nil {
			tokens = append(tokens, result.token)
		}
		if result.reason == reasonEndOfInput {
			r.eof = true
			break
		}
		if op, ok := result.token.(OperatorToken); ok && op.Text == "\n" && !all {
			// While a construct is open, the command cannot end, and a
			// parse of each line would take time that grows with the
			// square of the lines. The parser still looks at the lines
			// after 1, 2, 4, 8 and so on, so that a syntax error stops the
			// reading soon.
			newlines++
			open := r.alias.open()
			if r.verify != nil {
				_, verr := ParseTokens(tokens, options)
				r.verify(open, verr)
			}
			if open && newlines&(newlines-1) != 0 {
				continue
			}
			// The tokens of a here-document come before the new line that
			// ends its line, so the command is whole here when it parses.
			prog, err = parseTokensText(tokens, options, string(t.recorded))
			if !errors.As(err, new(ErrParsingAtEndOfInput)) {
				parsed = true
				break
			}
			if !open {
				r.cutShort++
			}
			prog, err = nil, nil
		}
	}

	cmd := &InputUnit{
		Text:         string(r.in.text),
		Expanded:     string(t.recorded),
		Line:         r.line,
		HereDocCuts:  t.hereCuts,
		HereDocsLeft: t.hereLeft,
	}
	r.line += t.crossState.cursor.Line - 1
	r.column = t.crossState.cursor.Column
	if r.eof && cmd.Text != "" && !strings.HasSuffix(cmd.Text, "\n") {
		// bash ends a last line that has no new line with one, and
		// counts it, so the end of the input is on the line after it.
		r.line++
	}
	if err == nil && !parsed {
		if r.eof && len(tokens) == 0 && cmd.Text == "" {
			return nil, io.EOF
		}
		prog, err = parseTokensText(tokens, options, string(t.recorded))
		if _, atEnd := err.(ErrParsingAtEndOfInput); atEnd {
			err = newlineAtEnd(tokens, options, string(t.recorded), err)
		}
	}
	if atEnd, ok := err.(ErrParsingAtEndOfInput); ok && r.alias != nil && len(r.alias.openers) > 0 {
		opener := r.alias.openers[len(r.alias.openers)-1]
		atEnd.Opener = &opener
		err = atEnd
	}
	if err != nil {
		var arr ErrParsingInArray
		if !all && errors.As(err, &arr) {
			r.resumeAfter(cmd, arr.Near.Position.Line)
			return cmd, err
		}
		r.eof = true
		return cmd, err
	}
	cmd.Program = prog
	return cmd, nil
}

// newlineAtEnd returns the error of tokens, the last command of the input,
// which does not end with a new line, as bash finds it. bash reads a new
// line at the end of the input. When the grammar takes no new line there,
// as after the ">" of "echo >", the error is at that new line, and bash
// names the token "newline". Otherwise, as after "|", it returns err, the
// error of the end of the input.
func newlineAtEnd(tokens []Token, options ParserOptions, text string, err error) error {
	if len(tokens) == 0 {
		return err
	}
	if op, ok := tokens[len(tokens)-1].(OperatorToken); ok && op.Text == "\n" {
		return err
	}
	end := tokens[len(tokens)-1].Location().End
	withNewline := append(slices.Clip(tokens), OperatorToken{Text: "\n", Span: Span{Start: end, End: end}})
	_, nlErr := parseTokensText(withNewline, options, text)
	if near, ok := nlErr.(ErrParsingNear); ok && near.Position == end {
		return nlErr
	}
	return err
}

// readRestOfLine reads the input up to the end of the line, so that the
// text of the command holds the whole line.
func (r *Reader) readRestOfLine() {
	for {
		c, ok, err := r.t.nextChar()
		if err != nil || !ok || c == '\n' {
			return
		}
	}
}

// resumeAfter makes the Reader go on after a syntax error in the value of
// an assignment of an array, at the line line of the command cmd, as bash
// does (ErrParsingInArray). bash drops the rest of that line, and reads the
// next line as the start of a new command. The Reader can have read lines
// after it already, while a construct was open. It reads them again.
func (r *Reader) resumeAfter(cmd *InputUnit, line int) {
	text := r.in.text
	end := 0
	for range line {
		i := bytes.IndexByte(text[end:], '\n')
		if i < 0 {
			end = len(text)
			break
		}
		end += i + 1
	}
	// The bytes that come next were all read, so they are in text. The
	// Reader reads them again before more input.
	r.in.pending = nil
	if rest := text[end:]; len(rest) != 0 {
		r.in.again = append(slices.Clone(rest), r.in.again...)
		r.eof = false
	}
	cmd.Text = string(text[:end])
	r.line = cmd.Line + line
	r.column = 1
	// A new tokenizer starts with no state of the command, and peeks no
	// character of the input that it gave back.
	t := newTokenizer(r.in, DefaultTokenizerOptions())
	t.recording = true
	t.lineAtATime = true
	r.t = t
}

// setAliases sets up the expansion of aliases for the next command. The
// text of an alias can still be left from the command before, when a new
// line in it ended that command. The tokenizer reads the rest of it first.
// The expander runs without aliases too, to count the constructs that are
// open.
func (r *Reader) setAliases(options ParserOptions) {
	if r.alias == nil {
		r.alias = newAliasExpander(nil, false)
	}
	r.alias.lookup = options.Aliases
	r.alias.posix = options.PosixMode
	r.alias.big5 = options.Big5
	r.alias.lexState = lexState{}
	r.alias.procSubst = nil
	r.alias.depth = 0
	r.alias.openers = r.alias.openers[:0]
	r.t.alias = r.alias
}

// inputReader reads the runes of a reader one byte at a time, so that it
// never reads past the end of a line, and keeps each byte that it reads.
type inputReader struct {
	r   io.Reader
	one [1]byte
	// pending holds the bytes read after a byte that did not start a valid
	// UTF-8 sequence. They come next.
	pending []byte
	// text holds the bytes read since the Reader cleared it.
	text []byte
	// again holds bytes that the Reader gave back after a syntax error
	// (resumeAfter). They come before more input, and go into text again.
	again []byte
	// last is the last byte that ReadByte read.
	last byte
}

// readByte reads one byte. An error of the reader ends the input, as the
// end of a file does.
func (in *inputReader) readByte() (byte, bool) {
	if len(in.pending) != 0 {
		b := in.pending[0]
		in.pending = in.pending[1:]
		return b, true
	}
	if len(in.again) != 0 {
		b := in.again[0]
		in.again = in.again[1:]
		in.text = append(in.text, b)
		return b, true
	}
	for {
		n, err := in.r.Read(in.one[:])
		if n == 1 {
			in.text = append(in.text, in.one[0])
			return in.one[0], true
		}
		if err != nil {
			return 0, false
		}
	}
}

// Read reads one byte into p, for the tokenizer, which reads runes.
func (in *inputReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	b, ok := in.readByte()
	if !ok {
		return 0, io.EOF
	}
	p[0] = b
	return 1, nil
}

// ReadByte reads one byte, for the tokenizer in a locale of Big5.
func (in *inputReader) ReadByte() (byte, error) {
	b, ok := in.readByte()
	if !ok {
		return 0, io.EOF
	}
	in.last = b
	return b, nil
}

// UnreadByte gives back the last byte that ReadByte read. The byte is
// already in text.
func (in *inputReader) UnreadByte() error {
	in.pending = append([]byte{in.last}, in.pending...)
	return nil
}

// ReadRune reads one rune. A byte that does not start a valid UTF-8
// sequence gives the rune of rawChar, with size 1.
func (in *inputReader) ReadRune() (rune, int, error) {
	b, ok := in.readByte()
	if !ok {
		return 0, 0, io.EOF
	}
	if b < utf8.RuneSelf {
		return rune(b), 1, nil
	}
	n := 0
	switch {
	case b&0xE0 == 0xC0:
		n = 2
	case b&0xF0 == 0xE0:
		n = 3
	case b&0xF8 == 0xF0:
		n = 4
	default:
		return rawChar(b), 1, nil
	}
	buf := []byte{b}
	for len(buf) < n {
		c, ok := in.readByte()
		if !ok {
			break
		}
		if c&0xC0 != 0x80 {
			in.pending = append([]byte{c}, in.pending...)
			break
		}
		buf = append(buf, c)
	}
	c, size := utf8.DecodeRune(buf)
	if size < len(buf) {
		in.pending = append(append([]byte(nil), buf[size:]...), in.pending...)
	}
	if c == utf8.RuneError && size == 1 {
		return rawChar(b), 1, nil
	}
	return c, size, nil
}
