//go:build linux && !tinygo

package scenetest

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// record asks [Suite.Golden] to write the answers of the reference.
var record = flag.Bool("record", false, "write the answers of the reference to testdata")

// covered holds the folders and the files of the host that those of a system
// cover, when the system has them.
var covered = []string{"etc/passwd", "etc/group", "etc/nsswitch.conf", "run", "mnt", "dev/shm", "dev/mqueue", "proc"}

// script puts the files of the folder $0 over those of the host, and loads
// the library $1 into the program of the other arguments.
const script = `for f in ` + "%s" + `; do
	[ -e "$0/$f" ] || continue
	mount --bind "$0/$f" "/$f" || exit 99
done
lib=$1; shift; cd / && LD_PRELOAD=$lib exec "$@"`

// NeedReference skips the test when the program on PATH is not the reference
// of the suite, or when the system gives this user no namespace. Ubuntu
// refuses one to a user without rights.
func (u *Suite) NeedReference(t *testing.T) {
	t.Helper()
	b, err := exec.Command(u.Cmd.Name, "--version").Output()
	if line, _, _ := strings.Cut(string(b), "\n"); err != nil || line != u.Version {
		t.Skipf("the program %s on PATH is not %s", u.Cmd.Name, u.Version)
	}
	if out, err := exec.Command("unshare", "-rmi", "true").CombinedOutput(); err != nil {
		t.Skipf("no namespace: %v: %s", err, out)
	}
}

// Shim compiles the library that stands for the kernel, and returns its
// path.
func (u *Suite) Shim(t *testing.T) string {
	t.Helper()
	u.NeedReference(t)
	lib := filepath.Join(t.TempDir(), "shim.so")
	src := filepath.Join("..", "internal", "scenetest", "testdata", "shim.c")
	if b, err := exec.Command("cc", "-shared", "-fPIC", "-O", "-U_FORTIFY_SOURCE", "-o", lib, src, "-ldl").CombinedOutput(); err != nil {
		t.Skipf("no library in place of the kernel: %v: %s", err, b)
	}
	return lib
}

// Reference runs the reference on the system s, as [Suite.Run] runs the
// applet.
func (u *Suite) Reference(t *testing.T, lib string, s *System, env, args []string) Answer {
	t.Helper()
	dir := t.TempDir()
	err := fs.WalkDir(s.Mem, ".", func(name string, d fs.DirEntry, err error) error {
		to := filepath.Join(dir, name)
		switch {
		case err != nil:
			return err
		case d.IsDir():
			return os.MkdirAll(to, 0o755)
		case d.Type() == fs.ModeSymlink:
			target, err := s.ReadLink(name)
			if err != nil {
				return err
			}
			return os.Symlink(target, to)
		}
		b, err := s.ReadFile(name)
		if err != nil {
			return err
		}
		return os.WriteFile(to, b, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	sh := fmt.Sprintf(script, strings.Join(covered, " "))
	cmd := exec.CommandContext(ctx, "unshare", append([]string{"-rmi", "sh", "-c", sh, dir, lib}, args...)...)
	cmd.Env = append([]string{"PATH=" + os.Getenv("PATH"), "LC_ALL=C.UTF-8", "TZ=UTC"}, env...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err = cmd.Run()
	status := cmd.ProcessState.ExitCode()
	if ctx.Err() != nil || status == 99 || status < 0 || status > 125 {
		t.Fatalf("%q: %v: %s", args, err, stderr.String())
	}
	return newAnswer("", stdout.String(), stderr.String(), status)
}

// Record writes the answers of the reference to the command lines runs.
func (u *Suite) Record(t *testing.T, runs []string) {
	t.Helper()
	lib := u.Shim(t)
	b := fmt.Appendf(nil, "# The answers of %s to %s, which the flag -record\n# writes. Do not edit.\n", u.Version, u.Cases)
	list := func(name string, list []string) {
		if len(list) > 0 {
			b = fmt.Appendf(b, "  %s:\n", name)
		}
		for _, l := range list {
			b = fmt.Appendf(b, "  - %q\n", l)
		}
	}
	for _, run := range runs {
		tree, env, args := split(run)
		a := u.Reference(t, lib, Read(t, tree), env, args)
		b = fmt.Appendf(b, "- run: %q\n", run)
		list("stdout", a.Stdout)
		list("stderr", a.Stderr)
		b = fmt.Appendf(b, "  status: %d\n", a.Status)
	}
	if err := os.WriteFile(filepath.Join("testdata", u.Answers), b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// Compare runs the applet and the reference on the system s, and reports a
// difference.
func (u *Suite) Compare(t *testing.T, lib string, s *System, env, args []string) {
	t.Helper()
	got, want := u.Run(t, s, env, args), u.Reference(t, lib, s, env, args)
	if got.String() != want.String() {
		t.Errorf("%q\ngot %s\nwant %s", append(env, args...), got, want)
	}
}

// AsApplet runs the applet on the system itself and ends the process, when
// the variable HAIL_SCENE_RUN names it. The function TestMain of a package
// calls it, so that the script of [Suite.Live] can start the applet.
func AsApplet(cmds ...*applet.Command) {
	for _, cmd := range cmds {
		if os.Getenv("HAIL_SCENE_RUN") != cmd.Name {
			continue
		}
		inv := &applet.Invocation{
			Args: append([]string{cmd.Name}, os.Args[1:]...), Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr,
			FS: vfs.OS(), Dir: "/", Env: applet.Environ(os.Environ()), Host: applet.SystemHost(),
		}
		os.Exit(cmd.Run(context.Background(), inv).Status)
	}
}

// liveScript runs the script $1, which ends with the status 99 when the system
// cannot do what it asks for, and then runs each command line with the reference
// and with the applet, which is the program $0. The answers go to the folder
// $2.
const liveScript = `dir=$2 name=$3; eval "$1"; shift 3
i=0
for run; do
	i=$((i + 1)); eval "set -- $run"
	"$name" "$@" > "$dir/$i.want" 2>&1; echo "status $?" >> "$dir/$i.want"
	HAIL_SCENE_RUN=$name "$0" "$@" > "$dir/$i.got" 2>&1; echo "status $?" >> "$dir/$i.got"
done
exit 0
`

// Live compares the applet with the reference on real objects, which the shell
// script setup makes in namespaces of processes, mounts and System V IPC. The
// objects end with the namespaces, also when the test fails.
func (u *Suite) Live(t *testing.T, setup string, runs []string) {
	t.Helper()
	u.NeedReference(t)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "unshare", append([]string{
		"-Urimpf", "--kill-child", "--mount-proc", "sh", "-c", liveScript, self, setup, dir, u.Cmd.Name,
	}, runs...)...)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "LC_ALL=C.UTF-8", "TZ=UTC"}
	switch out, err := cmd.CombinedOutput(); {
	case cmd.ProcessState != nil && cmd.ProcessState.ExitCode() == 99:
		t.Skipf("no namespaces: %s", out)
	case err != nil:
		t.Fatalf("%v: %s", err, out)
	}
	for i, run := range runs {
		var text [2]string
		for j, name := range []string{"got", "want"} {
			b, err := os.ReadFile(filepath.Join(dir, fmt.Sprintf("%d.%s", i+1, name)))
			if err != nil {
				t.Fatal(err)
			}
			text[j] = string(b)
		}
		if i == 0 {
			t.Logf("%s %s\n%s", u.Cmd.Name, run, text[1])
		}
		if text[0] != text[1] {
			t.Errorf("%s %s\ngot\n%s\nwant\n%s", u.Cmd.Name, run, text[0], text[1])
		}
	}
}
