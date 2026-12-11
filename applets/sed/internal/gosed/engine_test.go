package gosed

import (
	"errors"
	"io"
	"io/fs"
	"strings"
	"testing"
)

// a driver for running a program against input, and checking the output
func runprog(t *testing.T, prog, input, expected string) {
	t.Helper()
	runopts(t, prog, Options{}, input, expected)
}

// runopts runs a program with the options opts.
func runopts(t *testing.T, prog string, opts Options, input, expected string) {
	t.Helper()
	engine, err := New(strings.NewReader(prog), opts)
	if err != nil {
		t.Fatalf("Couldn't parse program <%s>, %s", prog, err.Error())
	}

	result, err := engine.RunString(input)
	if err != nil {
		t.Fatalf("Couldn't run program, %s", err.Error())
	}

	if result != expected {
		t.Fatalf("Program <%s> got result <%s> instead of <%s>", prog, result, expected)
	}
}

func TestReplNewlineWithSpace(t *testing.T) {
	prog := `:a;N;$!ba;s/\n/ /g` // as seen at https://linuxhint.com/sed-replace-newline-with-space/
	// ... and GitHub Issue #7 ... https://github.com/rwtodd/Go.Sed/issues/7
	runprog(t, prog,
		"first\nsecond\nthird\n",
		"first second third\n")
	runprog(t, prog,
		"first\nsecond\n",
		"first second\n")
	runprog(t, prog,
		"first\n",
		"first\n")
}

func TestBranchRedo(t *testing.T) {
	prog := `:redo;s/^\([^]]*\[[^] ]*\) /\1_/;t redo`
	runprog(t, prog,
		"one [place with some brackets] [and another]\n",
		"one [place_with_some_brackets] [and another]\n")
	runprog(t, prog,
		"one line without brackets\n",
		"one line without brackets\n")
}

func TestCommify(t *testing.T) {
	prog := `
# a program to commify numbers
:loop
s/\(.*[0-9]\)\([0-9][0-9][0-9]\)/\1,\2/
t loop
`
	runprog(t, prog,
		"12345\n",
		"12,345\n")
	runprog(t, prog,
		"12345678910\nthe best 1234.56\n",
		"12,345,678,910\nthe best 1,234.56\n")
}

func TestDelete(t *testing.T) {
	runprog(t, "d", "12345\n12345", "")
}

func TestSubst(t *testing.T) {
	runprog(t, `
# test a few features of s/pattern/replacement/flags
s:\([0-9]\)\([0-9]\)\([0-9]\):\1\t\2\t\3:  # put tabs between 3 digits
s/[a-z]/X/3g                # replace lowercase letters with an X, starting with the 3rd one
`,
		"a 234 is the Way\n12345 ONE two three\n",
		"a 2\t3\t4 iX XXX WXX\n1\t2\t345 ONE twX XXXXX\n")
}

func TestG(t *testing.T) {
	runprog(t, "$ !G",
		"one\ntwo\nthree\n",
		"one\n\ntwo\n\nthree\n")
}

func TestRemoveTags(t *testing.T) {
	runprog(t, `
# remove all the tags from an xml/html document
/</{
  :loop
  s/<[^<]*>//g
  /</ {
    N
    b loop
  }
  /^\s*$/d  # skip the line if it was all tags
}`,
		`<html><body>
<table
border=2><tr><td valign=top
align=right>1.</td>
<td>Line 1 Column 2</
td>
</table>
</body></html>`,
		"1.\nLine 1 Column 2\n")
}

func TestCatS(t *testing.T) {
	runprog(t, `
# Write non-empty lines.
/./ {
    p
    d
    }
# Write a single empty line, then look for more empty lines.
/^$/    p
# Get next line, discard the held <newline> (empty line),
# and look for more empty lines.
:Empty
/^$/    {
    N
    s/.//
    b Empty
    }
# Write the non-empty line before going back to search
# for the first in a set of empty lines.
    p
    d
`,
		"one\n\n\n\ntwo\n\n\n\nthree\n",
		"one\n\ntwo\n\nthree\n")
}

func TestOverflow(t *testing.T) {
	prog := `
# a program to commify numbers
:loop
s/\(.*[0-9]\)\([0-9][0-9][0-9]\)/\1,\2/
t loop
`
	engine, err := New(strings.NewReader(prog), Options{})
	if err != nil {
		t.Fatalf("Couldn't parse program <%s>, %s", prog, err.Error())
	}

	inbuf := strings.NewReader("123456\n")
	wrapped := engine.Wrap(inbuf)

	var ans string
	var buffer = make([]byte, 2) // pathological 2-byte buffer!
	for err == nil {
		var amt int
		amt, err = wrapped.Read(buffer)
		ans += string(buffer[:amt])
	}
	if err != io.EOF {
		t.Fatalf("Couldn't process program <%s>, %s", prog, err.Error())
	}
	if ans != "123,456\n" {
		t.Fatalf("Incorrect Answer <%s> instead of 123,456", ans)
	}
}

