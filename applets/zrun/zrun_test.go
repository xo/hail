package zrun

import (
	"context"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/internal/moreutils/moretest"
	"github.com/xo/hail/applets/lzop"
)

// TestGolden runs the cases of zrun and compares the answers with zrun of
// moreutils.
func TestGolden(t *testing.T) {
	applettest.GoldenRunner(t, Zrun, "zrun", moretest.Runner{})
}

// TestEnds checks the ends that differ from the reference or that a case
// cannot give, and that no temporary file stays.
func TestEnds(t *testing.T) {
	for _, tt := range []struct {
		args   []string
		want   applet.Result
		errOut string
	}{
		{[]string{"killed", "x"}, applet.Exit(255), "zrun: killed terminated abnormally: 15\n"},
		{[]string{"killed", "a.gz"}, applet.Exit(255), "zrun: killed terminated abnormally: 15\n"},
		{[]string{"nosuch", "a.gz"}, applet.Exit(2), "zrun: nosuch: No such file or directory\n"},
		{[]string{"./plain", "a.gz"}, applet.Exit(13), "zrun: ./plain: Permission denied\n"},
		{[]string{"cat", "a.gz", "nosuch.gz"}, applet.Exit(25), "gzip: nosuch.gz: No such file or directory\nzrun: preprocessing for nosuch.gz terminated with code 1\n"},
		{[]string{"cat", "a.gz", "bad.xz"}, applet.Exit(25), "xz: bad.xz: File format not recognized\nzrun: preprocessing for bad.xz terminated with code 1\n"},
	} {
		inv := moretest.Tree(t,
			applettest.File{Path: "a.gz", Data: "\x1f\x8b\x08\x00\x00\x00\x00\x00\x00\x03\x03\x00\x00\x00\x00\x00\x00\x00\x00\x00"},
			applettest.File{Path: "bad.xz", Data: "x"}, applettest.File{Path: "plain", Data: "x"})
		before := moretest.Names(t, inv)
		res, out, errOut := moretest.Run(context.Background(), Zrun, inv, tt.args...)
		if res != tt.want || out != "" || errOut != tt.errOut {
			t.Errorf("%q: %v, %q, %q, want %v, %q", tt.args, res, out, errOut, tt.want, tt.errOut)
		}
		if after := moretest.Names(t, inv); after != before {
			t.Errorf("%q: files after the run: %q", tt.args, after)
		}
	}
}

// TestLzop checks a file of lzop, which the recorder of the cases does not
// have, and the end of the context.
func TestLzop(t *testing.T) {
	var out, errOut strings.Builder
	pack := &applet.Invocation{Args: []string{"lzop", "-c"}, Applet: "lzop", Stdin: strings.NewReader("hello\n"), Stdout: &out, Stderr: &errOut}
	if res := lzop.Lzop.Run(context.Background(), pack); res.Status != 0 {
		t.Fatalf("lzop: %v, %q", res, errOut.String())
	}
	inv := moretest.Tree(t, applettest.File{Path: "a.lzo", Data: out.String()})
	if res, got, errOut := moretest.Run(context.Background(), Zrun, inv, "cat", "a.lzo"); res != applet.Exit(0) || got != "hello\n" || errOut != "" {
		t.Errorf("%v, %q, %q", res, got, errOut)
	}
	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(&applet.SignalCause{Signal: applet.SIGINT})
	if res, _, _ := moretest.Run(ctx, Zrun, moretest.Tree(t), "wait", "x"); res.Signal != applet.SIGINT {
		t.Errorf("the end of the context: %v", res)
	}
}
