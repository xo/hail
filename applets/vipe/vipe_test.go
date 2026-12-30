package vipe

import (
	"context"
	"io"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/internal/moreutils"
	"github.com/xo/hail/applets/internal/moreutils/moretest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of vipe and compares the answers with vipe of
// moreutils.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Vipe)
}

// tree returns an invocation with a terminal, an editor of the name edit that
// runs f on the text of its file.
func tree(t *testing.T, f func(inv *applet.Invocation, name, text string) applet.Result) *applet.Invocation {
	t.Helper()
	inv := moretest.Tree(t)
	if err := vfs.Mkdir(inv.FS.(*vfs.Mem), "dev", 0o755); err != nil {
		t.Fatal(err)
	}
	w, err := inv.OpenFile("/dev/tty", vfs.O_WRONLY|vfs.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	w.Close()
	inv.Env = append(inv.Env, "EDITOR=edit -x")
	inv.Runner = moretest.Runner{Extra: applettest.Programs{"edit": &applet.Command{Name: "edit", Run: func(_ context.Context, inv *applet.Invocation) applet.Result {
		if len(inv.Args) != 3 || inv.Args[1] != "-x" {
			t.Errorf("the editor got %q", inv.Args)
			return applet.Exit(1)
		}
		// The editor writes to the terminal, and not into the pipeline.
		if _, err := io.WriteString(inv.Stdout, "screen"); err != nil {
			t.Error(err)
		}
		name := inv.Args[2]
		r, err := inv.Open(name)
		if err != nil {
			t.Error(err)
			return applet.Exit(1)
		}
		text, _ := io.ReadAll(r)
		r.Close()
		return f(inv, name, string(text))
	}}}}
	return inv
}

// write gives the file name the text text.
func write(t *testing.T, inv *applet.Invocation, name, text string) {
	t.Helper()
	w, err := inv.OpenFile(name, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_TRUNC, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	if _, err := io.WriteString(w, text); err != nil {
		t.Fatal(err)
	}
}

// TestEdit checks a run with an editor: what the editor gets, what vipe
// writes, and that the file goes away.
func TestEdit(t *testing.T) {
	for _, tt := range []struct {
		name   string
		args   []string
		suffix string
		edit   func(inv *applet.Invocation, name, text string) applet.Result
		want   applet.Result
		out    string
		errOut string
	}{
		{"no change", nil, "", func(*applet.Invocation, string, string) applet.Result {
			return applet.Exit(0)
		}, applet.Exit(0), "in\n\x00", ""},
		{"a change", []string{"--suffix", "csv"}, ".csv", func(inv *applet.Invocation, name, text string) applet.Result {
			write(t, inv, name, text+"more")
			return applet.Exit(0)
		}, applet.Exit(0), "in\n\x00more", ""},
		{"a new file", []string{"-suf=.md"}, ".md", func(inv *applet.Invocation, name, _ string) applet.Result {
			if err := moreutils.Remove(inv, name); err != nil {
				t.Error(err)
			}
			write(t, inv, name, "new")
			return applet.Exit(0)
		}, applet.Exit(0), "new", ""},
		{"an editor that fails", nil, "", func(inv *applet.Invocation, name, _ string) applet.Result {
			write(t, inv, name, "lost")
			return applet.Exit(3)
		}, applet.Exit(2), "", "edit -x exited nonzero, aborting\n"},
		{"an editor that a signal ends", nil, "", func(*applet.Invocation, string, string) applet.Result {
			return applet.Killed(applet.SIGHUP)
		}, applet.Exit(2), "", "edit -x exited nonzero, aborting\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var name string
			inv := tree(t, func(inv *applet.Invocation, n, text string) applet.Result {
				if name = n; text != "in\n\x00" {
					t.Errorf("the editor got the text %q", text)
				}
				if fi, err := inv.Stat(n); err != nil || fi.Mode().Perm() != 0o600 {
					t.Errorf("the file has the mode %v, %v", fi.Mode(), err)
				}
				return tt.edit(inv, n, text)
			})
			inv.Stdin = strings.NewReader("in\n\x00")
			res, out, errOut := moretest.Run(context.Background(), Vipe, inv, tt.args...)
			if res != tt.want || out != tt.out || errOut != tt.errOut {
				t.Errorf("%v, %q, %q, want %v, %q, %q", res, out, errOut, tt.want, tt.out, tt.errOut)
			}
			if !strings.HasPrefix(name, "/w/tmp/") || !strings.HasSuffix(name, tt.suffix) {
				t.Errorf("the name of the file is %q", name)
			}
			if n := moretest.Names(t, inv); n != "" {
				t.Errorf("files that stay: %s", n)
			}
		})
	}
}

// TestFailures checks the ends before and after the editor.
func TestFailures(t *testing.T) {
	inv := moretest.Tree(t)
	// The rest of the message is the error of the system for its terminal.
	if res, out, errOut := moretest.Run(context.Background(), Vipe, inv); res != applet.Exit(6) || out != "" || !strings.HasPrefix(errOut, "vipe: no terminal for the editor: ") {
		t.Errorf("without a terminal: %v, %q, %q", res, out, errOut)
	}
	if n := moretest.Names(t, inv); n != "" {
		t.Errorf("files that stay: %s", n)
	}
	if res, _, errOut := moretest.Run(context.Background(), Vipe, moretest.Tree(t), "--suffix=a/b"); res != applet.Exit(2) || errOut == "" {
		t.Errorf("a suffix with a slash: %v, %q", res, errOut)
	}
	inv = tree(t, func(inv *applet.Invocation, name, _ string) applet.Result {
		if err := moreutils.Remove(inv, name); err != nil {
			t.Error(err)
		}
		return applet.Exit(0)
	})
	if res, _, errOut := moretest.Run(context.Background(), Vipe, inv); res != applet.Exit(2) || !strings.HasSuffix(errOut, ": No such file or directory\n") {
		t.Errorf("an editor that removes the file: %v, %q", res, errOut)
	}
}
