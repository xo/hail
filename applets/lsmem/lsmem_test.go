package lsmem

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of lsmem and compares the answers with
// util-linux.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Lsmem)
}

// runLsmem runs lsmem on the file system of ns.
func runLsmem(ns vfs.Namespace, args ...string) (stdout, stderr string, status int) {
	var out, errs bytes.Buffer
	inv := &applet.Invocation{
		Args: append([]string{"lsmem"}, args...), Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errs,
		FS: ns, Dir: "/", Env: applet.Environ{"LC_ALL=C.UTF-8"}, Host: applet.SystemHost(),
	}
	st := Lsmem.Run(context.Background(), inv).Status
	return out.String(), errs.String(), st
}

// TestNoBlocks checks the messages for a system without blocks of memory.
func TestNoBlocks(t *testing.T) {
	stdout, stderr, st := runLsmem(vfs.NewMem())
	if stdout != "" || st != 1 || !strings.HasPrefix(stderr, "lsmem: cannot ") {
		t.Errorf("got status %d, %q, %q", st, stdout, stderr)
	}
	mem := vfs.NewMem()
	name := ""
	for _, dir := range strings.Split("sys/devices/system/memory", "/") {
		name += "/" + dir
		if err := mem.Mkdir(name[1:], 0o755); err != nil {
			t.Fatal(err)
		}
	}
	const want = "lsmem: This system does not support memory blocks\n"
	if stdout, stderr, st := runLsmem(mem); stdout != "" || stderr != want || st != 1 {
		t.Errorf("got status %d, %q, %q, want %q", st, stdout, stderr, want)
	}
}

// TestSystem runs lsmem on the system itself. A virtual machine, a container
// and every system but Linux can have no blocks.
func TestSystem(t *testing.T) {
	stdout, stderr, st := runLsmem(vfs.OS())
	switch {
	case st == 0 && stderr == "" && strings.Contains(stdout, "\nTotal online memory: "):
	case st == 1 && stdout == "" && strings.HasPrefix(stderr, "lsmem: "):
		t.Logf("no blocks: %s", stderr)
	default:
		t.Errorf("got status %d, %q, %q", st, stdout, stderr)
	}
}

// TestParseHex reads the size of a block.
func TestParseHex(t *testing.T) {
	for s, want := range map[string]uint64{"8000000": 0x8000000, " 0x10": 16, "": 0, "zz": 0, "1g": 1, "ffffffffffffffff": 1<<64 - 1} {
		if got, err := parseHex(s); got != want || err != nil {
			t.Errorf("%q: got %d, %v, want %d", s, got, err, want)
		}
	}
	if _, err := parseHex("10000000000000000"); err == nil {
		t.Error("got no error for a number past the range")
	}
}

// TestDiffers checks what lsmem does better than the reference: a column that
// the machine does not have before one that it has, and a folder without
// blocks.
func TestDiffers(t *testing.T) {
	mem := vfs.NewMem()
	mkdir := func(name string) {
		t.Helper()
		if err := mem.Mkdir(name, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"sys", "sys/devices", "sys/devices/system", "sys/devices/system/memory"} {
		mkdir(name)
	}
	f, err := vfs.OpenFile(mem, "sys/devices/system/memory/block_size_bytes", vfs.O_WRONLY|vfs.O_CREATE, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.Write([]byte("8000000\n"))
	_ = f.Close()
	stdout, stderr, st := runLsmem(mem)
	if want := "lsmem: Failed to read /sys/devices/system/memory: it has no blocks of memory\n"; stdout != "" || stderr != want || st != 1 {
		t.Errorf("got status %d, %q, %q, want %q", st, stdout, stderr, want)
	}
	mkdir("sys/devices/system/memory/memory3")
	stdout, stderr, st = runLsmem(mem, "-n", "--summary=never", "-o", "CONFIGURED,BLOCK")
	if want := "3\n"; stdout != want || stderr != "" || st != 0 {
		t.Errorf("got status %d, %q, %q, want %q", st, stdout, stderr, want)
	}
}
