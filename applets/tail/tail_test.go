package tail

import (
	"fmt"
	"strings"
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of tail and compares the answers with GNU tail.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Tail)
}

// TestSeekAndStream checks that tail gives the same answer when it reads a
// file back from its end and when it reads the standard input as a stream,
// across the size of a read.
func TestSeekAndStream(t *testing.T) {
	var data strings.Builder
	for i := range 30000 {
		fmt.Fprintf(&data, "line %d %s\n", i, strings.Repeat("x", i%7))
	}
	data.WriteString("no end")
	for _, flag := range []string{"-n0", "-n1", "-n2", "-n5000", "-n29999", "-n30001", "-n40000", "-c0", "-c7", "-c70000", "-c999999", "-zn3"} {
		file := &applettest.Case{Name: "file", Args: []string{"tail", flag, "f"},
			Files: []applettest.File{{Path: "f", Data: data.String()}}}
		stream := &applettest.Case{Name: "stream", Args: []string{"tail", flag}, Stdin: data.String()}
		a, err := applettest.Run(Tail, file)
		if err != nil {
			t.Fatal(err)
		}
		b, err := applettest.Run(Tail, stream)
		if err != nil {
			t.Fatal(err)
		}
		if a.Stdout != b.Stdout || a.Status != b.Status {
			t.Errorf("%s: the file gives %d bytes, the stream %d", flag, len(a.Stdout), len(b.Stdout))
		}
	}
}
