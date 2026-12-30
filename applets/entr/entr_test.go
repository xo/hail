package entr

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/proc"
	"github.com/xo/hail/vfs"
)

// bound is the longest wait of a test. A test goes on as soon as what it waits
// for is there.
const bound = 20 * time.Second

// echoVar is the variable that makes the binary of the tests a program that
// writes its arguments and the variable PAGER.
const echoVar = "HAIL_ENTR_ECHO"

// TestMain runs that program, and lets the binary be the starter of proc.
func TestMain(m *testing.M) {
	if os.Getenv(echoVar) != "" {
		fmt.Printf("run %s %s\n", strings.Join(os.Args[1:], " "), os.Getenv("PAGER"))
		os.Exit(7)
	}
	proc.RunStarter(os.Args)
	os.Exit(m.Run())
}

// TestGolden runs the cases of entr and compares the answers with entr.
func TestGolden(t *testing.T) {
	applettest.GoldenRunner(t, Entr, "entr", applettest.Programs{})
}

// program is one run of the command.
type program struct {
	argv []string
	attr applet.ProcAttr
	inv  *applet.Invocation
	// end ends the run with a result. A signal ends it too.
	end chan applet.Result
	// got gets each signal of the run.
	got chan syscall.Signal
	// waits is how many times entr waited for events before the run.
	waits int
}

// programs is a runner that gives each run to the test. do is what each run
// does in place of a wait for the test, when it is not nil.
type programs struct {
	runs    chan *program
	watches *applettest.Watches
	do      func(p *program) (applet.Result, error)
}

func (r *programs) Run(ctx context.Context, inv *applet.Invocation, argv []string) (applet.Result, error) {
	return r.RunAttr(ctx, inv, argv, applet.ProcAttr{})
}

func (r *programs) RunAttr(ctx context.Context, inv *applet.Invocation, argv []string, attr applet.ProcAttr) (applet.Result, error) {
	p := &program{argv: argv, attr: attr, inv: inv, end: make(chan applet.Result, 1), got: make(chan syscall.Signal, 8), waits: r.watches.Waits()}
	select {
	case r.runs <- p:
	default:
		return applet.Result{}, errors.New("too many runs")
	}
	if r.do != nil {
		return r.do(p)
	}
	select {
	case res := <-p.end:
		return res, nil
	case sig := <-attr.Signals:
		p.got <- sig
		return applet.Killed(sig), nil
	case <-ctx.Done():
		return applet.Killed(syscall.SIGKILL), nil
	}
}

// job is a run of entr on the folder dir, with its events from watches.
type job struct {
	t        *testing.T
	dir      string
	out, err applettest.Output
	inv      *applet.Invocation
	watches  *applettest.Watches
	programs *programs
	signals  *applettest.Signals
	cancel   context.CancelCauseFunc
	done     chan applet.Result
}

