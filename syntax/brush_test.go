package syntax

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/goccy/go-yaml"
)

// The tests in this file compare the port with brush-parser itself, on the
// scripts of the YAML cases of brush. They run only when two variables name
// the tools:
//
//   - HAIL_BRUSHREF names the binary of internal/brushref, a small Rust
//     program that prints what brush-parser makes of each input.
//   - HAIL_BRUSH_CASES names the folder brush-shell/tests/cases of the
//     release of brush that docs/PORT.md pins.
//
// CONTRIBUTING.md says how to build the binary. Without the two variables,
// the tests skip.

// The separators of the records and fields that brushref reads and writes.
const (
	brushRecordSep = "\x1e"
	brushFieldSep  = "\x1f"
)

// brushInputs returns the scripts of the YAML cases of brush, each once, in
// a fixed order. It skips the test when the variables are not set.
func brushInputs(t *testing.T) (string, []string) {
	t.Helper()
	bin, cases := os.Getenv("HAIL_BRUSHREF"), os.Getenv("HAIL_BRUSH_CASES")
	if bin == "" || cases == "" {
		t.Skip("set HAIL_BRUSHREF and HAIL_BRUSH_CASES to compare with brush-parser")
	}
	seen := make(map[string]bool)
	var inputs []string
	err := filepath.WalkDir(cases, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Ext(path) != ".yaml" {
			return err
		}
		body, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var set struct {
			Cases []struct {
				Stdin string `yaml:"stdin"`
			} `yaml:"cases"`
		}
		if err := yaml.Unmarshal(body, &set); err != nil {
			t.Logf("skipping %s: %v", path, err)
			return nil
		}
		for _, c := range set.Cases {
			// brushref splits on the separators, so an input that holds one
			// cannot be sent.
			if c.Stdin == "" || seen[c.Stdin] || strings.ContainsAny(c.Stdin, brushRecordSep+brushFieldSep) {
				continue
			}
			seen[c.Stdin] = true
			inputs = append(inputs, c.Stdin)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("reading the cases in %s: %v", cases, err)
	}
	slices.Sort(inputs)
	if len(inputs) < 1000 {
		t.Fatalf("read %d scripts from %s, want more than 1000", len(inputs), cases)
	}
	return bin, inputs
}

// runBrushref runs brushref in mode on the inputs, and returns one record
// for each input.
func runBrushref(t *testing.T, bin, mode string, inputs []string) []string {
	t.Helper()
	cmd := exec.Command(bin, mode)
	cmd.Stdin = strings.NewReader(strings.Join(inputs, brushRecordSep))
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("running %s %s: %v\n%s", bin, mode, err, stderr.String())
	}
	records := strings.Split(strings.TrimSuffix(string(out), brushRecordSep), brushRecordSep)
	if len(records) != len(inputs) {
		t.Fatalf("%s %s gave %d records for %d inputs", bin, mode, len(records), len(inputs))
	}
	return records
}

