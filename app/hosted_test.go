package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/console"
	"github.com/xo/hail/vfs"
)

// hostedScreen collects what a hosted shell shows.
type hostedScreen struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (s *hostedScreen) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.Write(p)
}

func (s *hostedScreen) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.String()
}

// hosted is a shell that runs for a host page, as main_js.go starts one.
type hosted struct {
	t      *testing.T
	scr    *hostedScreen
	c      *console.Console
	files  *vfs.Mem
	status chan int
}

// skipHostedOnWindows skips a test of the hosted shell on Windows. A host
// page runs the browser build, whose files have the paths of Unix, such as
// /tmp. A build for Windows reads a path by the rules of Windows, where /tmp
// has no volume and is not absolute, and no host page runs it.
func skipHostedOnWindows(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("a hosted shell runs in the browser build, with the paths of Unix")
	}
}

// startHosted starts a hosted shell with the command line args.
func startHosted(t *testing.T, args ...string) *hosted {
	t.Helper()
	skipHostedOnWindows(t)
	h := &hosted{t: t, scr: new(hostedScreen), files: vfs.NewMem(), status: make(chan int, 1)}
	h.c = console.New(h.scr, 80, 24)
	cfg := hostConfig{
		Args:    args,
		Env:     []string{"HOME=/home/user", "PS1=$ ", "TERM=xterm-256color"},
		Files:   h.files,
		Console: h.c,
	}
	go func() { h.status <- runHosted(cfg) }()
	t.Cleanup(h.c.Close)
	return h
}

// waitFor waits until the screen holds want after the first from bytes,
// and returns the length of the screen then.
func (h *hosted) waitFor(from int, want string) int {
	h.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		s := h.scr.String()
		if i := strings.Index(s[min(from, len(s)):], want); i >= 0 {
			return from + i + len(want)
		}
		time.Sleep(5 * time.Millisecond)
	}
	h.t.Fatalf("the screen does not show %q after byte %d: %q", want, from, h.scr.String())
	return 0
}

// wait returns the exit status of the shell.
func (h *hosted) wait() int {
	h.t.Helper()
	select {
	case st := <-h.status:
		return st
	case <-time.After(20 * time.Second):
		h.t.Fatalf("the shell did not end: %q", h.scr.String())
		return 0
	}
}

func TestHostedInteractive(t *testing.T) {
	h := startHosted(t)
	at := h.waitFor(0, "$ ")
	h.c.Input([]byte("f() { echo \"f:$1\"; }; f hi | while read l; do echo \"<$l>\"; done\r"))
	at = h.waitFor(at, "<f:hi>\r\n")
	at = h.waitFor(at, "$ ")
	// A builtin reads a line from the terminal, which echoes it.
	h.c.Input([]byte("read x; echo \"got $x\"\r"))
	time.Sleep(50 * time.Millisecond)
	h.c.Input([]byte("abc\r"))
	at = h.waitFor(at, "abc\r\ngot abc\r\n")
	at = h.waitFor(at, "$ ")
	h.c.Input([]byte("exit 3\r"))
	if st := h.wait(); st != 3 {
		t.Errorf("status = %d, want 3", st)
	}
}

func TestHostedInterrupt(t *testing.T) {
	h := startHosted(t)
	at := h.waitFor(0, "$ ")
	h.c.Input([]byte("while :; do :; done; echo after\r"))
	time.Sleep(100 * time.Millisecond)
	h.c.Input([]byte{0x03})
	at = h.waitFor(at, "^C")
	at = h.waitFor(at, "$ ")
	h.c.Input([]byte("echo $?\r"))
	h.waitFor(at, "130\r\n")
	if strings.Contains(h.scr.String(), "after\r\n") {
		t.Errorf("the list went on after Ctrl-C: %q", h.scr.String())
	}
	h.c.Close()
	h.wait()
}

