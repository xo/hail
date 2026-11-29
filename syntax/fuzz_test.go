package syntax

import (
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

// fuzzSeeds are inputs that start the corpus of each fuzz test. They cover
// the constructs that are hardest to read: quotes, here-documents, nested
// substitutions, extglob, arithmetic and the compound commands.
var fuzzSeeds = []string{
	"echo hello | grep world",
	"a=1 b=(x [2]=y) cmd >out 2>&1 <in",
	"cat <<-EOF\n\tbody $x\n\tEOF\n",
	"cat <<'A' <<B\na\nA\nb\nB\n",
	`echo "$(echo "${a:-$(echo b)}")" '\'' $'\n' $"x"`,
	"echo `echo \\`date\\``",
	"for ((i = 0; i < 3; i++)); do echo $((i * 2)); done",
	"case $x in a|b) echo ab ;; *) echo other ;& esac",
	"if [[ -n $a && ( $b == c* || ! -f /d ) ]]; then :; elif true; then :; else :; fi",
	"f() { local x=1; return; } 2>/dev/null",
	"coproc cat; time -p sleep 1 &",
	"echo @(a|b) !(c) +(d) *(e) ?(f)",
	"diff <(ls a) >(cat)",
	"echo ${#a[@]} ${a//x/y} ${a,,} ${!p*} ${a@Q}",
	"while read -r l; do echo \"$l\"; done < file",
	"echo \\\n",
	"(cd /; ls) && { echo a; } || ! false",
	strings.Repeat("(", 60) + "\x01",
	"a=([k]+=v) ${!} ${!-d} ${x~} ${x~~} ${x!} cat <<$'E\\x4fF'\nEOF\n",
}

// fuzzDeadline is how long one input can take before the fuzz test calls it
// a hang.
const fuzzDeadline = 10 * time.Second

// withDeadline runs f, and fails the test when f does not return in time.
func withDeadline(t *testing.T, input string, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		f()
	}()
	select {
	case <-done:
	case <-time.After(fuzzDeadline):
		t.Fatalf("no answer in %v for input %q", fuzzDeadline, input)
	}
}

// FuzzParse parses any text. The parser must not panic and must not hang.
// The answer of CheckInput must agree with the parser: a text that it calls
// complete parses, and a text that parses is complete, or ends with a line
// continuation.
func FuzzParse(f *testing.F) {
	for _, s := range fuzzSeeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, input string) {
		withDeadline(t, input, func() {
			options := DefaultParserOptions()
			_, err := NewParser(strings.NewReader(input), options).ParseProgram()
			status := CheckInput(input, options)
			switch {
			case status == InputComplete && err != nil:
				t.Errorf("CheckInput calls %q complete, and the parser fails: %v", input, err)
			case err == nil && status == InputInvalid:
				t.Errorf("the parser reads %q, and CheckInput calls it invalid", input)
			}
		})
	})
}

// FuzzRead reads any text one complete command at a time, with aliases.
// Reader must not panic and must not hang. Without a syntax error, the
// texts of the commands that it reads make up the input.
func FuzzRead(f *testing.F) {
	for _, s := range fuzzSeeds {
		f.Add(s)
	}
	f.Add("a x\nb y; c\nd\n")
	defs := map[string]string{
		"a": "b ", "b": "a ", "c": "if true; then", "d": "fi\necho", "e": "cat <<E", "x": "x x ",
	}
	f.Fuzz(func(t *testing.T, input string) {
		withDeadline(t, input, func() {
			options := DefaultParserOptions()
			options.Aliases = func(name string) (string, bool) {
				v, ok := defs[name]
				return v, ok
			}
			rd := NewReader(strings.NewReader(input))
			var text strings.Builder
			for {
				u, err := rd.ReadCommand(options)
				if err != nil {
					if errors.Is(err, io.EOF) && text.String() != input {
						t.Errorf("Reader read %q of %q", text.String(), input)
					}
					return
				}
				text.WriteString(u.Text)
			}
		})
	})
}

// FuzzTokenize tokenizes any text in each mode. The tokenizer must not panic
// and must not hang.
func FuzzTokenize(f *testing.F) {
	for _, s := range fuzzSeeds {
		f.Add(s, false, false)
	}
	f.Fuzz(func(t *testing.T, input string, posix, sh bool) {
		withDeadline(t, input, func() {
			options := TokenizerOptions{EnableExtendedGlobbing: !sh, PosixMode: posix, ShMode: sh}
			_, _ = UncachedTokenizeStr(input, options)
		})
	})
}

// FuzzParseWord parses any text as a word. The word parser must not panic
// and must not hang.
func FuzzParseWord(f *testing.F) {
	for _, s := range fuzzSeeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, input string) {
		withDeadline(t, input, func() {
			_, _ = ParseWord(input, DefaultParserOptions())
		})
	})
}

// FuzzParseTestCommand parses the words of any text as the arguments of
// test. The parser of test must not panic and must not hang.
func FuzzParseTestCommand(f *testing.F) {
	for _, s := range []string{"-n a", "a = b", "! ( -f x -a -d y ) -o z", "-z", "( )", "a -nt b"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, input string) {
		withDeadline(t, input, func() {
			_, _ = ParseTestCommand(strings.Fields(input))
		})
	})
}
