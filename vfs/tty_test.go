package vfs

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// testTTY returns the file system of a terminal whose keys are the text keys
// and whose screen is the file screen. The terminal ends a line with CR LF when
// pairs is true.
func testTTY(t *testing.T, keys string, pairs bool) (fsys *ttyFS, screen string) {
	t.Helper()
	dir := t.TempDir()
	in, out := filepath.Join(dir, "in"), filepath.Join(dir, "out")
	if err := errors.Join(os.WriteFile(in, []byte(keys), 0o600), os.WriteFile(out, nil, 0o600)); err != nil {
		t.Fatal(err)
	}
	return &ttyFS{
		osFS: &osFS{root: in, device: true},
		open: func(screen bool) (*os.File, error) {
			if screen {
				return os.OpenFile(out, os.O_RDWR, 0)
			}
			return os.Open(in)
		},
		pairs: func(*os.File) bool { return pairs },
	}, out
}

// TestTTYFile reads and writes the terminal of Windows in each direction.
func TestTTYFile(t *testing.T) {
	fsys, screen := testTTY(t, "ab\r\n", true)
	for _, tt := range []struct {
		name        string
		flag        int
		read, write bool
	}{
		{"read", O_RDONLY, true, false},
		{"write", O_WRONLY | O_CREATE | O_TRUNC, false, true},
		{"append", O_WRONLY | O_CREATE | O_APPEND, false, true},
		{"both", O_RDWR | O_CREATE, true, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f, err := OpenFile(fsys, ".", tt.flag, 0o600)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			tty, ok := f.(*TTY)
			if !ok {
				t.Fatalf("the file is a %T, want a *TTY", f)
			}
			if (tty.In() != nil) != tt.read || (tty.Out() != nil) != tt.write {
				t.Errorf("the files are %v and %v", tty.In(), tty.Out())
			}
			if tt.read && tt.write && tty.Fd() == tty.OutFd() {
				t.Error("Fd and OutFd give one descriptor, want two")
			}
			data, err := io.ReadAll(f)
			if tt.read && (err != nil || string(data) != "ab\n") || !tt.read && !errors.Is(err, syscall.EBADF) {
				t.Errorf("the read gave %q, %v", data, err)
			}
			if _, err := f.Write([]byte("é\n")); tt.write != (err == nil) || !tt.write && !errors.Is(err, syscall.EBADF) {
				t.Errorf("the write gave %v", err)
			}
			if fi, err := f.Stat(); err != nil || fi.Mode()&fs.ModeCharDevice == 0 {
				t.Errorf("the information is %v, %v, want a device", fi, err)
			}
		})
	}
	if data, err := os.ReadFile(screen); err != nil || !bytes.HasSuffix(data, []byte("é\n")) {
		t.Errorf("the screen holds %q, %v", data, err)
	}
}

// TestTTYLines reads lines with reads of each size, as the builtin read and
// the applets do.
func TestTTYLines(t *testing.T) {
	for _, tt := range []struct {
		name, keys, want string
		pairs            bool
	}{
		{"CR LF", "a\r\n\r\nb\r\n", "a\n\nb\n", true},
		{"CR", "a\r\rb\r", "a\n\nb\n", false},
		{"CR LF in the mode of CR", "a\r\nb\r\n", "a\nb\n", false},
		{"LF", "a\n\nb", "a\n\nb", false},
		{"no LF after a CR", "a\rb\r\n", "a\nb\n", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			for size := 1; size < 12; size++ {
				fsys, _ := testTTY(t, tt.keys, tt.pairs)
				f, err := fsys.Open(".")
				if err != nil {
					t.Fatal(err)
				}
				var got []byte
				buf := make([]byte, size)
				for range 100 {
					n, err := f.Read(buf)
					got = append(got, buf[:n]...)
					if err != nil {
						break
					}
				}
				_ = f.Close()
				if string(got) != tt.want {
					t.Errorf("reads of %d bytes gave %q, want %q", size, got, tt.want)
				}
			}
		})
	}
}

