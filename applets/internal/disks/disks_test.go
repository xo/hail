package disks

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"slices"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/disks/diskstest"
	"github.com/xo/hail/applets/internal/superblock"
	"github.com/xo/hail/applets/internal/superblock/samples"
	"github.com/xo/hail/vfs"
)

// sample returns a sample and its size.
func sample(t testing.TB, name string) *samples.Image {
	t.Helper()
	img, err := samples.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	return img
}

// machine returns a system of Linux with the disk sda of the sample gpt, whose
// first partition holds an ext2, the disk sdb with an xfs, and an empty drive.
func machine(t testing.TB) *diskstest.FS {
	t.Helper()
	f := diskstest.New()
	gpt, ext2, xfs := sample(t, "gpt"), sample(t, "ext2"), sample(t, "xfs")
	table, err := superblock.ReadTable(gpt, gpt.Size, superblock.Options{})
	if err != nil {
		t.Fatal(err)
	}
	p := table.Partitions[0]
	f.Disk("sda", 8, 0, gpt, gpt.Size)
	f.Partition("sda", "sda1", p.Number, 8, 1, p.Start, ext2, ext2.Size)
	f.Disk("sdb", 8, 16, xfs, xfs.Size)
	f.Disk("sr0", 11, 0, strings.NewReader(""), 0)
	return f
}

func reader(f *diskstest.FS, blocks applet.Blocks) *Reader {
	return New(&applet.Invocation{
		Args: []string{"x"}, Stdin: strings.NewReader(""), Stdout: io.Discard, Stderr: io.Discard,
		FS: f, Dir: "/", Host: applet.Host{Blocks: blocks},
	})
}

func TestLinux(t *testing.T) {
	f := machine(t)
	r := reader(f, nil)
	list, err := r.List()
	if err != nil || !slices.Equal(list, []string{"/dev/sda1", "/dev/sdb"}) {
		t.Errorf("got the devices %q, %v", list, err)
	}
	d, err := r.Open("/dev/sda1")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if !d.IsDevice() || d.Sector != 512 || d.Size != 1<<20 {
		t.Errorf("got a device %t of %d bytes, with sectors of %d", d.IsDevice(), d.Size, d.Sector)
	}
	tags, err := d.Tags()
	if err != nil || superblock.Get(tags, "LABEL") != "my_ext2" || superblock.Get(tags, "PARTUUID") == "" {
		t.Errorf("got the tags %v, %v", tags, err)
	}
	e, ok := d.Entry()
	if !ok || e.Scheme != "gpt" || e.Disk != "8:0" || e.UUID != superblock.Get(tags, "PARTUUID") {
		t.Errorf("got the entry %+v, %t", e, ok)
	}
	if got := superblock.Get(d.Limits(), "LOGICAL_SECTOR_SIZE"); got != "512" {
		t.Errorf("got the sector size %q", got)
	}
	for _, tt := range []struct{ tag, value, want string }{
		{"LABEL", "my_ext2", "/dev/sda1"},
		{"UUID", strings.ToUpper(superblock.Get(tags, "UUID")), "/dev/sda1"},
		{"PARTUUID", e.UUID, "/dev/sda1"},
		{"PARTLABEL", e.Name, "/dev/sda1"},
		{"TYPE", "xfs", "/dev/sdb"},
		{"LABEL", "MY_EXT2", ""},
	} {
		p, err := r.Find(context.Background(), tt.tag, tt.value)
		if p != tt.want || (tt.want == "") != errors.Is(err, ErrNotFound) {
			t.Errorf("%s=%s: got %q, %v, want %q", tt.tag, tt.value, p, err, tt.want)
		}
	}
	// The user cannot read the devices.
	f.Deny(8, 1)
	f.Deny(8, 16)
	if _, err := r.Find(context.Background(), "LABEL", "my_ext2"); !errors.Is(err, ErrNotFound) {
		t.Errorf("without the right to read: got %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := r.Find(ctx, "LABEL", "my_ext2"); !errors.Is(err, context.Canceled) {
		t.Errorf("after the end of the context: got %v", err)
	}
}

// TestNotDisk checks that a pipe and a terminal never open. The open of one can
// wait without end.
func TestNotDisk(t *testing.T) {
	f := diskstest.New()
	if err := f.Mknod("dev/pipe", fs.ModeNamedPipe|0o600, 0); err != nil {
		t.Fatal(err)
	}
	if err := f.Mknod("dev/tty", fs.ModeDevice|fs.ModeCharDevice|0o600, 0x500); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"/dev/pipe", "/dev/tty", "/dev"} {
		if _, err := reader(f, nil).Open(p); !errors.Is(err, ErrNotDisk) {
			t.Errorf("%s: got %v", p, err)
		}
	}
	if _, err := reader(f, nil).Open("/dev/none"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a missing file: got %v", err)
	}
}

// blocks is the part Blocks of a fake host.
type blocks []applet.BlockDevice

func (b blocks) BlockDevices() ([]applet.BlockDevice, error) { return b, nil }

