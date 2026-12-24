package df

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of df and compares the answers with GNU df.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Df)
}

// mountinfo is a table of mounts for the tests. The device 0:47 is the
// device of every Mem.
const mountinfo = "24 29 0:23 / /proc rw - proc proc rw\n" +
	"29 1 0:47 / / rw - tmpfs rootfs rw\n" +
	"30 29 0:47 / /w/bind rw - tmpfs rootfs rw\n" +
	"31 29 0:48 / /mnt\\040x rw - nfs host:/x rw\n"

func TestColumns(t *testing.T) {
	mem := vfs.NewMem()
	files := []applettest.File{{Path: "proc", Dir: true}, {Path: "proc/self", Dir: true}, {Path: "proc/self/mountinfo", Data: mountinfo}, {Path: "w", Dir: true}, {Path: "w/f", Data: "x"}}
	if err := applettest.MakeTree(mem, ".", files, 0o022); err != nil {
		t.Fatal(err)
	}
	sf, err := mem.Statfs(".")
	if err != nil {
		t.Fatal(err)
	}
	size := sf.Blocks * 4
	used := (sf.Blocks - sf.Bfree) * 4
	avail := sf.Bavail * 4
	pct := (used*100 + used + avail - 1) / (used + avail)
	iused := sf.Files - sf.Ffree
	tests := []struct {
		args []string
		want string
	}{
		{[]string{"df", "f"}, fmt.Sprintf("Filesystem     1K-blocks  Used Available Use%% Mounted on\nrootfs           %d %5d   %d %3d%% /\n", size, used, avail, pct)},
		{[]string{"df", "--output=source,fstype,target,file", "f"}, "Filesystem     Type  Mounted on File\nrootfs         tmpfs /          f\n"},
		{[]string{"df", "-T", "-x", "nfs"}, fmt.Sprintf("Filesystem     Type  1K-blocks  Used Available Use%% Mounted on\nrootfs         tmpfs   %d %5d   %d %3d%% /\n", size, used, avail, pct)},
		{[]string{"df", "-i", "/"}, fmt.Sprintf("Filesystem      Inodes IUsed   IFree IUse%% Mounted on\nrootfs         %d %5d %d %4d%% /\n", sf.Files, iused, sf.Ffree, (iused*100+sf.Files-1)/sf.Files)},
		{[]string{"df", "-h", "--output=size,target", "/"}, " Size Mounted on\n 1.0G /\n"},
		{[]string{"df", "-P", "--total", "/"}, fmt.Sprintf("Filesystem     1024-blocks  Used Available Capacity Mounted on\nrootfs             %d %5d   %d %7d%% /\ntotal              %d %5d   %d %7d%% -\n", size, used, avail, pct, size, used, avail, pct)},
	}
	for _, test := range tests {
		var stdout, stderr bytes.Buffer
		inv := &applet.Invocation{Args: test.args, Stdout: &stdout, Stderr: &stderr, FS: mem, Dir: "/w", Env: applet.Environ(nil), Applet: "df"}
		res := Df.Run(context.Background(), inv)
		if res.Status != 0 || stdout.String() != test.want {
			t.Errorf("%q: %d %q\n%s\nwant\n%s", test.args, res.Status, stderr.String(), stdout.String(), test.want)
		}
	}
}

func TestMountinfo(t *testing.T) {
	list := parseMountinfo([]byte(mountinfo))
	if len(list) != 4 || list[3].target != "/mnt x" || list[3].source != "host:/x" || list[1].dev != 0x2f {
		t.Errorf("parseMountinfo = %+v", list)
	}
	if !strings.Contains(fmt.Sprint(list[0]), "proc") {
		t.Errorf("parseMountinfo = %+v", list)
	}
}