// TestTTYTakesNewline checks that a read of one line leaves nothing of that
// line for the next program that reads the keys.
func TestTTYTakesNewline(t *testing.T) {
	fsys, _ := testTTY(t, "ab\r\ncd\r\n", true)
	f, err := fsys.OpenFile(".", O_RDONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var b [1]byte
	for i := 0; i < 10 && b[0] != '\n'; i++ {
		if _, err := f.Read(b[:]); err != nil {
			t.Fatal(err)
		}
	}
	rest, err := io.ReadAll(f.(*TTY).In())
	if err != nil || string(rest) != "cd\r\n" {
		t.Errorf("the next program reads %q, %v, want %q", rest, err, "cd\r\n")
	}
}

// TestTTYDevice checks the operations that a device refuses, and the errors
// of a process without a terminal.
func TestTTYDevice(t *testing.T) {
	fsys, _ := testTTY(t, "", false)
	fsys.open = func(bool) (*os.File, error) { return nil, syscall.ENXIO }
	open := func(flag int) error {
		f, err := OpenFile(fsys, ".", flag, 0o600)
		if err == nil {
			_ = f.Close()
		}
		return err
	}
	_, linkErr := fs.ReadLink(fsys, ".")
	_, dirErr := fs.ReadDir(fsys, ".")
	_, readErr := fs.ReadFile(fsys, ".")
	for _, tt := range []struct {
		name string
		err  error
		want syscall.Errno
	}{
		{"read", open(O_RDONLY), syscall.ENXIO},
		{"write", open(O_WRONLY | O_CREATE | O_TRUNC), syscall.ENXIO},
		{"both", open(O_RDWR), syscall.ENXIO},
		{"O_EXCL", open(O_WRONLY | O_CREATE | O_EXCL), syscall.EEXIST},
		{"O_DIRECTORY", open(O_RDONLY | O_DIRECTORY), syscall.ENOTDIR},
		{"ReadFile", readErr, syscall.ENXIO},
		{"ReadLink", linkErr, syscall.EINVAL},
		{"ReadDir", dirErr, syscall.ENOTDIR},
		{"Mkdir", Mkdir(fsys, ".", 0o700), syscall.EEXIST},
		{"Remove", Remove(fsys, "."), syscall.EACCES},
		{"Rename", Rename(fsys, ".", "x"), syscall.EACCES},
		{"Chmod", Chmod(fsys, ".", 0o600), syscall.EPERM},
	} {
		if !errors.Is(tt.err, tt.want) {
			t.Errorf("%s: the error is %v, want %v", tt.name, tt.err, tt.want)
		}
	}
	if err := Access(fsys, ".", AccessRead|AccessWrite); err != nil {
		t.Error(err)
	}
	if err := Access(fsys, ".", AccessExec); !errors.Is(err, fs.ErrPermission) {
		t.Errorf("the terminal can run: %v", err)
	}
	a, errA := fs.Stat(fsys, ".")
	b, errB := fs.Lstat(fsys, ".")
	if errA != nil || errB != nil || a.Mode() != fs.ModeDevice|fs.ModeCharDevice|0o666 || !SameFile(a, b) {
		t.Errorf("the information is %v, %v and %v, %v", a, errA, b, errB)
	}
}

// TestMSYSTerminalName finds the pipes of the pseudo terminals of MSYS2.
func TestMSYSTerminalName(t *testing.T) {
	for name, want := range map[string]bool{
		"msys-dd50a72ab4668b33-pty0-to-master":        true,
		"msys-dd50a72ab4668b33-pty12-from-master":     true,
		"cygwin-e022582115c10879-pty1-to-master-nat":  true,
		"msys-dd50a72ab4668b33-1234-pipe-0x1":         false,
		"other-dd50a72ab4668b33-pty0-to-master":       false,
		"msys-pty0-to-master":                         false,
		"":                                            false,
		"LOCAL\\crashpad_1_2":                         false,
		"msys-dd50a72ab4668b33-pty0-echoloop":         false,
		"msys-dd50a72ab4668b33-pty0-master-ctl":       false,
		"cygwin-e022582115c10879-pty1-from-master":    true,
		"cygwin-e022582115c10879-sigwait-to-master-x": false,
	} {
		if got := isMSYSTerminalName(name); got != want {
			t.Errorf("isMSYSTerminalName(%q) = %v, want %v", name, got, want)
		}
	}
}

// TestTTYResolve finds /dev/tty in the namespace of the system by the rules
// of Windows.
func TestTTYResolve(t *testing.T) {
	old := hostRules
	hostRules.windows = true
	defer func() { hostRules = old }()
	for p, want := range map[string]bool{"/dev/tty": true, "/dev/null": false, "/dev/tty1": false, "/dev": false} {
		fsys, name, err := (&OSNamespace{}).Resolve(p)
		_, ok := fsys.(*ttyFS)
		if err != nil || ok != want || ok && name != "." {
			t.Errorf("Resolve(%q) = %T, %q, %v", p, fsys, name, err)
		}
		if IsWindowsDevice(p) != (want || p == "/dev/null") {
			t.Errorf("IsWindowsDevice(%q) = %v", p, IsWindowsDevice(p))
		}
	}
}
