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
	"github.com/xo/hail/vfs"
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
	for _, name := range []string{"SYSTEMROOT", "COMSPEC", "PATHEXT", "USERPROFILE", "TMP", "TEMP"} {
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
// substitution that a program of Windows reads as a file (D12).
//
// hail converts the arguments of a program of Windows as Git Bash does
// (D36), so cmd /c gives cmd.exe C:/, and the test writes cmd //c, as a
// script for Git Bash does. The file of a process substitution reaches a
// program as C:/..., which sort.exe opens. The type of cmd.exe reads the
// "/" in it as the start of an option and fails, as it does for the same
// path in Git Bash.
func TestWindowsNative(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "show.bat"), []byte("@echo off\r\necho [%1] [%2]\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("text\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := winRun(t, dir, systemPath(t, false), `
		p=$(type -P cmd); [[ ${p,,} == /c/*/system32/cmd ]] && echo found-cmd
		x=$(cmd //c echo hi); echo "[$x]"
		./show.bat "a b" 'x&echo INJECTED'
		show.bat 2>/dev/null || echo "not in PATH: $?"
		test -x show.bat && echo x-bat
		test -x notes.txt || echo no-x-txt
		echo gone > /dev/null; read -r v < /dev/null || echo eof
		sort <(echo from-procsubst)
		cmd //c "exit 3"; echo "status $?"
		"$SYSTEMROOT/System32/cmd.exe" //c echo slash
	`)
	want := "found-cmd\n[hi]\n[\"a b\"] [\"x&echo INJECTED\"]\r\nnot in PATH: 127\nx-bat\nno-x-txt\neof\nfrom-procsubst\r\nstatus 3\nslash\r\n"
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
		cmd //c "ping -n 30 127.0.0.1 >NUL" & pid=$!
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

// TestWindowsMSYS checks the paths of the shell on Windows against what Git
// Bash 5.3.15 in hail-win11 did on 2026-11-29 (D36): $PWD, pwd -W, ~,
// PATH, cd with each form of a path, the file of a process substitution,
// the mount of /tmp, a program without .exe, and the arguments and the
// environment of a program of Windows. The root "/" is C:\hail (W118), which
// the test needs, as CI makes it.
func TestWindowsMSYS(t *testing.T) {
	dir := t.TempDir()
	shellDir := vfs.HostMSYS().Shell(dir)
	temp := strings.TrimRight(filepath.ToSlash(os.TempDir()), "/")
	sys := vfs.HostMSYS().Shell(filepath.Join(os.Getenv("SYSTEMROOT"), "System32"))
	got := winRun(t, dir, systemPath(t, false), `
		echo "$PWD"; pwd -W
		case ~ in /c/*) echo home-shell;; *) echo "home $HOME";; esac
		case $PATH in *';'*) echo "semicolon $PATH";; /c/*:/c/*) echo colon-list;; esac
		cd /c/Windows/System32 && pwd; cd 'C:\Windows' && pwd; cd c:/Windows/System32 && pwd
		[ -d /c ] && echo d-c; [ -f 'C:\Windows\System32\cmd.exe' ] && echo f-bs; [ -f C:/Windows/System32/cmd.exe ] && echo f-fs
		cd /; pwd -W
		f=$(echo <(true)); case $f in /tmp/*/hail-procsubst.*) echo procsub-shell-form;; *) echo "procsub $f";; esac
		case $TMPDIR in /tmp/*) echo tmpdir-mounted;; *) echo "TMPDIR $TMPDIR";; esac
		cd /tmp && pwd && pwd -W
		cmd //c echo /tmp/x
		type -P cmd cmd.exe CMD; command -v cmd; hash -r; cmd //c exit 0; hash -t cmd; CMD //c echo upper
		cmd //c echo /c/x x=/c/y //c /c/a:/c/b
		MSYS_NO_PATHCONV=1 cmd /c echo /c/x
		MSYS2_ARG_CONV_EXCL=/c cmd //c echo /c/x /d/y
		FOO=/c/x cmd //c 'echo %FOO%'
	`)
	want := strings.Join([]string{
		shellDir, filepath.ToSlash(dir),
		"home-shell",
		"colon-list",
		"/c/Windows/System32", "/c/Windows", "/c/Windows/System32",
		"d-c", "f-bs", "f-fs",
		"C:/hail",
		"procsub-shell-form",
		"tmpdir-mounted",
		"/tmp", temp,
		temp + "/x",
		sys + "/cmd", sys + "/cmd.exe", sys + "/CMD", sys + "/cmd", sys + "/cmd", "upper",
		`C:/x x=C:/y /c C:\a;C:\b`,
		"/c/x",
		"/c/x D:/y",
		"C:/x",
	}, "\n") + "\n"
	if strings.ReplaceAll(got.stdout, "\r", "") != want {
		t.Errorf("stdout = %q\nwant %q\nstderr %q", got.stdout, want, got.stderr)
	}
}

// TestWindowsMSYSProgram checks that a program of Git for Windows gets the
// paths of the shell as they are, as Git Bash gives them, and that hail
// finds which programs link the runtime of MSYS2.
func TestWindowsMSYSProgram(t *testing.T) {
	got := winRun(t, t.TempDir(), systemPath(t, true), `
		printf '%s\n' /c/x x=/c/y
		ls -d /c/Windows
	`)
	if want := "/c/x\nx=/c/y\n/c/Windows\n"; got.stdout != want {
		t.Errorf("stdout = %q, want %q, stderr %q", got.stdout, want, got.stderr)
	}
	sh := New(Config{Name: "bash", Dir: t.TempDir(), Stdin: strings.NewReader(""), Stdout: io.Discard, Stderr: io.Discard})
	defer sh.close()
	for path, want := range map[string]bool{
		gitBin + `\ls.exe`: true,
		filepath.Join(os.Getenv("SYSTEMROOT"), "System32", "cmd.exe"): false,
		gitBin + `\nothing.exe`: false,
	} {
		if got := sh.isMSYSProgram(path); got != want {
			t.Errorf("isMSYSProgram(%q) = %v, want %v", path, got, want)
		}
	}
}
