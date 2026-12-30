package interp

// These tests run the rules of Windows (windows.go) on every system, through
// a shell whose family.win is set. The tests that need Windows itself are in
// windows_windows_test.go.

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/xo/hail/vfs"
)

// winShell returns a shell that follows the rules of Windows, in dir, with
// the environment env, and its output.
func winShell(t *testing.T, dir string, env []string) (*Shell, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	saved := hostWindows
	hostWindows = true
	defer func() { hostWindows = saved }()
	var stdout, stderr bytes.Buffer
	sh := New(Config{
		Name:   "bash",
		Env:    env,
		Dir:    dir,
		Stdin:  strings.NewReader(""),
		Stdout: &stdout,
		Stderr: &stderr,
		Umask:  0o022,
		Path:   "/bin/hail",
		Self:   "/bin/hail",
	})
	t.Cleanup(sh.close)
	return sh, &stdout, &stderr
}

// writeFiles writes each file of files under dir.
func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// TestWinEnvironment checks that Path becomes PATH, as a list of the shell
// joined by ":" (D36), and that a variable whose name no shell variable
// holds still reaches a child.
func TestWinEnvironment(t *testing.T) {
	sh, _, _ := winShell(t, t.TempDir(), []string{"Path=/a;/b", "ProgramFiles(x86)=/pf", "PATHEXT=.EXE", `SystemRoot=C:\WINDOWS`})
	if v, ok := sh.vars.get("SYSTEMROOT"); !ok || v != `C:\WINDOWS` {
		t.Errorf("SYSTEMROOT = %q, %v", v, ok)
	}
	if v, ok := sh.vars.get("PATH"); !ok || v != "/a:/b" {
		t.Errorf("PATH = %q, %v", v, ok)
	}
	if _, ok := sh.vars.get("Path"); ok {
		t.Error("Path is still a variable of its own")
	}
	if env := sh.environ(); !slices.Contains(env, "ProgramFiles(x86)=/pf") {
		t.Errorf("the environment of a child has no ProgramFiles(x86): %q", env)
	}
	if got := sh.splitPath("/a::/b"); !slices.Equal(got, []string{"/a", ".", "/b"}) {
		t.Errorf("splitPath = %q", got)
	}
}

// TestWinLookup checks that a command is found by its extension from
// PATHEXT, and that test -x decides by the extension and by the first
// bytes of the file.
func TestWinLookup(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	writeFiles(t, dir, map[string]string{
		"a/tool.exe":   "MZ...",
		"a/plain":      "echo plain\n",
		"b/script":     "#!/bin/sh\necho script\n",
		"b/run.bat":    "@echo off\n",
		"b/notes.txt":  "text\n",
		"b/image":      "MZ...",
		"b/tool.exe":   "MZ...",
		"b/upper.CMD":  "@echo off\n",
		"b/lower.vbs ": "x",
	})
	sh, stdout, stderr := winShell(t, dir, []string{"PATH=" + a + ";" + b, "PATHEXT=.COM;.EXE;.BAT;.CMD"})
	sh.RunString(`
		type -P tool script run notes.txt image
		command -v run.bat
		for f in a/tool.exe a/plain b/script b/run.bat b/notes.txt b/image b/upper.CMD a; do
			test -x "$f" && echo "x $f" || echo "no $f"
		done
	`)
	// The shell joins a directory of PATH and a name with "/", and shows
	// a path of Windows as Git Bash does, without .exe (D36).
	a, b = sh.fam.msys.Shell(a)+"/", sh.fam.msys.Shell(b)+"/"
	want := strings.Join([]string{
		// type -P gives a file that cannot run when no file can, as bash.
		a + "tool", b + "script", b + "run.bat", b + "notes.txt", b + "image", b + "run.bat",
		"x a/tool.exe", "no a/plain", "x b/script", "x b/run.bat", "no b/notes.txt",
		"x b/image", "x b/upper.CMD", "x a",
	}, "\n") + "\n"
	if stdout.String() != want {
		t.Errorf("stdout = %q\nwant %q\nstderr %q", stdout.String(), want, stderr.String())
	}
}

