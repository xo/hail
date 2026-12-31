//go:build windows && !tinygo

package proc

// These tests start real children on Windows. The test binary is the child:
// with HAIL_PROC_HELPER set, TestMain runs the helper that it names instead
// of the tests. They run in the Windows VM (docs/VMS.md).

import (
	"bufio"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// helperEnv names the helper that the test binary runs as a child.
const helperEnv = "HAIL_PROC_HELPER"

func TestMain(m *testing.M) {
	switch os.Getenv(helperEnv) {
	case "":
		os.Exit(m.Run())
	case "args":
		// Each argument, quoted, on a line of its own.
		for _, a := range os.Args[1:] {
			fmt.Println(strconv.Quote(a))
		}
	case "pipe":
		// The kind of the output, and then lines that other writers must not
		// cut.
		fmt.Println(overlapped(os.Stdout))
		for range pipeLines {
			fmt.Println(strings.Repeat("c", 999))
		}
	case "tree":
		// A grandchild that sleeps, and its process ID.
		cmd := exec.Command(os.Args[0])
		cmd.Env = append(os.Environ(), helperEnv+"=sleep")
		if err := cmd.Start(); err != nil {
			fmt.Println("error:", err)
			os.Exit(3)
		}
		fmt.Println(cmd.Process.Pid)
		time.Sleep(60 * time.Second)
	case "sleep":
		time.Sleep(60 * time.Second)
	case "break":
		// Catch Ctrl-Break, which Go gives as os.Interrupt.
		ch := make(chan os.Signal, 1)
		signal.Notify(ch, os.Interrupt)
		fmt.Println("ready")
		select {
		case <-ch:
			os.Exit(7)
		case <-time.After(30 * time.Second):
			os.Exit(1)
		}
	case "ctrlc":
		// The constant does not fit in an int of 32 bits.
		status := uint32(statusControlCExit)
		os.Exit(int(status))
	}
	os.Exit(0)
}

// helper returns the attributes that start the test binary as the helper
// name, with its output on the pipe w.
func helper(name string, w *os.File) *Attr {
	return &Attr{Env: append(os.Environ(), helperEnv+"="+name), Files: []*os.File{nil, w, os.Stderr}}
}

// startHelper starts the helper name with args, and returns the process and
// a reader of its output.
func startHelper(t *testing.T, name string, args []string, attr func(*Attr)) (*Process, *bufio.Reader) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	a := helper(name, w)
	if attr != nil {
		attr(a)
	}
	p, err := Start(exe, append([]string{exe}, args...), a)
	w.Close()
	if err != nil {
		t.Fatal(err)
	}
	return p, bufio.NewReader(r)
}

// TestWindowsArgs checks that each argument reaches a program of Windows
// whole, through the command line that commandLine joins.
func TestWindowsArgs(t *testing.T) {
	p, out := startHelper(t, "args", windowsArgs, nil)
	var got []string
	for {
		line, err := out.ReadString('\n')
		if err != nil {
			break
		}
		s, err := strconv.Unquote(strings.TrimSpace(line))
		if err != nil {
			t.Fatalf("reading %q: %v", line, err)
		}
		got = append(got, s)
	}
	if st, err := p.Wait(); err != nil || st.Code != 0 {
		t.Fatalf("status %v, %v", st, err)
	}
	if !slices.Equal(got, windowsArgs) {
		t.Errorf("got %q\nwant %q", got, windowsArgs)
	}
}