// TestHostedInterruptApplet checks that Ctrl-C of the page ends an applet
// that runs in the foreground, as SIGINT ends it on a terminal.
func TestHostedInterruptApplet(t *testing.T) {
	waiter := &applet.Command{
		Name: "waiter",
		Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
			_, _ = io.WriteString(inv.Stdout, "waiting\n")
			select {
			case <-ctx.Done():
				var sc *applet.SignalCause
				if errors.As(context.Cause(ctx), &sc) {
					return applet.Killed(sc.Signal)
				}
				return applet.Exit(1)
			case <-time.After(20 * time.Second):
				return applet.Exit(0)
			}
		},
	}
	withTestApplets(t, waiter)
	h := startHosted(t)
	at := h.waitFor(0, "$ ")
	// The browser build runs an applet that no file names, as
	// applet_fallback does.
	h.c.Input([]byte("shopt -s applet_fallback; waiter; echo \"st=$?\"\r"))
	at = h.waitFor(at, "waiting\r\n")
	start := time.Now()
	h.c.Input([]byte{0x03})
	at = h.waitFor(at, "^C")
	at = h.waitFor(at, "$ ")
	if d := time.Since(start); d > 10*time.Second {
		t.Errorf("the applet ended %v after Ctrl-C, and not at once", d)
	}
	h.c.Input([]byte("echo \"after=$?\"\r"))
	h.waitFor(at, "after=130\r\n")
	h.c.Close()
	h.wait()
}

// withTestApplets makes the shells of a test run the applets cmds, and
// nothing else, until the test ends.
func withTestApplets(t *testing.T, cmds ...*applet.Command) {
	t.Helper()
	lookup, has, names := lookupApplet, hasApplets, appletNames
	t.Cleanup(func() { lookupApplet, hasApplets, appletNames = lookup, has, names })
	appletNames = func() []string {
		var list []string
		for _, cmd := range cmds {
			list = append(list, cmd.Name)
		}
		return list
	}
	lookupApplet = func(name string) *applet.Command {
		for _, cmd := range cmds {
			if cmd.Name == name {
				return cmd
			}
		}
		return nil
	}
	hasApplets = func() bool { return true }
}

// TestHostedAppletTerminal checks that an applet of a hosted shell finds
// the console as its terminal, opens a session on it, reads keys in raw
// mode through Session.Terminal, and gives the console back to the shell.
func TestHostedAppletTerminal(t *testing.T) {
	liner := &applet.Command{
		Name: "liner",
		Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
			if !inv.IsTerminal(0) || !inv.IsTerminal(1) {
				inv.Errorf("not a terminal\n")
				return applet.Exit(1)
			}
			sess, err := inv.OpenSession(inv.Stdin, inv.Stdout)
			if err != nil {
				inv.Errorf("%v\n", err)
				return applet.Exit(1)
			}
			defer sess.Close()
			lt := sess.Terminal(ctx, inv.Stdout)
			if err := lt.SetRaw(true); err != nil {
				inv.Errorf("%v\n", err)
				return applet.Exit(1)
			}
			cols, rows := lt.Size()
			fmt.Fprintf(lt, "size %dx%d\n", cols, rows)
			var line []byte
			b := make([]byte, 16)
			told := false
			for !bytes.HasSuffix(line, []byte("\r")) {
				n, err := lt.Read(b)
				if err != nil {
					inv.Errorf("%v\n", err)
					return applet.Exit(1)
				}
				line = append(line, b[:n]...)
				if !told && bytes.Contains(line, []byte("c")) {
					// The test resizes the console now. The next Read
					// sees it before the Enter that follows.
					fmt.Fprintf(lt, "have c\n")
					told = true
				}
			}
			select {
			case <-lt.Resized():
			default:
				inv.Errorf("no resize\n")
				return applet.Exit(1)
			}
			cols, _ = lt.Size()
			fmt.Fprintf(lt, "got %q, width %d\n", line, cols)
			return applet.Exit(0)
		},
	}
	withTestApplets(t, liner)
	h := startHosted(t)
	at := h.waitFor(0, "$ ")
	h.c.Input([]byte("shopt -s applet_fallback; liner; echo \"st=$?\"\r"))
	at = h.waitFor(at, "size 80x24\r\n")
	// In raw mode, the console does not echo, and Ctrl-C is a key.
	h.c.Input([]byte("ab\x03c"))
	at = h.waitFor(at, "have c\r\n")
	h.c.Resize(100, 30)
	h.c.Input([]byte("\r"))
	at = h.waitFor(at, "got \"ab\\x03c\\r\", width 100\r\n")
	at = h.waitFor(at, "st=0\r\n")
	at = h.waitFor(at, "$ ")
	h.c.Input([]byte("echo \"back\"\r"))
	h.waitFor(at, "back\r\n")
	if strings.Contains(h.scr.String(), "ab^C") {
		t.Errorf("the console echoed the keys of raw mode: %q", h.scr.String())
	}
	h.c.Close()
	h.wait()
}

