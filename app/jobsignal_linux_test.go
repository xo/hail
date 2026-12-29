package app

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/head"
	"github.com/xo/hail/applets/sleep"
	"golang.org/x/sys/unix"
)

// init adds the applets sleep and head to testApplets, for the tests of
// this file. appletfd_linux_test.go adds cat.
func init() {
	testApplets["sleep"] = sleep.Sleep
	testApplets["head"] = head.Head
	// rev panics, in Run and in a task of its own.
	testApplets["rev"] = &applet.Command{Name: "rev", Run: func(_ context.Context, inv *applet.Invocation) applet.Result {
		if len(inv.Args) > 1 {
			task := applet.Go(func() { panic("in a task") })
			if err := task.Wait(); err != nil {
				panic(err)
			}
		}
		panic("in Run")
	}}
	// ping catches SIGINT and SIGQUIT, as the applet does, and needs no
	// network. It writes a line for each one, and SIGINT ends it with the
	// status 0.
	testApplets["ping"] = &applet.Command{Name: "ping", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
		signals, stop := inv.CatchSignals(applet.SIGINT, applet.SIGQUIT)
		defer stop()
		fmt.Fprintln(inv.Stdout, "ready")
		for range 5 {
			select {
			case <-ctx.Done():
				return applet.Exit(9)
			case sig := <-signals:
				fmt.Fprintf(inv.Stdout, "caught=%d\n", sig)
				if sig == applet.SIGINT {
					return applet.Exit(0)
				}
			}
		}
		return applet.Exit(8)
	}}
	// hostid and tac print the count of the other processes in the
	// session of hail, which are the keepers that it started. The
	// manifest runs tac as a job when its standard input is a terminal,
	// and hostid never.
	for _, name := range []string{"hostid", "tac"} {
		testApplets[name] = &applet.Command{Name: name, Run: func(_ context.Context, inv *applet.Invocation) applet.Result {
			fmt.Fprintf(inv.Stdout, "%s-others=%d\n", name, othersInSession())
			return applet.Exit(0)
		}}
	}
}

// othersInSession returns the count of the processes in the session of the
// process, other than the process itself, as /proc gives them.
func othersInSession() int {
	sid, err := unix.Getsid(0)
	if err != nil {
		return -1
	}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return -1
	}
	n := 0
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid == os.Getpid() {
			continue
		}
		if s, err := unix.Getsid(pid); err == nil && s == sid {
			n++
		}
	}
	return n
}

// TestShortAppletNoKeeper makes sure that an interactive hail runs a short
// applet at the prompt in its own process, with no keeper, and an applet
// that reads a terminal on its standard input as a job with a keeper. The
// field job of applets/manifest.yaml decides (W83).
func TestShortAppletNoKeeper(t *testing.T) {
	self, dir := appletLinks(t, "hostid", "tac")
	s := session{
		name: "short-applet-no-keeper",
		args: []string{"-i", "+O", "applet_process"},
		env:  []string{"PATH=" + dir + ":/usr/bin:/bin", withApplets + "=1"},
		steps: []step{
			// tac with its input on /dev/null runs before tac on the
			// terminal, so that the keeper of a job cannot still be in
			// the session when it counts, as in a slow build.
			{send: "hostid" + keyEnter, expect: "hostid-others="},
			{send: "tac </dev/null" + keyEnter, expect: "tac-others="},
			{send: "tac" + keyEnter, expect: "tac-others="},
			{send: "exit" + keyEnter, expect: ended},
		},
	}
	rec, err := record(self, t.TempDir(), s)
	if err != nil {
		t.Fatalf("recording hail: %v\nraw output: %q", err, rawOf(rec))
	}
	raw := string(rec.raw)
	if !strings.Contains(raw, "hostid-others=0\r\n") {
		t.Errorf("hostid did not run in the process of hail, alone in its session:\n%q", raw)
	}
	first, last := strings.Index(raw, "tac-others="), strings.LastIndex(raw, "tac-others=")
	if first < 0 || !strings.HasPrefix(raw[first:], "tac-others=0\r\n") {
		t.Errorf("tac with its input on /dev/null did not run in the process of hail:\n%q", raw)
	}
	if last <= first || strings.HasPrefix(raw[last:], "tac-others=0\r\n") {
		t.Errorf("tac on a terminal did not run as a job with a keeper:\n%q", raw)
	}
}