// TestWindowsBatch checks that a batch file runs through cmd.exe, that each
// argument reaches it as one, and that no operator of cmd.exe and no
// variable in an argument takes effect.
func TestWindowsBatch(t *testing.T) {
	dir := t.TempDir()
	bat := filepath.Join(dir, "show.bat")
	body := "@echo off\r\necho [%1] [%2] [%3] [%4] [%5]\r\n"
	if err := os.WriteFile(bat, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	args := []string{"show.bat", "a b", "x&echo INJECTED", "%PATH%", `q"r`, "^!x!"}
	p, err := Start(bat, args, &Attr{Dir: dir, Env: os.Environ(), Files: []*os.File{nil, w, w}})
	w.Close()
	if err != nil {
		t.Fatal(err)
	}
	data, _ := bufio.NewReader(r).ReadString(0)
	if st, err := p.Wait(); err != nil || st.Code != 0 {
		t.Fatalf("status %v, %v, output %q", st, err, data)
	}
	want := `["a b"] ["x&echo INJECTED"] ["%PATH%"] ["q""r"] ["^!x!"]` + "\r\n"
	if data != want {
		t.Errorf("got %q, want %q", data, want)
	}
	if _, err := Start(bat, []string{"show.bat", "two\nlines"}, &Attr{Dir: dir}); err == nil {
		t.Error("an argument with a new line: no error")
	}
}

// TestWindowsKillTree checks that Kill ends a child with every process that
// it started, and that the status of the child reports the signal.
func TestWindowsKillTree(t *testing.T) {
	p, out := startHelper(t, "tree", nil, nil)
	line, err := out.ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	gc, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil {
		t.Fatalf("reading the grandchild from %q: %v", line, err)
	}
	if err := Kill(p.Pid, syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	st, err := p.Wait()
	if err != nil || st.Signal != syscall.SIGTERM {
		t.Errorf("status %v, %v, want the signal SIGTERM", st, err)
	}
	// The grandchild ends with the job object.
	deadline := time.Now().Add(5 * time.Second)
	for alive(gc) == nil {
		if time.Now().After(deadline) {
			t.Fatalf("the grandchild %d still runs", gc)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// TestWindowsCtrlBreak checks that a child that ignores SIGINT leads a
// console process group, and that Kill sends it Ctrl-Break for SIGINT.
func TestWindowsCtrlBreak(t *testing.T) {
	p, out := startHelper(t, "break", nil, func(a *Attr) { a.Ignore = []syscall.Signal{syscall.SIGINT} })
	if line, err := out.ReadString('\n'); err != nil || strings.TrimSpace(line) != "ready" {
		t.Fatalf("got %q, %v", line, err)
	}
	if err := Kill(p.Pid, syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	if st, err := p.Wait(); err != nil || st.Code != 7 {
		t.Errorf("status %v, %v, want the exit status 7 of the handler", st, err)
	}
}

// TestWindowsCtrlCStatus checks that a child that Ctrl-C ended reports
// SIGINT.
func TestWindowsCtrlCStatus(t *testing.T) {
	p, _ := startHelper(t, "ctrlc", nil, nil)
	if st, err := p.Wait(); err != nil || st.Signal != syscall.SIGINT {
		t.Errorf("status %v, %v, want the signal SIGINT", st, err)
	}
}

// TestWindowsGroup checks that a child joins the job object of the group
// that it names, so that Kill of the group ends both children.
func TestWindowsGroup(t *testing.T) {
	leader, _ := startHelper(t, "sleep", nil, func(a *Attr) { a.Setpgid = true })
	member, _ := startHelper(t, "sleep", nil, func(a *Attr) { a.Setpgid, a.Pgid = true, leader.Pid })
	if err := Kill(-leader.Pid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	for _, p := range []*Process{leader, member} {
		done := make(chan Status, 1)
		go func() {
			st, _ := p.Wait()
			done <- st
		}()
		select {
		case st := <-done:
			if st.Exited() {
				t.Errorf("process %d: status %v, want a signal", p.Pid, st)
			}
		case <-time.After(5 * time.Second):
			t.Errorf("process %d still runs", p.Pid)
			_ = windows.TerminateJobObject(p.sys.job, 1)
		}
	}
}

// TestWindowsNice checks the priority class of a child with a niceness, which
// is never that of real time. The niceness counts from the class of the test,
// which is below the normal one on a runner of GitHub.
func TestWindowsNice(t *testing.T) {
	self := windows.CurrentProcess()
	class, err := windows.GetPriorityClass(self)
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetPriorityClass(self, windows.NORMAL_PRIORITY_CLASS); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = windows.SetPriorityClass(self, class) }()
	for n, want := range map[int]uint32{0: windows.NORMAL_PRIORITY_CLASS, -20: windows.HIGH_PRIORITY_CLASS, -40: windows.HIGH_PRIORITY_CLASS, 10: windows.BELOW_NORMAL_PRIORITY_CLASS, 19: windows.IDLE_PRIORITY_CLASS} {
		p, _ := startHelper(t, "sleep", nil, func(a *Attr) { a.Settings.Nice = n })
		h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(p.Pid))
		if err != nil {
			t.Fatal(err)
		}
		got, err := windows.GetPriorityClass(h)
		if err != nil || got != want {
			t.Errorf("nice %d: got the class %#x, %v, want %#x", n, got, err, want)
		}
		_ = windows.CloseHandle(h)
		_ = Kill(p.Pid, syscall.SIGKILL)
		_, _ = p.Wait()
	}
	_, err = Start("ping", []string{"ping"}, &Attr{Settings: Settings{Nice: 1, SetUID: true}})
	var ae *AttrError
	if !errors.As(err, &ae) || ae.Setting != SettingUID {
		t.Errorf("a user ID: got %v", err)
	}
}

// TestWindowsKillOthers checks kill -0 and the error of a process that is
// not there.
func TestWindowsKillOthers(t *testing.T) {
	if err := Kill(os.Getpid(), 0); err != nil {
		t.Errorf("kill -0 of the test: %v", err)
	}
	p, _ := startHelper(t, "ctrlc", nil, nil)
	_, _ = p.Wait()
	if err := Kill(p.Pid, 0); err == nil {
		t.Errorf("kill -0 of a process that ended: no error")
	}
	if err := Kill(os.Getpid(), syscall.Signal(19)); err == nil {
		t.Errorf("SIGSTOP: no error")
	}
}

// pipeLines is the number of lines of each writer of TestWindowsPipe.
const pipeLines = 500

// overlapped reports whether f takes overlapped input and output.
func overlapped(f *os.File) bool {
	var status windows.IO_STATUS_BLOCK
	var mode uint32
	const fileModeInformation = 16
	r, _, _ := windows.NewLazySystemDLL("ntdll.dll").NewProc("NtQueryInformationFile").Call(f.Fd(),
		uintptr(unsafe.Pointer(&status)), uintptr(unsafe.Pointer(&mode)), unsafe.Sizeof(mode), fileModeInformation)
	return r == 0 && mode&(windows.FILE_SYNCHRONOUS_IO_ALERT|windows.FILE_SYNCHRONOUS_IO_NONALERT) == 0
}

// TestWindowsPipe checks that a child gets an overlapped output from Pipe,
// which ssh.exe needs, and that hail and the child can write to it at the same
// time, as "{ echo; program; } | cat" does.
func TestWindowsPipe(t *testing.T) {
	r, w, err := Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if overlapped(r) {
		t.Error("the end to read takes overlapped input")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var writers sync.WaitGroup
	for _, c := range []string{"a", "b"} {
		writers.Go(func() {
			for range pipeLines {
				if _, err := w.WriteString(strings.Repeat(c, 999) + "\n"); err != nil {
					t.Error(err)
					return
				}
			}
		})
	}
	p, err := Start(exe, []string{exe}, helper("pipe", w))
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		writers.Wait()
		_, _ = p.Wait()
		_ = w.Close()
	}()
	got := map[string]int{}
	for lines := bufio.NewScanner(r); lines.Scan(); {
		got[lines.Text()]++
	}
	want := map[string]int{"true": 1}
	for _, c := range []string{"a", "b", "c"} {
		want[strings.Repeat(c, 999)] = pipeLines
	}
	if !maps.Equal(got, want) {
		t.Errorf("got %d kinds of lines, want 4 whole ones", len(got))
		for line, n := range got {
			t.Logf("%d x %.40q, %d bytes", n, line, len(line))
		}
	}
}
