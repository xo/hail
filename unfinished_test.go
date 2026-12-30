//go:build !no_applets && !no_applet_sort && (unix || windows) && !tinygo

package main

import (
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/xo/hail/internal/sigdie"
	"github.com/xo/hail/proc"
)

// TestSignalRemovesTemporaryFiles runs sort as a process of its own, through
// the option --applet and through a link, with an input that never ends. A
// signal removes the temporary files, also while sort waits for its input
// (W318).
func TestSignalRemovesTemporaryFiles(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Skipf("finding the test binary: %v", err)
	}
	sig := syscall.SIGTERM
	if runtime.GOOS == "windows" {
		// The test sends Ctrl-Break, which Go gives as SIGINT.
		sig = syscall.SIGINT
	}
	if sigdie.Ignored(sig) {
		t.Skip("the test started with the signal ignored")
	}
	link := filepath.Join(t.TempDir(), "sort")
	if runtime.GOOS == "windows" {
		link += ".exe"
	}
	linkErr := os.Symlink(self, link)
	for _, c := range []struct {
		name, path string
		argv       []string
	}{
		{"option", self, []string{"hail", "--applet=sort"}},
		{"link", link, []string{link}},
	} {
		t.Run(c.name, func(t *testing.T) {
			if c.path == link && linkErr != nil {
				t.Skip(linkErr)
			}
			dir := t.TempDir()
			inR, inW, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer inW.Close()
			p, err := proc.Start(c.path, append(c.argv, "-S", "1k", "-T", "."), &proc.Attr{
				Dir: dir, Env: append(os.Environ(), asHail+"=1"), Files: []*os.File{inR, os.Stdout, os.Stderr}, Setpgid: true,
			})
			_ = inR.Close()
			if err != nil {
				t.Fatal(err)
			}
			ended := make(chan proc.Status, 1)
			go func() {
				st, _ := p.Wait()
				ended <- st
			}()
			go func() { _, _ = io.WriteString(inW, strings.Repeat("a line of text\n", 10000)) }()
			// A run that never makes a file ends at the limit.
			deadline := time.Now().Add(limit)
			for len(names(t, dir)) == 0 && time.Now().Before(deadline) {
				time.Sleep(10 * time.Millisecond)
			}
			if len(names(t, dir)) == 0 {
				t.Error("sort made no temporary file")
			}
			if err := endProcess(p.Pid, sig); err != nil {
				t.Errorf("sending the signal: %v", err)
			}
			select {
			case st := <-ended:
				if st.Signal != sig {
					t.Errorf("sort ended with %v, want the signal %v", st, sig)
				}
			case <-time.After(limit):
				_ = endProcess(p.Pid, syscall.SIGKILL)
				t.Fatal("sort runs on after the signal")
			}
			if left := names(t, dir); len(left) > 0 {
				t.Errorf("the files %q are left", left)
			}
		})
	}
}

// names returns the names in the folder dir.
func names(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}
