package lsof

import (
	"bytes"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/openfiles"
	"github.com/xo/hail/applets/internal/openfiles/tapes"
)

// answer is what a run of lsof gives.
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

// replay runs the command line run over the tape.
func replay(t *testing.T, tp tapes.Tape, run string, pids [2]int) answer {
	t.Helper()
	c := parseCase(run, pids)
	var stdout, stderr bytes.Buffer
	inv := &applet.Invocation{
		Args: append([]string{"lsof"}, c.args...), Applet: "lsof", FS: tapes.FS{Tape: tp}, Dir: "/mnt/w", Env: applet.Environ{"LC_ALL=" + c.locale, "TZ=UTC"},
		Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr,
		Host: applet.Host{Procs: tapes.Procs{Tape: tp}, SocketTable: tapes.Sockets{Tape: tp}, Users: tapes.RootUsers{}, Resolver: tapes.Resolver{}, Clock: tapes.NewClock(sceneTime)},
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
		return fmt.Sprintf("%s0x%x", start, openfiles.JoinDevice(uint32(major), uint32(minor)))
	})
}

// TestGolden runs the command lines of testdata/cases.yaml over the tapes of
// the scene, and compares the answers with those of lsof in
// testdata/golden.yaml. [TestRecord] writes the tapes and that file.
func TestGolden(t *testing.T) {
	pids, want := tapes.ReadGolden(t)
	played := map[bool]tapes.Tape{false: tapes.Open(t, tapeName(false)), true: tapes.Open(t, tapeName(true))}
	for _, run := range tapes.Cases(t) {
		t.Run(run, func(t *testing.T) {
			w, ok := want[run]
			if !ok {
				t.Fatal("no answer of lsof is there. Run TestRecord with the flag -record")
			}
			w.Stdout = localDevices(w.Stdout)
			if got := replay(t, played[parseCase(run, pids).closed], run, pids); got != w {
				t.Error(tapes.Difference(got, w))
			}
		})
	}
}
