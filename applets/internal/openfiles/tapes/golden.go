package tapes

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/goccy/go-yaml"
)

// Answer is what a run of a program gives.
type Answer struct {
	Run, Stdout, Stderr string
	Status              int
}

// lines is an answer in golden.yaml. It holds lines, because a block of YAML
// does not keep the spaces at the end of a line.
type lines struct {
	Run    string   `yaml:"run"`
	Stdout []string `yaml:"stdout,omitempty"`
	Stderr []string `yaml:"stderr,omitempty"`
	Status int      `yaml:"status"`
}

// readYAML reads a file of testdata.
func readYAML(t *testing.T, name string, to any) {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	if err := yaml.UnmarshalWithOptions(b, to, yaml.Strict()); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
}

// Cases reads the command lines in testdata/cases.yaml.
func Cases(t *testing.T) []string {
	t.Helper()
	var runs []string
	readYAML(t, "cases.yaml", &runs)
	return runs
}

// ReadGolden reads testdata/golden.yaml: the two processes of the scene, and
// the answers of the reference by their command lines.
func ReadGolden(t *testing.T) (pids [2]int, answers map[string]Answer) {
	t.Helper()
	var file struct {
		PIDs    [2]int  `yaml:"pids"`
		Answers []lines `yaml:"answers"`
	}
	readYAML(t, "golden.yaml", &file)
	text := func(lines []string) string {
		if len(lines) == 0 {
			return ""
		}
		return strings.Join(lines, "\n") + "\n"
	}
	answers = make(map[string]Answer)
	for _, a := range file.Answers {
		answers[a.Run] = Answer{Run: a.Run, Stdout: text(a.Stdout), Stderr: text(a.Stderr), Status: a.Status}
	}
	return file.PIDs, answers
}

// WriteGolden writes testdata/golden.yaml.
func WriteGolden(t *testing.T, pids [2]int, answers []Answer) {
	t.Helper()
	var b strings.Builder
	fmt.Fprintf(&b, "pids: [%d, %d]\nanswers:\n", pids[0], pids[1])
	lines := func(name, s string) {
		if s == "" {
			return
		}
		fmt.Fprintf(&b, "  %s:\n", name)
		for l := range strings.SplitSeq(strings.TrimSuffix(s, "\n"), "\n") {
			fmt.Fprintf(&b, "  - %s\n", strconv.QuoteToASCII(l))
		}
	}
	for _, a := range answers {
		fmt.Fprintf(&b, "- run: %s\n", strconv.QuoteToASCII(a.Run))
		lines("stdout", a.Stdout)
		lines("stderr", a.Stderr)
		fmt.Fprintf(&b, "  status: %d\n", a.Status)
	}
	if err := os.WriteFile("testdata/golden.yaml", []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Difference shows the first line that differs between two answers.
func Difference(got, want Answer) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n", want.Run)
	if got.Status != want.Status {
		fmt.Fprintf(&b, "status %d, want %d\n", got.Status, want.Status)
	}
	for _, s := range [][3]string{{"stdout", got.Stdout, want.Stdout}, {"stderr", got.Stderr, want.Stderr}} {
		g, w := strings.Split(s[1], "\n"), strings.Split(s[2], "\n")
		for i := range max(len(g), len(w)) {
			var a, c string
			if i < len(g) {
				a = g[i]
			}
			if i < len(w) {
				c = w[i]
			}
			if a != c {
				fmt.Fprintf(&b, "%s, line %d:\n got %.400q\nwant %.400q\n", s[0], i+1, a, c)
				break
			}
		}
	}
	return b.String()
}
