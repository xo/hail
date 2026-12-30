package lsfd

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/openfiles/tapes"
)

// answer is what a run of lsfd gives.
type answer = tapes.Answer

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

// parseCase reads a command line of cases.yaml. The words $MAIN and $CHILD stand
// for the processes of the scene. Single quotes keep the blanks of a word. The
// first words can be "closed" and "C", for a run without rights and for the
// locale C.
func parseCase(line string, pids [2]int) testCase {
	c := testCase{locale: "C.UTF-8"}
	line = strings.NewReplacer("$MAIN", fmt.Sprint(pids[0]), "$CHILD", fmt.Sprint(pids[1])).Replace(line)
	var words []string
	for rest := strings.TrimSpace(line); rest != ""; rest = strings.TrimLeft(rest, " ") {
		var word strings.Builder
		for rest != "" && rest[0] != ' ' {
			if rest[0] == '\'' {
				in, after, _ := strings.Cut(rest[1:], "'")
				word.WriteString(in)
				rest = after
				continue
			}
			word.WriteByte(rest[0])
			rest = rest[1:]
		}
		words = append(words, word.String())
	}
	for ; words[0] != "lsfd"; words = words[1:] {
		if words[0] == "closed" {
			c.closed = true
		} else {
			c.locale = words[0]
		}
	}
	c.args = words[1:]
	return c
}

// release is the release of util-linux that the applet follows.
const release = "2.42.4"

// replay runs the command line run over the tape.
func replay(t *testing.T, tp tapes.Tape, run string, pids [2]int) answer {
	t.Helper()
	c := parseCase(run, pids)
	var stdout, stderr bytes.Buffer
	inv := &applet.Invocation{
		Args: append([]string{"lsfd"}, c.args...), Applet: "lsfd", FS: tapes.FS{Tape: tp}, Dir: "/mnt/w", Env: applet.Environ{"LC_ALL=" + c.locale},
		Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr,
		Host: applet.Host{Procs: tapes.Procs{Tape: tp}, SocketTable: tapes.Sockets{Tape: tp}, Users: tapes.RootUsers{}, FileProbe: tapes.Probe{Tape: tp}, Namespaces: tapes.Namespaces{Tape: tp}},
	}
	res := Lsfd.Run(t.Context(), inv)
	return answer{Run: run, Stdout: stdout.String(), Stderr: stderr.String(), Status: res.Status}
}

// TestGolden runs the command lines of testdata/cases.yaml over the tapes of
// the scene, and compares the answers with those of lsfd in
// testdata/golden.yaml. [TestRecord] writes the tapes and that file.
func TestGolden(t *testing.T) {
	pids, want := tapes.ReadGolden(t)
	played := map[bool]tapes.Tape{false: tapes.Open(t, tapeName(false)), true: tapes.Open(t, tapeName(true))}
	for _, run := range tapes.Cases(t) {
		t.Run(run, func(t *testing.T) {
			w, ok := want[run]
			if !ok {
				t.Fatal("no answer of lsfd is there. Run TestRecord with the flag -record")
			}
			if got := replay(t, played[parseCase(run, pids).closed], run, pids); got != w {
				t.Error(tapes.Difference(got, w))
			}
		})
	}
}
