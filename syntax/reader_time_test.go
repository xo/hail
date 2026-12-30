package syntax

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/goccy/go-yaml"
)

// The tests in this file check that Reader reads in time that grows with
// the length of its input, and not with its square. A command that is
// still open costs a parse of the text so far at each new line where the
// expander finds that it can end. So the expander must find each construct
// that is open.

// completionScript returns a script of the shape that a generator of
// completions for bash writes, such as the one of clap: one function of
// about lines lines, with a case of many items inside a for, and an item
// of a second case for each subcommand, with a case inside it.
func completionScript(lines int) string {
	var b strings.Builder
	b.WriteString("_gen() {\n")
	b.WriteString("    local i cur prev opts cmd\n")
	b.WriteString("    COMPREPLY=()\n")
	b.WriteString("    cur=\"${COMP_WORDS[COMP_CWORD]}\"\n")
	b.WriteString("    for i in \"${COMP_WORDS[@]:0:COMP_CWORD}\"\n")
	b.WriteString("    do\n")
	b.WriteString("        case \"${cmd},${i}\" in\n")
	b.WriteString("            \",$1\")\n                cmd=\"gen\"\n                ;;\n")
	n := lines / 20
	for i := range n {
		fmt.Fprintf(&b, "            gen,sub%d)\n                cmd=\"gen__sub%d\"\n                ;;\n", i, i)
	}
	b.WriteString("            *)\n                ;;\n        esac\n    done\n\n")
	b.WriteString("    case \"${cmd}\" in\n")
	for i := range n {
		fmt.Fprintf(&b, "        gen__sub%d)\n", i)
		b.WriteString("            opts=\"-h --help --verbose\"\n")
		b.WriteString("            if [[ ${cur} == -* || ${COMP_CWORD} -eq 2 ]] ; then\n")
		b.WriteString("                COMPREPLY=( $(compgen -W \"${opts}\" -- \"${cur}\") )\n")
		b.WriteString("                return 0\n            fi\n")
		b.WriteString("            case \"${prev}\" in\n                --verbose)\n")
		b.WriteString("                    COMPREPLY=($(compgen -f \"${cur}\"))\n                    return 0\n                    ;;\n")
		b.WriteString("                *)\n                    COMPREPLY=()\n                    ;;\n            esac\n")
		b.WriteString("            ;;\n")
	}
	b.WriteString("    esac\n}\n\n")
	b.WriteString("complete -F _gen -o bashdefault -o default gen\n")
	return b.String()
}

// manyFunctionsScript returns a script of the shape of the completions
// that cobra writes, such as the one of rclone: n functions, each with
// appends to arrays.
func manyFunctionsScript(n int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "_cmd_sub%d()\n{\n    last_command=\"cmd_sub%d\"\n    flags=()\n", i, i)
		for j := range 20 {
			fmt.Fprintf(&b, "    flags+=(\"--flag%d=\")\n    two_word_flags+=(\"--flag%d\")\n", j, j)
		}
		b.WriteString("    noun_aliases=()\n}\n\n")
	}
	return b.String()
}

// minReadTime returns the shortest time of three reads of input, one
// command at a time, and the number of commands. The shortest time is the
// one that load on the host changes least. On Unix it is the time of the
// processor, which does not count the time of other programs.
func minReadTime(t *testing.T, input string) (time.Duration, int) {
	t.Helper()
	best, commands := time.Duration(0), 0
	for i := range 3 {
		// The clock of Go on Windows moves in steps of up to 15 ms, so a
		// short read repeats until the time is long enough to measure.
		start, reps := usedTime(), 0
		for reps == 0 || usedTime()-start < 20*time.Millisecond {
			rd := NewReader(strings.NewReader(input))
			n := 0
			for {
				_, err := rd.ReadCommand(DefaultParserOptions())
				if errors.Is(err, io.EOF) {
					break
				}
				if err != nil {
					t.Fatalf("command %d: %v", n+1, err)
				}
				n++
			}
			commands = n
			reps++
		}
		if d := (usedTime() - start) / time.Duration(reps); i == 0 || d < best {
			best = d
		}
	}
	return best, commands
}

// TestReaderLargeCase checks that a function of 10,000 lines with a large
// case reads in well under a second. It took 30 seconds when the expander
// lost count of the parentheses after a case inside an item of a case.
func TestReaderLargeCase(t *testing.T) {
	input := completionScript(10000)
	d, n := minReadTime(t, input)
	// The blank line before the last command is a unit of its own.
	if n != 3 {
		t.Errorf("read %d units, want 3", n)
	}
	t.Logf("%d lines in %v", strings.Count(input, "\n"), d)
	if d > time.Second {
		t.Errorf("reading %d lines took %v, want under a second", strings.Count(input, "\n"), d)
	}
}

