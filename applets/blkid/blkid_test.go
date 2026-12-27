package blkid

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/internal/disks/diskstest"
	"github.com/xo/hail/applets/internal/superblock"
	"github.com/xo/hail/applets/internal/superblock/samples"
)

// TestGolden runs the cases of blkid and compares the answers with those of
// util-linux.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Blkid)
}

func sample(t testing.TB, name string) *samples.Image {
	t.Helper()
	img, err := samples.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	return img
}

// world is a fake system.
type world struct {
	fs       *diskstest.FS
	blocks   applet.Blocks
	terminal bool
}

// newWorld returns a system of Linux with the disk sda, which has a table and
// an ext2 in its first partition, the disk sdb with an xfs, and a swap on the
// device mapper.
func newWorld(t testing.TB) *world {
	t.Helper()
	w := &world{fs: diskstest.New()}
	gpt, ext2, xfs, swap := sample(t, "gpt"), sample(t, "ext2"), sample(t, "xfs"), sample(t, "swap")
	table, err := superblock.ReadTable(gpt, gpt.Size, superblock.Options{})
	if err != nil {
		t.Fatal(err)
	}
	w.fs.Disk("sda", 8, 0, gpt, gpt.Size)
	w.fs.Partition("sda", "sda1", table.Partitions[0].Number, 8, 1, table.Partitions[0].Start, ext2, ext2.Size)
	w.fs.Disk("sdb", 8, 16, xfs, xfs.Size)
	w.fs.Disk("dm-0", 253, 0, swap, swap.Size)
	w.fs.Write("sys/block/dm-0/dm/name", "swap\n")
	w.fs.Write("dev/mapper/swap", "")
	w.fs.Write("proc/self/mountinfo", "1 0 8:1 / /srv\\040x rw - ext2 /dev/sda1 rw\n")
	w.fs.Write("proc/swaps", "Filename Type Size Used Priority\n/dev/mapper/swap partition 1 0 -1\n")
	return w
}

// do runs blkid, and returns the output, the errors and the status.
func (w *world) do(args ...string) (string, string, int) {
	var stdout, stderr bytes.Buffer
	inv := &applet.Invocation{
		Args: append([]string{"blkid"}, args...), Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr,
		FS: w.fs, Dir: "/", Env: applet.Environ{"LC_ALL=C"}, Host: applet.Host{Blocks: w.blocks},
	}
	if w.terminal {
		inv.Host.Terms = applettest.NewTerms(applet.WinSize{Rows: 24, Cols: 80}, &stdout, &stderr)
	}
	st := Blkid.Run(context.Background(), inv).Status
	return stdout.String(), stderr.String(), st
}

