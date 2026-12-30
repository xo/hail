//go:build !js && !wasip1

package interp

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/cat"
	"github.com/xo/hail/applets/tee"
	"github.com/xo/hail/vfs"
)

// ttyNamespace is the namespace of the system, where /dev/tty is a [vfs.TTY]
// of two files, as on Windows.
type ttyNamespace struct {
	keys, screen string
}

// Resolve returns the terminal for /dev/tty.
func (n ttyNamespace) Resolve(p string) (fs.FS, string, error) {
	if p == "/dev/tty" {
		return ttyFiles{n}, ".", nil
	}
	return vfs.OS().Resolve(p)
}

// ttyFiles is the file system of the terminal of a ttyNamespace.
type ttyFiles struct {
	n ttyNamespace
}

// Open opens the keys.
func (f ttyFiles) Open(name string) (fs.File, error) {
	return f.OpenFile(name, vfs.O_RDONLY, 0)
}

// OpenFile opens the keys, the screen or both.
func (f ttyFiles) OpenFile(_ string, flag int, _ fs.FileMode) (vfs.File, error) {
	var in, out *os.File
	var err error
	if flag&vfs.O_WRONLY == 0 {
		if in, err = os.Open(f.n.keys); err != nil {
			return nil, err
		}
	}
	if flag&(vfs.O_WRONLY|vfs.O_RDWR) != 0 {
		if out, err = os.OpenFile(f.n.screen, os.O_WRONLY|os.O_APPEND, 0); err != nil {
			return nil, err
		}
	}
	return vfs.NewTTY(in, out), nil
}

// TestTTYRedirection redirects builtins, applets and programs to a terminal
// that has one file for its keys and another for its screen.
func TestTTYRedirection(t *testing.T) {
	applets := map[string]*applet.Command{"cat": cat.Cat, "tee": tee.Tee}
	for _, tt := range []struct {
		name, script, screen string
		// unix is true for a script that runs a program of Unix.
		unix bool
	}{
		{name: "read", script: `read x </dev/tty; echo "<$x>" >/dev/tty`, screen: "<a>\n"},
		{name: "read both", script: `exec 3<>/dev/tty; read x <&3; read y <&3; echo "<$x$y>" >&3`, screen: "<ab>\n"},
		{name: "applet", script: `cat <>/dev/tty >&0`, screen: "a\nb\n"},
		{name: "applet opens", script: `cat /dev/tty | tee /dev/tty >/dev/null`, screen: "a\nb\n"},
		{name: "program", script: `exec 3<>/dev/tty; /bin/cat <&3 >&3 2>&3`, screen: "a\r\nb\r\n", unix: true},
		{name: "program that fails", script: `/bin/cat <>/dev/tty >&0 2>&0 /nonexistent || echo "<$?>" >/dev/tty`, screen: "<1>\n", unix: true},
		{name: "program that reads", script: `/bin/cat </dev/tty >/dev/tty`, screen: "a\r\nb\r\n", unix: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if tt.unix && runtime.GOOS == "windows" {
				t.Skip("the program is one of Unix")
			}
			dir := t.TempDir()
			ns := ttyNamespace{keys: filepath.Join(dir, "keys"), screen: filepath.Join(dir, "screen")}
			if err := os.WriteFile(ns.keys, []byte("a\r\nb\r\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(ns.screen, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			sh := New(Config{
				Name:      "hail",
				Env:       []string{"PATH=", "LC_ALL=C"},
				Dir:       dir,
				Stdin:     strings.NewReader(""),
				Stdout:    &out,
				Stderr:    &out,
				Umask:     0o022,
				Namespace: ns,
				Applets:   func(name string) *applet.Command { return applets[name] },
				AsHail:    true,
			})
			t.Cleanup(sh.close)
			sh.RunString(tt.script)
			data, err := os.ReadFile(ns.screen)
			if err != nil {
				t.Fatal(err)
			}
			got := string(data)
			if tt.name == "program that fails" {
				// The message of the program is that of the system.
				_, got, _ = strings.Cut(got, "\n")
			}
			if got != tt.screen || out.Len() > 0 {
				t.Errorf("the screen shows %q and the output is %q, want %q", got, out.String(), tt.screen)
			}
		})
	}
}
