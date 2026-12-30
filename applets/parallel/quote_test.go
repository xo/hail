package parallel_test

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/internal/moreutils/moretest"
	"github.com/xo/hail/applets/parallel"
	"github.com/xo/hail/vfs"
)

// showArgs writes each of its arguments and a NUL.
var showArgs = applettest.Programs{"args": &applet.Command{Name: "args", Run: func(_ context.Context, inv *applet.Invocation) applet.Result {
	var b bytes.Buffer
	for _, a := range inv.Args[1:] {
		b.WriteString(a)
		b.WriteByte(0)
	}
	_, err := inv.Stdout.Write(b.Bytes())
	return applet.Exit(map[bool]int{true: 1}[err != nil])
}}}

// quoteForms are the options and the command of each way in which an
// argument reaches a job, and the arguments that the job gets.
var quoteForms = []struct {
	args []string
	want func(in []string) []string
}{
	{[]string{"-N20", "SHOW"}, func(in []string) []string { return in }},
	{[]string{"-X", "SHOW"}, func(in []string) []string { return in }},
	{[]string{"-m", "SHOW", "{}"}, func(in []string) []string { return in }},
	{[]string{"SHOW", "a{}b", "{}"}, func(in []string) []string {
		var out []string
		for _, s := range in {
			out = append(out, "a"+s+"b", s)
		}
		return out
	}},
	{[]string{"-q", "SHOW", "a b'{}", "$x"}, func(in []string) []string {
		var out []string
		for _, s := range in {
			out = append(out, "a b'"+s, "$x")
		}
		return out
	}},
	{[]string{"-X", "SHOW", "a{}b"}, func(in []string) []string {
		var out []string
		for _, s := range in {
			out = append(out, "a"+s+"b")
		}
		return out
	}},
}

// checkQuotes runs parallel with the arguments in, and compares them with
// those that the jobs got. sh is the shell, or "" for that of hail. show is the command that writes its arguments.
func checkQuotes(t *testing.T, runner applet.Runner, fsys vfs.Namespace, dir, sh, show string, in []string) {
	t.Helper()
	all := in
	for _, form := range quoteForms {
		in := all
		if sh != "" && !strings.HasPrefix(form.args[0], "-X") && form.args[0] != "-m" && form.args[0] != "-N20" {
			// Each argument starts a shell, which is slow on some systems.
			in = in[:min(len(in), 40)]
		}
		stdin := strings.Join(in, "\x00") + "\x00"
		args := []string{"-0", "-k", "-j2"}
		for _, a := range form.args {
			if a == "SHOW" {
				args = append(args, strings.Fields(show)...)
				continue
			}
			args = append(args, a)
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		inv := &applet.Invocation{
			FS: fsys, Dir: dir, Umask: 0o022, Runner: runner, Stdin: strings.NewReader(stdin), Whole: true,
			Env: applet.Environ{"TMPDIR=" + dir, "HOME=" + dir, "PATH=" + os.Getenv("PATH")},
		}
		if sh != "" {
			inv.Env = append(inv.Env, "PARALLEL_SHELL="+sh)
		}
		res, out, errs := moretest.Run(ctx, parallel.Parallel, inv, args...)
		cancel()
		got := strings.Split(strings.TrimSuffix(out, "\x00"), "\x00")
		want := form.want(in)
		if res.Status != 0 || errs != "" || len(got) != len(want) {
			t.Fatalf("%q: parallel %q = %d, %.500q, and the jobs got %d arguments, want %d", sh, args, res.Status, errs, len(got), len(want))
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("%q: parallel %q: a job got %q, want %q", sh, args, got[i], want[i])
			}
		}
	}
}

// hardArgs returns texts that a shell reads, and then arguments with every
// byte of ASCII but NUL at the start, in the middle and at the end.
func hardArgs() []string {
	in := []string{"", " ", "\n", "\\", "'", "\"", "''", `\'`, `"$(echo x)"`, "`echo x`", "$HOME", "~", "a  b", "*", "a\n\nb\n", "\\\n", "!!", "{}", "{a,b}", "-n", "a=b", "[a-z]", "#x", "x #y", "&", "'\"'\"'", "é\xff", "%s", "\r\n"}
	for c := 1; c < 256; c++ {
		if c > 0x80 && c%16 != 0 && c != 0xff {
			continue // no shell gives these bytes a meaning
		}
		in = append(in, string([]byte{byte(c), 'x', byte(c), 'y', byte(c)}))
	}
	return in
}

// systemShells returns the shells of the host that the tests use.
func systemShells(t testing.TB) []string {
	if runtime.GOOS == "windows" {
		return nil
	}
	var out []string
	for _, name := range []string{"sh", "bash", "dash", "zsh", "ksh", "mksh", "ash"} {
		if path, err := exec.LookPath(name); err == nil {
			out = append(out, path)
		}
	}
	if len(out) == 0 {
		t.Log("the host has no shell")
	}
	return out
}

// quoteEverywhere checks the arguments in with the shell of hail and with
// the shells of the host.
func quoteEverywhere(t *testing.T, shells []string, in []string) {
	t.Helper()
	inv := moretest.Tree(t)
	checkQuotes(t, moretest.Runner{Extra: showArgs}, inv.FS, "/w/tmp", "", "args", in)
	if len(shells) == 0 {
		return
	}
	dir := t.TempDir()
	show := filepath.Join(dir, "show")
	if err := os.WriteFile(show, []byte("#!/bin/sh\nfor a; do printf '%s\\0' \"$a\"; done\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, sh := range shells {
		checkQuotes(t, &applet.ProcessRunner{Umask: 0o022}, vfs.OS(), dir, sh, show, in)
	}
}

// TestQuotes checks that a job gets exactly the arguments that went in.
func TestQuotes(t *testing.T) {
	quoteEverywhere(t, systemShells(t), hardArgs())
}

// FuzzQuotes checks the same with any arguments, which a NUL ends.
func FuzzQuotes(f *testing.F) {
	f.Add("a b\x00'\x00\n")
	f.Add("$(x)\\\x00\"'`")
	shells := systemShells(f)
	f.Fuzz(func(t *testing.T, s string) {
		if len(s) > 4000 {
			t.Skip()
		}
		quoteEverywhere(t, shells, strings.Split(s, "\x00"))
	})
}
