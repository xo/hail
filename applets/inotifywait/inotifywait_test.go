package inotifywait

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// bound is the longest wait of a test. A test goes on as soon as what it waits
// for is there.
const bound = 20 * time.Second

// TestGolden runs the cases of inotifywait and compares the answers with
// inotify-tools.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Inotifywait)
}

// job is a run of inotifywait on the folder dir.
type job struct {
	t        *testing.T
	dir      string
	out, err applettest.Output
	inv      *applet.Invocation
	cancel   context.CancelFunc
	done     chan applet.Result
}

// newJob makes a run in a new folder, which holds the directories dirs.
func newJob(t *testing.T, dirs ...string) *job {
	t.Helper()
	j := &job{t: t, dir: t.TempDir(), done: make(chan applet.Result, 1)}
	for _, d := range dirs {
		j.must(os.MkdirAll(j.path(d), 0o755))
	}
	dir := j.dir
	if runtime.GOOS == "windows" {
		dir = vfs.HostMSYS().Shell(dir)
	}
	j.inv = &applet.Invocation{
		Stdin: strings.NewReader(""), Stdout: &j.out, Stderr: &j.err,
		FS: vfs.OS(), Dir: dir, Env: applet.Environ{"LC_ALL=C"}, Umask: 0o22,
		Host: applet.SystemHost(), Applet: "inotifywait", Direct: true,
	}
	return j
}

// path returns the path of the file name of the folder.
func (j *job) path(name string) string { return filepath.Join(j.dir, filepath.FromSlash(name)) }

// must ends the test after an error.
func (j *job) must(err error) {
	j.t.Helper()
	if err != nil {
		j.t.Fatal(err)
	}
}

// start starts inotifywait with args, and waits until it watches its files
// when ready is true.
func (j *job) start(ready bool, args ...string) {
	j.t.Helper()
	ctx, cancel := context.WithCancel(j.t.Context())
	j.cancel = cancel
	j.inv.Args = append([]string{"inotifywait"}, args...)
	go func() { j.done <- Inotifywait.Run(ctx, j.inv) }()
	j.t.Cleanup(cancel)
	if ready {
		j.must(j.err.Wait("Watches established.\n", 1, bound))
	}
}

// write writes data to the file name.
func (j *job) write(name, data string) {
	j.t.Helper()
	j.must(os.WriteFile(j.path(name), []byte(data), 0o644))
}

// want waits for the line of the output.
func (j *job) want(line string) {
	j.t.Helper()
	if err := j.out.Wait(line+"\n", 1, bound); err != nil {
		j.t.Fatalf("%v, and the messages %q", err, j.err.String())
	}
}

// end waits for the end of the run, and compares its status.
func (j *job) end(status int) {
	j.t.Helper()
	select {
	case res := <-j.done:
		if res.Status != status {
			j.t.Errorf("status %d, want %d, with the output %q and the messages %q", res.Status, status, j.out.String(), j.err.String())
		}
	case <-time.After(bound):
		j.t.Fatalf("the run did not end in %v, with the output %q and the messages %q", bound, j.out.String(), j.err.String())
	}
}

// needWatcher skips the test on a system that tells no changes of files.
func needWatcher(t *testing.T) {
	t.Helper()
	if applet.SystemHost().Watcher == nil {
		t.Skip("this system tells no changes of files")
	}
}

// TestRealFolder changes the files of a real folder.
func TestRealFolder(t *testing.T) {
	needWatcher(t)
	j := newJob(t, "d")
	j.start(true, "-m", "-e", "create,delete,move,modify", "d")
	j.write("d/a", "1")
	j.want("d/ CREATE a")
	j.write("d/a", "22")
	j.want("d/ MODIFY a")
	j.must(os.Rename(j.path("d/a"), j.path("d/b")))
	j.want("d/ MOVED_FROM a")
	j.want("d/ MOVED_TO b")
	j.must(os.Remove(j.path("d/b")))
	j.want("d/ DELETE b")
}

