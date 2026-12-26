package pty

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// childMode is the variable that makes this test binary run as the program in
// a terminal.
const childMode = "PTY_TEST_CHILD"

func TestMain(m *testing.M) {
	if mode := os.Getenv(childMode); mode != "" {
		os.Exit(child(mode))
	}
	os.Exit(m.Run())
}

// child is the program in the terminal.
func child(mode string) int {
	switch mode {
	case "print":
		w := bufio.NewWriter(os.Stdout)
		for i := range 5000 {
			_, _ = fmt.Fprintf(w, "line %d\n", i)
		}
		_, _ = fmt.Fprintln(w, "the end")
		_ = w.Flush()
		return 7
	case "wait":
		fmt.Println("ready")
		time.Sleep(20 * time.Second)
		return 9
	case "stop":
		if err := childStop(); err != nil {
			fmt.Println(err)
			return 1
		}
		fmt.Println("continued")
		return 5
	case "talk":
		fmt.Println("ready")
		in := bufio.NewScanner(os.Stdin)
		for in.Scan() {
			switch word := strings.TrimSpace(in.Text()); word {
			case "size":
				cols, rows, err := childSize()
				fmt.Println("size", cols, rows, err)
			case "env":
				_, home := os.LookupEnv("PTY_TEST_PARENT")
				fmt.Println("parent", home, "mark", os.Getenv("PTY_TEST_MARK"))
			case "dir":
				dir, err := os.Getwd()
				fmt.Println("dir", dir, err)
			case "system":
				fmt.Println("system", childSystem())
			case "quit":
				return 0
			default:
				fmt.Println("got", word)
			}
		}
	}
	return 1
}

// console is a terminal of a test, with all its output.
type console struct {
	*Terminal
	t *testing.T

	mu   sync.Mutex
	text strings.Builder
	done chan struct{}
}

// controls matches what a console of Windows writes between the text.
var controls = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(\x07|\x1b\\)`)

func run(t *testing.T, mode string, change func(*Command)) *console {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	c := Command{Path: exe, Args: []string{"-child"}, Size: Size{Cols: 90, Rows: 30}, Env: []string{childMode + "=" + mode}}
	// A program of Go on Windows needs this variable.
	if root := os.Getenv("SYSTEMROOT"); root != "" {
		c.Env = append(c.Env, "SYSTEMROOT="+root)
	}
	if change != nil {
		change(&c)
	}
	p, err := Start(c)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
	k := &console{Terminal: p, t: t, done: make(chan struct{})}
	go func() {
		defer close(k.done)
		b := make([]byte, 4096)
		for {
			n, err := p.Read(b)
			k.mu.Lock()
			k.text.Write(b[:n])
			k.mu.Unlock()
			if err != nil {
				if !errors.Is(err, io.EOF) && !errors.Is(err, os.ErrClosed) {
					t.Errorf("expected the end of the output, got: %v", err)
				}
				return
			}
		}
	}()
	t.Cleanup(func() { _ = p.Close() })
	return k
}

func (k *console) output() string {
	k.mu.Lock()
	defer k.mu.Unlock()
	return controls.ReplaceAllString(k.text.String(), "")
}

func (k *console) expect(want string) {
	k.t.Helper()
	for range 500 {
		if strings.Contains(k.output(), want) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	k.t.Fatalf("expected %q in the output, got: %q", want, k.output())
}

func (k *console) typeLine(s string) {
	k.t.Helper()
	if _, err := k.Write([]byte(s + "\r")); err != nil {
		k.t.Fatalf("expected no error, got: %v", err)
	}
}

// end waits for the program and for its output, with a limit of time.
func (k *console) end() Status {
	k.t.Helper()
	type result struct {
		status Status
		err    error
	}
	ended := make(chan result, 1)
	go func() {
		s, err := k.Wait()
		ended <- result{s, err}
	}()
	limit := time.After(10 * time.Second)
	var r result
	select {
	case r = <-ended:
	case <-limit:
		k.t.Fatal("the program did not end")
	}
	select {
	case <-k.done:
	case <-limit:
		k.t.Fatal("the output did not end")
	}
	if r.err != nil {
		k.t.Fatalf("expected no error, got: %v", r.err)
	}
	return r.status
}

func TestAllOutputAndStatusArrive(t *testing.T) {
	t.Parallel()
	k := run(t, "print", nil)
	if s := k.end(); s != (Status{Code: 7}) {
		t.Errorf("expected exit status 7, got: %v", s)
	}
	out := k.output()
	if !strings.Contains(out, "line 4999") || !strings.Contains(out, "the end") {
		t.Errorf("expected the last lines, got: %q", out[max(0, len(out)-200):])
	}
}

func TestTheProgramGetsWhatStartWasGiven(t *testing.T) {
	t.Setenv("PTY_TEST_PARENT", "yes")
	dir := t.TempDir()
	k := run(t, "talk", func(c *Command) {
		c.Env = append(c.Env, "PTY_TEST_MARK=here")
		c.Dir = dir
		c.Erase = 8
	})
	k.expect("ready")
	k.typeLine("size")
	k.expect("size 90 30 <nil>")
	if err := k.SetSize(Size{Cols: 120, Rows: 40}); err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
	k.typeLine("size")
	k.expect("size 120 40 <nil>")
	k.typeLine("env")
	k.expect("parent false mark here")
	k.typeLine("system")
	k.expect("system " + wantSystem)
	k.typeLine("dir")
	// macOS gives the folder another name through a link.
	k.expect(dir[max(0, len(dir)-20):])
	k.typeLine("quit")
	if s := k.end(); s != (Status{}) {
		t.Errorf("expected exit status 0, got: %v", s)
	}
	if err := k.Close(); err != nil {
		t.Errorf("expected no error, got: %v", err)
	}
	if err := k.SetSize(Size{Cols: 80, Rows: 24}); !errors.Is(err, os.ErrClosed) {
		t.Errorf("expected %v after the end, got: %v", os.ErrClosed, err)
	}
}

func TestCtrlCEndsTheProgram(t *testing.T) {
	t.Parallel()
	k := run(t, "wait", nil)
	k.expect("ready")
	if _, err := k.Write([]byte{3}); err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
	if s := k.end(); !slices.Contains(statusCtrlC, s) {
		t.Errorf("expected one of %v, got: %v", statusCtrlC, s)
	}
}

func TestCloseEndsTheProgram(t *testing.T) {
	t.Parallel()
	k := run(t, "wait", nil)
	k.expect("ready")
	if err := k.Close(); err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
	if s := k.end(); !slices.Contains(statusClosed, s) {
		t.Errorf("expected one of %v, got: %v", statusClosed, s)
	}
}

func TestAMissingProgramIsAnError(t *testing.T) {
	t.Parallel()
	_, err := Start(Command{Path: t.TempDir() + "/none", Args: []string{"none"}, Size: Size{Cols: 80, Rows: 24}})
	if !errors.Is(err, os.ErrNotExist) {
		t.Errorf("expected %v, got: %v", os.ErrNotExist, err)
	}
}

func TestAStoppedProgramContinues(t *testing.T) {
	t.Parallel()
	k := run(t, "stop", nil)
	if s := k.end(); s != (Status{Code: 5}) {
		t.Errorf("expected exit status 5, got: %v", s)
	}
	k.expect("continued")
}
