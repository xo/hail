//go:build linux && !tinygo

package findmnt

import (
	"bytes"
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// needReference skips the test when the program findmnt on PATH is not the
// reference.
func needReference(t *testing.T) {
	t.Helper()
	if b, err := exec.Command("findmnt", "--version").Output(); err != nil || strings.TrimSpace(string(b)) != "findmnt from util-linux 2.42.4" {
		t.Skip("the program findmnt on PATH is not findmnt of util-linux 2.42.4")
	}
}

// compare runs the applet and the reference in dir with args, and fails the
// test when an answer differs three times. A mount of the host can change
// between the two runs.
func compare(t *testing.T, dir string, args []string) {
	t.Helper()
	var diff string
	for range 3 {
		if diff = difference(t, dir, args); diff == "" {
			return
		}
	}
	t.Error(diff)
}

// difference runs the applet and the reference once, and returns a text that
// shows both answers when they differ.
func difference(t *testing.T, dir string, args []string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	var out, errOut, stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, "findmnt", args...)
	cmd.Dir, cmd.Env = dir, []string{"LC_ALL=C.UTF-8"}
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	if ctx.Err() != nil || cmd.ProcessState == nil {
		t.Fatalf("%q: %v", args, err)
	}
	inv := &applet.Invocation{
		Args: append([]string{"findmnt"}, args...), Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr,
		FS: vfs.OS(), Dir: dir, Env: applet.Environ{"LC_ALL=C.UTF-8"}, Host: applet.SystemHost(), Applet: "findmnt", Direct: true,
	}
	res := run(ctx, inv)
	if stdout.String() != out.String() || stderr.String() != errOut.String() || res.Status != cmd.ProcessState.ExitCode() {
		return fmt.Sprintf("%q\nstatus %d\n%s%s\nwant %d\n%s%s", args, res.Status, stderr.String(), stdout.String(), cmd.ProcessState.ExitCode(), errOut.String(), out.String())
	}
	return ""
}

// TestReferenceHost compares findmnt with the reference on the mounts and the
// devices of the host. It shows no size, because a size can change between
// the two runs.
func TestReferenceHost(t *testing.T) {
	needReference(t)
	dir := t.TempDir()
	for _, args := range []string{
		"", "-l", "-J", "-r", "-P", "-m", "-A", "--real", "--pseudo", "-U", "-c", "-v", "-s", "-s -e", "-s -J", "-x", "-x --verbose",
		"-T /", "-T /usr/bin", "-T .", "-T /proc/self", "/", "-R /", "-M /proc", "/nosuch", "-T /nosuch", "-no SOURCE -T /dev/null",
		"-ro TARGET,ID,PARENT,MAJ:MIN,FSROOT,PROPAGATION,OPT-FIELDS,VFS-OPTIONS,FS-OPTIONS",
		"-ro TARGET,UUID,LABEL,PARTUUID,PARTLABEL", "-o TARGET,MAJ:MIN,SOURCE", "-Recvruno SOURCE,TARGET,FSTYPE,OPTIONS,FSROOT /",
		"-N 1 -o TARGET,TID", "-o TARGET,INO.TOTAL -M /proc", "-Do FSTYPE,TARGET", "-s -o TARGET,FREQ,PASSNO,UUID",
	} {
		compare(t, dir, strings.Fields(args))
	}
}

// randomTable returns a table of mounts, whose numbers are in no order.
func randomTable(r *rand.Rand) string {
	pick := func(list ...string) string { return list[r.IntN(len(list))] }
	ids := r.Perm(12)
	var b strings.Builder
	fmt.Fprintf(&b, "%d 1 0:2 / / rw,relatime shared:1 - ext4 /dev/hail-root rw\n", ids[0]+20)
	targets := []string{""}
	for i := 1; i < 3+r.IntN(9); i++ {
		at := r.IntN(i)
		target := targets[at] + pick("/a", "/b", `/c\040d`, "/é", "")
		targets = append(targets, target)
		if target == "" {
			target = "/"
		}
		fmt.Fprintf(&b, "%d %d %d:%d %s %s %s%s - %s %s %s\n", ids[i]+20, ids[at]+20, r.IntN(300), r.IntN(3), pick("/", "/", "/x", `/y\040z`), target,
			pick("rw", "ro", "rw,nosuid,noatime", "ro,relatime"), pick("", " shared:3", " master:4", " shared:5 master:6", " unbindable"),
			pick("ext4", "tmpfs", "proc", "nfs4", "btrfs", "autofs"), pick("/dev/x", "tmpfs", "none", "h:/x", `a\040b`), pick("rw", "ro", "rw,size=4k", "rw,errors=remount-ro"))
	}
	return b.String()
}

// TestReferenceRandom compares findmnt with the reference on random tables.
func TestReferenceRandom(t *testing.T) {
	needReference(t)
	dir := t.TempDir()
	r := rand.New(rand.NewPCG(294, 0))
	pick := func(list ...string) string { return list[r.IntN(len(list))] }
	n := 400
	if testing.Short() {
		n = 40
	}
	for range n {
		if t.Failed() {
			return
		}
		table := randomTable(r)
		if err := os.WriteFile(filepath.Join(dir, "mi"), []byte(table), 0o644); err != nil {
			t.Fatal(err)
		}
		args := []string{"-F", "mi", pick("-n", "-u", "-v", "-a", "-A"), pick("-b", "-r", "-l", "-P", "-J", "-y", "-e")}
		for range r.IntN(3) {
			args = append(args, pick("-R", "-U", "-f", "-dbackward", "-ttmpfs,ext4", "-tnotmpfs", "-Orw", "-Onosize", "-O+nosuid", "-C"))
		}
		if r.IntN(2) == 0 {
			args = append(args, "-o", pick("TARGET,SOURCE,ID", "ID,TARGET,PARENT", "SOURCE,OPTIONS", "MAJ:MIN,TARGET", "FSROOT,PROPAGATION,OPT-FIELDS,TARGET", "+VFS-OPTIONS,FS-OPTIONS"))
		}
		switch r.IntN(4) {
		case 0:
			args = append(args, pick("/", "/a", "/b", "/dev/x", "none", "/c d", "0:1", "/a/b"))
		case 1:
			// With -f, the reference does not look at the mount point.
			if slices.Contains(args, "-f") {
				break
			}
			args = append(args, pick("/dev/x", "tmpfs", "a b"), pick("/a", "/", "/b"))
		}
		compare(t, dir, args)
		if t.Failed() {
			t.Logf("the table:\n%s", table)
		}
	}
}
