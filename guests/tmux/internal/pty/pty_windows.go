package pty

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Terminal is a pseudo-console (ConPTY) with a program in it.
//
// Read its output until io.EOF while Wait runs. Wait closes the console when
// the program ends, and the output ends after that.
//
// The console asks its terminal for modes of its own, such as ESC[?9001h, and
// for a size with ESC[8;h;wt. The reader of the output is that terminal, so
// these must not reach the terminal of a person.
type Terminal struct {
	process windows.Handle
	pid     uint32
	path    string
	in, out *os.File

	// mu guards console, which is 0 after its end. A call with a console that
	// ended uses memory that Windows freed.
	mu      sync.Mutex
	console windows.Handle
	// ended is set when Read returned the end of the output.
	ended bool
}

// heedCtrlC clears the state "ignore Ctrl-C", which this process can have from
// its parent, such as sshd. Each child inherits it.
var heedCtrlC = sync.OnceValue(func() error {
	ok, _, err := windows.NewLazySystemDLL("kernel32.dll").NewProc("SetConsoleCtrlHandler").Call(0, 0)
	if ok == 0 {
		return fmt.Errorf("calling SetConsoleCtrlHandler: %w", err)
	}
	return nil
})

// Start opens a pseudo-console and starts c in it. A console has no VERASE,
// so Start ignores c.Erase.
func Start(c Command) (*Terminal, error) {
	if err := heedCtrlC(); err != nil {
		return nil, err
	}
	t, consoleIn, consoleOut, err := newTerminal(c)
	if err != nil {
		return nil, err
	}
	// The console has its own copies of its ends.
	err = windows.CreatePseudoConsole(coord(c.Size), consoleIn, consoleOut, 0, &t.console)
	_ = windows.CloseHandle(consoleIn)
	_ = windows.CloseHandle(consoleOut)
	if err != nil {
		t.closePipes()
		return nil, fmt.Errorf("opening a pseudo-console: %w", err)
	}
	if err := t.start(c); err != nil {
		t.closeConsole()
		t.closePipes()
		return nil, fmt.Errorf("starting %s: %w", c.Path, err)
	}
	return t, nil
}

// newTerminal returns a terminal with its pipes, and the ends of the pipes
// that belong to the console.
func newTerminal(c Command) (t *Terminal, consoleIn, consoleOut windows.Handle, err error) {
	var in, out windows.Handle
	if err := windows.CreatePipe(&consoleIn, &in, nil, 0); err != nil {
		return nil, 0, 0, fmt.Errorf("making the pipe of the input: %w", err)
	}
	if err := windows.CreatePipe(&out, &consoleOut, nil, 0); err != nil {
		_ = windows.CloseHandle(consoleIn)
		_ = windows.CloseHandle(in)
		return nil, 0, 0, fmt.Errorf("making the pipe of the output: %w", err)
	}
	t = &Terminal{
		path: c.Path,
		in:   os.NewFile(uintptr(in), "console input"),
		out:  os.NewFile(uintptr(out), "console output"),
	}
	return t, consoleIn, consoleOut, nil
}

// start starts the program c in the console.
func (t *Terminal) start(c Command) error {
	attrs, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		return fmt.Errorf("making the attributes: %w", err)
	}
	defer attrs.Delete()
	// The value of this attribute is the handle itself, not its address.
	value := *(*unsafe.Pointer)(unsafe.Pointer(&t.console))
	if err := attrs.Update(windows.PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE, value, unsafe.Sizeof(t.console)); err != nil {
		return fmt.Errorf("setting the console: %w", err)
	}
	info := windows.StartupInfoEx{ProcThreadAttributeList: attrs.List()}
	info.Cb = uint32(unsafe.Sizeof(info))
	// The standard handles are empty. Without this flag, the child gets those
	// of this process when they are redirected.
	info.Flags = windows.STARTF_USESTDHANDLES

	path, err := windows.UTF16PtrFromString(c.Path)
	if err != nil {
		return fmt.Errorf("reading the path: %w", err)
	}
	line, err := windows.UTF16PtrFromString(windows.ComposeCommandLine(c.Args))
	if err != nil {
		return fmt.Errorf("reading the arguments: %w", err)
	}
	env, err := envBlock(c.Env)
	if err != nil {
		return err
	}
	var dir *uint16
	if c.Dir != "" {
		if dir, err = windows.UTF16PtrFromString(c.Dir); err != nil {
			return fmt.Errorf("reading the directory: %w", err)
		}
	}
	var p windows.ProcessInformation
	err = windows.CreateProcess(path, line, nil, nil, false,
		windows.EXTENDED_STARTUPINFO_PRESENT|windows.CREATE_UNICODE_ENVIRONMENT,
		&env[0], dir, &info.StartupInfo, &p)
	if err != nil {
		return fmt.Errorf("creating the process: %w", err)
	}
	_ = windows.CloseHandle(p.Thread)
	t.process, t.pid = p.Process, p.ProcessId
	return nil
}

