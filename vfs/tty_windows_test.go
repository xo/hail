//go:build windows

package vfs

import (
	"errors"
	"io/fs"
	"os"
	"syscall"
	"testing"

	"golang.org/x/sys/windows"
)

// asOpener is the variable that makes the test binary open /dev/tty and end
// with 0 when it has a terminal, with 3 when the error is ENXIO, and with 4
// for another error.
const asOpener = "HAIL_TEST_OPEN_TTY"

// openTTY opens /dev/tty with flag.
func openTTY(flag int) (File, error) {
	fsys, name, err := OS().Resolve("/dev/tty")
	if err != nil {
		return nil, err
	}
	return OpenFile(fsys, name, flag, 0)
}

// TestTTYNoConsole opens /dev/tty in a process that has no console, and in one
// whose console has no window. The error is that of Unix, and the name exists.
func TestTTYNoConsole(t *testing.T) {
	if os.Getenv(asOpener) == "1" {
		for _, flag := range []int{O_RDONLY, O_WRONLY, O_RDWR} {
			f, err := openTTY(flag)
			switch {
			case err == nil:
				_ = f.Close()
				os.Exit(5)
			case !errors.Is(err, syscall.ENXIO):
				os.Stderr.WriteString(err.Error() + "\n")
				os.Exit(4)
			}
		}
		fsys, name, _ := OS().Resolve("/dev/tty")
		if fi, err := fs.Stat(fsys, name); err != nil || fi.Mode()&fs.ModeCharDevice == 0 {
			os.Exit(6)
		}
		os.Exit(3)
	}
	self, err := os.Executable()
	if err != nil {
		t.Skip(err)
	}
	null, err := os.OpenFile(winNull, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	for name, flags := range map[string]uint32{
		"no console": windows.DETACHED_PROCESS,
		"no window":  windows.CREATE_NO_WINDOW,
	} {
		t.Run(name, func(t *testing.T) {
			p, err := os.StartProcess(self, []string{self, "-test.run=^TestTTYNoConsole$"}, &os.ProcAttr{
				Env:   append(os.Environ(), asOpener+"=1"),
				Files: []*os.File{null, null, os.Stderr},
				Sys:   &syscall.SysProcAttr{CreationFlags: flags},
			})
			if err != nil {
				t.Fatal(err)
			}
			st, err := p.Wait()
			if err != nil || st.ExitCode() != 3 {
				t.Errorf("the program ended with %v, %v, want the status 3 (4: another error, 5: it opened the terminal, 6: no information)", st, err)
			}
		})
	}
}

// TestTTYInMSYSTerminal gives the process a standard error that has the name
// of a pseudo terminal of MSYS2.
func TestTTYInMSYSTerminal(t *testing.T) {
	name, err := windows.UTF16PtrFromString(`\\.\pipe\msys-0123456789abcdef-pty0-to-master`)
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateNamedPipe(name, windows.PIPE_ACCESS_DUPLEX, windows.PIPE_TYPE_BYTE, 1, 4096, 4096, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h)
	old, err := windows.GetStdHandle(windows.STD_ERROR_HANDLE)
	if err != nil {
		t.Fatal(err)
	}
	if inMSYSTerminal() {
		t.Skip("the test runs in a terminal of MSYS2")
	}
	if err := windows.SetStdHandle(windows.STD_ERROR_HANDLE, h); err != nil {
		t.Fatal(err)
	}
	found := inMSYSTerminal()
	f, openErr := openTTY(O_RDONLY)
	if err := windows.SetStdHandle(windows.STD_ERROR_HANDLE, old); err != nil {
		t.Fatal(err)
	}
	if !found {
		t.Error("the pipe is not a terminal of MSYS2")
	}
	if openErr == nil {
		_ = f.Close()
	}
	if !errors.Is(openErr, syscall.ENXIO) {
		t.Errorf("the open gave %v, want %v", openErr, syscall.ENXIO)
	}
}

// TestTTYHere reports what /dev/tty is where the test runs. It fails only for
// an error other than ENXIO.
func TestTTYHere(t *testing.T) {
	w, _, _ := getConsoleWindow.Call()
	t.Logf("the window of the console is %#x, and a terminal of MSYS2: %v", w, inMSYSTerminal())
	for _, flag := range []int{O_RDONLY, O_WRONLY, O_RDWR} {
		f, err := openTTY(flag)
		t.Logf("open with %d: %v", flag, err)
		if err == nil {
			_ = f.Close()
		} else if !errors.Is(err, syscall.ENXIO) {
			t.Errorf("open with %d: %v", flag, err)
		}
	}
}