// newJob makes a run with the files names in a new folder. Its watcher tells
// the events tells. Each run of the command ends at once when quick is true.
func newJob(t *testing.T, tells applet.WatchMask, quick bool, names ...string) *job {
	t.Helper()
	j := &job{
		t: t, dir: t.TempDir(), done: make(chan applet.Result, 1),
		watches: applettest.NewWatches(tells), signals: applettest.NewSignals(),
		programs: &programs{runs: make(chan *program, 32)},
	}
	j.programs.watches = j.watches
	if quick {
		j.programs.do = func(*program) (applet.Result, error) { return applet.Exit(0), nil }
	}
	for _, n := range names {
		j.write(n, "")
	}
	dir := j.dir
	if runtime.GOOS == "windows" {
		dir = vfs.HostMSYS().Shell(dir)
	}
	j.inv = &applet.Invocation{
		Stdin: strings.NewReader(strings.Join(names, "\n") + "\n"), Stdout: &j.out, Stderr: &j.err,
		FS: vfs.OS(), Dir: dir, Env: applet.Environ{"LC_ALL=C"}, Umask: 0o22,
		Host: applet.SystemHost(), Runner: j.programs, Catcher: j.signals, Applet: "entr", Direct: true,
	}
	j.inv.Host.Watcher = j.watches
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

// write writes data to the file name.
func (j *job) write(name, data string) {
	j.t.Helper()
	j.must(os.WriteFile(j.path(name), []byte(data), 0o644))
}

// start starts entr with args. With -p it waits until entr waits for changes
// for the second time, because entr drops those of the first moment.
func (j *job) start(args ...string) {
	j.t.Helper()
	ctx, cancel := context.WithCancelCause(j.t.Context())
	j.cancel = cancel
	j.inv.Args = append([]string{"entr"}, args...)
	go func() { j.done <- Entr.Run(ctx, j.inv) }()
	j.t.Cleanup(func() { cancel(nil) })
	if slices.Contains(args, "-p") {
		j.must(j.watches.WaitWaits(2, bound))
	}
}

// run waits for the next run of the command.
func (j *job) run() *program {
	j.t.Helper()
	select {
	case p := <-j.programs.runs:
		return p
	case res := <-j.done:
		j.done <- res
		select {
		case p := <-j.programs.runs:
			return p
		default:
		}
		j.t.Fatalf("entr ended with %+v and the messages %q in place of a run", res, j.err.String())
	case <-time.After(bound):
		j.t.Fatalf("no run in %v, with the messages %q", bound, j.err.String())
	}
	return nil
}

// want waits for the next run, and compares its arguments.
func (j *job) want(argv ...string) *program {
	j.t.Helper()
	p := j.run()
	if !slices.Equal(p.argv, argv) {
		j.t.Errorf("entr ran %q, want %q", p.argv, argv)
	}
	return p
}

// idle waits until entr waits for the changes after the run p. The first wait
// takes those that came during the run.
func (j *job) idle(p *program) {
	j.t.Helper()
	j.must(j.watches.WaitWaits(p.waits+2, bound))
}

// send sends the events mask of the n-th watch of the file name.
func (j *job) send(name string, n int, mask applet.WatchMask) {
	j.t.Helper()
	id, _, err := j.watches.WaitWatch(name, n, bound)
	j.must(err)
	j.watches.Send(applet.WatchEvent{ID: id, Mask: mask})
}

// end waits for the end of entr, and compares its result. Every run of the
// command must be read before.
func (j *job) end(want applet.Result) {
	j.t.Helper()
	select {
	case res := <-j.done:
		if res != want {
			j.t.Errorf("entr ended with %+v, want %+v, and the messages %q", res, want, j.err.String())
		}
	case <-time.After(bound):
		j.t.Fatalf("entr did not end in %v, with the messages %q", bound, j.err.String())
	}
	select {
	case p := <-j.programs.runs:
		j.t.Errorf("entr also ran %q", p.argv)
	default:
	}
}

// quit ends entr with SIGINT, as Ctrl-C does.
func (j *job) quit() {
	j.t.Helper()
	j.signals.Send(applet.SIGINT)
	j.end(applet.Exit(0))
}

// linux holds the events that Linux tells.
const linux = applet.WatchAll

// others holds the events of a system that does not tell the close of a file.
const others = linux &^ (applet.WatchOpen | applet.WatchAccess | applet.WatchCloseWrite | applet.WatchCloseNoWrite)

// TestRuns checks the first run, the run after a change, and the name of /_.
func TestRuns(t *testing.T) {
	j := newJob(t, linux, true, "f", "g")
	j.start("-n", "echo", "/_", "a/_", "/_")
	j.idle(j.want("echo", "f", "a/_", "/_"))
	j.send("g", 1, applet.WatchCloseWrite)
	j.want("echo", "g", "a/_", "/_")
	j.quit()

	j = newJob(t, linux, true, "f", "g")
	j.start("-n", "-p", "echo", "/_")
	j.send("g", 1, applet.WatchCloseWrite)
	j.want("echo", "g")
	j.quit()
}

// TestShell checks the command of -s, and the variable PAGER.
func TestShell(t *testing.T) {
	j := newJob(t, linux, true, "f")
	j.start("-n", "-s", "make; echo $0")
	p := j.want("/bin/sh", "-c", "make; echo $0", "f")
	if got := p.inv.Env.Get("PAGER"); got != "/bin/cat" {
		t.Errorf("PAGER is %q", got)
	}
	j.quit()

	j = newJob(t, linux, true, "f")
	j.inv.Env = append(j.inv.Env, "SHELL=/bin/zsh", "PAGER=less")
	j.start("-n", "-s", "make")
	p = j.want("/bin/zsh", "-c", "make", "f")
	if got := p.inv.Env.Get("PAGER"); got != "less" {
		t.Errorf("PAGER is %q", got)
	}
	j.quit()
}

// TestModes checks which events of the attributes start the command: a new
// mode does, and a new time does not.
func TestModes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a file of Windows has no mode of Unix")
	}
	j := newJob(t, linux, true, "f", "g")
	j.start("-n", "-p", "echo", "/_")
	// The attributes of f do not change, so only g starts the command.
	j.send("f", 1, applet.WatchAttrib)
	j.must(os.Chmod(j.path("g"), 0o700))
	j.send("g", 1, applet.WatchAttrib)
	j.want("echo", "g")
	j.quit()
}