// envBlock returns env as CreateProcess reads it: each entry ends with a
// zero, and one more zero ends the block.
func envBlock(env []string) ([]uint16, error) {
	var block []uint16
	for _, e := range env {
		u, err := windows.UTF16FromString(e)
		if err != nil {
			name, _, _ := strings.Cut(e, "=")
			return nil, fmt.Errorf("reading the variable %q: %w", name, err)
		}
		block = append(block, u...)
	}
	if len(block) == 0 {
		block = append(block, 0)
	}
	return append(block, 0), nil
}

func coord(s Size) windows.Coord { return windows.Coord{X: int16(s.Cols), Y: int16(s.Rows)} }

// Read reads output of the program. It returns io.EOF at its end.
func (t *Terminal) Read(b []byte) (int, error) {
	n, err := t.out.Read(b)
	switch {
	case err == nil:
		return n, nil
	case errors.Is(err, io.EOF), errors.Is(err, windows.ERROR_BROKEN_PIPE):
		t.setEnded()
		return n, io.EOF
	}
	t.setEnded()
	return n, fmt.Errorf("reading the terminal: %w", err)
}

func (t *Terminal) setEnded() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.ended = true
}

// Pending reports whether output can still come. The console can hold output
// after the end of the program, and it always ends it when Wait returned.
func (t *Terminal) Pending() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return !t.ended
}

// Write writes input of the program.
func (t *Terminal) Write(b []byte) (int, error) {
	n, err := t.in.Write(b)
	if err != nil {
		return n, fmt.Errorf("writing to the terminal: %w", err)
	}
	return n, nil
}

// SetSize sets the size of the terminal.
func (t *Terminal) SetSize(s Size) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.console == 0 {
		return fmt.Errorf("setting the size of the terminal: %w", os.ErrClosed)
	}
	if err := windows.ResizePseudoConsole(t.console, coord(s)); err != nil {
		return fmt.Errorf("setting the size of the terminal: %w", err)
	}
	return nil
}

// Name returns an empty text, because a console has no path.
func (t *Terminal) Name() string { return "" }

// PID returns the process ID of the program.
func (t *Terminal) PID() int { return int(t.pid) }

// Wait waits for the end of the program, and then closes the console. Call it
// once.
func (t *Terminal) Wait() (Status, error) {
	defer func() { _ = windows.CloseHandle(t.process) }()
	// Some versions of Windows wait here until somebody read the output.
	defer t.closeConsole()
	if _, err := windows.WaitForSingleObject(t.process, windows.INFINITE); err != nil {
		return Status{}, fmt.Errorf("waiting for %s: %w", t.path, err)
	}
	var code uint32
	if err := windows.GetExitCodeProcess(t.process, &code); err != nil {
		return Status{}, fmt.Errorf("reading the exit status of %s: %w", t.path, err)
	}
	return Status{Code: code}, nil
}

// Close closes the console, which ends each program in it. It does not wait
// for them.
func (t *Terminal) Close() error {
	t.closeConsole()
	t.closePipes()
	return nil
}

// closeConsole closes the console once. It does not hold the lock while it
// waits for Windows.
func (t *Terminal) closeConsole() {
	t.mu.Lock()
	console := t.console
	t.console = 0
	t.mu.Unlock()
	if console != 0 {
		windows.ClosePseudoConsole(console)
	}
}

func (t *Terminal) closePipes() {
	_ = t.in.Close()
	_ = t.out.Close()
}

// Wait waits for the end of a program that has no terminal.
func Wait(p *os.Process) (Status, error) {
	st, err := p.Wait()
	if err != nil {
		return Status{}, fmt.Errorf("waiting for process %d: %w", p.Pid, err)
	}
	return Status{Code: uint32(st.ExitCode())}, nil //nolint:gosec // the code has 32 bits
}
