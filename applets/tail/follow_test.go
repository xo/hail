package tail

import (
	"bytes"
	"context"
	"io"
	"io/fs"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// stepClock runs one step at each sleep, and ends the run after the last
// step.
type stepClock struct {
	steps  []func()
	cancel context.CancelFunc
}

func (c *stepClock) Now() time.Time { return time.Unix(0, 0) }

func (c *stepClock) Sleep(ctx context.Context, _ time.Duration) error {
	if len(c.steps) == 0 {
		c.cancel()
		return ctx.Err()
	}
	step := c.steps[0]
	c.steps = c.steps[1:]
	step()
	return nil
}

// fakeProcs is a set of processes in which only alive lives.
type fakeProcs struct {
	alive int
}

func (p fakeProcs) PIDs() ([]int, error) { return []int{p.alive}, nil }
func (p fakeProcs) ReadFile(pid int, _ string) ([]byte, error) {
	if pid == p.alive {
		return []byte("1"), nil
	}
	return nil, fs.ErrNotExist
}
func (p fakeProcs) ReadLink(int, string) (string, error) { return "", fs.ErrNotExist }

// follow runs tail with args on the files of mem, with the steps between
// the checks, and returns what it wrote and its status.
func follow(t *testing.T, mem *vfs.Mem, args []string, steps ...func()) (string, string, int) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var stdout, stderr bytes.Buffer
	inv := &applet.Invocation{
		Args:   args,
		Stdin:  bytes.NewReader(nil),
		Stdout: &stdout,
		Stderr: &stderr,
		FS:     mem,
		Dir:    "/w",
		Env:    applet.Environ{"LC_ALL=C"},
		Umask:  0o022,
		Host:   applet.Host{Clock: &stepClock{steps: steps, cancel: cancel}, Procs: fakeProcs{alive: 1}},
		Applet: "tail",
	}
	res := Tail.Run(ctx, inv)
	return stdout.String(), stderr.String(), res.Status
}

