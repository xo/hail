package reset

import (
	"bytes"
	"context"
	"io"
	"strings"
	"syscall"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// fakeTerms is a terminal on the standard error, with the modes mode.
type fakeTerms struct {
	tty  any
	mode applet.Termios
	set  bool
}

func (f *fakeTerms) Name(any) (string, error) { return "/dev/pts/0", nil }

func (f *fakeTerms) Attr(t any) (applet.Termios, error) {
	if t != f.tty {
		return applet.Termios{}, syscall.ENOTTY
	}
	return f.mode, nil
}

func (f *fakeTerms) SetAttr(_ any, _ int, m applet.Termios) error {
	f.mode, f.set = m, true
	return nil
}

func (f *fakeTerms) Size(any) (applet.WinSize, error) { return applet.WinSize{}, syscall.ENOTTY }

func (f *fakeTerms) SetSize(any, applet.WinSize) error { return syscall.ENOTTY }

// hostFS returns a file system in memory with the terminfo entry vt100 of
// the host, or skips the test.
func hostFS(t *testing.T) *vfs.Mem {
	t.Helper()
	var buf []byte
	for _, dir := range []string{"/usr/share/terminfo/", "/lib/terminfo/", "/etc/terminfo/"} {
		fsys, rel, err := vfs.OS().Resolve(dir + "v/vt100")
		if err != nil {
			continue
		}
		f, err := fsys.Open(rel)
		if err != nil {
			continue
		}
		buf, err = io.ReadAll(f)
		f.Close()
		if err == nil {
			break
		}
	}
	if buf == nil {
		t.Skip("the host has no terminfo entry vt100")
	}
	mem := vfs.NewMem()
	for _, d := range []string{"usr", "usr/share", "usr/share/terminfo", "usr/share/terminfo/v"} {
		if err := mem.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	f, err := vfs.OpenFile(mem, "usr/share/terminfo/v/vt100", vfs.O_WRONLY|vfs.O_CREATE, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	f.Write(buf)
	f.Close()
	return mem
}

// TestReset resets a fake terminal of the type vt100. The strings are what
// reset of ncurses 6.6 wrote for vt100.
func TestReset(t *testing.T) {
	mem := hostFS(t)
	tests := []struct {
		args   []string
		tty    bool
		stdout string
		stderr string
		status int
	}{
		{nil, true, "\x1b<\x1b>\x1b[?3;4;5l\x1b[?7;8h\x1b[r\r", "", 0},
		{[]string{"-I", "-r"}, true, "", "Terminal type is vt100.\n", 0},
		{[]string{"bogus"}, true, "", "reset: unknown terminal type bogus\n", 1},
		{nil, false, "", "reset: terminal attributes: No such device or address\n\n", 10},
	}
	for _, test := range tests {
		var stdout, stderr bytes.Buffer
		terms := &fakeTerms{}
		if test.tty {
			terms.tty = &stderr
		}
		inv := &applet.Invocation{
			Args: append([]string{"reset"}, test.args...), Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr,
			FS: mem, Dir: "/", Env: applet.Environ{"TERM=vt100"}, Host: applet.Host{Terms: terms},
		}
		st := Reset.Run(context.Background(), inv).Status
		if stdout.String() != test.stdout || stderr.String() != test.stderr || st != test.status {
			t.Errorf("%v: got %q, %q, %d; want %q, %q, %d", test.args, stdout.String(), stderr.String(), st, test.stdout, test.stderr, test.status)
		}
		if erase := indexErase; test.status == 0 && (!terms.set || erase >= 0 && terms.mode.Cc[erase] != 0x7f) {
			t.Errorf("%v: the modes were not reset: %+v", test.args, terms.mode)
		}
	}
}
