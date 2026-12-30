package chronic

import (
	"context"
	"io"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/internal/moreutils/moretest"
)

// TestGolden runs the cases of chronic and compares the answers with chronic of
// moreutils.
func TestGolden(t *testing.T) {
	applettest.GoldenRunner(t, Chronic, "chronic", moretest.Runner{})
}

// writer returns a program that writes n bytes of c to its standard output
// and ends with the status status.
func writer(n int, c string, status int) *applet.Command {
	return &applet.Command{Name: "writer", Run: func(_ context.Context, inv *applet.Invocation) applet.Result {
		for range n / 1000 {
			_, _ = io.WriteString(inv.Stdout, strings.Repeat(c, 1000))
		}
		return applet.Exit(status)
	}}
}

// TestLargeOutput checks that output past the limit of the memory goes to a
// temporary file, and that the file goes away.
func TestLargeOutput(t *testing.T) {
	const size = spoolMemory + 1_000_000
	for _, status := range []int{0, 3} {
		inv := moretest.Tree(t)
		inv.Runner = moretest.Runner{Extra: applettest.Programs{"writer": writer(size, "x", status)}}
		res, out, errOut := moretest.Run(context.Background(), Chronic, inv, "writer")
		want := 0
		if status != 0 {
			want = size / 1000 * 1000
		}
		if res.Status != status || len(out) != want || strings.Trim(out, "x") != "" || errOut != "" {
			t.Errorf("status %d, %d bytes, %q, want %d, %d bytes", res.Status, len(out), errOut, status, want)
		}
		if n := moretest.Names(t, inv); n != "" {
			t.Errorf("files that stay: %s", n)
		}
	}
}

// TestSpool checks the order of the bytes of a spool with a small limit, and
// that nothing gets lost when no temporary file can be made.
func TestSpool(t *testing.T) {
	for _, tmp := range []string{"/w/tmp", "/w/nosuch"} {
		inv := moretest.Tree(t)
		inv.Env = applet.Environ{"TMPDIR=" + tmp}
		var out, errOut strings.Builder
		inv.Args, inv.Applet, inv.Stderr = []string{"chronic"}, "chronic", &errOut
		s := newSpool(inv, &out)
		s.limit = 10
		var want strings.Builder
		for i := range 100 {
			p := strings.Repeat(string(rune('a'+i%26)), i%7)
			want.WriteString(p)
			if n, err := s.Write([]byte(p)); n != len(p) || err != nil {
				t.Fatalf("%s: write %d: %d, %v", tmp, i, n, err)
			}
		}
		if s.open != (tmp == "/w/nosuch") || len(s.mem) > s.limit {
			t.Errorf("%s: open %v, %d bytes in memory", tmp, s.open, len(s.mem))
		}
		if !s.open && out.Len() != 0 {
			t.Errorf("%s: %d bytes before the end", tmp, out.Len())
		}
		if err := s.show(); err != nil {
			t.Fatal(err)
		}
		s.close()
		if out.String() != want.String() || s.size != int64(want.Len()) {
			t.Errorf("%s: %q, want %q", tmp, out.String(), want.String())
		}
		if s.open != strings.HasPrefix(errOut.String(), "chronic: cannot keep the output, so it follows: ") {
			t.Errorf("%s: message %q", tmp, errOut.String())
		}
	}
}

// TestEnds checks the statuses that differ from the reference or that a case
// cannot give: a program that a signal ends, one that is not there, and one
// that cannot run.
func TestEnds(t *testing.T) {
	for _, tt := range []struct {
		args        []string
		status      int
		out, errOut string
	}{
		{[]string{"killed"}, 1, "", ""},
		{[]string{"-v", "killed"}, 1, "STDOUT:\n\nSTDERR:\n\nRETVAL: 143\n", ""},
		{[]string{"nosuch"}, 2, "", "chronic: nosuch: No such file or directory\n"},
		{[]string{"./plain"}, 255, "", "chronic: ./plain: Permission denied\n"},
		{[]string{""}, 2, "", "chronic: : No such file or directory\n"},
	} {
		res, out, errOut := moretest.Run(context.Background(), Chronic, moretest.Tree(t, applettest.File{Path: "plain", Data: "x"}), tt.args...)
		if res != applet.Exit(tt.status) || out != tt.out || errOut != tt.errOut {
			t.Errorf("%q: %v, %q, %q, want %d, %q, %q", tt.args, res, out, errOut, tt.status, tt.out, tt.errOut)
		}
	}
	inv := moretest.Tree(t)
	inv.Runner = nil
	if res, _, errOut := moretest.Run(context.Background(), Chronic, inv, "true"); res.Status != 255 || !strings.Contains(errOut, "cannot run a program") {
		t.Errorf("without a runner: %v, %q", res, errOut)
	}
}

// TestCancel checks that chronic ends with its context, and shows nothing.
func TestCancel(t *testing.T) {
	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(&applet.SignalCause{Signal: applet.SIGINT})
	if res, out, _ := moretest.Run(ctx, Chronic, moretest.Tree(t), "wait"); res.Signal != applet.SIGINT || out != "" {
		t.Errorf("%v, %q", res, out)
	}
}
