package which

import (
	"bytes"
	"context"
	"io"
	"io/fs"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of which and compares the answers with GNU
// which.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Which)
}

// TestPath holds what GNU which 2.25 printed for the same tree and PATH,
// in a folder /w, with the home /w.
func TestPath(t *testing.T) {
	mem := vfs.NewMemAs(1000, 1000, nil)
	for _, d := range []string{"w", "w/bin", "w/sub", "w/bin/dir"} {
		if err := mem.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, mode := range map[string]int{"w/bin/x": 0o755, "w/sub/x": 0o755, "w/bin/y": 0o644, "w/sub/z": 0o755, "w/e": 0o755} {
		f, err := vfs.OpenFile(mem, name, vfs.O_WRONLY|vfs.O_CREATE, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.WriteString(f, "#!/bin/sh\n")
		f.Close()
		if err := mem.Chmod(name, fs.FileMode(mode)); err != nil {
			t.Fatal(err)
		}
	}
	ids := &applet.IDs{UID: 1000, EUID: 1000, GID: 1000, EGID: 1000}
	host := applet.Host{Users: &applet.FileUsers{FS: mem, Process: ids}}
	tests := []struct {
		path   string
		args   []string
		want   string
		status int
	}{
		{"bin", []string{"x"}, "/w/bin/x\n", 0},
		{"bin:sub", []string{"-a", "x"}, "/w/bin/x\n/w/sub/x\n", 0},
		{"bin:sub", []string{"y", "z", "dir", "nope"}, "which: no y in (bin:sub)\nwhich: no dir in (bin:sub)\nwhich: no nope in (bin:sub)\n/w/sub/z\n", 3},
		{"./bin", []string{"x"}, "/w/bin/x\n", 0},
		{"./bin", []string{"--show-dot", "x"}, "./bin/x\n", 0},
		{"bin", []string{"--show-dot", "x"}, "/w/bin/x\n", 0},
		{".:bin", []string{"--skip-dot", "x"}, "which: no x in (.:bin)\n", 1},
		{".:bin", []string{"--show-dot", "x", "e"}, "/w/bin/x\n./e\n", 0},
		{"", []string{"x"}, "which: no x in ()\n", 1},
		{"bin:", []string{"e"}, "/w/e\n", 0},
		{"bin::sub", []string{"-a", "e"}, "/w/e\n", 0},
		{"~/bin", []string{"x"}, "/w/bin/x\n", 0},
		{"~/bin", []string{"--show-tilde", "x"}, "~/bin/x\n", 0},
		{"~/bin", []string{"--skip-tilde", "x"}, "which: no x in (~/bin)\n", 1},
		{"bin", []string{"--show-tilde", "sub/x"}, "~/sub/x\n", 0},
		{"bin", []string{"--tty-only", "-a", "x"}, "/w/bin/x\n", 0},
	}
	for _, test := range tests {
		var out bytes.Buffer
		inv := &applet.Invocation{
			Args: append([]string{"which"}, test.args...), Stdin: strings.NewReader(""),
			Stdout: &out, Stderr: &out, FS: mem, Dir: "/w",
			Env:  applet.Environ{"LC_ALL=C", "PATH=" + test.path, "HOME=/w/"},
			Host: host,
		}
		st := Which.Run(context.Background(), inv).Status
		if got := out.String(); got != test.want || st != test.status {
			t.Errorf("PATH=%s %v:\ngot  %q, %d\nwant %q, %d", test.path, test.args, got, st, test.want, test.status)
		}
	}
}

// TestUsage checks the status of a usage error, which GNU which gives
// with its help.
func TestUsage(t *testing.T) {
	for _, args := range [][]string{nil, {"-z"}, {"--foo"}} {
		var out bytes.Buffer
		inv := &applet.Invocation{
			Args: append([]string{"which"}, args...), Stdin: strings.NewReader(""),
			Stdout: &out, Stderr: &out, Env: applet.Environ{"LC_ALL=C"},
		}
		if st := Which.Run(context.Background(), inv).Status; st != statusUsage {
			t.Errorf("%v: status %d, want %d", args, st, statusUsage)
		}
	}
}
