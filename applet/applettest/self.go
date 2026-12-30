package applettest

import (
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/proc"
)

// This file runs an applet as a process of its own, for an applet that starts
// another program or that waits for one. The process is the binary of the test
// itself, so it needs no build of hail.

// selfVar tells the binary of the test what to be: a way of SelfRun and the name
// of an applet, or "sleep".
const selfVar = "HAIL_TEST_SELF"

// The ways to run an applet with [SelfRun].
const (
	// Alone is a standalone binary, which holds nothing but the applet. Its
	// program can take its place (D57).
	Alone = "alone"
	// Link is a link to hail.
	Link = "hail"
)

// maxSelf is the longest that a process of [SelfRun] or [Sleeper] runs.
const maxSelf = time.Minute

// SelfMain runs the tests of m, or the applet of cmds that [SelfRun] asks for.
// TestMain calls it.
func SelfMain(m *testing.M, cmds ...*applet.Command) {
	proc.RunStarter(os.Args)
	way, name, _ := strings.Cut(os.Getenv(selfVar), "|")
	if way == "" {
		os.Exit(m.Run())
	}
	// A program that the applet starts can be the binary of the test too.
	_ = os.Unsetenv(selfVar)
	time.AfterFunc(maxSelf, func() { os.Exit(99) })
	if way == "sleep" {
		_, _ = os.Stdout.WriteString("\n")
		_, _ = io.Copy(io.Discard, os.Stdin)
		os.Exit(0)
	}
	i := slices.IndexFunc(cmds, func(c *applet.Command) bool { return c.Name == name })
	if i < 0 {
		os.Exit(98)
	}
	if way == Alone {
		os.Args[0] = name
		applet.Main(cmds[i])
	}
	applet.MainArgs(cmds[i], append([]string{name}, os.Args[1:]...), true)
}

// SelfRun runs the applet name with the arguments args as a process of its own,
// and returns its output, its messages and its status, which is 128 and the
// number of the signal for one that a signal ended. env holds more variables.
func SelfRun(t *testing.T, way, name string, env []string, args ...string) (stdout, stderr string, status int) {
	t.Helper()
	outR, outW := pipe(t)
	errR, errW := pipe(t)
	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Skip(err)
	}
	defer null.Close()
	p := startSelf(t, way+"|"+name, []*os.File{null, outW, errW}, env, append([]string{name}, args...))
	_ = outW.Close()
	_ = errW.Close()
	text := make(chan string, 1)
	go func() {
		b, _ := io.ReadAll(io.LimitReader(errR, 1<<20))
		text <- string(b)
	}()
	b, _ := io.ReadAll(io.LimitReader(outR, 1<<20))
	stderr = <-text
	st, err := p.Wait()
	if err != nil {
		t.Fatal(err)
	}
	status = st.Code
	if sig, ok := st.Signal.(syscall.Signal); ok && sig != 0 {
		status = 128 + int(sig)
	}
	return string(b), stderr, status
}

// startSelf starts the binary of the test as the text as says.
func startSelf(t *testing.T, as string, files []*os.File, env, argv []string) *proc.Process {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Skipf("finding the test binary: %v", err)
	}
	base := slices.DeleteFunc(os.Environ(), func(v string) bool {
		return strings.HasPrefix(v, "LC_ALL=") || strings.HasPrefix(v, "HAIL_")
	})
	env = slices.Concat(base, []string{"LC_ALL=C", selfVar + "=" + as}, env)
	p, err := proc.Start(self, argv, &proc.Attr{Env: env, Files: files})
	if errors.Is(err, errors.ErrUnsupported) {
		t.Skip(err)
	}
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// Sleep is a process that waits until [Sleep.End].
type Sleep struct {
	// Pid is its process ID.
	Pid   int
	p     *proc.Process
	stdin *os.File
}

// Sleeper starts a process that does nothing until the test ends it, or for one
// minute. The name of the program is the one of the binary of the test.
//
// It returns when the process runs, and not only when it started. At the end of
// execve, Linux sets the limit of the stack again to what it was before, and a
// test can change that limit just before.
func Sleeper(t *testing.T) *Sleep {
	t.Helper()
	inR, inW := pipe(t)
	outR, outW := pipe(t)
	p := startSelf(t, "sleep", []*os.File{inR, outW, nil}, nil, []string{"sleeper"})
	_, _ = inR.Close(), outW.Close()
	s := &Sleep{Pid: p.Pid, p: p, stdin: inW}
	t.Cleanup(func() { s.End() })
	if _, err := io.ReadFull(outR, make([]byte, 1)); err != nil {
		t.Fatalf("waiting for the process: %v", err)
	}
	return s
}

// End ends the process, and takes its status so that nothing is left of it.
func (s *Sleep) End() {
	if s.p != nil {
		_ = s.stdin.Close()
		_, _ = s.p.Wait()
		s.p = nil
	}
}
