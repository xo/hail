package applet_test

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// These tests check the list of the files that a signal removes (W318), with
// applets that hold one step each. The package applets tests the real ones.

// TestMain runs an applet of this file when a test of signals started the
// process, and runs the tests otherwise.
func TestMain(m *testing.M) {
	applettest.SignalChild(secondSignal, ignoredSignal, ownSignal, keepsFile)
	applettest.SelfMain(m)
}

// say writes a line for the test to the standard error.
func say(inv *applet.Invocation, line string) {
	fmt.Fprintln(inv.Stderr, line)
}

// open makes the unfinished file tmp.
func open(inv *applet.Invocation) (done func()) {
	f, done, err := inv.OpenUnfinished("tmp", vfs.O_WRONLY|vfs.O_CREATE|vfs.O_EXCL, 0o600)
	if err != nil {
		say(inv, err.Error())
		os.Exit(97)
	}
	_ = f.Close()
	return done
}

// hang waits for longer than a test takes.
func hang() applet.Result {
	time.Sleep(time.Minute)
	return applet.Exit(99)
}

// slowRemove is a namespace of one file system that says when it removes a
// file, and waits for the end of the standard input before it does.
type slowRemove struct {
	vfs.Namespace
	inv     *applet.Invocation
	started chan struct{}
}

func (s *slowRemove) Resolve(p string) (fs.FS, string, error) {
	fsys, name, err := s.Namespace.Resolve(p)
	return slowFS{fsys, s}, name, err
}

type slowFS struct {
	fs.FS
	s *slowRemove
}

func (f slowFS) OpenFile(name string, flag int, perm fs.FileMode) (vfs.File, error) {
	return vfs.OpenFile(f.FS, name, flag, perm)
}

func (f slowFS) Remove(name string) error {
	say(f.s.inv, "removing")
	close(f.s.started)
	_, _ = io.Copy(io.Discard, f.s.inv.Stdin)
	return vfs.Remove(f.FS, name)
}

// secondSignal takes its file off the list while a signal removes the file.
// It must get no further.
var secondSignal = &applet.Command{Name: "second", Run: func(_ context.Context, inv *applet.Invocation) applet.Result {
	s := &slowRemove{Namespace: inv.FS, inv: inv, started: make(chan struct{})}
	inv.FS = s
	done := open(inv)
	say(inv, "ready")
	<-s.started
	done()
	say(inv, "past done")
	return applet.Exit(0)
}}

// TestSecondSignal checks that a second signal does not end the process while
// the first one removes the files, and that the applet does not go on past
// done.
func TestSecondSignal(t *testing.T) {
	dir := t.TempDir()
	p := applettest.SignalCase{Cmd: secondSignal, Step: applettest.Never, Open: true}.Start(t, dir)
	wantLine(t, p, "ready")
	first, second := syscall.SIGTERM, applet.SIGINT
	if runtime.GOOS == "windows" {
		first = applet.SIGINT
	}
	p.Send(t, first)
	wantLine(t, p, "removing")
	p.Send(t, second)
	p.CloseStdin()
	st, rest := p.End(t)
	if st.Signal != first || rest != "" {
		t.Errorf("the applet ended with %v, %q, want the signal %v", st, rest, first)
	}
	wantFile(t, dir, false)
}

// ignoredSignal ignores SIGINT, as a program does that a script starts with &.
var ignoredSignal = &applet.Command{Name: "ignored", Run: func(_ context.Context, inv *applet.Invocation) applet.Result {
	signal.Ignore(syscall.SIGINT)
	open(inv)
	say(inv, "ready")
	return hang()
}}

// TestIgnoredSignal checks that a signal that the process ignores removes
// nothing and stays ignored.
func TestIgnoredSignal(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not tell which signals a process ignores")
	}
	dir := t.TempDir()
	p := applettest.SignalCase{Cmd: ignoredSignal, Step: applettest.Never}.Start(t, dir)
	wantLine(t, p, "ready")
	p.Send(t, applet.SIGINT)
	p.Send(t, syscall.SIGTERM)
	if st, rest := p.End(t); st.Signal != syscall.SIGTERM || rest != "" {
		t.Errorf("the applet ended with %v, %q, want the signal %v", st, rest, syscall.SIGTERM)
	}
	wantFile(t, dir, false)
}