// TestRealTree makes and moves directories below a watched one. The events of
// the new directories have the right names.
func TestRealTree(t *testing.T) {
	needWatcher(t)
	j := newJob(t, "d/old/in", "d/skip")
	j.start(true, "-m", "-r", "-e", "create,moved_to", "--format", "%w%f", "d", "@d/skip")
	j.write("d/old/in/1", "")
	j.want("d/old/in/1")
	j.must(os.Mkdir(j.path("d/new"), 0o755))
	j.want("d/new")
	j.write("d/new/2", "")
	j.want("d/new/2")
	j.must(os.Rename(j.path("d/old"), j.path("d/new/moved")))
	j.want("d/new/moved")
	j.write("d/new/moved/in/3", "")
	j.want("d/new/moved/in/3")
	j.write("d/skip/4", "")
	j.write("d/5", "")
	j.want("d/5")
	if out := j.out.String(); strings.Contains(out, "skip/4") {
		t.Errorf("the output names a file below @d/skip: %q", out)
	}
}

// TestRealEnd ends runs by an event, by the time and by the end of the file.
func TestRealEnd(t *testing.T) {
	needWatcher(t)
	j := newJob(t, "d")
	j.start(true, "-t", "15", "-e", "create", "d")
	j.write("d/a", "")
	j.end(0)
	if got := j.out.String(); got != "d/ CREATE a\n" {
		t.Errorf("one event: got %q", got)
	}

	j = newJob(t, "d")
	j.start(true, "-t", "1", "d")
	j.end(2)

	j = newJob(t)
	j.write("f", "")
	j.start(true, "-e", "delete_self", "f")
	j.must(os.Remove(j.path("f")))
	j.end(0)
	if got := j.out.String(); got != "f DELETE_SELF \n" {
		t.Errorf("a file that goes: got %q", got)
	}
}

// TestRealExists waits for files that come and go, also below directories that
// are not there yet.
func TestRealExists(t *testing.T) {
	needWatcher(t)
	j := newJob(t)
	j.start(false, "--exists", "true", "-t", "15", "--type", "file", "a/b/c")
	j.must(os.MkdirAll(j.path("a/b"), 0o755))
	j.write("a/b/c", "")
	j.end(0)
	j.start(false, "--exists", "false", "-t", "15", "a/b/c")
	j.must(os.RemoveAll(j.path("a")))
	j.end(0)
	j.start(false, "--exists", "true", "-t", "1", "a/b/c")
	j.end(2)
	if out := j.out.String(); out != "" {
		t.Errorf("--exists wrote %q", out)
	}
}

// TestRealOutfile writes the events to a file.
func TestRealOutfile(t *testing.T) {
	needWatcher(t)
	j := newJob(t, "d")
	j.write("out", "first\n")
	j.start(true, "-o", "out", "-e", "create", "d")
	j.write("d/a", "")
	j.end(0)
	got, err := os.ReadFile(j.path("out"))
	j.must(err)
	if string(got) != "first\nd/ CREATE a\n" {
		t.Errorf("the file holds %q", got)
	}
}

// all holds each event that a system can tell.
const all = applet.WatchAll

// fake returns a run whose events come from the watcher w.
func fake(t *testing.T, tells applet.WatchMask) (*job, *applettest.Watches) {
	t.Helper()
	j := newJob(t, "d")
	w := applettest.NewWatches(tells)
	j.inv.Host.Watcher = w
	return j, w
}