// TestReaderTimeIsLinear checks that the time to read grows about as the
// length of the input does, from 5,000 to 20,000 lines: about 4 times, and
// not 16 times as a square would.
func TestReaderTimeIsLinear(t *testing.T) {
	shapes := []struct {
		name string
		make func(lines int) string
	}{
		{"one large case", completionScript},
		{"many functions", func(lines int) string { return manyFunctionsScript(lines / 45) }},
		{"an array", func(lines int) string {
			return "a=(\n" + strings.Repeat("  \"element\" [k]=v\n", lines) + ")\necho \"${#a[@]}\"\n"
		}},
		{"an and-or list", func(lines int) string {
			return strings.Repeat("true &&\n", lines) + "echo done\n"
		}},
		{"a pipeline", func(lines int) string {
			return "echo a |\n" + strings.Repeat("cat |\n", lines) + "cat\n"
		}},
		{"a here-document", func(lines int) string {
			return "if true; then\ncat <<EOF\n" + strings.Repeat("line $x\n", lines) + "EOF\nfi\n"
		}},
	}
	for _, s := range shapes {
		t.Run(s.name, func(t *testing.T) {
			// Load on the host makes a read slower and never faster. So each
			// round can only bring the shortest times closer to the true
			// ones, and a reader whose time is a square stays at 16.
			var small, large time.Duration
			ratio := 0.0
			for i := range 5 {
				d, _ := minReadTime(t, s.make(5000))
				if i == 0 || d < small {
					small = d
				}
				if d, _ = minReadTime(t, s.make(20000)); i == 0 || d < large {
					large = d
				}
				ratio = float64(large) / float64(max(small, time.Microsecond))
				t.Logf("round %d: 5,000 lines in %v, 20,000 lines in %v: %.1f times", i+1, small, large, ratio)
				if ratio <= 8 {
					break
				}
			}
			if ratio > 8 {
				t.Errorf("4 times the lines took %.1f times as long, want about 4", ratio)
			}
		})
	}
}

// caseScripts returns the scripts of the YAML cases in the folder
// internal/compat/testdata/brush/cases, each once.
func caseScripts(t *testing.T) []string {
	t.Helper()
	root := filepath.Join("..", "internal", "compat", "testdata", "brush", "cases")
	seen := make(map[string]bool)
	var scripts []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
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
			return fmt.Errorf("reading %s: %w", path, err)
		}
		for _, c := range set.Cases {
			if c.Stdin != "" && !seen[c.Stdin] {
				seen[c.Stdin] = true
				scripts = append(scripts, c.Stdin)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(scripts) < 1000 {
		t.Fatalf("found %d scripts in %s, want more than 1,000", len(scripts), root)
	}
	return scripts
}

// TestReaderOpenAgreesWithParser checks the answer of the expander at each
// new line of the scripts of the YAML cases, and of the scripts above.
// When the expander finds the command open, the parser must not read it as
// whole, or Reader would read past its end. When the expander finds that
// the command can end and the parser finds it cut short, the line costs a
// parse. The test counts the lines of this second kind, and fails when a
// script of the shapes above has one that does not end with the "()" of a
// function, whose body comes on the next line.
//
// HAIL_READER_SCRIPTS can name more scripts to check, separated as the
// folders of PATH are, such as the completions that a host installs.
func TestReaderOpenAgreesWithParser(t *testing.T) {
	type input struct {
		text string
		// strict is true when only a line that ends with "()" can cost a
		// parse.
		strict bool
	}
	var inputs []input
	for _, s := range caseScripts(t) {
		inputs = append(inputs, input{text: s})
	}
	for _, path := range filepath.SplitList(os.Getenv("HAIL_READER_SCRIPTS")) {
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		inputs = append(inputs, input{text: string(body)})
	}
	for _, s := range []string{
		completionScript(400),
		manyFunctionsScript(3),
		"a=(\n1\n2\n)\n",
		"true &&\nfalse ||\necho a |\ncat |&\ncat\n",
		"case a in a) case b in b) ;; esac ;; if) echo ;; esac\n",
		"case a in\n(a) case b in\n(b) ;;\nesac ;;\n(c) ;;\nesac\n",
		"f() {\n  echo $(\ncase x in x) echo ;; esac\n)\n}\n",
		"f()\n{\n  :\n}\n",
		"for ((i = 0; i < 2; i++)) {\n  echo $i\n}\necho a\n",
		"for x in a b; {\n  echo $x\n}\nselect x in a\n{\n  break\n}\n",
	} {
		inputs = append(inputs, input{text: s, strict: true})
	}
	cutShort := 0
	for _, in := range inputs {
		rd := NewReader(strings.NewReader(in.text))
		n := 0
		rd.verify = func(open bool, err error) {
			atEnd := errors.As(err, new(ErrParsingAtEndOfInput))
			switch {
			case open && err == nil:
				t.Errorf("the expander finds a command open where it parses, in %q", in.text)
			case !open && atEnd:
				n++
			}
		}
		for {
			_, err := rd.ReadCommand(DefaultParserOptions())
			if err != nil {
				break
			}
		}
		if in.strict && n > strings.Count(in.text, "()\n") {
			t.Errorf("%d new lines cost a parse in %q", n, in.text)
		}
		cutShort += n
	}
	t.Logf("%d inputs, %d new lines cost a parse", len(inputs), cutShort)
}