// brushDepartures holds, for each mode of brushref, the inputs of the YAML
// cases that the port reads differently from brush-parser on purpose. The
// value names the item of the backlog that made the departure.
// docs/PORT.md lists the departures. The comparison checks that each of
// these inputs still differs, and that every other input matches, so that
// a new difference fails the test and does not pass as a departure.
var brushDepartures = map[string]map[string]string{
	"tokens": {
		"cat <<$'E\\x4fF'\na\nEOF\necho after\n":     "W29: the here tag $'E\\x4fF' ends at the line EOF",
		"x=$(cat <<EOF\nbody\nEOF)\necho \"[$x]\"\n": "a line EOF) ends the here-document in $(",
	},
	"parse": {
		"a=(x y)\na+=([0]+=z)\ndeclare -p a\ndeclare -A m=([k]=v)\nm+=([k]+=w [j]+=u)\ndeclare -p m\ndeclare -a d=(p q)\ndeclare -a d+=([1]+=r)\ndeclare -p d\n": "W29: [k]+=v in ( ) adds to the element k",
		"cat <<$'E\\x4fF'\na\nEOF\necho after\n":     "W29: the here tag $'E\\x4fF' ends at the line EOF",
		"x=$(cat <<EOF\nbody\nEOF)\necho \"[$x]\"\n": "a line EOF) ends the here-document in $(",
		"echo a=(1 2)\necho \"after: $?\"\n":         "a=( after a name that takes no array is a syntax error",
		// The parse of the whole program expands no alias, so the name is
		// mydecl and not declare. Reader expands it, as bash does.
		"shopt -s expand_aliases\nalias mydecl='declare -a'\nv=\"a b\"\nmydecl arr=($v)\ndeclare -p arr\n":                                                              "a=( after a name that takes no array is a syntax error",
		"echo \"1\" | select opt in a b c; do\n  echo \"selected: $opt\"\n  break\ndone\necho \"after select\"\n":                                                       "select is a command",
		"target=\"\"\ndeclare -n ref=target\necho \"2\" | {\n  select ref in apple banana cherry; do\n      echo \"target=$target ref=$ref\"\n      break\n  done\n}\n": "select is a command",
		"for f in; do echo $f; done\n": "an in with no words gives a loop over no words",
		// A reserved word starts no array, so the error is found earlier,
		// where bash finds it.
		"for (){ :; }\necho \"exit: $?\"\n":                                                 "a reserved word starts no array",
		"[[ ( a\n) ]] && echo should-not-print\n":                                           "a reserved word starts no array",
		"[[ ( ! a\n) ]] && echo should-not-print\n":                                         "a reserved word starts no array",
		"[[ ( -z ) ]] && echo should-not-print\n":                                           "a reserved word starts no array",
		"set -e\necho \"before\"\nif false; then echo hi; done\necho \"after\"\n":           "a reserved word is no assignment",
		"shopt -s expand_aliases\nalias myalias=if\nmyalias true; then echo \"true\"; fi\n": "a reserved word is no assignment",
	},
	"word": {
		`"${!}"`:           "W29: ${!} is $!",
		`"[${!:+set}]"`:    "W29: ${!:+set} is $! with an alternative",
		`"[${!:-none}]"`:   "W29: ${!:-none} is $! with a default",
		`"last bg: ${!}"`:  "W29: ${!} is $!",
		`"${x~}"`:          "W29: ${x~} changes the case of the first character",
		`"${x~~}"`:         "W29: ${x~~} changes the case of each character",
		"${ false; }":      "W42: ${ command; } runs the command in the shell",
		"${bad name} $x\n": "W29: a ${...} that matches no form is a bad substitution",
		"${x!}":            "W29: a ${...} that matches no form is a bad substitution",
		"${x!} $x\n":       "W29: a ${...} that matches no form is a bad substitution",
		`x="a ${y!} b"`:    "W29: a ${...} that matches no form is a bad substitution",
		"x=${ echo hi; }":  "W42: ${ command; } runs the command in the shell",
		"a ${USER b\n":     "W29: a ${ that no } closes is a bad substitution to the end",
		"\"$(case x in x) echo matched;; esac)\"": "the ) of a pattern of case does not end $(",
		"$(case x in x) echo matched;; esac)\n":   "the ) of a pattern of case does not end $(",
		"\"[${arr[@]///Z}]\"":                     "a / that starts the pattern of ${x//...} is a part of it",
		"\"[${var///Z}] [${var//''/Z}] [${var/''/Z}] [${var//$empty/Z}] [${var/$empty/Z}]\"": "a / that starts the pattern of ${x//...} is a part of it",
		"\"`echo 'a\\\"b'`\"":  "a backslash before a \" in `...` in double quotes is removed",
		"\"`echo \\\"q\\\"`\"": "a backslash before a \" in `...` in double quotes is removed",
	},
}

// compareWithBrush compares the record of brush-parser for each input with
// the record that port writes, and reports the first differences.
func compareWithBrush(t *testing.T, mode string, port func(input string) string) {
	t.Helper()
	bin, inputs := brushInputs(t)
	compareInputsWithBrush(t, bin, mode, inputs, brushDepartures[mode], port)
}