// TestDuring checks the changes that come while the command runs. entr drops
// them, and takes them with -a.
func TestDuring(t *testing.T) {
	for _, all := range []bool{false, true} {
		j := newJob(t, linux, false, "f", "g")
		args := []string{"-n", "echo", "/_"}
		if all {
			args = append([]string{"-a"}, args...)
		}
		j.start(args...)
		p := j.want("echo", "f")
		j.send("g", 1, applet.WatchCloseWrite)
		p.end <- applet.Exit(0)
		if all {
			p = j.want("echo", "g")
			p.end <- applet.Exit(0)
			j.quit()
			continue
		}
		// entr takes the change of g, waits a moment for more, and then waits
		// for the next change.
		j.must(j.watches.WaitWaits(p.waits+3, bound))
		j.quit()
	}
}

// TestOnce checks the statuses of -z.
func TestOnce(t *testing.T) {
	for _, tt := range []struct {
		args []string
		res  applet.Result
		err  error
		want int
	}{
		{[]string{"-z"}, applet.Exit(0), nil, 0},
		{[]string{"-z"}, applet.Exit(7), nil, 7},
		{[]string{"-z"}, applet.Killed(syscall.SIGKILL), nil, 137},
		{[]string{"-z", "-r"}, applet.Exit(3), nil, 3},
		{[]string{"-z"}, applet.Result{}, &fs.PathError{Op: "exec", Path: "x", Err: syscall.ENOENT}, 1},
	} {
		j := newJob(t, linux, true, "f")
		j.programs.do = func(*program) (applet.Result, error) { return tt.res, tt.err }
		j.start(append(append([]string{"-n"}, tt.args...), "x")...)
		j.want("x")
		j.end(applet.Exit(tt.want))
		if tt.err != nil && !strings.HasPrefix(j.err.String(), "entr: exec x: ") {
			t.Errorf("a command that is not there gives the messages %q", j.err.String())
		}
	}
}

// TestRestart checks that -r ends the command with its process group before
// the next run, with the signal of ENTR_RESTART_SIGNAL.
func TestRestart(t *testing.T) {
	for _, tt := range []struct {
		env  string
		want syscall.Signal
	}{{"", syscall.SIGTERM}, {"HUP", applet.SIGHUP}, {"SIGINT", applet.SIGINT}} {
		j := newJob(t, linux, false, "f")
		if tt.env != "" {
			j.inv.Env = append(j.inv.Env, "ENTR_RESTART_SIGNAL="+tt.env)
		}
		j.start("-n", "-r", "serve")
		p := j.want("serve")
		if !p.attr.NewGroup {
			t.Error("the command has no process group of its own")
		}
		if data, err := io.ReadAll(p.inv.Stdin); err != nil || len(data) > 0 {
			t.Errorf("the standard input of the command gives %q, %v", data, err)
		}
		// With -r, the first wait can come before the run.
		j.must(j.watches.WaitWaits(2, bound))
		j.send("f", 1, applet.WatchCloseWrite)
		next := j.want("serve")
		for _, p := range []*program{p, next} {
			if p == next {
				j.quit()
			}
			select {
			case sig := <-p.got:
				if sig != tt.want {
					t.Errorf("the command got %v, want %v", sig, tt.want)
				}
			default:
				t.Error("the command got no signal")
			}
		}
	}
}

