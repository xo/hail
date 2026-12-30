//go:build !tinygo && !no_applets

package main

import (
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// TestDevTTYProgram gives a program of Windows the console as its standard
// files, through /dev/tty.
func TestDevTTYProgram(t *testing.T) {
	for name, redirect := range map[string]string{
		"two files": "</dev/tty >/dev/tty",
		"one file":  "<>/dev/tty >&0 2>&0",
	} {
		t.Run(name, func(t *testing.T) {
			script := `echo no | { "$SYSTEMROOT/System32/cmd.exe" //v:on //c "set /p x=go:& echo got[!x!]" ` + redirect + `; } >/dev/null; echo end:$?`
			s := hailInTerminal(t, t.TempDir(), script)
			s.expect("go:")
			s.keys("yes\r")
			s.expect("got[yes]")
			s.expect("end:0")
			s.end()
		})
	}
}

// TestDevTTYNoTerminal runs hail where no user can type: with a console that
// has no window. A program that asks the terminal fails with the error of Unix
// and does not wait.
func TestDevTTYNoTerminal(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Skip(err)
	}
	for _, tt := range []struct {
		script, want string
	}{
		{`read x </dev/tty; echo "<$?>" >&2`, "/dev/tty: No such device or address\n<1>\n"},
		{`echo x >/dev/tty; echo "<$?>" >&2`, "/dev/tty: No such device or address\n<1>\n"},
		{`: <>/dev/tty; echo "<$?>" >&2`, "/dev/tty: No such device or address\n<1>\n"},
		{`cat /dev/tty; echo "<$?>" >&2`, "/dev/tty: No such device or address\n<1>\n"},
		{`echo a | xargs -p echo; echo "<$?>" >&2`, "/dev/tty for reading: No such device or address\n<1>\n"},
		{`[ -e /dev/tty ] && [ -c /dev/tty ]; echo "<$?>" >&2`, "<0>\n"},
	} {
		t.Run(tt.script, func(t *testing.T) {
			null, err := os.OpenFile("NUL", os.O_RDWR, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer null.Close()
			r, w, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			p, err := os.StartProcess(self, []string{"hail", "-c", tt.script}, &os.ProcAttr{
				Dir:   t.TempDir(),
				Env:   append(os.Environ(), asHail+"=1"),
				Files: []*os.File{null, null, w},
				Sys:   &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW},
			})
			_ = w.Close()
			if err != nil {
				t.Fatal(err)
			}
			ended := make(chan string, 1)
			go func() {
				b := make([]byte, 1<<16)
				n := 0
				for n < len(b) {
					m, err := r.Read(b[n:])
					n += m
					if err != nil {
						break
					}
				}
				ended <- string(b[:n])
			}()
			got := waitText(t, p, ended)
			if !strings.HasSuffix(got, tt.want) {
				t.Errorf("the output is %q, want %q at its end", got, tt.want)
			}
		})
	}
}

// waitText waits for the output of the process p, and ends p when it waits
// for a key that nobody can type.
func waitText(t *testing.T, p *os.Process, ended <-chan string) string {
	t.Helper()
	defer func() { _, _ = p.Wait() }()
	select {
	case got := <-ended:
		return got
	case <-time.After(limit):
		_ = p.Kill()
		t.Fatal("hail did not end")
		return ""
	}
}
