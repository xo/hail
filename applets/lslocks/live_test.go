//go:build linux && !tinygo

package lslocks

import (
	"os"
	"testing"

	"github.com/xo/hail/applets/internal/scenetest"
)

// TestMain lets the test binary be lslocks, for TestLive.
func TestMain(m *testing.M) {
	scenetest.AsApplet(Lslocks)
	os.Exit(m.Run())
}

// setup makes files with locks: one that two processes share, one on a folder,
// and one that a process waits for. The kernel hides the lock of a process
// that ended from a namespace of processes, so each process of flock stays. The
// last lines wait until the kernel lists the five of them.
const setup = `mount -t tmpfs none /mnt && mkdir /mnt/dir && echo text > /mnt/file && echo more > "/mnt/a file" || exit 99
flock -s /mnt/file sleep 60 &
flock -s /mnt/file sleep 60 &
flock /mnt/dir sleep 60 &
locks() {
	i=0
	until [ "$(wc -l < /proc/locks)" = $1 ]; do
		i=$((i + 1)); [ $i -lt 200 ] || exit 99; sleep 0.05
	done
}
flock "/mnt/a file" sleep 60 & pid=$!
locks 4
flock "/mnt/a file" true &
locks 5`

// TestLive compares lslocks with the reference on real locks.
func TestLive(t *testing.T) {
	suite.Live(t, setup, []string{
		"--output-all", "", "-J --output-all", "-b -r", "-i -o PATH,PID", "-p $pid", "-p 1 --output-all", "-Q 'BLOCKER'", "-Q 'SIZE == 5'",
	})
}