// compareInputsWithBrush is compareWithBrush for a given set of inputs. An
// input in departures must differ, and each input in departures must be one
// of the inputs.
func compareInputsWithBrush(t *testing.T, bin, mode string, inputs []string, departures map[string]string, port func(input string) string) {
	t.Helper()
	want := runBrushref(t, bin, mode, inputs)
	const shown = 10
	failed, departed := 0, 0
	seen := make(map[string]bool)
	for i, input := range inputs {
		got := port(input)
		reason, departs := departures[input]
		seen[input] = true
		switch {
		case departs && got == want[i]:
			t.Errorf("input %q: the port must depart from brush-parser (%s), and it matches", input, reason)
		case departs:
			departed++
		case got != want[i]:
			failed++
			if failed <= shown {
				t.Errorf("input %q:\n%s", input, firstDifference(got, want[i]))
			}
		}
	}
	for input, reason := range departures {
		if !seen[input] {
			t.Errorf("the departure %q (%s) is not an input of the mode %s", input, reason, mode)
		}
	}
	t.Logf("%s: %d of %d inputs match brush-parser, and %d depart from it as docs/PORT.md says",
		mode, len(inputs)-failed-departed, len(inputs), departed)
	if failed > shown {
		t.Errorf("%d more inputs differ", failed-shown)
	}
}

// firstDifference describes the first line where got and want differ.
func firstDifference(got, want string) string {
	gl, wl := strings.Split(got, "\n"), strings.Split(want, "\n")
	for i := 0; i < len(gl) || i < len(wl); i++ {
		var g, w string
		if i < len(gl) {
			g = gl[i]
		}
		if i < len(wl) {
			w = wl[i]
		}
		if g != w {
			return "line " + strconv.Itoa(i+1) + ":\n got: " + strconv.Quote(g) + "\nwant: " + strconv.Quote(w)
		}
	}
	return "no line differs"
}

// TestTokensMatchBrush compares the tokens of the port with the tokens of
// brush-parser.
func TestTokensMatchBrush(t *testing.T) {
	compareWithBrush(t, "tokens", func(input string) string {
		tokens, err := UncachedTokenizeStr(input, DefaultTokenizerOptions())
		if err != nil {
			return "ERROR: " + err.Error()
		}
		r := &ron{}
		tokenizerResult{input: input, result: tokens}.ron(r)
		return r.String()
	})
}

// TestWordsMatchBrush compares the pieces of each word with the pieces that
// brush-parser gives. The words are the word tokens of the scripts.
func TestWordsMatchBrush(t *testing.T) {
	bin, scripts := brushInputs(t)
	seen := make(map[string]bool)
	var words []string
	for _, script := range scripts {
		tokens, err := UncachedTokenizeStr(script, DefaultTokenizerOptions())
		if err != nil {
			continue
		}
		for _, tok := range tokens {
			w, ok := tok.(WordToken)
			if !ok || w.Text == "" || seen[w.Text] || strings.ContainsAny(w.Text, brushRecordSep+brushFieldSep) {
				continue
			}
			seen[w.Text] = true
			words = append(words, w.Text)
		}
	}
	slices.Sort(words)
	compareInputsWithBrush(t, bin, "word", words, brushDepartures["word"], func(input string) string {
		pieces, err := ParseWord(input, DefaultParserOptions())
		if err != nil {
			return "ERROR: " + err.Error()
		}
		r := &ron{}
		parseTestResults{input: input, result: pieces}.ron(r)
		return r.String()
	})
}

// TestProgramsMatchBrush compares the tree that the parser of the port makes
// of each script, with every location, and the text that String prints for
// it, with what brush-parser gives. For a script that does not parse, it
// compares the text of the error.
func TestProgramsMatchBrush(t *testing.T) {
	compareWithBrush(t, "parse", parseRecord)
}

// parseRecord returns what brushref writes in the mode parse for input.
func parseRecord(input string) string {
	program, err := NewParser(strings.NewReader(input), DefaultParserOptions()).ParseProgram()
	if err != nil {
		return "ERROR: " + err.Error() + brushFieldSep
	}
	r := &ron{}
	r.strct("ParseResult",
		field{"input", func() { r.str(input) }},
		field{"result", func() { program.ron(r) }},
	)
	return r.String() + brushFieldSep + program.String()
}