// TestRename checks an editor that writes a new file and gives it the old
// name: entr watches the new file.
func TestRename(t *testing.T) {
	j := newJob(t, linux, true, "f")
	j.start("-n", "-p", "echo", "/_")
	j.write("new", "new")
	id, _, err := j.watches.WaitWatch("f", 1, bound)
	j.must(err)
	j.must(os.Rename(j.path("new"), j.path("f")))
	j.watches.Send(applet.WatchEvent{ID: id, Mask: applet.WatchAttrib}, applet.WatchEvent{ID: id, Mask: applet.WatchDeleteSelf})
	j.idle(j.want("echo", "f"))
	j.send("f", 2, applet.WatchCloseWrite)
	j.want("echo", "f")
	j.quit()
}

// TestGone checks a file that goes and does not come back.
func TestGone(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake watcher takes a path that is not there")
	}
	j := newJob(t, linux, true, "f")
	j.inv.Host.Watcher = &statWatches{j.watches}
	j.start("-n", "-p", "echo")
	id, _, err := j.watches.WaitWatch("f", 1, bound)
	j.must(err)
	j.must(os.Remove(j.path("f")))
	j.watches.Send(applet.WatchEvent{ID: id, Mask: applet.WatchDeleteSelf})
	j.end(applet.Exit(1))
	if got := j.err.String(); got != "entr: cannot open 'f': No such file or directory\n" {
		t.Errorf("got the messages %q", got)
	}
}

// statWatches is a watcher that fails for a file that is not there.
type statWatches struct {
	*applettest.Watches
}

func (w *statWatches) OpenWatch() (applet.FileWatch, error) { return w, nil }

func (w *statWatches) Add(path string, mask applet.WatchMask) (int, error) {
	if _, err := os.Lstat(path); err != nil {
		return 0, err
	}
	return w.Watches.Add(path, mask)
}

// TestFolders checks -d: a new file ends entr with the status 2, after the
// command for -p, and a file that starts with a dot counts for -dd only.
func TestFolders(t *testing.T) {
	for _, tt := range []struct {
		args []string
		name string
		runs int
		end  bool
	}{
		{[]string{"-d"}, "new", 1, true},
		{[]string{"-d"}, ".new", 0, false},
		{[]string{"-d", "-d"}, ".new", 1, true},
		{[]string{"-d", "-r"}, "new", 0, true},
	} {
		j := newJob(t, linux, true, "f")
		j.must(os.Mkdir(j.path("d"), 0o755))
		j.write("d/f", "")
		j.inv.Stdin = strings.NewReader("d/f\n")
		j.start(append(append([]string{"-n", "-p"}, tt.args...), "echo")...)
		id, _, err := j.watches.WaitWatch("d", 1, bound)
		j.must(err)
		j.write("d/"+tt.name, "")
		j.watches.Send(applet.WatchEvent{ID: id, Mask: applet.WatchCreate, Name: tt.name})
		for range tt.runs {
			j.want("echo")
		}
		if !tt.end {
			// entr took the event when it runs the command for the next one.
			j.send("d/f", 1, applet.WatchCloseWrite)
			j.want("echo")
			j.quit()
			continue
		}
		j.end(applet.Exit(2))
		if got := j.err.String(); got != "entr: directory altered\n" {
			t.Errorf("%q: got the messages %q", tt.args, got)
		}
	}
}

// TestLostEvents checks that a full queue gives a message, starts the command
// and makes entr watch each file again.
func TestLostEvents(t *testing.T) {
	j := newJob(t, linux, true, "f", "g")
	j.start("-n", "-p", "echo")
	for _, n := range []string{"f", "g"} {
		_, _, err := j.watches.WaitWatch(n, 1, bound)
		j.must(err)
	}
	j.watches.Send(applet.WatchEvent{ID: -1, Mask: applet.WatchOverflow})
	j.want("echo")
	for _, n := range []string{"f", "g"} {
		_, _, err := j.watches.WaitWatch(n, 2, bound)
		j.must(err)
	}
	j.quit()
	if got := j.err.String(); !strings.Contains(got, "events were lost") {
		t.Errorf("the messages %q do not tell the loss", got)
	}
}

