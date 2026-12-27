//go:build linux && !tinygo

package losetup

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// fakeSys runs losetup with a folder in the place of /sys. It runs in new
// user and mount namespaces, so that the host does not change.
const fakeSys = `mount --rbind "$0" /sys && exec losetup "$@"`

// TestReference compares the lists with those of util-linux. Both read the
// same devices from a fake /sys, so no loop device of the host is in use.
func TestReference(t *testing.T) {
	version, err := exec.Command("losetup", "--version").Output()
	if err != nil || strings.TrimSpace(string(version)) != "losetup from util-linux 2.42.4" {
		t.Skipf("losetup of PATH is not the reference: %q, %v", version, err)
	}
	devices := map[int]device{
		0: {file: "/etc/passwd"},
		1: {file: "/x/a b\tc", offset: 1024, limit: 4096, autoclear: true, partscan: true, dio: true, readOnly: true, sector: 4096},
		2: {file: "/x\x1b[31m\xc3\xa9\"\\"},
		3: {unused: true},
		4: {file: "/gone (deleted)", offset: 512, autoclear: true},
	}
	// The numbers are those of no loop device that the host can have, so /dev
	// has no node for them.
	const first = 900000
	w := newWorld(nil)
	for i, d := range devices {
		d.noNode = true
		w.add(first+i, d)
	}
	dir := fakeFolder(t, devices, first)
	w.fs.Write("etc/passwd", "x")
	for _, args := range []string{
		"", "-a", "-l", "-l -n", "-l --raw", "--raw", "-J", "-l -J", "-J -a", "-l --output-all", "--output-all --raw", "-J --output-all",
		"-O NAME", "-O name,MAJ:MIN", "-O +MAJ:MIN,REF", "-O MAJ:MIN,MAJ,MIN,PARTSCAN", "-a -O NAME", "-n -a", "-n -l --output-all",
		"-j /etc/passwd", "-j /none", "-J -j /none", "-j /etc/passwd -o 512", "-j /etc/passwd -o 0", "-l -j /etc/passwd", "-J -l -j /etc/passwd",
		"/dev/loop900000", "loop900001", "-l /dev/loop900001", "-l /dev/loop900003", "-O NAME /dev/loop900001", "/dev/loop900003",
		"/dev/loop900009", "-a /dev/loop900001",
	} {
		cmd := exec.Command("unshare", append([]string{"--map-root-user", "--mount", "sh", "-c", fakeSys, dir}, strings.Fields(args)...)...)
		cmd.Env = []string{"LC_ALL=C", "PATH=" + os.Getenv("PATH")}
		var stdout, stderr strings.Builder
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		_ = cmd.Run()
		if s := stderr.String(); strings.Contains(s, "unshare: ") || strings.Contains(s, "mount: ") {
			t.Skipf("no namespace for the reference: %s", s)
		}
		out, errs, st := w.do(strings.Fields(args)...)
		if out != stdout.String() || errs != stderr.String() || st != cmd.ProcessState.ExitCode() {
			t.Errorf("losetup %s:\ngot  %q, %q, %d\nwant %q, %q, %d", args, out, errs, st, stdout.String(), stderr.String(), cmd.ProcessState.ExitCode())
		}
	}
}

// fakeFolder writes the devices, whose numbers start at first, to a folder as
// /sys has them. The reference shows the devices in the order of the folder,
// and the applet in that of the numbers, so the two orders must be the same.
func fakeFolder(t *testing.T, devices map[int]device, first int) string {
	t.Helper()
	write := func(dir string, i int) {
		n := first + i
		folder := filepath.Join(dir, "block", "loop"+strconv.Itoa(n))
		for name, data := range devices[i].files(n) {
			p := filepath.Join(folder, name)
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(data+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		link := filepath.Join(dir, "dev", "block", "7:"+strconv.Itoa(n))
		if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(folder, link); err != nil {
			t.Fatal(err)
		}
	}
	// Some file systems give the newest name first, and some the oldest.
	for _, newest := range []bool{false, true} {
		dir := t.TempDir()
		for i := range len(devices) {
			if newest {
				i = len(devices) - 1 - i
			}
			write(dir, i)
		}
		f, err := os.Open(filepath.Join(dir, "block"))
		if err != nil {
			t.Fatal(err)
		}
		names, err := f.Readdirnames(-1)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		if slices.IsSorted(names) {
			return dir
		}
	}
	t.Skip("the file system of the temporary folder has an order of its own")
	return ""
}