// scriptSignals ends applets in a script: a write to a pipe that head
// closed, kill on a job of sleep, and kill on a job of cat that waits for a
// pipe. Its output under hail is that of bash with GNU coreutils.
const scriptSignals = `cat /dev/zero | head -c 1 >/dev/null; echo pipe=${PIPESTATUS[*]}
sleep 30 & pid=$!; kill $pid; wait $pid; echo kill=$?
cat < <(exec /usr/bin/sleep 5 2>/dev/null </dev/null) & pid=$!; /usr/bin/sleep 0.2; kill $pid; wait $pid; echo cat=$?
`

// TestAppletScriptSignals runs scriptSignals under hail, with the applets
// in the process of the shell, and under bash 5.3 when it is on the path.
// It also makes sure that a panic in an applet gives one line and the
// status 134, from Run and from a task of the applet.
func TestAppletScriptSignals(t *testing.T) {
	self, dir := appletLinks(t, "cat", "sleep", "head", "rev")
	for _, p := range []string{"/usr/bin/sleep", "/dev/zero"} {
		if _, err := os.Stat(p); err != nil {
			t.Skipf("no %s", p)
		}
	}
	env := []string{"LC_ALL=C", "PATH=" + dir + ":/usr/bin:/bin", asHail + "=1", withApplets + "=1"}
	const want = "pipe=141 0\nkill=143\ncat=143\n"
	stdout, stderr, st := runProgram(t, 30*time.Second, self, env, "hail", "-c", scriptSignals)
	if stdout != want || stderr != "" || st.Code != 0 {
		t.Errorf("hail printed %q, %q, %d, want %q", stdout, stderr, st.Code, want)
	}
	if bash := findBash53(t); bash != "" {
		benv := []string{"LC_ALL=C", "PATH=/usr/bin:/bin"}
		bout, berr, bst := runProgram(t, 30*time.Second, bash, benv, "bash", "-c", scriptSignals)
		if bout != want || berr != "" || bst.Code != 0 {
			t.Errorf("bash printed %q, %q, %d, want %q", bout, berr, bst.Code, want)
		}
	}
	for _, args := range []string{"rev", "rev task"} {
		stdout, stderr, st = runProgram(t, 30*time.Second, self, env, "hail", "-c", args+"; echo st=$?")
		if stdout != "st=134\n" || strings.Count(stderr, "\n") != 1 || !strings.Contains(stderr, "rev: panic: ") || st.Code != 0 {
			t.Errorf("%s: hail printed %q, %q, %d, want st=134 and one line", args, stdout, stderr, st.Code)
		}
	}
}

// jobSignalSteps are the keys of TestAppletJobSignals: Ctrl-C on cat,
// Ctrl-Z on sleep and then fg and Ctrl-C, kill %1 on a job of sleep, and a
// pipeline whose first program writes to a pipe that head closed.
var jobSignalSteps = []step{
	{send: "cat" + keyEnter, expect: ""},
	{send: keyCtrlC, expect: "test$ "},
	{send: "echo cat=$?" + keyEnter, expect: "cat=130"},
	{send: "sleep 30" + keyEnter, expect: ""},
	{send: keyCtrlZ, expect: "test$ "},
	{send: "echo tstp=$?" + keyEnter, expect: "tstp=148"},
	{send: "fg" + keyEnter, expect: "sleep 30"},
	{send: keyCtrlC, expect: "test$ "},
	{send: "echo fg=$?" + keyEnter, expect: "fg=130"},
	{send: "sleep 30 &" + keyEnter, expect: "test$ "},
	// && and not ; before wait: at each ; an interactive shell reports a job
	// that ended and forgets it, so wait finds no job when sleep ends fast.
	{send: "kill %1 && wait %1; echo kill=$?" + keyEnter, expect: "kill=143"},
	{send: "cat /dev/zero | head -c 1 | wc -c; echo pipe=${PIPESTATUS[*]}" + keyEnter, expect: "pipe="},
	{send: "exit" + keyEnter, expect: ended},
}

// jobSignalWants are the texts that the output of TestAppletJobSignals
// holds, under hail and under bash. bash also prints the notice
// "Terminated" when wait takes the job that kill ended. hail prints no
// such notice, for a program as for an applet, so the texts leave it out.
var jobSignalWants = []string{
	"cat=130", "Stopped", "tstp=148", "fg=130", "kill=143",
	"pipe=141 0 0",
}

