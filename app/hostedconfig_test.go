package app

import (
	"bytes"
	"io/fs"
	"strings"
	"testing"

	"github.com/xo/hail/console"
	"github.com/xo/hail/env"
	"github.com/xo/hail/vfs"
)

// TestHostedConfig checks that a page writes the config.yaml of its user,
// with z turned on, and that its shell reads the file through the files of
// the page (W143).
func TestHostedConfig(t *testing.T) {
	h := startHosted(t)
	at := h.waitFor(0, "$ ")
	h.c.Input([]byte("shopt -q hailz && echo hailz-on; type -t z\r"))
	at = h.waitFor(at, "hailz-on\r\nbuiltin\r\n")
	at = h.waitFor(at, "$ ")
	// The prompt records each directory, and z finds it.
	h.c.Input([]byte("cd /tmp\r"))
	at = h.waitFor(at, "$ ")
	h.c.Input([]byte("cd\r"))
	at = h.waitFor(at, "$ ")
	h.c.Input([]byte("z tm; pwd\r"))
	at = h.waitFor(at, "/tmp\r\n")
	h.waitFor(at, "$ ")
	h.c.Input([]byte("exit\r"))
	h.wait()
	file := pageConfigDir + "/" + env.FileName
	root := h.files.As(0, 0, nil)
	for _, f := range []struct {
		path string
		mode fs.FileMode
	}{
		{pageConfigDir, fs.ModeDir | 0o700},
		{file, 0o600},
	} {
		// The files of the page are read as root, because the directory is
		// for the user of the page alone.
		fsys, name, err := root.Resolve(f.path)
		if err != nil {
			t.Fatal(err)
		}
		info, err := fs.Stat(fsys, name)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode() != f.mode {
			t.Errorf("%s has the mode %v, want %v", f.path, info.Mode(), f.mode)
		}
		if st, ok := vfs.StatOf(info); !ok || st.UID != pageIDs.UID {
			t.Errorf("owner of %s = %+v, want %d", f.path, st, pageIDs.UID)
		}
	}
	fsys, name, err := root.Resolve(file)
	if err != nil {
		t.Fatal(err)
	}
	data, err := fs.ReadFile(fsys, name)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(data, []byte("\nz: true\n")) || bytes.Contains(data, []byte("#z:")) {
		t.Errorf("%s does not turn on z:\n%s", file, data)
	}
	if got, want := len(data), len(env.DefaultConfig())-2; got != want {
		t.Errorf("%s holds %d bytes, want the default file with z on, %d bytes", file, got, want)
	}
}

// TestHostedConfigOwn checks that a page that gives its own config.yaml
// keeps it, and that its shell reads it.
func TestHostedConfigOwn(t *testing.T) {
	skipHostedOnWindows(t)
	files := vfs.NewMem()
	if err := writePageFile(files, pageConfigDir+"/"+env.FileName, []byte("z: false\nprompt: 'own> '\n")); err != nil {
		t.Fatal(err)
	}
	h := &hosted{t: t, scr: new(hostedScreen), files: files, status: make(chan int, 1)}
	h.c = console.New(h.scr, 80, 24)
	cfg := hostConfig{
		Env:     []string{"HOME=/home/user", "TERM=xterm-256color"},
		Files:   files,
		Console: h.c,
	}
	go func() { h.status <- runHosted(cfg) }()
	t.Cleanup(h.c.Close)
	at := h.waitFor(0, "own> ")
	h.c.Input([]byte("shopt -q hailz || echo hailz-off\r"))
	h.waitFor(at, "hailz-off\r\n")
	h.c.Input([]byte("exit\r"))
	h.wait()
	if s := h.scr.String(); strings.Contains(s, "config") {
		t.Errorf("the shell warned: %q", s)
	}
}
