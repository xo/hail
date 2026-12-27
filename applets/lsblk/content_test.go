package lsblk

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/disks/diskstest"
	"github.com/xo/hail/applets/internal/superblock"
	"github.com/xo/hail/applets/internal/superblock/samples"
)

// TestContent checks the columns of the content of a device on a system
// without the database of udev.
func TestContent(t *testing.T) {
	gpt, err := samples.Open("gpt")
	if err != nil {
		t.Fatal(err)
	}
	ext2, err := samples.Open("ext2")
	if err != nil {
		t.Fatal(err)
	}
	table, err := superblock.ReadTable(gpt, gpt.Size, superblock.Options{})
	if err != nil {
		t.Fatal(err)
	}
	p := table.Partitions[0]
	f := diskstest.New()
	f.Disk("sda", 8, 0, gpt, gpt.Size)
	f.Partition("sda", "sda1", p.Number, 8, 1, p.Start, ext2, ext2.Size)
	run := func(args ...string) string {
		var stdout, stderr bytes.Buffer
		inv := &applet.Invocation{
			Args: append([]string{"lsblk"}, args...), Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr,
			FS: f, Dir: "/", Env: applet.Environ{"LC_ALL=C"}, Host: applet.Host{Users: &applet.FileUsers{FS: f, Process: &applet.IDs{}}},
		}
		if st := Lsblk.Run(context.Background(), inv).Status; st != 0 || stderr.Len() > 0 {
			t.Errorf("%q: got %d, %q", args, st, stderr.String())
		}
		return stdout.String()
	}
	args := []string{"-n", "-r", "-o", "NAME,FSTYPE,FSVER,LABEL,UUID,PTTYPE,PARTN,PARTUUID"}
	want := "sda     gpt  \nsda1 ext2 1.0 my_ext2 12345678-9abc-def0-1234-56789abcdef0 gpt 1 " + p.UUID + "\n"
	if got := run(args...); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	// The user cannot read the devices.
	f.Deny(8, 0)
	f.Deny(8, 1)
	if got, want := run(args...), "sda       \nsda1       \n"; got != want {
		t.Errorf("without the right to read: got %q, want %q", got, want)
	}
}
