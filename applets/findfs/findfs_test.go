package findfs

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/internal/disks/diskstest"
	"github.com/xo/hail/applets/internal/superblock/samples"
)

// TestGolden runs the cases of findfs and compares the answers with those of
// util-linux.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Findfs)
}

// disk returns a system with the partition sdb1, which holds an ext2.
func disk(t *testing.T) *diskstest.FS {
	t.Helper()
	img, err := samples.Open("ext2")
	if err != nil {
		t.Fatal(err)
	}
	f := diskstest.New()
	f.Disk("sdb", 8, 16, strings.NewReader(""), 0)
	f.Partition("sdb", "sdb1", 1, 8, 17, 2048, img, img.Size)
	return f
}

func do(f *diskstest.FS, terminal bool, args ...string) (string, string, int) {
	var stdout, stderr bytes.Buffer
	inv := &applet.Invocation{
		Args: append([]string{"findfs"}, args...), Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr,
		FS: f, Dir: "/", Env: applet.Environ{"LC_ALL=C"},
	}
	if terminal {
		inv.Host.Terms = applettest.NewTerms(applet.WinSize{Rows: 24, Cols: 80}, &stdout, &stderr)
	}
	st := Findfs.Run(context.Background(), inv).Status
	return stdout.String(), stderr.String(), st
}

// TestFind checks the search for a device.
func TestFind(t *testing.T) {
	f := disk(t)
	for _, tt := range []struct{ arg, out, errs string }{
		{"LABEL=my_ext2", "/dev/sdb1\n", ""},
		{`LABEL="my_ext2"`, "/dev/sdb1\n", ""},
		{"UUID=12345678-9ABC-DEF0-1234-56789abcdef0", "/dev/sdb1\n", ""},
		{"LABEL=none", "", "findfs: unable to resolve 'LABEL=none'\n"},
		{"PARTUUID=none", "", "findfs: unable to resolve 'PARTUUID=none'\n"},
		{"ID=none", "", "findfs: unable to resolve 'ID=none'\n"},
	} {
		if out, errs, st := do(f, false, tt.arg); out != tt.out || errs != tt.errs || (st == 0) != (tt.errs == "") {
			t.Errorf("%s: got %q, %q, %d", tt.arg, out, errs, st)
		}
	}
	// The links of udev come first, and need no right to read a device.
	f.Deny(8, 17)
	f.Write("dev/disk/by-label/x", "")
	if err := f.Remove("dev/disk/by-label/x"); err != nil {
		t.Fatal(err)
	}
	if err := f.Symlink("../../sdb1", "dev/disk/by-label/root"); err != nil {
		t.Fatal(err)
	}
	if out, errs, st := do(f, false, "LABEL=root"); out != "/dev/sdb1\n" || errs != "" || st != 0 {
		t.Errorf("with a link of udev: got %q, %q, %d", out, errs, st)
	}
	if out, _, st := do(f, false, "LABEL=my_ext2"); out != "" || st != 1 {
		t.Errorf("without the right to read: got %q, %d", out, st)
	}
}

// TestNoList checks a system that has no list of its devices.
func TestNoList(t *testing.T) {
	f := diskstest.New()
	if err := f.Remove("sys/block"); err != nil {
		t.Fatal(err)
	}
	if out, errs, st := do(f, false, "LABEL=x"); out != "" || !strings.Contains(errs, "listing the block devices") || st != 1 {
		t.Errorf("got %q, %q, %d", out, errs, st)
	}
}

// TestTerminal checks that no control character reaches a terminal (D82).
func TestTerminal(t *testing.T) {
	for _, arg := range []string{"\x1b[31m\u009b", "LABEL=\x1b[31m\u009b"} {
		out, errs, _ := do(disk(t), true, arg)
		if strings.ContainsAny(out+errs, "\x1b\u009b") {
			t.Errorf("%q: got %q, %q", arg, out, errs)
		}
	}
}