// TestOutput checks the forms of an event in the output, and the status of a
// run that it ends. The texts are those of inotifywait 4.26.
func TestOutput(t *testing.T) {
	for _, tt := range []struct {
		args   string
		event  applet.WatchEvent
		want   string
		status int
	}{
		{"", applet.WatchEvent{Mask: applet.WatchOpen, Name: "a"}, "d/ OPEN a\n", 0},
		{"", applet.WatchEvent{Mask: applet.WatchOpen | applet.WatchIsDir}, "d/ OPEN,ISDIR \n", 0},
		{"", applet.WatchEvent{Mask: applet.WatchCloseWrite, Name: "a b"}, "d/ CLOSE_WRITE,CLOSE a b\n", 0},
		{"-c", applet.WatchEvent{Mask: applet.WatchCloseNoWrite, Name: "a"}, "d/,\"CLOSE_NOWRITE,CLOSE\",a\n", 0},
		{"-c", applet.WatchEvent{Mask: applet.WatchModify, Name: "a,\"b"}, "d/,MODIFY,\"a,\"\"b\"\n", 0},
		{"-c", applet.WatchEvent{Mask: applet.WatchModify, Name: "a b"}, "d/,MODIFY,a b\n", 0},
		{"-c", applet.WatchEvent{Mask: applet.WatchModify, Name: " a"}, "d/,MODIFY,\" a\"\n", 0},
		{"--format %e:%w:%f", applet.WatchEvent{Mask: applet.WatchCreate | applet.WatchIsDir, Name: "a"}, "CREATE,ISDIR:d/:a\n", 0},
		{"--format %|e%%%x%", applet.WatchEvent{Mask: applet.WatchCloseWrite, Name: "a"}, "CLOSE_WRITE|CLOSE%%x%\n", 0},
		{"--format %c", applet.WatchEvent{Mask: applet.WatchMovedFrom, Name: "a", Cookie: 0x1f2e}, "1f2e\n", 0},
		{"--format %f%0 --no-newline", applet.WatchEvent{Mask: applet.WatchModify, Name: "a"}, "a\x00", 0},
		{"--format %f%n%T --timefmt %s", applet.WatchEvent{Mask: applet.WatchModify, Name: "a"}, "a\n1000\n", 0},
		{"-qq", applet.WatchEvent{Mask: applet.WatchModify, Name: "a"}, "", 0},
		{"-e open", applet.WatchEvent{Mask: applet.WatchUnmount}, "d/ UNMOUNT \n", 1},
		{"-e unmount", applet.WatchEvent{Mask: applet.WatchUnmount}, "d/ UNMOUNT \n", 0},
		{"", applet.WatchEvent{Mask: applet.WatchIgnored}, "", 1},
	} {
		j, w := fake(t, all)
		j.inv.Host.Clock = &clock{now: time.Unix(1000, 0)}
		j.start(false, append(strings.Fields(tt.args), "d")...)
		id, _, err := w.WaitWatch("d", 1, bound)
		j.must(err)
		tt.event.ID = id
		w.Send(tt.event)
		j.end(tt.status)
		if got := j.out.String(); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.args, got, tt.want)
		}
	}
}

// clock is a clock that a test moves. Nothing ends a sleep but its context.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (*clock) Sleep(ctx context.Context, _ time.Duration) error {
	<-ctx.Done()
	return ctx.Err()
}

func (c *clock) move(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// TestFilters checks which events the patterns leave out.
func TestFilters(t *testing.T) {
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"--exclude", "[.]o$"}, "b.c B.O "},
		{[]string{"--excludei", "[.]o$"}, "b.c "},
		{[]string{"--include", "[.]o$"}, "a.o "},
		{[]string{"--includei", "[.]o$"}, "a.o B.O "},
		{[]string{"--exclude", "^d/b"}, "a.o B.O "},
		{[]string{"-e", "create"}, ""},
	} {
		j, w := fake(t, all)
		j.start(false, append(tt.args, "-m", "--format", "%f ", "--no-newline", "d")...)
		id, _, err := w.WaitWatch("d", 1, bound)
		j.must(err)
		for _, name := range []string{"a.o", "b.c", "B.O"} {
			w.Send(applet.WatchEvent{ID: id, Mask: applet.WatchModify, Name: name})
		}
		// The last event ends the run.
		w.Send(applet.WatchEvent{ID: -1, Mask: applet.WatchOverflow})
		j.must(j.err.Wait("events were lost", 1, bound))
		j.cancel()
		<-j.done
		if got := j.out.String(); got != tt.want {
			t.Errorf("%q: got %q, want %q", tt.args, got, tt.want)
		}
	}
}

// TestTimeoutOfNoise checks that events that the run does not show leave the
// time of -t as it is.
func TestTimeoutOfNoise(t *testing.T) {
	j, w := fake(t, all)
	c := &clock{now: time.Unix(1000, 0)}
	j.inv.Host.Clock = c
	j.start(true, "-t", "10", "--exclude", "x", "d")
	id, _, err := w.WaitWatch("d", 1, bound)
	j.must(err)
	// The time of -t starts after the message that start waits for.
	j.must(w.WaitWaits(1, bound))
	c.move(11 * time.Second)
	w.Send(applet.WatchEvent{ID: id, Mask: applet.WatchModify, Name: "x"})
	j.end(2)
	if got := j.out.String(); got != "" {
		t.Errorf("got %q", got)
	}
}