// TestReaderMatchesBrush checks that Reader, which reads one complete
// command at a time (W28), reads each script into the same commands as the
// parser of the whole program, which matches brush-parser. A script that
// does not parse as a whole must give a syntax error in Reader too.
func TestReaderMatchesBrush(t *testing.T) {
	_, inputs := brushInputs(t)
	matched, departed := 0, 0
	for _, input := range inputs {
		if _, ok := readerDepartures[input]; ok {
			// Reader reads the input as bash does, and the parse of the
			// whole program cannot. Check that the two still differ.
			whole, wholeErr := NewParser(strings.NewReader(input), DefaultParserOptions()).ParseProgram()
			unit, readErr := NewReader(strings.NewReader(input)).ReadAll(DefaultParserOptions())
			same := (wholeErr != nil) == (readErr != nil) && (wholeErr != nil || unit.Program.String() == whole.String())
			if same {
				t.Errorf("input %q: Reader must depart from the whole program (%s), and it matches", input, readerDepartures[input])
			}
			departed++
			continue
		}
		whole, wholeErr := NewParser(strings.NewReader(input), DefaultParserOptions()).ParseProgram()
		rd := NewReader(strings.NewReader(input))
		var got []string
		var readErr error
		for {
			u, err := rd.ReadCommand(DefaultParserOptions())
			if err != nil {
				if !errors.Is(err, io.EOF) {
					readErr = err
				}
				break
			}
			for i := range u.Program.CompleteCommands {
				got = append(got, u.Program.CompleteCommands[i].String())
			}
		}
		var want []string
		if wholeErr == nil {
			for i := range whole.CompleteCommands {
				want = append(want, whole.CompleteCommands[i].String())
			}
		}
		switch {
		case (wholeErr != nil) != (readErr != nil):
			t.Errorf("input %q: the whole program gives %v, Reader gives %v", input, wholeErr, readErr)
		case wholeErr == nil && !slices.Equal(got, want):
			t.Errorf("input %q: Reader reads %q, the whole program is %q", input, got, want)
		default:
			matched++
		}
	}
	t.Logf("reader: %d of %d inputs match the parser of the whole program, and %d depart from it", matched, len(inputs), departed)
}

// readerDepartures holds the inputs of the YAML cases that Reader reads
// differently from the parse of the whole program on purpose. Reader has
// the expander of aliases, which knows where a command can start, and so
// reads some words as bash does where the parse of the whole program
// follows brush-parser. Reader also parses the command of each command
// substitution as it reads it, as bash does.
var readerDepartures = map[string]string{
	"c[(1)]=x\ndeclare -p c\ni=1\nd[(i+1)*2]=y\ndeclare -p d\n": "the subscript of an assignment is one piece of the word",
	"x=\"[$(if)]\"\necho \"rc=$? x=$x\"\n":                      "a syntax error in $(...) is found as the script is read",
}