// TestReplacement checks the parts of a replacement and the flags of s.
func TestReplacement(t *testing.T) {
	tests := []struct {
		prog, input, want string
	}{
		{`s/o*/[&]/`, "foo\n", "[]foo\n"},
		{`s/fo*/[&]/`, "foo\n", "[foo]\n"},
		{`s/\(l*\)o/<\1>/`, "hello\n", "he<ll>\n"},
		{`s/x/\&\\/`, "x\n", "&\\\n"},
		{`s/x/$HOME/`, "x\n", "$HOME\n"},
		{`s/x/a\nb/`, "x\n", "a\nb\n"},
		{"s/x/a\\\nb/", "x\n", "a\nb\n"},
		{`s|/|\|x|g`, "a/b\n", "a|xb\n"},
		{`s/\(.\)\(.*\)/\U\1\E\2/`, "abc\n", "Abc\n"},
		{`s/.*/\U&/`, "abc\n", "ABC\n"},
		{`s/.*/\u&/`, "abc\n", "Abc\n"},
		{`s/.*/\L\u&/`, "ABC\n", "Abc\n"},
		{`s/HELLO/bye/I`, "Hello\n", "bye\n"},
		{`N;s/^b/X/M`, "a\nb\n", "a\nX\n"},
		{`N;s/^b/X/`, "a\nb\n", "a\nb\n"},
		{`/A/Id`, "a\nb\n", "b\n"},
		{`/a/s//x/`, "bab\n", "bxb\n"},
		{`s/a/b/;s//c/`, "aaa\n", "bca\n"},
	}
	for _, test := range tests {
		runprog(t, test.prog, test.input, test.want)
	}
	runopts(t, `s/(a|b)+/<\1>/`, Options{Extended: true}, "xabab\n", "x<b>\n")
}

// TestText checks the text of a, i and c.
func TestText(t *testing.T) {
	tests := []struct {
		prog, input, want string
	}{
		{"1a foo", "x\n", "x\nfoo\n"},
		{"1a   foo  ", "x\n", "x\nfoo  \n"},
		{`1a\foo`, "x\n", "x\nfoo\n"},
		{"1a\\\n  foo\\\nbar", "x\n", "x\n  foo\nbar\n"},
		{`1a foo\tbar`, "x\n", "x\nfoo\tbar\n"},
		{"1i\\\nnew", "x\n", "new\nx\n"},
		{"1a foo\n1q", "x\ny\n", "x\nfoo\n"},
	}
	for _, test := range tests {
		runprog(t, test.prog, test.input, test.want)
	}
}

// TestNewline checks that a last line with no newline stays so.
func TestNewline(t *testing.T) {
	runprog(t, "s/a/b/", "a\nca", "b\ncb")
	runprog(t, "p", "a\nb", "a\na\nb\nb")
	runprog(t, "$a foo", "a\nb", "a\nb\nfoo\n")
	runprog(t, "s/a/b/", "a\r\nb\r\n", "b\r\nb\r\n")
}

// TestLongError checks that an error with many tokens after it does not
// block the compile. Before, the lexer ran on a goroutine, and blocked for
// ever on a channel of 128 tokens after the parser stopped.
func TestLongError(t *testing.T) {
	prog := "k;" + strings.Repeat("p;", 500)
	done := make(chan error, 1)
	go func() {
		_, err := New(strings.NewReader(prog), Options{})
		done <- err
	}()
	if err := <-done; err == nil || !strings.Contains(err.Error(), "unknown command: 'k'") {
		t.Fatalf("got %v, want the error of k", err)
	}
}

// memFiles is a Files in memory.
type memFiles struct {
	files map[string]string
	out   map[string]*strings.Builder
}

func (m *memFiles) ReadFile(name string) ([]byte, error) {
	s, ok := m.files[name]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return []byte(s), nil
}

func (m *memFiles) Create(name string) (io.Writer, error) {
	if name == "bad" {
		return nil, fs.ErrPermission
	}
	b := &strings.Builder{}
	m.out[name] = b
	return b, nil
}

// TestFiles checks r and w through Files.
func TestFiles(t *testing.T) {
	m := &memFiles{files: map[string]string{"in": "IN\n"}, out: map[string]*strings.Builder{}}
	opts := Options{Files: m}
	runopts(t, "1r in\n2r nosuch\nw out", opts, "a\nb\n", "a\nIN\nb\n")
	if got := m.out["out"].String(); got != "a\nb\n" {
		t.Errorf("w wrote %q", got)
	}
	runopts(t, "w /dev/stdout", opts, "a\n", "a\na\n")
	var fe *FileError
	if _, err := New(strings.NewReader("w bad"), opts); !errors.As(err, &fe) || fe.Name != "bad" {
		t.Errorf("w bad gave %v", err)
	}
}