// TestDevices checks the devices of the system. The expected texts have the
// format of util-linux, which the golden cases compare.
func TestDevices(t *testing.T) {
	w := newWorld(t)
	// The name in /dev/mapper is the device itself.
	if err := w.fs.Remove("dev/mapper/swap"); err != nil {
		t.Fatal(err)
	}
	if err := w.fs.Symlink("../dm-0", "dev/mapper/swap"); err != nil {
		t.Fatal(err)
	}
	out, errs, st := w.do("-o", "device")
	if out != "/dev/mapper/swap\n/dev/sda1\n/dev/sdb\n" || errs != "" || st != 0 {
		t.Errorf("got %q, %q, %d", out, errs, st)
	}
	out, _, _ = w.do("-s", "TYPE", "-s", "LABEL")
	const all = `/dev/mapper/swap: LABEL="my_swap" TYPE="swap"
/dev/sda1: LABEL="my_ext2" TYPE="ext2"
/dev/sdb: LABEL="my_xfs" TYPE="xfs"
`
	if out != all {
		t.Errorf("got %q, want %q", out, all)
	}
	uuid := "12345678-9abc-def0-1234-56789abcdef0"
	for _, tt := range []struct {
		args []string
		out  string
		st   int
	}{
		{[]string{"-L", "my_xfs"}, "/dev/sdb\n", 0},
		{[]string{"-L", "none"}, "", 2},
		{[]string{"-U", "87654321-0000-0000-0000-000000000000"}, "", 2},
		{[]string{"-l", "-t", "TYPE=ext2", "-o", "device"}, "/dev/sda1\n", 0},
		{[]string{"-t", "TYPE=btrfs"}, "", 2},
		{[]string{"-p", "-o", "value", "-s", "PART_ENTRY_SCHEME", "-s", "PART_ENTRY_NUMBER", "-s", "PART_ENTRY_DISK", "/dev/sda1"}, "gpt\n1\n8:0\n", 0},
		{[]string{"-p", "-D", "-o", "value", "-s", "PART_ENTRY_SCHEME", "-s", "TYPE", "/dev/sda1"}, "ext2\n", 0},
		{[]string{"-i", "/dev/sdb"}, "DEVNAME=/dev/sdb\nLOGICAL_SECTOR_SIZE=512\n", 0},
		{[]string{"-i", "-o", "udev", "/dev/sdb"}, "ID_IOLIMIT_LOGICAL_SECTOR_SIZE=512\n", 0},
	} {
		if out, errs, st := w.do(tt.args...); out != tt.out || errs != "" || st != tt.st {
			t.Errorf("%q: got %q, %q, %d, want %q, %d", tt.args, out, errs, st, tt.out, tt.st)
		}
	}
	if out, _, st := w.do("-U", uuid, "-o", "device"); st != 0 || !strings.HasPrefix(out, "/dev/") {
		t.Errorf("-U: got %q, %d", out, st)
	}
	out, _, _ = w.do("-o", "list")
	for _, want := range []string{"/srv x ", "<swap> ", "(not mounted) "} {
		if !strings.Contains(out, want) {
			t.Errorf("-o list: got %q without %q", out, want)
		}
	}
}

// TestDenied checks a user who cannot read the devices.
func TestDenied(t *testing.T) {
	w := newWorld(t)
	for _, n := range [][2]uint64{{8, 0}, {8, 1}, {8, 16}, {253, 0}} {
		w.fs.Deny(n[0], n[1])
	}
	if out, errs, _ := w.do(); out != "" || !strings.Contains(errs, "Permission denied") {
		t.Errorf("got %q, %q", out, errs)
	}
	if out, errs, st := w.do("-p", "/dev/sda1"); out != "" || errs != "blkid: error: /dev/sda1: Permission denied\n" || st != 2 {
		t.Errorf("-p: got %q, %q, %d", out, errs, st)
	}
	if out, errs, st := w.do("-L", "my_xfs"); out != "" || errs != "" || st != 2 {
		t.Errorf("-L: got %q, %q, %d", out, errs, st)
	}
}

// two writes a file with an ext2 and an xfs, which no program can tell apart.
func two(t testing.TB, w *world) {
	t.Helper()
	b := make([]byte, 1<<20)
	if _, err := sample(t, "ext2").ReadAt(b, 0); err != nil {
		t.Fatal(err)
	}
	fat := make([]byte, 512)
	if _, err := sample(t, "fat12").ReadAt(fat, 0); err != nil {
		t.Fatal(err)
	}
	copy(b, fat)
	w.fs.Write("two", string(b))
}

// TestAmbiguous checks the status 8 of the manual for a device with two
// contents. util-linux 2.42.4 itself gives the status 2 and no message.
func TestAmbiguous(t *testing.T) {
	w := newWorld(t)
	two(t, w)
	if out, errs, st := w.do("-p", "two"); out != "" || !strings.HasPrefix(errs, "blkid: two: ambivalent result (") || st != 8 {
		t.Errorf("-p: got %q, %q, %d", out, errs, st)
	}
	out, errs, st := w.do("-p", "-o", "udev", "two")
	if !strings.HasPrefix(out, "ID_FS_AMBIVALENT=filesystem:vfat:") || !strings.Contains(out, " filesystem:ext2:1.0") || errs != "" || st != 8 {
		t.Errorf("-p -o udev: got %q, %q, %d", out, errs, st)
	}
	if out, errs, st := w.do("two"); out != "" || errs != "" || st != 2 {
		t.Errorf("got %q, %q, %d", out, errs, st)
	}
	if out, errs, st := w.do("-p", "-n", "ext2", "-s", "TYPE", "two"); out != "two: TYPE=\"ext2\"\n" || errs != "" || st != 0 {
		t.Errorf("-n: got %q, %q, %d", out, errs, st)
	}
}