// TestDeparturesFromBrush shows each place where the port reads an input
// differently from brush-parser on purpose (W29). For each input, the
// record of brush-parser holds brush and the record of the port holds port.
// docs/PORT.md lists the departures, and departure_test.go tests what bash
// does with each input.
func TestDeparturesFromBrush(t *testing.T) {
	bin, _ := brushInputs(t)
	wordRecord := func(input string) string {
		pieces, err := ParseWord(input, DefaultParserOptions())
		if err != nil {
			return "ERROR: " + err.Error()
		}
		r := &ron{}
		parseTestResults{input: input, result: pieces}.ron(r)
		return r.String()
	}
	tests := []struct {
		mode, input, brush, port string
	}{
		// ${!} is $!. brush reads "!" as an indirection, and finds no name.
		{"word", "${!}", `piece: Text("$")`, "parameter: Special(LastBackgroundProcessId)"},
		// ${!-d} is $! with a default. brush reads the indirection of $-,
		// and cannot read the rest.
		{"word", "${!-d}", `piece: Text("$")`, "UseDefaultValues(\n        parameter: Special(LastBackgroundProcessId)"},
		// ${!-} is $! with an empty default. brush reads the indirection
		// of $-.
		{"word", "${!-}", "parameter: Special(CurrentOptionFlags),\n        indirect: true", "UseDefaultValues(\n        parameter: Special(LastBackgroundProcessId)"},
		// ${!:1} is a part of $!.
		{"word", "${!:1}", `piece: Text("$")`, "Substring(\n        parameter: Special(LastBackgroundProcessId)"},
		// ${!$} is a bad substitution in bash. brush reads the indirection
		// of $$.
		{"word", "${!$}", "parameter: Special(ProcessId),\n        indirect: true", `BadSubstitution("${!$}")`},
		// ${x~} and ${x~~} change the case of the first character, or of
		// each character.
		{"word", "${x~}", `piece: Text("$")`, "ToggleCaseFirstChar("},
		{"word", "${x~~[ab]}", `piece: Text("$")`, "ToggleCasePattern("},
		// A ${...} that matches no form is a bad substitution when the word
		// expands.
		{"word", "a${x!}b", `piece: Text("{x!}b")`, `BadSubstitution("${x!}")`},
		{"word", "${a b}", `piece: Text("$")`, `BadSubstitution("${a b}")`},
		// A ${ that no "}" closes is a bad substitution to the end.
		{"word", "a${x b", `piece: Text("{x b")`, `BadSubstitution("${x b")`},
		// The default of ${x:-${y!}} is ${y!}. brush stops it at the first
		// "}".
		{"word", "${x:-${y!}}", `default_value: Some("${y!")`, `default_value: Some("${y!}")`},
		// [k]+=v in ( ) adds v to the element k. brush reads a value with
		// no key.
		{"parse", "a=([k]+=v)", "(None, Word(", "(Some(Word("},
		// The here tag $'EOF' ends at the line EOF, and $"EOF" too.
		{"parse", "cat <<$'EOF'\nbody\nEOF\n", "ERROR: unterminated here document", "HereDocument("},
		{"parse", "cat <<$\"EOF\"\nbody\nEOF\n", "ERROR: unterminated here document", "HereDocument("},
		{"parse", "cat <<E$'O\\x41'F\nbody\nEOAF\n", "ERROR: unterminated here document", "HereDocument("},
		// A process substitution after the text of a word is part of the
		// word. brush ends the word before it.
		{"word", "x<(true)y", `piece: Text("x<(true)y")`, `piece: ProcessSubstitution(Read, "true")`},
		{"parse", "echo x<(true)y", "echo x <(( true )) y", "echo x<(true)y"},
		{"parse", "f=<(echo a)", "ERROR: syntax error", "AssignmentWord("},
		// ${#-} is the length of $-, and ${#%} is a bad substitution.
		{"word", "${#-}", "UseDefaultValues(", "ParameterLength(\n        parameter: Special(CurrentOptionFlags)"},
		{"word", "${#%}", "RemoveSmallestSuffixPattern(", `BadSubstitution("${#%}")`},
		// a=( after a name that takes no array is a syntax error.
		{"parse", "printf x a=(1)", "printf x a=(1)", "ERROR: syntax error at line 1 col 12"},
		// esac without a "(" before it ends a case, and is no pattern.
		{"parse", "case x in esac) echo done; esac", "case x in \n    esac)", "ERROR: syntax error at line 1 col 15"},
		// A line of the tag and ")" ends a here-document in $(...).
		{"parse", "x=$(cat <<EOF\nbody\nEOF)\n", "ERROR: unterminated here document", `x=$(cat <<EOF\nbody\nEOF\n)`},
		// The ")" of a pattern of case does not end $(...).
		{"word", "$(case x in x) echo a;; esac)", `CommandSubstitution("case x in x")`, `CommandSubstitution("case x in x) echo a;; esac")`},
		// ${!name[@]} lists the keys only before the "}". Otherwise "!" is
		// an indirection.
		{"word", "${!a[@]@Q}", `piece: Text("$")`, "Transform(\n        parameter: NamedWithAllIndices("},
		// A ":" that ends a "?" does not end the offset of ${x:offset}.
		{"word", "${s:j?1:0:j}", `piece: Text("$")`, `value: "j?1:0",`},
		// A "/" that starts the pattern of ${x//pattern} is a part of it.
		{"word", "${a///a/}", `pattern: "",`, `pattern: "/a",`},
		// In double quotes, a backslash before a '"' in `...` is removed.
		{"word", "\"`echo \\\"q\\\"`\"", `BackquotedCommandSubstitution("echo \\\"q`, `BackquotedCommandSubstitution("echo \"q\"")`},
		// A tilde prefix ends at "/", ":" or the end of the word. brush
		// ends it at ";" and "}" too.
		{"word", "~;x", "TildeExpansion(Home)", `piece: Text("~;x")`},
		{"word", "~}", "TildeExpansion(Home)", `piece: Text("~}")`},
		// ${ command; } and ${| command; } run the command in the shell.
		// brush reads a parameter expansion, and fails.
		{"word", "a${ echo b; }c", `piece: Text("$")`, `FunctionSubstitution(" echo b; ", false)`},
		{"word", "${|REPLY=1;}", `piece: Text("$")`, `FunctionSubstitution("REPLY=1;", true)`},
		// A process substitution that starts a word is one word with the
		// text that touches it (W41). brush ends the word after the ")".
		{"parse", "echo <(true)x", "<(( true )) x", "echo <(true)x"},
		{"parse", "echo <(a)<(b)", "<(( a )) <(( b ))", "echo <(a)<(b)"},
		{"parse", "a=(<(true))", "ERROR: syntax error", "AssignmentWord("},
		// A reserved word where a command starts is a syntax error at that
		// word, and not at the token after it.
		{"parse", "echo a; fi", "ERROR: syntax error at end of input", "ERROR: syntax error at line 1 col 9"},
		{"parse", "for (){ :; }", "ERROR: syntax error at line 1 col 7", "ERROR: syntax error at line 1 col 5"},
		// select is a command.
		{"parse", "select x in a b; do echo $x; done", "ERROR: syntax error", "SelectClause("},
		// An in with no words gives a loop over no words, and not over the
		// positional parameters.
		{"parse", "for x in; do echo $x; done", "values: None", "values: Some([])"},
		// {fd} before a redirection names the variable of a new
		// descriptor. brush reads it as a word.
		{"parse", "exec {fd}>&-", "exec {fd} >& -", "exec {fd}>& -"},
		// time can follow !, and takes -- as -p. brush reads time after !
		// as a command, and -- after time as a command.
		{"parse", "! time true", `value: "time"`, "time ! true"},
		{"parse", "time -- true", `value: "--"`, "time -p true"},
	}
	for _, tt := range tests {
		want := runBrushref(t, bin, tt.mode, []string{tt.input})[0]
		var got string
		if tt.mode == "word" {
			got = wordRecord(tt.input)
		} else {
			got = parseRecord(tt.input)
		}
		if got == want {
			t.Errorf("%s %q: the port reads it as brush-parser does", tt.mode, tt.input)
		}
		if !strings.Contains(want, tt.brush) {
			t.Errorf("%s %q: brush-parser gives\n%s\nwhich does not hold %q", tt.mode, tt.input, want, tt.brush)
		}
		if !strings.Contains(got, tt.port) {
			t.Errorf("%s %q: the port gives\n%s\nwhich does not hold %q", tt.mode, tt.input, got, tt.port)
		}
	}
}

