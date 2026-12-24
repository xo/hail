package lsblk

import (
	"bytes"
	"context"
	"io/fs"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// fakeBlocks and fakeMounts are the parts of a host for the tests.
type (
	fakeBlocks []applet.BlockDevice
	fakeMounts []applet.MountPoint
)

func (b fakeBlocks) BlockDevices() ([]applet.BlockDevice, error) { return b, nil }
func (m fakeMounts) Mounts() ([]applet.MountPoint, error)        { return m, nil }

// The devices of a host with FreeBSD, one with macOS, where only root can
// read the sizes, and one with Windows.
var (
	freebsd = applet.Host{
		Blocks: fakeBlocks{
			{Name: "ada0", Type: "disk", Minor: 90, Size: 16 << 30, Sector: 512},
			{Name: "ada0p1", Type: "part", Parents: []string{"ada0"}, Minor: 91, Size: 512 << 10, Start: 20480, PartTable: "gpt", PartType: "83bd6b9d-7f41-11dc-be0b-001560b84f0f", PartNumber: 1},
			{Name: "ada0p2", Type: "part", Parents: []string{"ada0"}, Minor: 92, Size: 15 << 30, Aliases: []string{"gpt/root"}, PartNumber: 2},
			{Name: "ada1", Type: "disk", Minor: 93, Size: 1 << 30},
			{Name: "ada1.eli", Type: "crypt", Parents: []string{"ada1"}, Minor: 94, Size: 1 << 30},
			{Name: "cd0", Type: "rom", Minor: 95, Removable: true, ReadOnly: true},
		},
		Mounts: fakeMounts{{Source: "/dev/gpt/root", Target: "/", Type: "ufs"}, {Source: "devfs", Target: "/dev", Type: "devfs"}, {Source: "/dev/ada1.eli", Target: "/secret", Type: "ufs"}},
	}
	darwin = applet.Host{
		Blocks: fakeBlocks{
			{Name: "disk0", Type: "disk", Major: 1},
			{Name: "disk0s1", Type: "part", Parents: []string{"disk0"}, Major: 1, Minor: 1},
			{Name: "disk0s2", Type: "part", Parents: []string{"disk0"}, Major: 1, Minor: 2, Size: 1 << 30},
			{Name: "disk0s2s1", Type: "part", Parents: []string{"disk0s2"}, Major: 1, Minor: 3},
		},
		Mounts: fakeMounts{{Source: "/dev/disk0s2s1", Target: "/", Type: "apfs"}},
	}
	windows = applet.Host{
		Blocks: fakeBlocks{
			{Name: "sda", Aliases: []string{"PhysicalDrive0"}, Type: "disk", Major: 8, Size: 1 << 40, Model: "WD_BLACK", Serial: "S1", Transport: "nvme"},
			{Name: "sda3", Aliases: []string{"C:"}, Type: "part", Parents: []string{"sda"}, Major: 8, Minor: 3, Size: 1 << 39, FSType: "ntfs", Label: "System"},
		},
		Mounts: fakeMounts{{Source: "C:", Target: "/c", Type: "ntfs"}},
	}
)

// TestHost runs lsblk on systems without /sys.
func TestHost(t *testing.T) {
	for _, tt := range []struct {
		name string
		host applet.Host
		args string
		want string
		st   int
	}{
		{"freebsd", freebsd, "-i", `NAME       MAJ:MIN RM SIZE RO TYPE  MOUNTPOINTS
ada0         0:90   0  16G  0 disk  
|-ada0p1     0:91   0 512K  0 part  
` + "`" + `-ada0p2     0:92   0  15G  0 part  /
ada1         0:93   0   1G  0 disk  
` + "`" + `-ada1.eli   0:94   0   1G  0 crypt /secret
cd0          0:95   1       1 rom   
`, 0},
		{"freebsd parts", freebsd, "-r -n -o NAME,FSTYPE,PARTTYPENAME,PARTN,START,PKNAME,LOG-SEC,MQ /dev/ada0",
			"ada0      512 \nada0p1  FreeBSD\\x20boot 1 40 ada0 512 \nada0p2 ufs  2  ada0 512 \n", 0},
		{"freebsd operand", freebsd, "-d -n -r -o NAME /dev/gpt/root", "ada0p2\n", 0},
		{"freebsd missing", freebsd, "/dev/none", "lsblk: /dev/none: No such file or directory\n", exitAllFailed},
		{"freebsd not a device", freebsd, "/dev/null", "lsblk: /dev/null: not a block device\n", exitAllFailed},
		{"darwin", darwin, "-l -n -o NAME,SIZE,FSTYPE,MOUNTPOINT", "disk0                \ndisk0s1              \ndisk0s2      1G      \ndisk0s2s1       apfs /\n", 0},
		{"windows", windows, "-n -P -o NAME,FSTYPE,LABEL,MODEL,TRAN,HOTPLUG,MOUNTPOINT", `NAME="sda" FSTYPE="" LABEL="" MODEL="WD_BLACK" TRAN="nvme" HOTPLUG="0" MOUNTPOINT=""` + "\n" +
			`NAME="sda3" FSTYPE="ntfs" LABEL="System" MODEL="" TRAN="" HOTPLUG="0" MOUNTPOINT="/c"` + "\n", 0},
		{"windows drive", windows, "-n -r -o NAME C:", "sda3\n", 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			mem := vfs.NewMemAs(0, 0, nil)
			if err := mem.Mkdir("dev", 0o755); err != nil {
				t.Fatal(err)
			}
			if err := mem.Mknod("dev/null", fs.ModeDevice|fs.ModeCharDevice|0o666, makedev(1, 3)); err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			inv := &applet.Invocation{
				Args: append([]string{"lsblk"}, strings.Fields(tt.args)...), Stdin: strings.NewReader(""), Stdout: &out, Stderr: &out,
				FS: mem, Dir: "/", Env: applet.Environ{"LC_ALL=C"}, Host: tt.host,
			}
			if st := Lsblk.Run(context.Background(), inv).Status; st != tt.st || out.String() != tt.want {
				t.Errorf("got %d\n%s\nwant %d\n%s", st, out.String(), tt.st, tt.want)
			}
		})
	}
}