// TestAppletJobSignals runs cat, sleep and head as applets in the process
// of an interactive hail, which runs them as jobs (W83). Ctrl-C ends cat,
// Ctrl-Z stops sleep, fg lets it go on, kill %1 ends a job of sleep, and a
// write to a pipe with no reader ends cat by SIGPIPE. When bash 5.3 is on
// the path, the same keys go to bash with GNU coreutils, and both outputs
// hold the same texts.
func TestAppletJobSignals(t *testing.T) {
	self, dir := appletLinks(t, "cat", "sleep", "head")
	for _, p := range []string{"/usr/bin/wc", "/dev/zero"} {
		if _, err := os.Stat(p); err != nil {
			t.Skipf("no %s", p)
		}
	}
	s := session{
		name:  "applet-job-signals",
		args:  []string{"-i", "+O", "applet_process"},
		env:   []string{"PATH=" + dir + ":/usr/bin:/bin", withApplets + "=1"},
		steps: jobSignalSteps,
	}
	rec, err := record(self, t.TempDir(), s)
	if err != nil {
		t.Fatalf("recording hail: %v\nraw output: %q", err, rawOf(rec))
	}
	for _, want := range jobSignalWants {
		if !strings.Contains(string(rec.raw), want) {
			t.Errorf("the output of hail lacks %q:\n%q", want, rec.raw)
		}
	}
	bash := findBash53(t)
	if bash == "" {
		return
	}
	s = session{
		name:  "applet-job-signals-bash",
		args:  []string{"--norc", "--noprofile", "--noediting", "-i"},
		steps: jobSignalSteps,
	}
	rec, err = record(bash, t.TempDir(), s)
	if err != nil {
		t.Fatalf("recording bash: %v\nraw output: %q", err, rawOf(rec))
	}
	for _, want := range jobSignalWants {
		if !strings.Contains(string(rec.raw), want) {
			t.Errorf("the output of bash lacks %q:\n%q", want, rec.raw)
		}
	}
}

// TestAppletCatchesSignals makes sure that an applet in the process of the
// shell can catch SIGINT and SIGQUIT, as ping does, and that the shell goes
// on after it, as bash does after a program that did not die of SIGINT. A
// trap of the shell runs after the applet ends.
func TestAppletCatchesSignals(t *testing.T) {
	self, dir := appletLinks(t, "ping")
	s := session{
		name: "applet-catches-signals",
		args: []string{"-i", "+O", "applet_process"},
		env:  []string{"PATH=" + dir + ":/usr/bin:/bin", withApplets + "=1"},
		steps: []step{
			{send: "ping" + keyEnter, expect: "ready"},
			{send: "\x1c", expect: "caught=3"},
			{send: "\x1c", expect: "caught=3"},
			{send: keyCtrlC, expect: "caught=2"},
			{send: "echo st=$?" + keyEnter, expect: "st=0"},
			{send: "exit" + keyEnter, expect: ended},
		},
	}
	rec, err := record(self, t.TempDir(), s)
	if err != nil {
		t.Fatalf("recording hail: %v\nraw output: %q", err, rawOf(rec))
	}
	if n := strings.Count(string(rec.raw), "caught=3"); n != 2 {
		t.Errorf("the applet caught SIGQUIT %d times, want 2:\n%q", n, rec.raw)
	}

	env := []string{"LC_ALL=C", "PATH=" + dir + ":/usr/bin:/bin", asHail + "=1", withApplets + "=1"}
	const kill = "(/usr/bin/sleep 0.3; kill -QUIT $$; /usr/bin/sleep 0.3; kill -INT $$) & "
	for script, want := range map[string]string{
		kill + "ping; echo st=$?":                          "ready\ncaught=3\ncaught=2\nst=0\n",
		"trap 'echo trap' INT; " + kill + "ping; echo end": "ready\ncaught=3\ncaught=2\ntrap\nend\n",
	} {
		stdout, stderr, st := runProgram(t, 30*time.Second, self, env, "hail", "-c", script)
		if stdout != want || stderr != "" || st.Code != 0 {
			t.Errorf("%s: hail printed %q, %q, %d, want %q", script, stdout, stderr, st.Code, want)
		}
	}
}
