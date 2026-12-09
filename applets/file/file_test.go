package file

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"io/fs"
	"runtime"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of file and compares the answers with file
// 5.48.
func TestGolden(t *testing.T) {
	applettest.Golden(t, File)
}

// runIn runs file with the arguments args in the folder /w of the file
// system mem, and returns the standard output, the standard error and the
// status.
func runIn(t *testing.T, mem *vfs.Mem, env []string, args ...string) (string, string, int) {
	t.Helper()
	var out, errOut bytes.Buffer
	inv := &applet.Invocation{
		Args:   append([]string{"file"}, args...),
		Stdin:  strings.NewReader(""),
		Stdout: &out,
		Stderr: &errOut,
		FS:     mem,
		Dir:    "/w",
		Env:    applet.Environ(append([]string{"LC_ALL=C"}, env...)),
		Umask:  0o022,
		Host:   applet.SystemHost(),
		Applet: "file",
		Direct: true,
	}
	res := File.Run(context.Background(), inv)
	return out.String(), errOut.String(), res.Status
}

// write writes a file of the data data with the mode mode into mem.
func write(t *testing.T, mem *vfs.Mem, name, data string, mode fs.FileMode) {
	t.Helper()
	f, err := mem.OpenFile(name, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_TRUNC, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(f, data); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := mem.Chmod(name, mode); err != nil {
		t.Fatal(err)
	}
}

// mkdev returns the number of the device major/minor, for a major and a
// minor below 256, in the form that the C library of the system gives.
// macOS keeps the major in the top 8 bits. Linux, FreeBSD and NetBSD
// keep a small major in the second byte.
func mkdev(major, minor uint64) uint64 {
	if runtime.GOOS == "darwin" {
		return major<<24 | minor
	}
	return major<<8 | minor
}

// devNumbers returns the major and the minor number of a device as file
// prints them after its kind. libmagic prints them only on a system of
// Unix.
func devNumbers(major, minor int) string {
	switch runtime.GOOS {
	case "windows", "js", "wasip1", "plan9":
		return ""
	}
	return fmt.Sprintf(" (%d/%d)", major, minor)
}

// TestKinds holds what file 5.48 printed for files that the cases cannot
// make: modes with setuid, setgid and sticky bits, devices, named pipes,
// and files that the user cannot read.
func TestKinds(t *testing.T) {
	root := vfs.NewMemAs(0, 0, nil)
	user := vfs.NewMemAs(1000, 1000, nil)
	for _, mem := range []*vfs.Mem{root, user} {
		if err := mem.Mkdir("w", 0o777); err != nil {
			t.Fatal(err)
		}
	}
	if err := root.Mknod("w/null", fs.ModeCharDevice|0o666, mkdev(1, 3)); err != nil {
		t.Fatal(err)
	}
	if err := root.Mknod("w/sda1", fs.ModeDevice|0o660, mkdev(8, 1)); err != nil {
		t.Fatal(err)
	}
	if err := root.Mkfifo("w/ff", 0o644); err != nil {
		t.Fatal(err)
	}
	if err := root.Mkdir("w/sd", 0o777|fs.ModeSticky); err != nil {
		t.Fatal(err)
	}
	if err := root.Chmod("w/sd", 0o777|fs.ModeSticky); err != nil {
		t.Fatal(err)
	}
	write(t, user, "w/j", "{\"a\":1}\n", 0o755|fs.ModeSetuid)
	write(t, user, "w/sg", "{\"a\":1}\n", 0o644|fs.ModeSetgid)
	write(t, user, "w/u", "hi\n", 0)
	write(t, user, "w/w3", "x", 0o333)
	if err := user.Mkdir("w/nr", 0); err != nil {
		t.Fatal(err)
	}
	if err := user.Mkdir("w/nr2", 0o700); err != nil {
		t.Fatal(err)
	}
	write(t, user, "w/nr2/x", "hi\n", 0o644)
	if err := user.Chmod("w/nr2", 0); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		mem  *vfs.Mem
		args []string
		out  string
		st   int
	}{
		{root, []string{"null", "sda1", "ff", "sd"}, "null: character special" + devNumbers(1, 3) + "\nsda1: block special" + devNumbers(8, 1) + "\nff:   fifo (named pipe)\nsd:   sticky, directory\n", 0},
		{root, []string{"-E", "null", "ff"}, "null: character special" + devNumbers(1, 3) + "\nff:   fifo (named pipe)\n", 0},
		{root, []string{"-E", "-s", "null", "ff"}, "null: empty\nff:   ERROR: (null)\n", 1},
		{root, []string{"--extension", "null"}, "null: ???\n", 0},
		{root, []string{"-i", "null", "sda1", "ff", "sd"}, "null: inode/chardevice; charset=binary\nsda1: inode/blockdevice; charset=binary\nff:   inode/fifo; charset=binary\nsd:   inode/directory; charset=binary\n", 0},
		{root, []string{"-s", "null", "ff"}, "null: empty\nff:   ERROR: (null)\n", 1},
		{root, []string{"--apple", "null"}, "null: UNKNUNKN\n", 0},
		{user, []string{"j", "sg"}, "j:  setuid JSON text data\nsg: setgid JSON text data\n", 0},
		{user, []string{"--mime-type", "j"}, "j: application/json\n", 0},
		{user, []string{"u", "w3", "nr", "nr2/x"}, "u:     regular file, no read permission\nw3:    writable, executable, regular file, no read permission\nnr:    directory\nnr2/x: cannot open `nr2/x' (Permission denied)\n", 0},
		{user, []string{"-i", "u", "nr"}, "u:  regular file, no read permission\nnr: inode/directory; charset=binary\n", 0},
		{user, []string{"--apple", "u", "nr"}, "u:  regular file, no read permission\nnr: no read permission\n", 0},
		{user, []string{"-E", "nr2/x"}, "nr2/x: ERROR: cannot stat `nr2/x' (Permission denied)\n", 1},
		// file gives an error for a file that it cannot read with -E since
		// its commit ac156c8b.
		{user, []string{"-E", "u"}, "u: ERROR: Unreadable file\n", 1},
		{user, []string{"-E", "-i", "u"}, "u: ERROR: Unreadable file\n", 1},
		{user, []string{"-E", "--apple", "u", "nr"}, "u:  ERROR: Unreadable file\nnr: ERROR: Unreadable file\n", 1},
		{user, []string{"-E", "--extension", "nr"}, "nr: ERROR: Unreadable file\n", 1},
		{user, []string{"-E", "-s", "u", "nr"}, "u:  ERROR: Unreadable file\nnr: directory\n", 1},
	}
	for _, test := range tests {
		out, errOut, st := runIn(t, test.mem, nil, test.args...)
		if out != test.out || errOut != "" || st != test.st {
			t.Errorf("%v: got %q, %q, %d; want %q, \"\", %d", test.args, out, errOut, st, test.out, test.st)
		}
	}
}