// hostDisks is the part Blocks of a fake host.
type hostDisks []applet.BlockDevice

func (d hostDisks) BlockDevices() ([]applet.BlockDevice, error) { return d, nil }

// TestHost checks a system that gives its devices with the part Blocks.
func TestHost(t *testing.T) {
	w := &world{fs: diskstest.New(), blocks: hostDisks{
		{Name: "disk0", Type: "disk", Size: 1 << 30, Sector: 4096, PartTable: "gpt"},
		{Name: "disk0s1", Type: "part", Parents: []string{"disk0"}, Size: 1 << 20, Start: 4096, FSType: "msdos", Label: "EFI", PartTable: "gpt", PartNumber: 1, PartUUID: "1111", PartLabel: "boot"},
		{Name: "disk1", Aliases: []string{"C:"}, Type: "disk", Size: 1 << 30, FSType: "ntfs", Label: "Windows"},
	}}
	const want = `/dev/disk0s1: LABEL="EFI" TYPE="vfat" PARTLABEL="boot" PARTUUID="1111"
C:: LABEL="Windows" TYPE="ntfs"
`
	if out, errs, st := w.do(); out != want || errs != "" || st != 0 {
		t.Errorf("got %q, %q, %d, want %q", out, errs, st, want)
	}
	if out, errs, st := w.do("-L", "Windows"); out != "C:\n" || errs != "" || st != 0 {
		t.Errorf("-L: got %q, %q, %d", out, errs, st)
	}
	w = &world{fs: diskstest.New()}
	if err := w.fs.Remove("sys/block"); err != nil {
		t.Fatal(err)
	}
	if out, errs, st := w.do(); out != "" || !strings.Contains(errs, "listing the block devices") || st != 2 {
		t.Errorf("without a list of the devices: got %q, %q, %d", out, errs, st)
	}
}

// FuzzBlkid writes a label and a UUID from the fuzzer in each format to a
// terminal. No control character can reach it (D82).
func FuzzBlkid(f *testing.F) {
	f.Add([]byte("\x1b[31mred\x07\n"), []byte("0123456789abcdef"), "a b")
	f.Add([]byte("\xc2\x9b31m"), []byte{}, "\x1b]0;x\x07")
	f.Add([]byte(` "\'$`+"`\x7f"), []byte{0xff}, "é\u009b")
	head := make([]byte, 2048)
	if _, err := sample(f, "ext2").ReadAt(head, 0); err != nil {
		f.Fatal(err)
	}
	f.Fuzz(func(t *testing.T, label, uuid []byte, name string) {
		if name = strings.Map(func(r rune) rune {
			if r == '/' || r == 0 || r == '\\' || r == ':' {
				return 'x'
			}
			return r
		}, name); len(name) > 100 || !utf8.ValidString(name) || strings.Trim(name, ".") == "" || name[0] == '-' {
			t.Skip()
		}
		b := bytes.Clone(head)
		copy(b[1024+104:1024+120], uuid)
		copy(b[1024+120:1024+136], label)
		w := &world{fs: diskstest.New(), terminal: true}
		w.fs.Write(name, string(b))
		for _, format := range formats {
			for _, args := range [][]string{{"-o", format, name}, {"-d", "-o", format, name}, {"-p", "-o", format, name}} {
				out, errs, _ := w.do(args...)
				for _, r := range out + errs {
					if r < ' ' && r != '\n' && r != '\t' || r >= 0x7f && r < 0xa0 {
						t.Fatalf("%q writes the character %q: %q, %q", args, r, out, errs)
					}
				}
			}
		}
	})
}
