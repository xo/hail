package xz

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of xz, lzma, xzcat and unxz, and compares the
// answers with xz of XZ Utils 5.8.5.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Xz)
	applettest.Golden(t, Lzma)
	applettest.Golden(t, Xzcat)
	applettest.Golden(t, Unxz)
}

// TestRoundTrip checks that xz 5.8.5 decompresses what the applets
// compress, and the other way, in the formats .xz, .lzma and raw (D63).
func TestRoundTrip(t *testing.T) {
	for _, c := range []applettest.Codec{{
		Compress:      []string{"xz", "-c", "-0"},
		Decompress:    []string{"xz", "-dc"},
		RefCompress:   []string{"xz", "-c", "-0"},
		RefDecompress: []string{"xz", "-dc"},
	}, {
		Compress:      []string{"xz", "-c", "-6", "-T0", "-C", "sha256", "--block-size=100000"},
		Decompress:    []string{"xz", "-dc"},
		RefCompress:   []string{"xz", "-c", "-6", "-T0", "-C", "sha256", "--block-size=100000"},
		RefDecompress: []string{"xz", "-dc"},
	}, {
		Compress:      []string{"lzma", "-c", "-9"},
		Decompress:    []string{"lzma", "-dc"},
		RefCompress:   []string{"xz", "--format=lzma", "-c", "-9"},
		RefDecompress: []string{"xz", "--format=lzma", "-dc"},
	}, {
		Compress:      []string{"xz", "--format=raw", "-qc", "-1"},
		Decompress:    []string{"xz", "--format=raw", "-qdc", "-1"},
		RefCompress:   []string{"xz", "--format=raw", "-qc", "-1"},
		RefDecompress: []string{"xz", "--format=raw", "-qdc", "-1"},
	}} {
		cmd := Xz
		if c.Compress[0] == "lzma" {
			cmd = Lzma
		}
		applettest.RoundTrip(t, cmd, c, applettest.Inputs(300_000))
	}
}

// TestList checks that --list reads the blocks and the streams that the
// applet writes, without xz.
func TestList(t *testing.T) {
	fsys := vfs.NewMem()
	data := bytes.Repeat([]byte("the data of the test\n"), 10_000)
	run := func(stdin []byte, args ...string) ([]byte, string, int) {
		t.Helper()
		var out, errOut bytes.Buffer
		inv := &applet.Invocation{
			Args: append([]string{"xz"}, args...), Stdin: bytes.NewReader(stdin), Stdout: &out, Stderr: &errOut,
			FS: fsys, Dir: "/", Env: applet.Environ{"LC_ALL=C"},
		}
		res := Xz.Run(context.Background(), inv)
		return out.Bytes(), errOut.String(), res.Status
	}
	a, _, _ := run(data, "-c", "--block-size=60000", "-C", "crc32")
	b, _, _ := run(nil, "-c", "-C", "none")
	for name, b := range map[string][]byte{"a.xz": a, "b.xz": b, "ab.xz": append(append(append([]byte{}, a...), 0, 0, 0, 0), b...)} {
		f, err := fsys.OpenFile(name, vfs.O_WRONLY|vfs.O_CREATE, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write(b); err != nil {
			t.Fatal(err)
		}
		_ = f.Close()
	}
	out, errOut, status := run(nil, "-l", "--robot", "-v", "ab.xz")
	want := []string{
		"name\tab.xz",
		fmt.Sprintf("file\t2\t4\t%d\t%d\t", len(a)+4+len(b), len(data)),
		fmt.Sprintf("stream\t1\t4\t0\t0\t%d\t%d\t", len(a), len(data)),
		fmt.Sprintf("stream\t2\t0\t%d\t%d\t%d\t0\t---\tNone\t0", len(a)+4, len(data), len(b)),
		"block\t1\t1\t1\t12\t0\t",
		"block\t1\t4\t4\t",
		"totals\t2\t4\t",
	}
	got := string(out)
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Errorf("--list --robot -v: %q does not hold %q", got, w)
		}
	}
	if errOut != "" || status != 0 {
		t.Errorf("--list --robot -v: got %q, %d", errOut, status)
	}
	for _, name := range []string{"a.xz", "ab.xz"} {
		out, errOut, status := run(nil, "-dc", name)
		if !bytes.Equal(out, data) || errOut != "" || status != 0 {
			t.Errorf("-dc %s: got %d bytes, %q, %d", name, len(out), errOut, status)
		}
	}
}