// TestWinExecutable checks the rule of Cygwin for a file that can run.
func TestWinExecutable(t *testing.T) {
	exts := []string{".EXE", ".BAT"}
	for _, tt := range []struct {
		name string
		head string
		want bool
	}{
		{`C:\x\prog.exe`, "", true},
		{`prog.EXE`, "", true},
		{`run.bat`, "", true},
		{`script`, "#!/bin/sh", true},
		{`image`, "MZ\x90", true},
		{`notes.txt`, "text", false},
		{`dir.exe\file`, "", false},
		{`noext`, "", false},
	} {
		if got := vfs.WinExecutable(tt.name, []byte(tt.head), exts); got != tt.want {
			t.Errorf("%q %q: got %v, want %v", tt.name, tt.head, got, tt.want)
		}
	}
}

// TestShebang checks how the #! line reads.
func TestShebang(t *testing.T) {
	for _, tt := range []struct {
		data   string
		win    bool
		interp string
		arg    string
		ok     bool
	}{
		{"#!/bin/sh\necho", false, "/bin/sh", "", true},
		{"#! /usr/bin/env python3 -u\n", false, "/usr/bin/env", "python3 -u", true},
		{"#!/bin/bash\r\n", true, "/bin/bash", "", true},
		{"#!/bin/bash\r\n", false, "/bin/bash\r", "", true},
		{"#!/bin/sh\t-e  \n", false, "/bin/sh", "-e", true},
		{"#!\n", false, "", "", false},
		{"echo\n", false, "", "", false},
	} {
		interp, arg, ok := vfs.Shebang([]byte(tt.data), tt.win)
		if interp != tt.interp || arg != tt.arg || ok != tt.ok {
			t.Errorf("%q: got %q %q %v, want %q %q %v", tt.data, interp, arg, ok, tt.interp, tt.arg, tt.ok)
		}
	}
}

// TestWinCommand checks which program runs a file on Windows, and with which
// arguments.
func TestWinCommand(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	writeFiles(t, dir, map[string]string{
		"bin/python3.exe": "MZ",
		"bin/perl.exe":    "MZ",
		"env.py":          "#!/usr/bin/env python3 -u\nprint(1)\n",
		"envs.py":         "#!/usr/bin/env -S perl -w\n",
		"abs.pl":          "#!/usr/bin/perl -T\r\n",
		"sh.sh":           "#!/bin/sh\necho\n",
		"bash.sh":         "#!/bin/bash\r\necho\r\n",
		"zsh.sh":          "#!/bin/zsh\necho\n",
		"plain.sh":        "echo\n",
		"prog":            "MZ\x90",
		"run.bat":         "@echo off\n",
	})
	sh, _, _ := winShell(t, dir, []string{"PATH=" + bin, "PATHEXT=.EXE;.BAT"})
	python, perl := sh.fam.msys.Shell(bin)+"/python3.exe", sh.fam.msys.Shell(bin)+"/perl.exe"
	for _, tt := range []struct {
		file string
		path string
		argv []string
		err  error
	}{
		{"env.py", python, []string{"python3", "-u", "env.py", "a"}, nil},
		{"envs.py", perl, []string{"perl", "-w", "envs.py", "a"}, nil},
		{"abs.pl", perl, []string{"perl", "-T", "abs.pl", "a"}, nil},
		{"sh.sh", "/bin/hail", []string{"sh", "sh.sh", "a"}, nil},
		{"bash.sh", "/bin/hail", []string{"bash", "bash.sh", "a"}, nil},
		{"zsh.sh", "", nil, syscall.ENOENT},
		{"plain.sh", "", nil, syscall.ENOEXEC},
		{"prog", "prog", []string{"prog", "a"}, nil},
		{"run.bat", "run.bat", []string{"run.bat", "a"}, nil},
	} {
		path, argv, err := sh.winCommand(tt.file, []string{tt.file, "a"})
		if tt.err != nil {
			if !errors.Is(err, tt.err) {
				t.Errorf("%s: got %v, want %v", tt.file, err, tt.err)
			}
			continue
		}
		if err != nil || path != tt.path || !slices.Equal(argv, tt.argv) {
			t.Errorf("%s: got %q %q %v, want %q %q", tt.file, path, argv, err, tt.path, tt.argv)
		}
	}
}