// TestWrites checks that entr waits for the close of a file where the system
// tells it, and for the write elsewhere.
func TestWrites(t *testing.T) {
	for _, tt := range []struct {
		tells applet.WatchMask
		env   string
		want  bool
	}{{linux, "", false}, {others, "", true}, {linux, "ENTR_INOTIFY_WORKAROUND=1", true}} {
		j := newJob(t, tt.tells, true, "f")
		if tt.env != "" {
			j.inv.Env = append(j.inv.Env, tt.env)
		}
		j.start("-n", "-p", "echo")
		_, mask, err := j.watches.WaitWatch("f", 1, bound)
		j.must(err)
		if got := mask&applet.WatchModify != 0; got != tt.want {
			t.Errorf("tells %#x, %q: the mask %#x has the writes: %t, want %t", tt.tells, tt.env, mask, got, tt.want)
		}
		j.quit()
	}
}

// TestSignals checks what each signal does to entr.
func TestSignals(t *testing.T) {
	for _, tt := range []struct {
		sig  syscall.Signal
		want applet.Result
	}{{applet.SIGINT, applet.Exit(0)}, {applet.SIGHUP, applet.Exit(0)}, {syscall.SIGTERM, applet.Killed(syscall.SIGTERM)}} {
		j := newJob(t, linux, true, "f")
		j.start("-n", "echo")
		j.want("echo")
		j.signals.Send(tt.sig)
		j.end(tt.want)

		// The end of the context does the same, as in the shell.
		j = newJob(t, linux, false, "f")
		j.start("-n", "echo")
		j.want("echo")
		j.cancel(&applet.SignalCause{Signal: tt.sig})
		j.end(tt.want)
	}
}

// TestClear checks what -c writes.
func TestClear(t *testing.T) {
	for _, tt := range []struct{ arg, want string }{{"-c", "\x1b[2J\x1b[H"}, {"-cc", "\x1b[2J\x1b[3J\x1b[H"}} {
		j := newJob(t, linux, true, "f")
		j.start("-n", "-z", tt.arg, "echo")
		j.want("echo")
		j.end(applet.Exit(0))
		if got := j.out.String(); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.arg, got, tt.want)
		}
	}
}

// TestStatus checks -x: the script that entr writes, and the lines that it
// gives awk.
func TestStatus(t *testing.T) {
	for _, tt := range []struct {
		arg  string
		res  applet.Result
		safe bool
		want string
	}{{"-x", applet.Exit(3), true, "exit|3|make\n"}, {"-xx", applet.Killed(syscall.SIGKILL), false, "signal|9|make\n"}} {
		j := newJob(t, linux, true, "f")
		var lines string
		var once sync.Once
		j.programs.do = func(p *program) (applet.Result, error) {
			if p.argv[0] != "awk" {
				return tt.res, nil
			}
			data, err := io.ReadAll(p.inv.Stdin)
			once.Do(func() { lines = string(data) })
			return applet.Exit(0), err
		}
		j.inv.Env = append(j.inv.Env, "HOME=home")
		j.must(os.Mkdir(j.path("home"), 0o755))
		j.start("-n", "-z", tt.arg, "bin/make")
		for range 2 {
			// awk and the command can come in either order.
			if p := j.run(); p.argv[0] == "awk" {
				want := []string{"awk", "-F", "|", "-f", "home/.entr/status.awk"}
				if !slices.Equal(p.argv[:5], want) || (len(p.argv) == 6) != tt.safe {
					t.Errorf("%s: awk got %q", tt.arg, p.argv)
				}
			}
		}
		j.end(applet.Exit(tt.res.Status))
		if lines != tt.want {
			t.Errorf("%s: awk read %q, want %q", tt.arg, lines, tt.want)
		}
		if got := j.out.String(); got != "entr: created 'home/.entr/status.awk'\n" {
			t.Errorf("%s: the output is %q", tt.arg, got)
		}
		script, err := os.ReadFile(j.path("home/.entr/status.awk"))
		if err != nil || string(script) != statusScript {
			t.Errorf("%s: the script holds %q, %v", tt.arg, script, err)
		}
	}
}

// ttyNamespace is a namespace with a terminal at /dev/tty.
type ttyNamespace struct {
	vfs.Namespace
	dev fs.FS
}

func (n ttyNamespace) Resolve(p string) (fs.FS, string, error) {
	if p == "/dev/tty" {
		return n.dev, "tty", nil
	}
	return n.Namespace.Resolve(p)
}

// consoleTerms gives the session of each file to the console.
type consoleTerms struct {
	*applettest.Terms
	con *applettest.Console
}

