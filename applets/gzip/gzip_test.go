package gzip

import (
	"compress/gzip"
	"io"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of gzip, gunzip, zcat and gzcat and compares the
// answers with GNU gzip.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Gzip)
	applettest.Golden(t, Gunzip)
	applettest.Golden(t, Zcat)
	applettest.Golden(t, Gzcat)
}

// TestRoundTrip checks that GNU gzip decompresses what the applet
// compresses, and the other way, at three levels (D63).
func TestRoundTrip(t *testing.T) {
	for _, level := range []string{"-1", "-6", "-9"} {
		applettest.RoundTrip(t, Gzip, applettest.Codec{
			Compress:      []string{"gzip", "-c", level},
			Decompress:    []string{"gzip", "-dc"},
			RefCompress:   []string{"gzip", "-c", level},
			RefDecompress: []string{"gzip", "-dc"},
		}, applettest.Inputs(300_000))
	}
}

// TestCompress compresses with gzip and reads the result back. The bytes
// of compress/flate differ from those of GNU gzip, so the golden cases
// cannot hold them.
func TestCompress(t *testing.T) {
	for _, tt := range []struct {
		args []string
		name string
		xfl  byte
		out  string
	}{
		{[]string{"gzip", "日本"}, "日本", 0, "日本.gz"},
		{[]string{"gzip", "\xffé"}, "\xffé", 0, "\xffé.gz"},
		{[]string{"gzip", "-k", "a"}, "a", 0, "a.gz"},
		{[]string{"gzip", "-9", "a"}, "a", 2, "a.gz"},
		{[]string{"gzip", "--fast", "-n", "a"}, "", 4, "a.gz"},
		{[]string{"gzip", "-S", ".zz", "a"}, "a", 0, "a.zz"},
		{[]string{"gzip", "-c", "a"}, "a", 0, ""},
	} {
		c := &applettest.Case{Name: "compress", Args: tt.args, Files: []applettest.File{{Path: tt.args[len(tt.args)-1], Data: "hello\nhello\nhello\n", Mode: "640"}}}
		a, err := applettest.Run(Gzip, c)
		if err != nil {
			t.Fatal(err)
		}
		if a.Status != 0 || a.Stderr != "" {
			t.Fatalf("%q: status %d, stderr %q", tt.args, a.Status, a.Stderr)
		}
		data := a.Stdout
		kept := false
		for _, f := range a.Files {
			switch f.Path {
			case tt.out:
				data = f.Data
				if f.Mode != "640" {
					t.Errorf("%q: mode %s", tt.args, f.Mode)
				}
			case tt.args[len(tt.args)-1]:
				kept = true
			}
		}
		if want := tt.out == "" || tt.args[1] == "-k"; kept != want {
			t.Errorf("%q: kept the input %v", tt.args, kept)
		}
		if len(data) < 10 || data[8] != tt.xfl || data[9] != 3 {
			t.Fatalf("%q: header % x", tt.args, data[:min(len(data), 10)])
		}
		zr, err := gzip.NewReader(strings.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(zr)
		if err != nil || string(got) != "hello\nhello\nhello\n" || string(latin1(zr.Name)) != tt.name {
			t.Errorf("%q: %q, name %q, %v", tt.args, got, zr.Name, err)
		}
	}
}

// TestEnvLevel checks the levels that gzip takes from GZIP.
func TestEnvLevel(t *testing.T) {
	tests := []struct {
		gzip string
		want int
	}{
		{"", 6},
		{"-1", 1},
		{"-12", 2},
		{"-21", 1},
		{"-1x", 1},
		{"x-1", 6},
		{"-0", 6},
		{"--fast --best", 9},
		{"--best -1", 1},
		{"-v --bogus", 6},
		{"  -3\t-4  ", 4},
	}
	for _, test := range tests {
		inv := &applet.Invocation{Env: applet.Environ{"GZIP=" + test.gzip}}
		if got := envLevel(inv, 6); got != test.want {
			t.Errorf("GZIP=%q: level %d, want %d", test.gzip, got, test.want)
		}
	}
}

// TestForceSuffix checks that -f compresses a file whose name ends with the
// suffix, as GNU gzip does.
func TestForceSuffix(t *testing.T) {
	a, err := applettest.Run(Gzip, &applettest.Case{Name: "force", Args: []string{"gzip", "-f", "a.gz"}, Files: []applettest.File{{Path: "a.gz", Data: "a\n"}}})
	if err != nil {
		t.Fatal(err)
	}
	if a.Status != 0 || a.Stderr != "" || len(a.Files) != 1 || a.Files[0].Path != "a.gz.gz" {
		t.Errorf("status %d, stderr %q, files %v", a.Status, a.Stderr, a.Files)
	}
}

// TestVersion checks the short name of --version.
func TestVersion(t *testing.T) {
	for _, cmd := range []*applet.Command{Gzip, Gunzip, Zcat} {
		a, err := applettest.Run(cmd, &applettest.Case{Name: "version", Args: []string{cmd.Name, "-V"}})
		if err != nil {
			t.Fatal(err)
		}
		if a.Status != 0 || a.Stderr != "" || !strings.Contains(a.Stdout, "gzip") {
			t.Errorf("%s -V: status %d, output %q, stderr %q", cmd.Name, a.Status, a.Stdout, a.Stderr)
		}
	}
}
