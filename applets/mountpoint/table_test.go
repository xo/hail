package mountpoint

import (
	"bytes"
	"context"
	"io/fs"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// memory returns a file system on one device. With a table, /b, "/a b", /f
// and /new/x are mounts of the same file system, so their devices do not tell
// them from their parent folders.
func memory(t *testing.T, table bool) *vfs.Mem {
	t.Helper()
	mem := vfs.NewMemAs(0, 0, nil)
	for _, d := range []string{"proc", "proc/self", "a", "b", "a b", "old", "old/x"} {
		if err := mem.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write := func(name, data string) {
		f, err := vfs.OpenFile(mem, name, vfs.O_WRONLY|vfs.O_CREATE, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(data)); err != nil {
			t.Fatal(err)
		}
		f.Close()
	}
	write("f", "")
	write("g", "")
	if table {
		// The kernel shows the new name of a renamed folder.
		write("proc/self/mountinfo", `20 1 8:1 / / rw - ext4 /dev/sda1 rw
21 20 8:1 /a /b rw - ext4 /dev/sda1 rw
22 20 8:1 /g /f rw - ext4 /dev/sda1 rw
23 20 0:44 /a /a\040b rw - btrfs /dev/sda1 rw
24 20 8:1 /a /new/x rw - ext4 /dev/sda1 rw
`)
	}
	if err := mem.Rename("old", "new"); err != nil {
		t.Fatal(err)
	}
	if err := vfs.Symlink(mem, "b", "link"); err != nil {
		t.Fatal(err)
	}
	return mem
}

func runMem(fsys vfs.Namespace, mounts applet.Mounts, args ...string) (string, int) {
	var out bytes.Buffer
	inv := &applet.Invocation{
		Args: append([]string{"mountpoint"}, args...), Stdin: bytes.NewReader(nil), Stdout: &out, Stderr: &out,
		FS: fsys, Dir: "/", Env: applet.Environ{"LC_ALL=C"}, Host: applet.Host{Mounts: mounts},
	}
	st := run(context.Background(), inv).Status
	return out.String(), st
}

// TestTable checks that the table of mounts decides, and not the numbers of
// the devices (W292). genfstab of arch-install-scripts asks for a bind mount.
func TestTable(t *testing.T) {
	mem := memory(t, true)
	tests := []struct {
		name   string
		args   []string
		want   string
		status int
	}{
		{"the root", []string{"/"}, "/ is a mountpoint\n", 0},
		{"a bind mount of a folder", []string{"/b"}, "/b is a mountpoint\n", 0},
		{"the source of a bind mount", []string{"/a"}, "/a is not a mountpoint\n", 32},
		{"a bind mount of a file", []string{"/f"}, "/f is a mountpoint\n", 0},
		{"a file", []string{"/g"}, "/g is not a mountpoint\n", 32},
		{"a name with a space", []string{"a b/"}, "a b/ is a mountpoint\n", 0},
		{"a link", []string{"/link"}, "/link is a mountpoint\n", 0},
		{"a link that is not followed", []string{"--nofollow", "/link"}, "/link is not a mountpoint\n", 32},
		{"a folder with --nofollow", []string{"--nofollow", "/b"}, "/b is a mountpoint\n", 0},
		{"a mount below a renamed folder", []string{"/new/x"}, "/new/x is a mountpoint\n", 0},
		{"a renamed folder", []string{"/new"}, "/new is not a mountpoint\n", 32},
		{"the number of the table", []string{"-d", "/a b"}, "0:44\n", 0},
		{"quiet", []string{"-q", "/a"}, "", 32},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if out, st := runMem(mem, nil, test.args...); out != test.want || st != test.status {
				t.Errorf("got %q, %d; want %q, %d", out, st, test.want, test.status)
			}
		})
	}
}

// TestNoTable checks the rule for a system without a table: the root and a
// folder on another device than its parent.
func TestNoTable(t *testing.T) {
	mem := memory(t, false)
	for name, want := range map[string]int{"/": 0, "/b": 32, "/f": 32, "/new/x": 32} {
		if out, st := runMem(mem, nil, name); st != want {
			t.Errorf("%s: got %q, %d; want %d", name, out, st, want)
		}
	}
	if out, st := runMem(devices{mem}, nil, "/b"); st != 0 || out != "/b is a mountpoint\n" {
		t.Errorf("/b on another device: got %q, %d", out, st)
	}
}

// devices is a file system that gives /b another device.
type devices struct{ *vfs.Mem }

func (d devices) Resolve(p string) (fs.FS, string, error) {
	_, name, err := d.Mem.Resolve(p)
	return d, name, err
}

func (d devices) Stat(name string) (fs.FileInfo, error) {
	info, err := d.Mem.Stat(name)
	if err != nil || name != "b" {
		return info, err
	}
	st, _ := vfs.StatOf(info)
	other := *st
	other.Dev++
	return device{info, &other}, nil
}

type device struct {
	fs.FileInfo
	st *vfs.FileStat
}

func (d device) Sys() any { return d.st }

// hostMounts gives a table as a call of the system does.
type hostMounts []applet.MountPoint

func (h hostMounts) Mounts() ([]applet.MountPoint, error) { return h, nil }

// TestHostTable checks a table that a call of the system gives, as on macOS
// and on Windows.
func TestHostTable(t *testing.T) {
	mem := memory(t, false)
	h := hostMounts{{Source: "C:", Target: "/b", Type: "NTFS"}}
	for name, want := range map[string]int{"/": 0, "/b": 0, "/a": 32} {
		if out, st := runMem(mem, h, name); st != want {
			t.Errorf("%s: got %q, %d; want %d", name, out, st, want)
		}
	}
}