// TestParensMatchBrush compares the parser with brush-parser on every short
// text made of "(", ")", " ", "x", ";" and a new line, and on runs of "("
// of a few kinds up to 14 deep. The cache of W25 must give the same trees
// and the same errors as brush-parser, which has no cache.
func TestParensMatchBrush(t *testing.T) {
	bin, _ := brushInputs(t)
	alphabet := []string{"(", ")", " ", "x", ";", "\n"}
	var inputs []string
	level := []string{""}
	for range 6 {
		var next []string
		for _, s := range level {
			for _, c := range alphabet {
				next = append(next, s+c)
			}
		}
		inputs = append(inputs, next...)
		level = next
	}
	shapes := []struct{ pre, unit, post string }{
		{"", "(", "\x01"}, {"", "( ", "x"}, {"", "(", ")"}, {"", "((", ")"},
		{"", "((a)", ""}, {"", "(a;", ""}, {"", "{ (", ""}, {"[[ ", "(", " x"},
		{"for ((", "(", ""}, {"f() ", "(", ""}, {"", "(", "))"}, {"", "(", "x))"},
	}
	for _, sh := range shapes {
		for n := 1; n <= 14; n++ {
			inputs = append(inputs, sh.pre+strings.Repeat(sh.unit, n)+sh.post)
		}
	}
	compareInputsWithBrush(t, bin, "parse", inputs, nil, parseRecord)
}