// TestBlockSizeEnv tests the block sizes that DF_BLOCK_SIZE and BLOCK_SIZE
// give, as GNU df 9.12 takes them: human-readable, si and their
// abbreviations, and DF_BLOCK_SIZE before BLOCK_SIZE.
func TestBlockSizeEnv(t *testing.T) {
	mem := vfs.NewMem()
	files := []applettest.File{{Path: "proc", Dir: true}, {Path: "proc/self", Dir: true}, {Path: "proc/self/mountinfo", Data: mountinfo}, {Path: "w", Dir: true}}
	if err := applettest.MakeTree(mem, ".", files, 0o022); err != nil {
		t.Fatal(err)
	}
	sf, err := mem.Statfs(".")
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		env  []string
		want string
	}{
		{[]string{"BLOCK_SIZE=human-readable"}, " Size Mounted on\n 1.0G /\n"},
		{[]string{"BLOCK_SIZE=h"}, " Size Mounted on\n 1.0G /\n"},
		{[]string{"DF_BLOCK_SIZE=si"}, " Size Mounted on\n 1.1G /\n"},
		{[]string{"DF_BLOCK_SIZE=s", "BLOCK_SIZE=1K"}, " Size Mounted on\n 1.1G /\n"},
		{[]string{"DF_BLOCK_SIZE=1K", "BLOCK_SIZE=si"}, fmt.Sprintf("1K-blocks Mounted on\n%9d /\n", sf.Blocks*4)},
		{[]string{"BLOCK_SIZE=sii"}, fmt.Sprintf("1K-blocks Mounted on\n%9d /\n", sf.Blocks*4)},
	}
	for _, test := range tests {
		var stdout, stderr bytes.Buffer
		args := []string{"df", "--output=size,target", "/"}
		inv := &applet.Invocation{Args: args, Stdout: &stdout, Stderr: &stderr, FS: mem, Dir: "/w", Env: applet.Environ(test.env), Applet: "df"}
		res := Df.Run(context.Background(), inv)
		if res.Status != 0 || stdout.String() != test.want {
			t.Errorf("%q: %d %q\n%s\nwant\n%s", test.env, res.Status, stderr.String(), stdout.String(), test.want)
		}
	}
}

// TestHeader tests the header of the sizes, as GNU df 9.12 writes it: the
// block size with a suffix, the block size in bytes under -P, and no block
// size from the environment under -P.
func TestHeader(t *testing.T) {
	mem := vfs.NewMem()
	files := []applettest.File{{Path: "proc", Dir: true}, {Path: "proc/self", Dir: true}, {Path: "proc/self/mountinfo", Data: mountinfo}, {Path: "w", Dir: true}}
	if err := applettest.MakeTree(mem, ".", files, 0o022); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		env  []string
		args []string
		want string
	}{
		{nil, []string{"-B", "1"}, "1B-blocks"},
		{nil, []string{"-B", "512"}, "512B-blocks"},
		{nil, []string{"-B", "1000"}, "1kB-blocks"},
		{nil, []string{"-B", "1023"}, "1.1kB-blocks"},
		{nil, []string{"-B", "1536"}, "1.6kB-blocks"},
		{nil, []string{"-B", "1572864"}, "1.5M-blocks"},
		{nil, []string{"-B", "999999"}, "1MB-blocks"},
		{nil, []string{"-B", "10500"}, "11kB-blocks"},
		{nil, []string{"-B", "1048576000"}, "1000M-blocks"},
		{nil, []string{"-B", "1025024"}, "1001K-blocks"},
		{nil, []string{"-B", "2E"}, "2E-blocks"},
		{nil, []string{"-B", "KiB"}, "1KiB-blocks"},
		{nil, []string{"-B", "MB"}, "1MB-blocks"},
		{nil, []string{"-B", "2KiB"}, "2K-blocks"},
		{nil, []string{"-B", "0x10"}, "16B-blocks"},
		{nil, []string{"-B", "010"}, "8B-blocks"},
		{[]string{"DF_BLOCK_SIZE=99999999999999999999"}, nil, "19EB-blocks"},
		{[]string{"DF_BLOCK_SIZE=Y"}, nil, "19EB-blocks"},
		{[]string{"DF_BLOCK_SIZE=1y"}, nil, "1B-blocks"},
		{[]string{"DF_BLOCK_SIZE=2x"}, nil, "2B-blocks"},
		{[]string{"DF_BLOCK_SIZE=x", "BLOCK_SIZE=1M"}, nil, "1K-blocks"},
		{[]string{"DF_BLOCK_SIZE=", "BLOCK_SIZE=1M"}, nil, "1K-blocks"},
		{[]string{"BLOCK_SIZE=", "BLOCKSIZE=1M"}, nil, "1K-blocks"},
		{[]string{"BLOCKSIZE=1M"}, nil, "1M-blocks"},
		{[]string{"DF_BLOCK_SIZE=", "POSIXLY_CORRECT=1"}, nil, "512B-blocks"},
		{[]string{"DF_BLOCK_SIZE=1M"}, []string{"-P"}, "Filesystem     1024-blocks  Used Available Capacity Mounted on"},
		{[]string{"DF_BLOCK_SIZE=1M", "POSIXLY_CORRECT=1"}, []string{"-P"}, "Filesystem     512-blocks  Used Available Capacity Mounted on"},
		{nil, []string{"-P", "-B", "1M"}, "Filesystem     1048576-blocks  Used Available Capacity Mounted on"},
		{nil, []string{"-P", "-B", "1000"}, "Filesystem     1000-blocks  Used Available Capacity Mounted on"},
		{nil, []string{"-P", "-h"}, "Filesystem      Size  Used Avail Use% Mounted on"},
		{nil, []string{"-P", "-H"}, "Filesystem      Size  Used Avail Use% Mounted on"},
	}
	for _, test := range tests {
		var stdout, stderr bytes.Buffer
		args := append([]string{"df"}, test.args...)
		if !strings.Contains(strings.Join(test.args, " "), "-P") {
			args = append(args, "--output=size")
		}
		args = append(args, "/")
		inv := &applet.Invocation{Args: args, Stdout: &stdout, Stderr: &stderr, FS: mem, Dir: "/w", Env: applet.Environ(test.env), Applet: "df"}
		res := Df.Run(context.Background(), inv)
		header, _, _ := strings.Cut(stdout.String(), "\n")
		if res.Status != 0 || strings.TrimSpace(header) != test.want {
			t.Errorf("%q %q: %d %q\n%q\nwant\n%q", test.env, args, res.Status, stderr.String(), header, test.want)
		}
	}
}

