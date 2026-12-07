package mktemp

import (
	"bytes"
	"context"
	"regexp"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of mktemp and compares the answers with GNU
// mktemp.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Mktemp)
}

func TestNames(t *testing.T) {
	tests := []struct {
		args []string
		env  []string
		// name matches the name that mktemp shows.
		name string
		// dir is true when mktemp makes a directory, and dry when it makes
		// nothing.
		dir, dry bool
	}{
		{args: []string{"mktemp"}, name: `^/tmp/tmp\.[A-Za-z0-9]{10}$`},
		{args: []string{"mktemp"}, env: []string{"TMPDIR=/w/d"}, name: `^/w/d/tmp\.[A-Za-z0-9]{10}$`},
		{args: []string{"mktemp", "fooXXX"}, name: `^foo[A-Za-z0-9]{3}$`},
		{args: []string{"mktemp", "XXXy"}, name: `^[A-Za-z0-9]{3}y$`},
		{args: []string{"mktemp", "--suffix=.c", "aXXXX"}, name: `^a[A-Za-z0-9]{4}\.c$`},
		{args: []string{"mktemp", "-d", "dXXX"}, name: `^d[A-Za-z0-9]{3}$`, dir: true},
		{args: []string{"mktemp", "-u", "uXXX"}, name: `^u[A-Za-z0-9]{3}$`, dry: true},
		{args: []string{"mktemp", "-p", "d", "pXXX"}, name: `^d/p[A-Za-z0-9]{3}$`},
		{args: []string{"mktemp", "-p", "d/", "pXXX"}, name: `^d/p[A-Za-z0-9]{3}$`},
		{args: []string{"mktemp", "-t", "tXXX"}, env: []string{"TMPDIR=/w/d"}, name: `^/w/d/t[A-Za-z0-9]{3}$`},
		{args: []string{"mktemp", "-t", "-p", "d", "tXXX"}, name: `^d/t[A-Za-z0-9]{3}$`},
		{args: []string{"mktemp", "--tmpdir", "tXXX"}, name: `^/tmp/t[A-Za-z0-9]{3}$`},
	}
	for _, test := range tests {
		mem := vfs.NewMem()
		for _, d := range []string{"w", "w/d", "tmp"} {
			if err := mem.Mkdir(d, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		var stdout, stderr bytes.Buffer
		inv := &applet.Invocation{
			Args:   test.args,
			Stdout: &stdout,
			Stderr: &stderr,
			FS:     mem,
			Dir:    "/w",
			Env:    applet.Environ(test.env),
			Umask:  0o022,
			Applet: "mktemp",
		}
		res := Mktemp.Run(context.Background(), inv)
		name := strings.TrimSuffix(stdout.String(), "\n")
		if res.Status != 0 || !regexp.MustCompile(test.name).MatchString(name) {
			t.Errorf("%q: %d %q %q, want a match of %s", test.args, res.Status, name, stderr.String(), test.name)
			continue
		}
		info, err := inv.Lstat(name)
		switch {
		case test.dry:
			if err == nil {
				t.Errorf("%q: %s exists", test.args, name)
			}
		case err != nil:
			t.Errorf("%q: %v", test.args, err)
		case test.dir && (!info.IsDir() || info.Mode().Perm() != 0o700):
			t.Errorf("%q: mode %v, want a directory with 0700", test.args, info.Mode())
		case !test.dir && (!info.Mode().IsRegular() || info.Mode().Perm() != 0o600):
			t.Errorf("%q: mode %v, want a file with 0600", test.args, info.Mode())
		}
	}
}