// TestCRReader checks that a CR before a new line is dropped, one byte at
// a time, and that the reader reads no byte past a new line.
func TestCRReader(t *testing.T) {
	for in, want := range map[string]string{
		"a\r\nb\r\n":   "a\nb\n",
		"a\rb\r\n":     "a\rb\n",
		"a\r\r\n":      "a\r\n",
		"end\r":        "end\r",
		"\r\n\r\n":     "\n\n",
		"no cr at all": "no cr at all",
	} {
		got, err := io.ReadAll(&crReader{r: strings.NewReader(in)})
		if err != nil || string(got) != want {
			t.Errorf("%q: got %q, %v, want %q", in, got, err, want)
		}
	}
	src := strings.NewReader("line\r\nrest")
	r := &crReader{r: src}
	buf := make([]byte, 16)
	var line []byte
	for !bytes.HasSuffix(line, []byte("\n")) {
		n, err := r.Read(buf)
		if err != nil || n != 1 {
			t.Fatalf("read %d, %v", n, err)
		}
		line = append(line, buf[0])
	}
	if rest, _ := io.ReadAll(src); string(line) != "line\n" || string(rest) != "rest" {
		t.Errorf("got %q, then %q in the input", line, rest)
	}
}

// TestWinCRLFScript checks that a script with CRLF runs as bash on Windows
// runs it, and that read keeps a CR, as there.
func TestWinCRLFScript(t *testing.T) {
	sh, stdout, stderr := winShell(t, t.TempDir(), nil)
	script := "x=abc\r\necho \"[$x]\" ${#x}\r\nif true; then\r\n  echo in\r\nfi\r\nf() {\r\n  echo func\r\n}\r\nf\r\n" +
		"echo q\"a\r\nb\"q\r\nread -r v <<< $'v\\r'\r\necho ${#v}\r\n"
	if status := sh.RunString(script); status != 0 {
		t.Errorf("status %d, stderr %q", status, stderr.String())
	}
	if want := "[abc] 3\nin\nfunc\nqa\nbq\n2\n"; stdout.String() != want {
		t.Errorf("stdout = %q, want %q", stdout.String(), want)
	}
}

// TestWinSubstTrim checks that a command substitution drops the CRs at its
// end on Windows, and keeps them elsewhere.
func TestWinSubstTrim(t *testing.T) {
	sh, stdout, _ := winShell(t, t.TempDir(), nil)
	sh.RunString(`x=$(printf 'a\r\nb\r\n\r\n'); printf '%q\n' "$x"`)
	if want := "$'a\\r\\nb'\n"; stdout.String() != want {
		t.Errorf("Windows: got %q, want %q", stdout.String(), want)
	}
	sh, stdout, _ = winShell(t, t.TempDir(), nil)
	sh.fam.win = false
	sh.RunString(`x=$(printf 'a\r\n'); printf '%q\n' "$x"`)
	if want := "$'a\\r'\n"; stdout.String() != want {
		t.Errorf("Unix: got %q, want %q", stdout.String(), want)
	}
}

// TestWinProcSubst checks that a process substitution that is a word gives
// a temporary file on Windows (D12), which is gone after the command.
func TestWinProcSubst(t *testing.T) {
	tmp := t.TempDir()
	sh, stdout, stderr := winShell(t, t.TempDir(), []string{"TMPDIR=" + tmp})
	sh.RunString(`
		source <(echo 'echo sourced')
		f=$(echo <(echo x))
		case $f in "$TMPDIR"[/\\]hail-procsubst.*) echo in-tmpdir;; *) echo "elsewhere: $f";; esac
		test -e "$f" && echo still-there || echo removed
		w() { echo payload > "$1"; echo wrote; }
		w >(read -r v; echo "got $v")
		while read -r l; do echo "line $l"; done < <(echo piped)
	`)
	want := "sourced\nin-tmpdir\nremoved\nwrote\ngot payload\nline piped\n"
	if stdout.String() != want {
		t.Errorf("stdout = %q, want %q\nstderr %q", stdout.String(), want, stderr.String())
	}
	if left, _ := os.ReadDir(tmp); len(left) != 0 {
		t.Errorf("files left in TMPDIR: %v", left)
	}
}