// TestHostedNestedShell checks that sh -c and an interactive hail run as
// new shells in the process of the shell, where hail cannot start a
// process, as in the browser build.
func TestHostedNestedShell(t *testing.T) {
	// shout runs sh -c through its runner, as a guest runs a command of
	// the shell, such as \! of usql.
	shout := &applet.Command{
		Name: "shout",
		Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
			if inv.Runner == nil {
				inv.Errorf("no runner\n")
				return applet.Exit(1)
			}
			res, err := inv.Runner.Run(ctx, inv, []string{"sh", "-c", "echo \"via runner $1\"; exit 5", "sh", inv.Args[1]})
			if err != nil {
				inv.Errorf("%v\n", err)
				return applet.Exit(1)
			}
			fmt.Fprintf(inv.Stdout, "runner st=%d\n", res.Status)
			return applet.Exit(0)
		},
	}
	withTestApplets(t, shout)
	start := canStart
	t.Cleanup(func() { canStart = start })
	canStart = false
	h := startHosted(t)
	at := h.waitFor(0, "$ ")
	h.c.Input([]byte("shopt -s applet_fallback; x=out; export y=env; sh -c 'echo \"[$0] [$x] [$y] $(pwd)\"; exit 3' name; echo \"st=$?\"\r"))
	at = h.waitFor(at, "[name] [] [env] /home/user\r\n")
	at = h.waitFor(at, "st=3\r\n")
	at = h.waitFor(at, "$ ")
	h.c.Input([]byte("shout arg\r"))
	at = h.waitFor(at, "via runner arg\r\n")
	at = h.waitFor(at, "runner st=5\r\n")
	at = h.waitFor(at, "$ ")
	h.c.Input([]byte("PS1='in$ ' hail --norc\r"))
	at = h.waitFor(at, "in$ ")
	h.c.Input([]byte("echo \"inner $y\"; exit 4\r"))
	at = h.waitFor(at, "inner env\r\n")
	at = h.waitFor(at, "$ ")
	h.c.Input([]byte("echo \"after=$?\"\r"))
	h.waitFor(at, "after=4\r\n")
	h.c.Close()
	h.wait()
}

func TestHostedCommand(t *testing.T) {
	h := startHosted(t, "hail", "-c", `echo one > f; echo two >> f; while read l; do echo "[$l]"; done < f; cd /; pwd; nosuch; echo "st=$?"`)
	if st := h.wait(); st != 0 {
		t.Errorf("status = %d, want 0", st)
	}
	out := h.scr.String()
	for _, want := range []string{"[one]\r\n[two]\r\n/\r\n", "nosuch: command not found\r\n", "st=127\r\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("screen = %q, want it to hold %q", out, want)
		}
	}
	// The file is in the memory of the file system, in the directory of
	// $HOME.
	data, err := fs.ReadFile(h.files, "home/user/f")
	if err != nil || string(data) != "one\ntwo\n" {
		t.Errorf("home/user/f = %q, %v, want %q", data, err, "one\ntwo\n")
	}
}

func TestWriteFile(t *testing.T) {
	skipHostedOnWindows(t)
	m := vfs.NewMem()
	if err := writeFile(m, "/a/b/c.sh", []byte("echo hi\n")); err != nil {
		t.Fatal(err)
	}
	data, err := fs.ReadFile(m, "a/b/c.sh")
	if err != nil || string(data) != "echo hi\n" {
		t.Errorf("a/b/c.sh = %q, %v", data, err)
	}
	if err := mkdirAll(m, "/a/b/c.sh/d"); err == nil {
		t.Error("mkdirAll under a file did not fail")
	}
}