// TestNames holds what file 5.48 printed for names that a golden file
// cannot hold.
func TestNames(t *testing.T) {
	mem := vfs.NewMem()
	if err := mem.Mkdir("w", 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, mem, "w/a\tb", "x\n", 0o644)
	write(t, mem, "w/a", "x\n", 0o644)
	write(t, mem, "w/z\xff", "x\n", 0o644)
	tests := []struct {
		env  []string
		args []string
		out  string
	}{
		{nil, []string{"a\tb", "a"}, "a\\011b: ASCII text\na:      ASCII text\n"},
		{nil, []string{"-r", "a\tb", "a"}, "a\tb: ASCII text\na:   ASCII text\n"},
		{[]string{"LC_ALL=C.UTF-8"}, []string{"a\tb", "z\xff", "a"}, "a\\011b: ASCII text\nz\\377:  ASCII text\na:      ASCII text\n"},
		{[]string{"LC_ALL=C.UTF-8"}, []string{"-r", "a\tb", "z\xff", "a"}, "a\tb:   ASCII text\nz\xff: ASCII text\na:     ASCII text\n"},
	}
	for _, test := range tests {
		out, errOut, st := runIn(t, mem, test.env, test.args...)
		if out != test.out || errOut != "" || st != 0 {
			t.Errorf("%v %q: got %q, %q, %d; want %q", test.env, test.args, out, errOut, st, test.out)
		}
	}
}

// TestRules checks the flags that need rules that the applet cannot read.
func TestRules(t *testing.T) {
	mem := vfs.NewMem()
	if err := mem.Mkdir("w", 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, mem, "w/a", "x\n", 0o644)
	for _, test := range []struct {
		args []string
		err  string
	}{
		{[]string{"-m", "x", "a"}, "file: cannot use -m: the rules of file are built into hail\n"},
		{[]string{"-l"}, "file: cannot use -l: the rules of file are built into hail\n"},
		{[]string{"-c", "a"}, "file: cannot use -c: the rules of file are built into hail\n"},
		{[]string{"-C"}, "file: cannot use -C: the rules of file are built into hail\n"},
		{[]string{"-m", "x", "-f", "a"}, "file: cannot use -m: the rules of file are built into hail\n"},
	} {
		out, errOut, st := runIn(t, mem, nil, test.args...)
		if out != "" || errOut != test.err || st != 1 {
			t.Errorf("%v: got %q, %q, %d; want \"\", %q, 1", test.args, out, errOut, st, test.err)
		}
	}
	out, errOut, st := runIn(t, mem, nil, "-l", "-f", "a")
	if out != "" || !strings.HasPrefix(errOut, "Usage: file ") || st != 1 {
		t.Errorf("-l -f: got %q, %q, %d", out, errOut, st)
	}
}
