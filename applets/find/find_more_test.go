package find

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// runIn runs find with the arguments args in the folder /w of mem.
func runIn(t *testing.T, mem *vfs.Mem, args ...string) (string, string, int) {
	t.Helper()
	var out, errOut bytes.Buffer
	inv := &applet.Invocation{
		Args:   append([]string{"find"}, args...),
		Stdin:  strings.NewReader(""),
		Stdout: &out,
		Stderr: &errOut,
		FS:     mem,
		Dir:    "/w",
		Env:    applet.Environ{"LC_ALL=C", "TZ=UTC"},
		Umask:  0o022,
		Applet: "find",
		Direct: true,
	}
	res := Find.Run(context.Background(), inv)
	return out.String(), errOut.String(), res.Status
}

// write writes the file name of the data data into mem.
func write(t *testing.T, mem *vfs.Mem, name, data string) {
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
}

// TestUsed holds what GNU find 4.11.0 printed for -used, for a file read
// three days and three milliseconds after the change of its status, and
// for one read three days before it. The cases cannot set these times.
func TestUsed(t *testing.T) {
	mem := vfs.NewMem()
	if err := mem.Mkdir("w", 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, mem, "w/u", "hi\n")
	info, err := mem.Stat("w/u")
	if err != nil {
		t.Fatal(err)
	}
	st, _ := vfs.StatOf(info)
	for _, test := range []struct {
		atime time.Time
		match map[string]bool
	}{
		{st.Ctime.Add(72*time.Hour + 3*time.Millisecond), map[string]bool{
			"-5": true, "-3": false, "-2": false, "2": false, "3": false, "4": true,
			"+2": true, "+3": true, "+4": false, "0": false, "+-1": true, "3.5": true, "-3.01": true,
		}},
		{st.Ctime.Add(-72 * time.Hour), map[string]bool{
			"-5": false, "-3": false, "3": false, "+2": false, "0": false,
		}},
	} {
		if err := mem.Chtimes("w/u", test.atime, time.Time{}, true); err != nil {
			t.Fatal(err)
		}
		for arg, match := range test.match {
			want := ""
			if match {
				want = "u\n"
			}
			out, errOut, status := runIn(t, mem, "u", "-used", arg)
			if out != want || errOut != "" || status != 0 {
				t.Errorf("-used %s, atime %v after ctime: got %q, %q, %d; want %q", arg, test.atime.Sub(st.Ctime), out, errOut, status, want)
			}
		}
	}
}

// TestFstype checks -fstype and %F, which read /proc/self/mountinfo. The
// device 0:47 is the device of every file of vfs.Mem.
func TestFstype(t *testing.T) {
	mem := vfs.NewMem()
	for _, dir := range []string{"w", "proc", "proc/self"} {
		if err := mem.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write(t, mem, "w/a", "hi\n")
	tests := []struct {
		args []string
		out  string
	}{
		{[]string{"a", "-printf", "%F|%8F|%-8F|\n"}, "unknown| unknown|unknown |\n"},
		{[]string{"a", "-fstype", "unknown"}, "a\n"},
		{[]string{"a", "-fstype", "tmpfs"}, ""},
	}
	for _, test := range tests {
		out, errOut, status := runIn(t, mem, test.args...)
		if out != test.out || errOut != "" || status != 0 {
			t.Errorf("no mounts, %q: got %q, %q, %d; want %q", test.args, out, errOut, status, test.out)
		}
	}
	write(t, mem, "proc/self/mountinfo", "22 1 0:21 / /proc rw - proc proc rw\n"+
		"30 1 0:47 / / rw shared:1 - ext4 /dev/sda1 rw\n"+
		"31 30 0:47 / /w rw shared:2 - tmpfs tmpfs rw\n")
	tests = []struct {
		args []string
		out  string
	}{
		{[]string{"a", "-printf", "%F|%8F|\n"}, "tmpfs|   tmpfs|\n"},
		{[]string{"a", "-fstype", "tmpfs"}, "a\n"},
		{[]string{"a", "-fstype", "ext4"}, ""},
		{[]string{"a", "!", "-fstype", "proc"}, "a\n"},
	}
	for _, test := range tests {
		out, errOut, status := runIn(t, mem, test.args...)
		if out != test.out || errOut != "" || status != 0 {
			t.Errorf("mounts, %q: got %q, %q, %d; want %q", test.args, out, errOut, status, test.out)
		}
	}
}

// TestMountLine checks the device that mountLine finds, in the form of
// st_dev on Linux.
func TestMountLine(t *testing.T) {
	for _, test := range []struct {
		line string
		dev  uint64
		typ  string
		ok   bool
	}{
		{"30 1 8:1 / / rw - ext4 /dev/sda1 rw", 0x801, "ext4", true},
		{"30 1 259:3 / / rw shared:1 - btrfs /dev/nvme0n1p3 rw", 259<<8 | 3, "btrfs", true},
		{"30 1 0:300 / /x rw - tmpfs tmpfs rw", 0x10002c, "tmpfs", true},
		{"30 1 4096:5 / /x rw - xfs /dev/x rw", 1<<44 | 5, "xfs", true},
		{"30 1 8:1 / / rw", 0, "", false},
		{"", 0, "", false},
	} {
		dev, typ, ok := mountLine(test.line)
		if dev != test.dev || typ != test.typ || ok != test.ok {
			t.Errorf("%q: got %#x, %q, %v; want %#x, %q, %v", test.line, dev, typ, ok, test.dev, test.typ, test.ok)
		}
	}
}