// fakeMounts is a table of mounts for the tests.
type fakeMounts []applet.MountPoint

func (m fakeMounts) Mounts() ([]applet.MountPoint, error) { return m, nil }

// namedFS is a file system whose statistics name its mount, as those of
// macOS, the BSD systems and Windows do.
type namedFS struct{ *vfs.Mem }

// Resolve returns the file system for every path.
func (f namedFS) Resolve(p string) (fs.FS, string, error) {
	_, name, err := f.Mem.Resolve(p)
	return f, name, err
}

// Statfs names the mount of /Users as macOS does, and of every other file as
// the root.
func (f namedFS) Statfs(name string) (vfs.Statfs, error) {
	st, err := f.Mem.Statfs(name)
	st.TypeName, st.Source, st.Target = "apfs", "/dev/disk3s1s1", "/"
	if strings.HasPrefix(name, "Users") || strings.HasPrefix(name, "System/Volumes/Data") {
		st.Source, st.Target = "/dev/disk3s5", "/System/Volumes/Data"
	}
	return st, err
}

// TestHostMounts runs df on a system that gives its mounts by a call.
func TestHostMounts(t *testing.T) {
	mem := vfs.NewMem()
	files := []applettest.File{
		{Path: "dev", Dir: true}, {Path: "net", Dir: true}, {Path: "home", Dir: true},
		{Path: "Users", Dir: true}, {Path: "Users/a", Data: "x"},
		{Path: "System", Dir: true}, {Path: "System/Volumes", Dir: true}, {Path: "System/Volumes/Data", Dir: true},
	}
	if err := applettest.MakeTree(mem, ".", files, 0o022); err != nil {
		t.Fatal(err)
	}
	host := applet.Host{Mounts: fakeMounts{
		{Source: "/dev/disk3s1s1", Target: "/", Type: "apfs"},
		{Source: "devfs", Target: "/dev", Type: "devfs"},
		{Source: "/dev/disk3s5", Target: "/System/Volumes/Data", Type: "apfs"},
		{Source: "//u@host/x", Target: "/net", Type: "smbfs", Remote: true},
		{Source: "map auto_home", Target: "/home", Type: "autofs"},
	}}
	tests := []struct {
		args []string
		want string
	}{
		{nil, "Filesystem     Type  Mounted on\n/dev/disk3s1s1 apfs  /\n/dev/disk3s5   apfs  /System/Volumes/Data\n//u@host/x     smbfs /net\n"},
		{[]string{"-l"}, "Filesystem     Type Mounted on\n/dev/disk3s1s1 apfs /\n/dev/disk3s5   apfs /System/Volumes/Data\n"},
		{[]string{"/Users/a"}, "Filesystem     Type Mounted on\n/dev/disk3s5   apfs /System/Volumes/Data\n"},
		{[]string{"/"}, "Filesystem     Type Mounted on\n/dev/disk3s1s1 apfs /\n"},
	}
	for _, test := range tests {
		var stdout, stderr bytes.Buffer
		args := append([]string{"df", "--output=source,fstype,target"}, test.args...)
		inv := &applet.Invocation{Args: args, Stdout: &stdout, Stderr: &stderr, FS: namedFS{mem}, Dir: "/", Host: host, Applet: "df"}
		res := Df.Run(context.Background(), inv)
		if res.Status != 0 || stdout.String() != test.want {
			t.Errorf("%q: %d %q\n%s\nwant\n%s", args, res.Status, stderr.String(), stdout.String(), test.want)
		}
	}
}