// TestUnsupported checks the messages of what the applets do not do.
func TestUnsupported(t *testing.T) {
	for _, test := range []struct {
		args []string
		err  string
	}{
		{[]string{"xzcat", "-z", "--format=lzip"}, "xzcat: Compression of lzip files (.lz) is not supported\n"},
		{[]string{"unxz", "--format=raw", "a"}, "unxz: With --format=raw, --suffix=.SUF is required unless writing to stdout\n"},
		{[]string{"xzcat", "-z", "--format=raw", "--lzma2=dict=1MiB"}, "xzcat: A chain of filters with --format=raw is not supported by this applet\n"},
		{[]string{"xzcat", "-lvv", "a"}, "xzcat: --list with -vv is not supported by this applet\n"},
		{[]string{"xzcat", "--info-memory"}, "xzcat: --info-memory is not supported by this applet\n"},
		{[]string{"xzcat", "--filters-help"}, "xzcat: --filters-help is not supported by this applet\n"},
		{[]string{"xzcat", "-qq", "-z", "--format=lzip"}, ""},
	} {
		var out, errOut bytes.Buffer
		inv := &applet.Invocation{
			Args: test.args, Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errOut,
			FS: vfs.NewMem(), Dir: "/", Env: applet.Environ{"LC_ALL=C"},
		}
		res := Xzcat.Run(context.Background(), inv)
		if out.String() != "" || errOut.String() != test.err || res.Status != 1 {
			t.Errorf("%q: got %q, %q, %d; want \"\", %q, 1", test.args, out.String(), errOut.String(), res.Status, test.err)
		}
	}
}

// TestHelp checks that -h and -H write the help, and -V the version.
func TestHelp(t *testing.T) {
	for _, args := range [][]string{{"xzcat", "-h"}, {"xzcat", "-H"}, {"xzcat", "--long-help"}, {"xzcat", "-V"}} {
		var out, errOut bytes.Buffer
		inv := &applet.Invocation{
			Args: args, Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errOut,
			FS: vfs.NewMem(), Dir: "/", Env: applet.Environ{"LC_ALL=C"}, Applet: "xzcat", Direct: true,
		}
		res := Xzcat.Run(context.Background(), inv)
		want := "xzcat compress or decompress .xz and .lzma files, and decompress .lz files\n\nUsage:\n  xzcat [OPTION]... [FILE]...\n"
		if args[1] == "-V" {
			want = "xz (XZ Utils) 5.8.5\n"
		}
		if !strings.HasPrefix(out.String(), want) || errOut.String() != "" || res.Status != 0 {
			t.Errorf("%q: got %q, %q, %d", args, out.String(), errOut.String(), res.Status)
		}
	}
}

// TestNumeric checks --list in a locale with a comma as the decimal sign and a
// point between the thousands. --robot keeps the point.
func TestNumeric(t *testing.T) {
	fsys := vfs.NewMem()
	applettest.CommaLocale(t, fsys)
	run := func(stdin []byte, args ...string) string {
		t.Helper()
		var out, errOut bytes.Buffer
		inv := &applet.Invocation{
			Args: append([]string{"xz"}, args...), Stdin: bytes.NewReader(stdin), Stdout: &out, Stderr: &errOut,
			FS: fsys, Dir: "/", Env: applettest.NumericEnv(fsys),
		}
		if res := Xz.Run(context.Background(), inv); res.Status != 0 || errOut.Len() > 0 {
			t.Fatalf("%q: got status %d, %q", args, res.Status, errOut.String())
		}
		return out.String()
	}
	packed := run(bytes.Repeat([]byte("the data of the test\n"), 10_000), "-c", "-0", "-C", "none", "--block-size=200")
	f, err := fsys.OpenFile("a.xz", vfs.O_WRONLY|vfs.O_CREATE, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write([]byte(packed)); err != nil {
		t.Fatal(err)
	}
	f.Close()
	text := run(nil, "-l", "a.xz")
	for _, want := range []string{" 1.050 ", ",1 KiB "} {
		if !strings.Contains(text, want) {
			t.Errorf("-l: got %q without %q", text, want)
		}
	}
	if robot := run(nil, "-l", "--robot", "a.xz"); strings.Contains(robot, ",") || !strings.Contains(robot, "\t1050\t") {
		t.Errorf("-l --robot: got %q", robot)
	}
}