// TestWinLogicalPath checks that cd cleans a path of Windows as text, as
// it cleans a path of Unix: "." and ".." go, with either separator, and
// the volume and the separators that stay keep their form.
func TestWinLogicalPath(t *testing.T) {
	saved := hostWindows
	hostWindows = true
	defer func() { hostWindows = saved }()
	for in, want := range map[string]string{
		`C:\a\b\..`:            `C:\a`,
		`C:\a\b\..\..\..`:      `C:\`,
		`C:/`:                  `C:/`,
		`C:\x\001/a\b`:         `C:\x\001/a\b`,
		`C:\a\.\b\\c\`:         `C:\a\b\c`,
		`c:/a/../b`:            `c:/b`,
		`\\srv\share\a\..\b`:   `\\srv\share\b`,
		`\\srv\share\..\..\x`:  `\\srv\share\x`,
		`relative\a\..`:        `relative\a\..`,
		`\\srv\share`:          `\\srv\share`,
		`D:\dir\..\other\file`: `D:\other\file`,
	} {
		if got := logicalPath(in); got != want {
			t.Errorf("logicalPath(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestWinPromptDir checks \w, \W and PROMPT_DIRTRIM with the paths of
// Windows, where "\" separates the elements as "/" does.
func TestWinPromptDir(t *testing.T) {
	sh, _, _ := winShell(t, t.TempDir(), nil)
	saved := hostWindows
	hostWindows = true
	defer func() { hostWindows = saved }()
	for _, tt := range []struct {
		pwd, home, trim string
		w, base         string
	}{
		{`C:\Users\me\src\hail`, `C:\Users\me`, "", `~\src\hail`, "hail"},
		{`C:\Users\me`, `C:\Users\me`, "", "~", "~"},
		{`C:\Users\mel`, `C:\Users\me`, "", `C:\Users\mel`, "mel"},
		{`C:\`, `C:\Users\me`, "", `C:\`, `C:\`},
		{`C:\Users\me\aa/bb\c\d`, `C:\Users\me`, "2", `~\...\c\d`, "d"},
		{`C:\Users\me\a/b\c\d`, `C:\Users\me`, "2", `~\a/b\c\d`, "d"},
		{`D:\a\b\c\d`, `C:\Users\me`, "1", `...\d`, "d"},
	} {
		sh.setVar("PWD", tt.pwd)
		sh.setVar("HOME", tt.home)
		sh.setVar("PROMPT_DIRTRIM", tt.trim)
		if got := sh.promptDir(false); got != tt.w {
			t.Errorf("\\w of %q = %q, want %q", tt.pwd, got, tt.w)
		}
		if got := sh.promptDir(true); tt.trim == "" && got != tt.base {
			t.Errorf("\\W of %q = %q, want %q", tt.pwd, got, tt.base)
		}
	}
}

// TestWinShellPaths checks that cd, pwd, dirs and the prompt show a path
// as Git Bash does on Windows (D36), and that cd reads the three forms of
// a path. The files are in memory, so the test runs on every system. Git
// Bash 5.3.15 in hail-win11 printed the same on 2026-11-29, with its own
// root in place of C:/hail.
func TestWinShellPaths(t *testing.T) {
	mem := vfs.NewMem()
	for _, d := range []string{"c", "c/Users", "c/Users/me", "c/Users/me/src", "c/Windows"} {
		if err := vfs.Mkdir(mem, d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	saved := hostWindows
	hostWindows = true
	var stdout, stderr bytes.Buffer
	sh := New(Config{
		Name:      "bash",
		Env:       []string{`HOME=C:\Users\me`, `Path=C:\Windows;C:\Users\me\src;`},
		Dir:       `C:\Users\me`,
		Stdin:     strings.NewReader(""),
		Stdout:    &stdout,
		Stderr:    &stderr,
		Namespace: mem,
	})
	hostWindows = saved
	t.Cleanup(sh.close)
	sh.fam.msys = vfs.MSYS{Root: `C:\hail`}
	sh.RunString(`
		echo "$PWD $HOME $PATH"; pwd
		cd 'C:\Windows'; pwd; echo "$OLDPWD"
		cd - ; cd c:/Users/me/src; pwd
		cd C:; pwd
		cd /c/Users/me/src; cd ../..; pwd
		cd /c; cd ..; pwd; pwd -W
		cd /c/Windows; pwd -W; cd /c; pwd -W
		pushd 'C:\Users'; popd
		PS1='[\w|\W]'; echo "${PS1@P}"; cd /; echo "${PS1@P}"; cd ~/src; echo "${PS1@P}"
		cd 'C:\Nowhere'
	`)
	want := strings.Join([]string{
		"/c/Users/me /c/Users/me /c/Windows:/c/Users/me/src", "/c/Users/me",
		"/c/Windows", "/c/Users/me",
		"/c/Users/me", "/c/Users/me/src",
		"/c",
		"/c/Users",
		"/", "C:/hail",
		"C:/Windows", "C:/",
		"/c/Users /c", "/c",
		"[/c|c]", "[/|/]", "[~/src|src]",
	}, "\n") + "\n"
	if stdout.String() != want {
		t.Errorf("stdout = %q\nwant %q", stdout.String(), want)
	}
	if want := "cd: C:\\Nowhere: No such file or directory\n"; !strings.HasSuffix(stderr.String(), want) {
		t.Errorf("stderr = %q, want %q", stderr.String(), want)
	}
}

// TestWinPwdW checks that pwd -W is an error where hail does not follow
// the rules of Windows, as in bash.
func TestWinPwdW(t *testing.T) {
	sh, _, stderr := winShell(t, t.TempDir(), nil)
	sh.fam.win = false
	if status := sh.RunString("pwd -W"); status != 2 || !strings.Contains(stderr.String(), "usage: pwd [-LP]") {
		t.Errorf("status %d, stderr %q", status, stderr.String())
	}
}

// TestWinHideExe checks that type, command -v and hash show a program
// without the .exe that the lookup added, as Git Bash 5.3.15 in hail-win11
// showed it on 2026-11-29 (D36), and that the path still names the
// program. Git Bash finds no .bat, .cmd or .com, and hail shows them with
// their extension.
func TestWinHideExe(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"bin/p1.exe":   "MZ",
		"bin/p3.bat":   "@echo off\n",
		"bin/both":     "MZ",
		"bin/both.exe": "MZ",
	})
	bin := filepath.Join(dir, "bin")
	sh, stdout, stderr := winShell(t, dir, []string{"PATH=" + bin, "PATHEXT=.COM;.EXE;.BAT;.CMD"})
	sh.RunString(`
		type -P p1 p3 p1.exe both both.exe
		command -v p1; type p1; type -a p1; type -t p1
		command -v "${PATH}/p1"; type -P ./bin/p1.exe
		hash p1 p1.exe; hash -t p1 p1.exe; hash -l
		hash -p "$PATH/p1.exe" hp; hash -t hp
	`)
	b := sh.fam.msys.Shell(bin)
	want := strings.Join([]string{
		b + "/p1", b + "/p3.bat", b + "/p1.exe", b + "/both", b + "/both.exe",
		b + "/p1", "p1 is " + b + "/p1", "p1 is " + b + "/p1", "file",
		b + "/p1", "./bin/p1.exe",
		"p1\t" + b + "/p1", "p1.exe\t" + b + "/p1.exe",
		"builtin hash -p " + b + "/p1 p1", "builtin hash -p " + b + "/p1.exe p1.exe",
		b + "/p1.exe",
	}, "\n") + "\n"
	if stdout.String() != want {
		t.Errorf("stdout = %q\nwant %q\nstderr %q", stdout.String(), want, stderr.String())
	}
	if got := sh.exeFile(b + "/p1"); got != b+"/p1.exe" {
		t.Errorf("exeFile of p1 = %q", got)
	}
	if got := sh.exeFile(b + "/both"); got != b+"/both" {
		t.Errorf("exeFile of both = %q", got)
	}
}

// TestWinTmpMount checks that the shell mounts /tmp on the temporary
// folder of its own environment, as Git Bash 5.3.15 in hail-win11 did on
// 2026-11-29 (D36): TMP and TEMP that name it show as /tmp, and /tmp
// names the folder. The test reads the folder with Native, because /tmp
// of the host is a link on macOS.
func TestWinTmpMount(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip(`C:\T is no folder here, and TestWindowsMSYS checks /tmp on Windows`)
	}
	sh, stdout, stderr := winShell(t, t.TempDir(), []string{`TMP=C:\T`, `TEMP=c:\t\sub`, `TMPDIR=C:\Windows\Temp`})
	sh.RunString(`echo "$TMP $TEMP $TMPDIR"; cd /tmp && pwd`)
	if want := "/tmp /tmp/sub /c/Windows/Temp\n/tmp\n"; stdout.String() != want {
		t.Errorf("stdout = %q, want %q, stderr %q", stdout.String(), want, stderr.String())
	}
	if got := sh.fam.msys.Native("/tmp/x"); got != "C:/T/x" {
		t.Errorf(`Native("/tmp/x") = %q`, got)
	}
	if got := winDir(sh.fam.msys, "/tmp"); got != "C:/T" {
		t.Errorf("pwd -W of /tmp = %q", got)
	}
}