// TestLostEvents checks that a full queue gives a message, ends a run without
// -m with a failure, and makes -r look for new directories.
func TestLostEvents(t *testing.T) {
	j, w := fake(t, all)
	j.start(true, "d")
	w.Send(applet.WatchEvent{ID: -1, Mask: applet.WatchOverflow})
	j.end(1)
	if got := j.err.String(); !strings.Contains(got, "The queue of events was full, and events were lost.\n") {
		t.Errorf("the messages %q do not tell the loss", got)
	}

	j, w = fake(t, all)
	j.start(true, "-m", "-r", "d")
	j.must(os.Mkdir(j.path("d/new"), 0o755))
	w.Send(applet.WatchEvent{ID: -1, Mask: applet.WatchOverflow})
	id, _, err := w.WaitWatch("d/new", 1, bound)
	j.must(err)
	w.Send(applet.WatchEvent{ID: id, Mask: applet.WatchCreate, Name: "f"})
	j.want("d/new/ CREATE f")
}

// TestUnknownEvent checks that a system that does not tell an event says so,
// and that a run without -e waits for the others.
func TestUnknownEvent(t *testing.T) {
	const some = applet.WatchModify | applet.WatchCreate
	for _, e := range []string{"open", "access", "close", "modify,close_write"} {
		j, _ := fake(t, some)
		j.start(false, "-e", e, "d")
		j.end(1)
		if got := j.err.String(); !strings.HasPrefix(got, "This system does not tell the event ") {
			t.Errorf("-e %s: got the messages %q", e, got)
		}
	}
	j, w := fake(t, some)
	j.start(false, "d")
	id, mask, err := w.WaitWatch("d", 1, bound)
	j.must(err)
	if mask&all != some {
		t.Errorf("the mask is %#x, want %#x", mask&all, some)
	}
	w.Send(applet.WatchEvent{ID: id, Mask: applet.WatchCreate, Name: "a"})
	j.end(0)
}

// TestTerminalNames checks that no control character of a name reaches a
// terminal (D82), and that a pipe gets the name as it is.
func TestTerminalNames(t *testing.T) {
	const name = "a\x1b]0;t\x07\nb"
	for _, args := range [][]string{{"d"}, {"-c", "d"}, {"--format", "%w%f", "d"}} {
		for _, terminal := range []bool{true, false} {
			j, w := fake(t, all)
			if terminal {
				j.inv.Host.Terms = applettest.NewTerms(applet.WinSize{Cols: 80, Rows: 24}, &j.out, &j.err)
			}
			j.start(false, args...)
			id, _, err := w.WaitWatch("d", 1, bound)
			j.must(err)
			w.Send(applet.WatchEvent{ID: id, Mask: applet.WatchModify, Name: name})
			j.end(0)
			got := j.out.String()
			if raw := strings.ContainsAny(strings.TrimSuffix(got, "\n"), "\x1b\x07\n"); raw == terminal {
				t.Errorf("%q, terminal %t: got %q", args, terminal, got)
			}
		}
	}
}

// background is a runner that notes the program of -d.
type background struct {
	argv []string
	attr applet.ProcAttr
}

func (b *background) Run(ctx context.Context, inv *applet.Invocation, argv []string) (applet.Result, error) {
	return b.RunAttr(ctx, inv, argv, applet.ProcAttr{})
}

func (b *background) RunAttr(_ context.Context, _ *applet.Invocation, argv []string, attr applet.ProcAttr) (applet.Result, error) {
	b.argv, b.attr = argv, attr
	return applet.Exit(0), nil
}

// TestBackground checks how -d starts hail again, and the message of a binary
// that holds no hail.
func TestBackground(t *testing.T) {
	j, _ := fake(t, all)
	b := &background{}
	j.inv.Runner, j.inv.Self = b, []string{"/bin/hail", "--applet=inotifywait"}
	j.start(false, "-d", "-o", "log", "d")
	j.end(0)
	want := []string{"/bin/hail", "--applet=inotifywait", "--foreground", "-d", "-o", "log", "d"}
	if !slices.Equal(b.argv, want) || !b.attr.Detach || !b.attr.Setsid {
		t.Errorf("-d ran %q with %+v, want %q", b.argv, b.attr, want)
	}

	j, _ = fake(t, all)
	j.inv.Runner = b
	j.start(false, "-d", "-o", "log", "d")
	j.end(1)
	if got := j.err.String(); !strings.Contains(got, "cannot go to the background") {
		t.Errorf("a standalone binary says %q", got)
	}
}
