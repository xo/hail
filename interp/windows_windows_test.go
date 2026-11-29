//go:build windows && !tinygo

package interp

// These tests run the shell on Windows itself, with the programs of Windows,
// and with those of Git for Windows where it is installed. They run in the
// Windows VM (docs/VMS.md). windows_test.go tests the same rules on every
// system.

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xo/hail/proc"
)

// gitBin is the folder of the programs of Unix in Git for Windows.
const gitBin = `C:\Program Files\Git\usr\bin`

// winRun runs script in a new shell in dir, with the environment of the
// test and PATH, and returns what it printed. The shell has no copy of hail
// to start, so a script of sh never starts the test binary.
func winRun(t *testing.T, dir, path, script string) result {
	t.Helper()
	var stdout, stderr bytes.Buffer
	env := []string{"PATH=" + path, "TMPDIR=" + t.TempDir()}
	for _, name := range []string{"SYSTEMROOT", "COMSPEC", "PATHEXT", "USERPROFILE"} {
		env = append(env, name+"="+os.Getenv(name))
	}
	sh := New(Config{
		Name:   "bash",
		Env:    env,
		Dir:    dir,
		Stdin:  strings.NewReader(""),
		Stdout: &stdout,
		Stderr: &stderr,
		Path:   "hail",
	})
	defer sh.close()
	status := sh.RunString(script)
	return result{stdout: stdout.String(), stderr: stderr.String(), status: status}
}

// systemPath returns the folders of the system for PATH, and the folder of
// Git for Windows when git is true and it is installed.
func systemPath(t *testing.T, git bool) string {
	root := os.Getenv("SYSTEMROOT")
	path := filepath.Join(root, "System32") + ";" + root
	if git {
		if _, err := os.Stat(gitBin); err != nil {
			t.Skip("Git for Windows is not installed")
		}
		path = gitBin + ";" + path
	}
	return path
}

// TestWindowsNative runs programs and batch files of Windows through the
// shell: PATHEXT, a command substitution without the CR of cmd.exe, the
// arguments of a batch file, test -x, /dev/null, and a process
// substitution that cmd.exe reads as a file (D12).
func TestWindowsNative(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "show.bat"), []byte("@echo off\r\necho [%1] [%2]\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("text\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := winRun(t, dir, systemPath(t, false), `
		p=$(type -P cmd); [[ ${p,,} == *'\cmd.exe' ]] && echo found-cmd
		x=$(cmd /c echo hi); echo "[$x]"
		./show.bat "a b" 'x&echo INJECTED'
		show.bat 2>/dev/null || echo "not in PATH: $?"
		test -x show.bat && echo x-bat
		test -x notes.txt || echo no-x-txt
		echo gone > /dev/null; read -r v < /dev/null || echo eof
		cmd /c type <(echo from-procsubst)
		cmd /c "exit 3"; echo "status $?"
	`)
	want := "found-cmd\n[hi]\n[\"a b\"] [\"x&echo INJECTED\"]\r\nnot in PATH: 127\nx-bat\nno-x-txt\neof\nfrom-procsubst\nstatus 3\n"
	if got.stdout != want {
		t.Errorf("stdout = %q\nwant %q\nstderr %q", got.stdout, want, got.stderr)
	}
}

// TestWindowsCRLFFile runs a script file whose lines end with CRLF, as Git
// for Windows reads it.
func TestWindowsCRLFFile(t *testing.T) {
	dir := t.TempDir()
	script := "x=abc\r\nif true; then\r\n  echo \"[$x]\"\r\nfi\r\n"
	if err := os.WriteFile(filepath.Join(dir, "crlf.sh"), []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	got := winRun(t, dir, systemPath(t, false), ". ./crlf.sh\n")
	if got.stdout != "[abc]\n" || got.status != 0 {
		t.Errorf("got %q, status %d, stderr %q", got.stdout, got.status, got.stderr)
	}
}

// TestWindowsKillJob checks that kill of a job of & ends its program and
// the programs that it started, through the job object of the program.
func TestWindowsKillJob(t *testing.T) {
	got := winRun(t, t.TempDir(), systemPath(t, false), `
		cmd /c "ping -n 30 127.0.0.1 >NUL" & pid=$!
		ping -n 2 127.0.0.1 >/dev/null
		kill $pid; wait $pid; echo "status $?"
	`)
	if got.stdout != "status 143\n" {
		t.Errorf("stdout = %q, stderr %q", got.stdout, got.stderr)
	}
	// tasklist names ping.exe while one runs. Every child starts through
	// proc (rule 14 of AGENTS.md).
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	tasklist := filepath.Join(os.Getenv("SYSTEMROOT"), "System32", "tasklist.exe")
	p, err := proc.Start(tasklist, []string{"tasklist", "/FI", "IMAGENAME eq PING.EXE", "/NH"}, &proc.Attr{Env: os.Environ(), Files: []*os.File{nil, w, w}})
	w.Close()
	if err != nil {
		t.Fatal(err)
	}
	out, _ := io.ReadAll(r)
	_, _ = p.Wait()
	if bytes.Contains(bytes.ToUpper(out), []byte("PING.EXE")) {
		t.Errorf("ping.exe still runs: %s", out)
	}
}

// TestWindowsGit runs scripts with a #! line through the programs of Git
// for Windows, and reads how its programs end.
func TestWindowsGit(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"s1":     "#!/bin/sh\necho \"sh $1\"\n",
		"s2":     "#!/usr/bin/env bash\r\necho \"bash $1\"\r\n",
		"s3.sh":  "echo \"no line $1\"\n",
		"tz.txt": "",
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got := winRun(t, dir, systemPath(t, true), `
		./s1 q; ./s2 r; ./s3.sh s
		sh -c 'kill -TERM $$'; echo "term $?"
		sh -c 'exit 4'; echo "exit $?"
		echo a > f.txt; sh -c 'echo b' >> f.txt; echo c >> f.txt
		while read -r l; do printf '%s,' "$l"; done < f.txt; echo
		cat <(echo one) <(echo two)
		echo up | tr a-z A-Z
	`)
	want := "sh q\nbash r\nno line s\nterm 143\nexit 4\na,b,c,\none\ntwo\nUP\n"
	if got.stdout != want {
		t.Errorf("stdout = %q\nwant %q\nstderr %q", got.stdout, want, got.stderr)
	}
}