// newMem returns a file system with the folder /w and the files of the
// pairs of names and data.
func newMem(t *testing.T, files ...string) *vfs.Mem {
	t.Helper()
	mem := vfs.NewMem()
	if err := mem.Mkdir("w", 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < len(files); i += 2 {
		put(t, mem, files[i], files[i+1], false)
	}
	return mem
}

// put writes data to the file name of mem, at its end when add is true.
func put(t *testing.T, mem *vfs.Mem, name, data string, add bool) {
	t.Helper()
	flag := vfs.O_WRONLY | vfs.O_CREATE | vfs.O_TRUNC
	if add {
		flag = vfs.O_WRONLY | vfs.O_CREATE | vfs.O_APPEND
	}
	f, err := vfs.OpenFile(mem, "w/"+name, flag, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(f, data); err != nil {
		t.Fatal(err)
	}
	f.Close()
}

// TestFollowDescriptor follows a file that grows and is truncated.
func TestFollowDescriptor(t *testing.T) {
	mem := newMem(t, "f", "a\n")
	out, errs, status := follow(t, mem, []string{"tail", "-f", "f"},
		func() { put(t, mem, "f", "b\n", true) },
		func() {},
		func() { put(t, mem, "f", "", false) },
		func() { put(t, mem, "f", "c\n", true) },
	)
	if out != "a\nb\nc\n" || errs != "tail: f: file truncated\n" || status != 1 {
		t.Errorf("got %q, %q, %d", out, errs, status)
	}
}

// TestFollowHeaders writes a header when the output moves to another file.
func TestFollowHeaders(t *testing.T) {
	mem := newMem(t, "f", "a\n", "g", "b\n")
	out, _, _ := follow(t, mem, []string{"tail", "-f", "f", "g"},
		func() { put(t, mem, "g", "b2\n", true) },
		func() { put(t, mem, "f", "a2\n", true); put(t, mem, "f", "a3\n", true) },
	)
	if want := "==> f <==\na\n\n==> g <==\nb\nb2\n\n==> f <==\na2\na3\n"; out != want {
		t.Errorf("got %q, want %q", out, want)
	}
}

// TestFollowName follows a name that goes away, comes back and is
// replaced, with -F.
func TestFollowName(t *testing.T) {
	mem := newMem(t, "g", "a\n")
	out, errs, _ := follow(t, mem, []string{"tail", "-F", "g"},
		func() { _ = vfs.Remove(mem, "w/g") },
		func() { put(t, mem, "g", "new\n", false) },
		func() { _ = vfs.Rename(mem, "w/g", "w/h"); put(t, mem, "g", "n2\n", false) },
	)
	wantErr := "tail: 'g' has become inaccessible: No such file or directory\n" +
		"tail: 'g' has appeared;  following new file\n" +
		"tail: 'g' has been replaced;  following new file\n"
	if out != "a\nnew\nn2\n" || errs != wantErr {
		t.Errorf("got %q, %q", out, errs)
	}
}

// TestFollowGone ends when no file is left.
func TestFollowGone(t *testing.T) {
	mem := newMem(t, "g", "a\n")
	out, errs, status := follow(t, mem, []string{"tail", "--follow=name", "g"},
		func() { _ = vfs.Remove(mem, "w/g") },
		func() { t.Error("tail checked again after no file was left") },
	)
	wantErr := "tail: 'g' has become inaccessible: No such file or directory\ntail: no files remaining\n"
	if out != "a\n" || errs != wantErr || status != 1 {
		t.Errorf("got %q, %q, %d", out, errs, status)
	}
	out, errs, status = follow(t, mem, []string{"tail", "-f", "nofile"})
	wantErr = "tail: cannot open 'nofile' for reading: No such file or directory\ntail: no files remaining\n"
	if out != "" || errs != wantErr || status != 1 {
		t.Errorf("got %q, %q, %d", out, errs, status)
	}
}

// TestFollowRetry waits for a file that is missing, with --retry.
func TestFollowRetry(t *testing.T) {
	mem := newMem(t)
	out, errs, _ := follow(t, mem, []string{"tail", "-f", "--retry", "nof"},
		func() {},
		func() { put(t, mem, "nof", "hi\n", false) },
	)
	wantErr := "tail: warning: --retry only effective for the initial open\n" +
		"tail: cannot open 'nof' for reading: No such file or directory\n" +
		"tail: 'nof' has appeared;  following new file\n"
	if out != "hi\n" || errs != wantErr {
		t.Errorf("got %q, %q", out, errs)
	}
}

// TestFollowDirectory gives up on a directory, unless --retry is given.
func TestFollowDirectory(t *testing.T) {
	mem := newMem(t)
	if err := mem.Mkdir("w/d", 0o755); err != nil {
		t.Fatal(err)
	}
	_, errs, status := follow(t, mem, []string{"tail", "-f", "d"})
	wantErr := "tail: error reading 'd': Is a directory\n" +
		"tail: d: cannot follow end of this type of file; giving up on this name\n" +
		"tail: no files remaining\n"
	if errs != wantErr || status != 1 {
		t.Errorf("got %q, %d", errs, status)
	}
	_, errs, _ = follow(t, mem, []string{"tail", "-F", "d"}, func() {})
	wantErr = "tail: error reading 'd': Is a directory\ntail: d: cannot follow end of this type of file\n"
	if errs != wantErr {
		t.Errorf("with -F, got %q", errs)
	}
}

// TestFollowPid ends after the process of --pid ends, and a pipe is not
// followed.
func TestFollowPid(t *testing.T) {
	mem := newMem(t, "f", "a\n")
	out, _, status := follow(t, mem, []string{"tail", "--pid=7", "-f", "f"},
		func() { t.Error("tail slept after the process ended") })
	if out != "a\n" || status != 0 {
		t.Errorf("got %q, %d", out, status)
	}
	out, _, status = follow(t, mem, []string{"tail", "-f"},
		func() { t.Error("tail followed a pipe") })
	if out != "" || status != 0 {
		t.Errorf("a pipe: got %q, %d", out, status)
	}
	_, errs, status := follow(t, mem, []string{"tail", "-F", "-"})
	if errs != "tail: cannot follow '-' by name\n" || status != 1 {
		t.Errorf("-F -: got %q, %d", errs, status)
	}
}