func (c consoleTerms) OpenSession(_, _ any, o applet.SessionOptions) (applet.TerminalSession, error) {
	return c.Terms.OpenSession(c.con, c.con, o)
}

// TestKeys checks the keys of the terminal, and that the command gets the
// terminal in its own mode.
func TestKeys(t *testing.T) {
	j := newJob(t, linux, false, "f")
	con := applettest.NewConsole(applet.WinSize{Cols: 80, Rows: 24})
	mem := vfs.NewMem()
	j.must(applettest.MakeTree(mem, ".", []applettest.File{{Path: "tty"}}, 0))
	j.inv.FS = ttyNamespace{vfs.OS(), mem}
	j.inv.Host.Terms = consoleTerms{con.Terms, con}
	j.start("-p", "less")
	j.must(con.WaitOpened(bound))
	con.Type("x", " ")
	p := j.want("less")
	if m, ok := con.Mode(); !ok || !m.Lines || !m.Echo {
		t.Errorf("the mode during the command is %+v", m)
	}
	p.end <- applet.Exit(0)
	j.must(con.WaitIdle(bound))
	if m, ok := con.Mode(); !ok || m.Lines || m.Echo || !m.Signals {
		t.Errorf("the mode between the runs is %+v", m)
	}
	con.Type("q")
	j.end(applet.Exit(0))
}

// real makes a run with the watcher and the programs of the system.
func real(t *testing.T, names ...string) *job {
	t.Helper()
	host := applet.SystemHost()
	if host.Watcher == nil {
		t.Skip("this system tells no changes of files")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	j := newJob(t, 0, false, names...)
	j.inv.Host.Watcher = host.Watcher
	j.inv.Runner = &applet.ProcessRunner{Umask: 0o22, Starter: self}
	j.inv.Env = append(applet.Environ(os.Environ()), "LC_ALL=C", echoVar+"=1", "PAGER=p")
	return j
}

// exe returns the path of the binary of the tests for the command.
func exe(t *testing.T) string {
	t.Helper()
	p, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		return vfs.HostMSYS().Shell(p)
	}
	return p
}

// TestRealWrites writes real files, also as an editor does, which gives a new
// file the old name.
func TestRealWrites(t *testing.T) {
	j := real(t, "f", "g")
	j.start("-n", exe(t), "/_")
	j.must(j.out.Wait("run f p\n", 1, bound))
	// A change just after the end of a run belongs to that run, so the test
	// writes until the next run comes.
	again := func(want string, n int, change func(i int)) {
		t.Helper()
		var err error
		for i := range 100 {
			change(i)
			if err = j.out.Wait(want, n, bound/100); err == nil {
				return
			}
		}
		t.Fatalf("%v, and the messages %q", err, j.err.String())
	}
	again("run g p\n", 1, func(i int) { j.write("g", fmt.Sprint(i)) })
	n := strings.Count(j.out.String(), "run f p\n")
	for k := range 2 {
		again("run f p\n", n+1+k, func(i int) {
			j.write("f~", fmt.Sprint(i))
			j.must(os.Rename(j.path("f~"), j.path("f")))
		})
		n = max(n, strings.Count(j.out.String(), "run f p\n")-1-k)
	}
	j.quit()
}

// TestRealFolder makes a new file next to a watched one.
func TestRealFolder(t *testing.T) {
	j := real(t, "f")
	j.start("-n", "-d", exe(t), "x")
	j.must(j.out.Wait("run x p\n", 1, bound))
	// A file that comes just after the run belongs to the run.
	for i := 0; i < 100 && j.err.Wait("altered", 1, bound/100) != nil; i++ {
		j.write(fmt.Sprintf("new%d", i), "")
	}
	j.end(applet.Exit(2))
	if got := j.err.String(); got != "entr: directory altered\n" {
		t.Errorf("got the messages %q", got)
	}
}

// TestRealOnce checks the status of a real program.
func TestRealOnce(t *testing.T) {
	for _, args := range [][]string{{"-n", "-z"}, {"-n", "-z", "-r"}} {
		j := real(t, "f")
		j.start(append(args, exe(t), "/_")...)
		j.end(applet.Exit(7))
		if got := j.out.String(); got != "run f p\n" {
			t.Errorf("%q: got the output %q", args, got)
		}
	}
}
