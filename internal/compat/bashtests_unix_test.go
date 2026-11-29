//go:build linux

package compat

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// TestBashSuiteRun runs a folder of small tests, written in the form of the
// tests of bash, under /bin/sh, and checks the verdict of each. It also
// checks that a job that a test leaves running is gone when Run returns,
// and that a test runs with a terminal.
func TestBashSuiteRun(t *testing.T) {
	t.Parallel()
	build := t.TempDir()
	dir := filepath.Join(build, "tests")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	pidFile := filepath.Join(t.TempDir(), "pid")
	run := func(name string) string {
		return "${THIS_SH} ./" + name + ".tests > ${BASH_TSTOUT} 2>&1\ndiff ${BASH_TSTOUT} " + name + ".right && rm -f ${BASH_TSTOUT}\n"
	}
	files := map[string]string{
		"run-ok":       "echo 'warning: this line does not count' >&2\n" + run("ok"),
		"ok.tests":     "echo hi\nrecho there\n",
		"ok.right":     "hi\nthere\n",
		"recho":        "#!/bin/sh\necho \"$@\"\n",
		"run-bad":      run("bad"),
		"bad.tests":    "echo hello\n",
		"bad.right":    "hi\n",
		"run-more":     run("ok") + "echo more\n",
		"run-slow":     run("slow"),
		"slow.tests":   "sleep 60 &\necho $! > " + pidFile + "\nsleep 60\n",
		"slow.right":   "",
		"run-helper":   run("helper"),
		"helper.tests": "zecho x\n",
		"helper.right": "x\n",
		"run-name":     run("name"),
		"name.tests":   "echo ${THIS_SH##*/}\n",
		"name.right":   "bash\n",
		"run-tty":      run("tty"),
		"tty.tests":    "test -t 0 && echo tty\n: < /dev/tty && echo opened\n",
		"tty.right":    "tty\nopened\n",
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	tests, err := LoadBashTests(dir)
	if err != nil {
		t.Fatal(err)
	}
	suite := BashSuite{Dir: dir, BuildDir: build, Timeout: 2 * time.Second, Jobs: 4}
	results, err := suite.Run("/bin/sh", tests)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]BashVerdict{
		"ok":     BashMatches,
		"bad":    BashDiffers,
		"more":   BashDiffers,
		"slow":   BashTimedOut,
		"helper": BashSkipped,
		"name":   BashMatches,
		"tty":    BashMatches,
	}
	for i, test := range tests {
		v, why := results[i].Right()
		if v != want[test.Name] {
			t.Errorf("%s: Right() = %v, %q, want %v", test.Name, v, why, want[test.Name])
		}
		if test.Name == "helper" && !strings.Contains(why, "zecho") {
			t.Errorf("helper: the reason %q does not name zecho", why)
		}
		if v, why := results[i].Same(results[i]); v != want[test.Name] && v != BashMatches {
			t.Errorf("%s: Same() of itself = %v, %q", test.Name, v, why)
		}
	}
	body, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatalf("the slow test wrote no process ID: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(body)))
	if err != nil {
		t.Fatal(err)
	}
	// The job can stay a zombie for a moment, until its new parent reaps
	// it.
	for stop := time.Now().Add(2 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		state, _, ok := procStat(pid)
		if unix.Kill(pid, 0) != nil || ok && state == 'Z' {
			break
		}
		if time.Now().After(stop) {
			t.Fatalf("the job %d of the slow test still runs", pid)
		}
	}
}