// TestHost checks the devices that the part Blocks of the host gives.
func TestHost(t *testing.T) {
	f := diskstest.New()
	ext2 := sample(t, "ext2")
	f.Disk("disk1", 1, 1, ext2, ext2.Size)
	r := reader(f, blocks{
		{Name: "disk0", Type: "disk", Major: 1, Minor: 0, Size: 1 << 30},
		{Name: "disk0s1", Type: "part", Parents: []string{"disk0"}, Size: 1 << 20, Start: 1 << 20, PartNumber: 1, PartTable: "gpt", PartUUID: "AA", FSType: "cd9660", Label: "x"},
		{Name: "disk1", Type: "disk", Size: 1 << 20, Sector: 512, FSType: "ext2fs"},
	})
	list, err := r.List()
	if err != nil || !slices.Equal(list, []string{"/dev/disk0s1", "/dev/disk1"}) {
		t.Errorf("got the devices %q, %v", list, err)
	}
	// The system tells what the user cannot read.
	tags, err := r.Tags("/dev/disk0s1")
	want := []superblock.Tag{{Name: "LABEL", Value: "x"}, {Name: "TYPE", Value: "iso9660"}, {Name: "PARTUUID", Value: "AA"}}
	if err != nil || !slices.Equal(tags, want) {
		t.Errorf("got the tags %v, %v, want %v", tags, err, want)
	}
	// The node with an r before the name is the same device.
	for _, p := range []string{"/dev/disk1", "/dev/rdisk1"} {
		d, err := r.Open(p)
		if err != nil {
			t.Errorf("%s: %v", p, err)
			continue
		}
		if d.Host() == nil || d.Host().Name != "disk1" {
			t.Errorf("%s: got the device %+v", p, d.Host())
		}
		d.Close()
	}
	if p, err := r.Find(context.Background(), "LABEL", "my_ext2"); p != "/dev/disk1" || err != nil {
		t.Errorf("LABEL=my_ext2: got %q, %v", p, err)
	}
	if p, err := r.Find(context.Background(), "PARTUUID", "aa"); p != "/dev/disk0s1" || err != nil {
		t.Errorf("PARTUUID=aa: got %q, %v", p, err)
	}
	d, err := r.Open("/dev/disk0s1")
	if err != nil {
		t.Fatal(err)
	}
	if e, ok := d.Entry(); !ok || e.Number != 1 || e.Start != 2048 || e.Disk != "1:0" {
		t.Errorf("got the entry %+v, %t", e, ok)
	}
}

// points is the part Mounts of a fake host.
type points []applet.MountPoint

func (p points) Mounts() ([]applet.MountPoint, error) { return p, nil }

// TestDrive reads a drive of Windows, whose name is also a folder.
func TestDrive(t *testing.T) {
	f := diskstest.New()
	f.Write("C:/file", "")
	r := reader(f, blocks{{Name: "disk1", Aliases: []string{"C:"}, Type: "disk", Size: 1 << 30, FSType: "ntfs", Label: "Windows"}})
	want := []superblock.Tag{{Name: "LABEL", Value: "Windows"}, {Name: "TYPE", Value: "ntfs"}}
	if tags, err := r.Tags("C:"); err != nil || !slices.Equal(tags, want) {
		t.Errorf("got %v, %v, want %v", tags, err, want)
	}
	if p, err := r.Find(context.Background(), "LABEL", "Windows"); p != "C:" || err != nil {
		t.Errorf("LABEL=Windows: got %q, %v", p, err)
	}
}

// TestMountedType checks the type of a device that only its mount tells.
func TestMountedType(t *testing.T) {
	r := reader(diskstest.New(), blocks{{Name: "disk1s1", Type: "part"}, {Name: "disk1s2", Type: "part", FSType: "msdos"}})
	r.inv.Host.Mounts = points{{Source: "/dev/disk1s1", Target: "/", Type: "apfs"}, {Source: "/dev/disk1s2", Target: "/x", Type: "y"}, {Source: "devfs", Target: "/dev", Type: "devfs"}}
	for p, want := range map[string]string{"/dev/disk1s1": "apfs", "/dev/disk1s2": "vfat"} {
		if tags, err := r.Tags(p); superblock.Get(tags, "TYPE") != want || err != nil {
			t.Errorf("%s: got %v, %v, want %s", p, tags, err, want)
		}
	}
}

// TestSystem lists the devices of the system of the test, and reads those that
// the user can read. It checks no value, because each host has its own.
func TestSystem(t *testing.T) {
	r := New(&applet.Invocation{
		Args: []string{"x"}, Stdin: strings.NewReader(""), Stdout: io.Discard, Stderr: io.Discard,
		FS: vfs.OS(), Dir: "/", Host: applet.SystemHost(),
	})
	list, err := r.List()
	if errors.Is(err, errors.ErrUnsupported) {
		t.Skip(err)
	}
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range list {
		tags, err := r.Tags(p)
		t.Logf("%s: %v, %v", p, tags, err)
		if errors.Is(err, ErrNotDisk) {
			t.Errorf("%s: a device of the list is no disk", p)
		}
	}
}
