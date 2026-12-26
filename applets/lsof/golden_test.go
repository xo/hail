package lsof

import (
	"bytes"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/goccy/go-yaml"

	"github.com/xo/hail/applet"
)

// answer is what a run of lsof gives.
type answer struct {
	Run, Stdout, Stderr string
	Status              int
}

// golden is an answer in golden.yaml. It holds lines, because a block of YAML
// does not keep the spaces at the end of a line.
type golden struct {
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

// tapeName names the file of the tape with the rights to read the processes,
// or of the one without them.
func tapeName(closed bool) string {
	if closed {
		return "closed.tape"
	}
	return "open.tape"
}

// testCase is a command line of cases.yaml.
type testCase struct {
	args   []string
	locale string
	// closed says that the run has no right to read the processes.
	closed bool
}

// parseCase reads a command line of cases.yaml. The words MAIN and CHILD stand
// for the processes of the scene, and ” for an empty word. The first words
// can be "closed" and "C", for a run without rights and for the locale C.
func parseCase(line string, pids [2]int) testCase {
	c := testCase{locale: "C.UTF-8"}
	words := strings.Fields(line)
	for ; words[0] != "lsof"; words = words[1:] {
		if words[0] == "closed" {
			c.closed = true
		} else {
			c.locale = words[0]
		}
	}
	for _, w := range words[1:] {
		if w == "''" {
			w = ""
		}
		w = strings.NewReplacer("MAIN", fmt.Sprint(pids[0]), "CHILD", fmt.Sprint(pids[1])).Replace(w)
		c.args = append(c.args, w)
	}
	return c
}

// sceneTime is the time of the clock in the scene.
var sceneTime = time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)

// maskUsage replaces the usage of a program, which is its own (D53).
func maskUsage(s string) string {
	for _, start := range []string{"Usage:", "lsof " + release + "\n"} {
		if i := strings.Index(s, start); i >= 0 {
			return s[:i] + "USAGE\n"
		}
	}
	return s
}

// difference shows the first line that differs between two answers.
func difference(got, want answer) string {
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

// replay runs the command line run over the tape.
func replay(t *testing.T, tp tape, run string, pids [2]int) answer {
	t.Helper()
	c := parseCase(run, pids)
	var stdout, stderr bytes.Buffer
	inv := &applet.Invocation{
		Args: append([]string{"lsof"}, c.args...), Applet: "lsof", FS: tapeFS{tp}, Dir: "/mnt/w", Env: applet.Environ{"LC_ALL=" + c.locale, "TZ=UTC"},
		Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr,
		Host: applet.Host{Procs: tapeProcs{tp}, SocketTable: tapeSockets{tp}, Users: rootUsers{}, Resolver: localResolver{}, Clock: &stillClock{now: sceneTime}},
	}
	res := Lsof.Run(t.Context(), inv)
	return answer{Run: run, Stdout: stdout.String(), Stderr: maskUsage(stderr.String()), Status: res.Status}
}

// rawDevice finds the number of a device in the fields D and r, and in JSON.
var rawDevice = regexp.MustCompile(`((?m:^|\x00)[Dr]|"(?:device_number|raw_device)":")0x([0-9a-f]+)`)

// localDevices writes the numbers of devices in s, which are those of Linux,
// as this system packs them.
func localDevices(s string) string {
	return rawDevice.ReplaceAllStringFunc(s, func(m string) string {
		start, hex, _ := strings.Cut(m, "0x")
		dev, err := strconv.ParseUint(hex, 16, 64)
		if err != nil {
			return m
		}
		major, minor := dev>>32&0xfffff000|dev>>8&0xfff, dev>>12&0xffffff00|dev&0xff
		return fmt.Sprintf("%s0x%x", start, joinDevice(uint32(major), uint32(minor)))
	})
}

// TestGolden runs the command lines of testdata/cases.yaml over the tapes of
// the scene, and compares the answers with those of lsof in
// testdata/golden.yaml. [TestRecord] writes the tapes and that file.
func TestGolden(t *testing.T) {
	var runs []string
	readYAML(t, "cases.yaml", &runs)
	var file struct {
		PIDs    [2]int   `yaml:"pids"`
		Answers []golden `yaml:"answers"`
	}
	readYAML(t, "golden.yaml", &file)
	want := make(map[string]answer)
	text := func(lines []string) string {
		if len(lines) == 0 {
			return ""
		}
		return strings.Join(lines, "\n") + "\n"
	}
	for _, a := range file.Answers {
		want[a.Run] = answer{Run: a.Run, Stdout: localDevices(text(a.Stdout)), Stderr: text(a.Stderr), Status: a.Status}
	}
	tapes := map[bool]tape{false: openTape(t, tapeName(false)), true: openTape(t, tapeName(true))}
	for _, run := range runs {
		t.Run(run, func(t *testing.T) {
			w, ok := want[run]
			if !ok {
				t.Fatal("no answer of lsof is there. Run TestRecord with the flag -record")
			}
			if got := replay(t, tapes[parseCase(run, file.PIDs).closed], run, file.PIDs); got != w {
				t.Error(difference(got, w))
			}
		})
	}
}