// ownSignal takes SIGINT itself, once, and leaves the next one to the list.
var ownSignal = &applet.Command{Name: "own", Run: func(_ context.Context, inv *applet.Invocation) applet.Result {
	open(inv)
	ch, stop := inv.WatchSignals(applet.SIGINT)
	say(inv, "ready")
	<-ch
	stop()
	stop()
	_, err := inv.Stat("tmp")
	say(inv, fmt.Sprintf("caught, %v", err))
	return hang()
}}

// TestWatchedSignal checks that a signal that the applet takes itself removes
// nothing, until the applet no longer takes it.
func TestWatchedSignal(t *testing.T) {
	dir := t.TempDir()
	p := applettest.SignalCase{Cmd: ownSignal, Step: applettest.Never}.Start(t, dir)
	wantLine(t, p, "ready")
	p.Send(t, applet.SIGINT)
	wantLine(t, p, "caught, <nil>")
	p.Send(t, applet.SIGINT)
	if st, rest := p.End(t); st.Signal != applet.SIGINT || rest != "" {
		t.Errorf("the applet ended with %v, %q, want the signal %v", st, rest, applet.SIGINT)
	}
	wantFile(t, dir, false)
}

// keepsFile opens files that no signal removes: one that is finished, one
// that the applet opened without the list, and a device.
var keepsFile = &applet.Command{Name: "keeps", Run: func(_ context.Context, inv *applet.Invocation) applet.Result {
	open(inv)()
	if f, err := inv.OpenFile("plain", vfs.O_WRONLY|vfs.O_CREATE, 0o600); err == nil {
		_ = f.Close()
	}
	if _, _, err := inv.OpenUnfinished("/dev/null", vfs.O_WRONLY, 0); err != nil {
		say(inv, err.Error())
	}
	say(inv, "ready")
	return hang()
}}

// TestFinishedFile checks that a signal leaves a file that is finished and a
// file that is not on the list.
func TestFinishedFile(t *testing.T) {
	dir := t.TempDir()
	p := applettest.SignalCase{Cmd: keepsFile, Step: applettest.Never}.Start(t, dir)
	wantLine(t, p, "ready")
	p.Send(t, applet.SIGINT)
	if st, rest := p.End(t); st.Signal != applet.SIGINT || rest != "" {
		t.Errorf("the applet ended with %v, %q, want the signal %v", st, rest, applet.SIGINT)
	}
	wantFile(t, dir, true)
	if _, err := os.Stat(filepath.Join(dir, "plain")); err != nil {
		t.Error(err)
	}
}

// TestNoUnfinishedFile checks that an applet that is a process of its own
// starts no goroutine before it opens an unfinished file, and that an applet
// in the shell never does.
func TestNoUnfinishedFile(t *testing.T) {
	before := runtime.NumGoroutine()
	whole := applet.Process(&applet.Command{Name: "test"})
	if f, err := whole.Open(os.DevNull); err == nil {
		_ = f.Close()
	}
	mem := vfs.NewMem()
	shell := &applet.Invocation{FS: applettest.System(mem), Dir: "/"}
	f, done, err := shell.OpenUnfinished("tmp", vfs.O_WRONLY|vfs.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	done()
	if after := runtime.NumGoroutine(); after > before {
		t.Errorf("%d goroutines run, and %d ran before", after, before)
	}
}

// wantLine checks the next line of the applet p.
func wantLine(t *testing.T, p *applettest.SignalProcess, want string) {
	t.Helper()
	if got := p.Line(); got != want {
		t.Fatalf("the applet wrote %q, want %q", got, want)
	}
}

// wantFile checks whether the file tmp is in dir.
func wantFile(t *testing.T, dir string, want bool) {
	t.Helper()
	_, err := os.Stat(filepath.Join(dir, "tmp"))
	if got := err == nil; got != want {
		t.Errorf("tmp is there: %v, want %v", got, want)
	}
}
