//go:build linux && !tinygo

package ipc

import (
	"context"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/xo/hail/applets/internal/scenetest"
)

// TestMain lets the test binary be an applet, for the tests on real objects.
func TestMain(m *testing.M) {
	scenetest.AsApplet(Lsipc, Ipcmk)
	os.Exit(m.Run())
}

// liveObjects makes two objects of each kind in a namespace. The last line
// removes nothing: the kernel removes the objects with the namespace.
const liveObjects = `mount -t tmpfs none /dev/shm && mount -t mqueue none /dev/mqueue || exit 99
for i in 1 2; do
	ipcmk -M ${i}000 -Q -S $i -m ${i}00 -q -s -n /object$i || exit 99
done > /dev/null`

// TestLsipcLive compares lsipc with the reference on real objects.
func TestLsipcLive(t *testing.T) {
	lsipcSuite.Live(t, liveObjects, []string{
		"", "-m", "-q", "-s", "-M", "-S", "-m -c -J", "-q -t -b", "-s -t", "-Q -e -o NAME,PERMS,OWNER",
		"-m -i 1", "-q -i 0", "-s -i 1", "-M -N object1", "-S -N object2", "-Q -N /object1", "-g -b", "-Q -g",
	})
}

// ipcmkState runs the program $1 with the arguments that follow, and writes
// what it made. The keys are random, so it writes only whether there is one.
const ipcmkState = `mount -t tmpfs none /dev/shm && mount -t mqueue none /dev/mqueue || exit 99
umask 0027
"$@" 2> /dev/shm/.err; echo "status $?"; cat /dev/shm/.err; rm /dev/shm/.err
for f in msg sem shm; do
	awk 'NR > 1 { $1 = ($1 != 0); $NF = ""; print }' /proc/sysvipc/$f | sed 's/ [0-9]\{9,\} / TIME /g'
done
cd /dev && stat -c '%n %A %s %h' shm/* mqueue/* 2> /dev/null
od -An -tx1 shm/sem.* 2> /dev/null
exit 0`

// TestIpcmkLive compares what ipcmk makes with what the reference makes. Each
// run has namespaces of its own, which take the objects with them.
func TestIpcmkLive(t *testing.T) {
	suite := &scenetest.Suite{Cmd: Ipcmk, Version: "ipcmk from util-linux 2.42.4"}
	suite.NeedReference(t)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	state := func(env string, argv ...string) string {
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "unshare", append([]string{"-imrpf", "--kill-child", "--mount-proc", "sh", "-c", ipcmkState, "sh"}, argv...)...)
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "LC_ALL=C.UTF-8", env}
		out, err := cmd.CombinedOutput()
		if cmd.ProcessState != nil && cmd.ProcessState.ExitCode() == 99 {
			t.Skipf("no namespaces: %s", out)
		}
		if err != nil {
			t.Fatalf("%q: %v: %s", argv, err, out)
		}
		return string(out)
	}
	for _, args := range [][]string{
		{"-M", "4096"}, {"-M", "1"}, {"-M", "1K", "-p", "600"}, {"-M", "0"}, {"-M", "99E"}, {"-M", "0x10"},
		{"-Q"}, {"-Q", "-p", "0"}, {"-Q", "-p", "7777"}, {"-S", "3"}, {"-S", "0"}, {"-S", "-1"}, {"-S", "32001"}, {"-S", " 2"},
		{"-m", "100", "-n", "/a"}, {"-m", "0", "-n", "a", "-p", "666"}, {"-m", "1M", "-n", "//a"}, {"-m", "1", "-n", "a/b"},
		{"-m", "1", "-n", "/"}, {"-m", "1", "-n", ".."}, {"-m", "1", "-n", ""}, {"-m", "1", "-n", "sem.x"},
		{"-q", "-n", "/a"}, {"-q", "-n", "/a", "-p", "666"}, {"-q", "-n", "a"}, {"-q", "-n", "/"}, {"-q", "-n", "/a/b"},
		{"-s", "-n", "/a"}, {"-s", "-n", "a", "-p", "777"}, {"-s", "-n", "."}, {"-s", "-n", ""}, {"-s", "-n", "a/b"},
		{"-M", "10", "-m", "10", "-Q", "-q", "-S", "1", "-s", "-n", "/all"},
		{"-Q", "-S", "0", "-M", "10"}, {"-s", "-q", "-m", "5", "-n", "x"},
	} {
		want := state("A=", append([]string{"ipcmk"}, args...)...)
		got := state("HAIL_SCENE_RUN=ipcmk", append([]string{self}, args...)...)
		if got != want {
			t.Errorf("ipcmk %q\ngot\n%swant\n%s", args, got, want)
		}
	}
}
