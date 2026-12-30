package app

import (
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/xo/hail/proc"
	"golang.org/x/sys/unix"
)

// outsideStops is the count of the stops of each job of TestOutsideContinue.
const outsideStops = 200

// TestOutsideContinue makes a job go on with SIGCONT from another process, each
// time that the job stops itself (W307). The test is that process. The job goes
// on once for each signal: no signal is lost, and no signal ends two stops. The
// test sends the signal to the process group of the job or to its process ID, as
// soon as the process that stopped shows its stop. It also runs bash when bash
// 5.3 is on the path.
func TestOutsideContinue(t *testing.T) {
	loop := fmt.Sprintf("i=0; while [ $i -lt %d ]; do i=$((i + 1)); kill -STOP PID; done", outsideStops)
	program := "sh -c 'echo stops=$$; " + strings.ReplaceAll(loop, "PID", "$$") + "'"
	subshell := "echo stops=$BASHPID; " + strings.ReplaceAll(loop, "PID", "$BASHPID")
	shells := map[string][]string{"hail": {self(t)}}
	if bash := findBash53(t); bash != "" {
		shells["bash"] = []string{bash, "--norc"}
	}
	for _, tt := range []struct {
		name, script string
		// group is true for a signal to the group. The test then looks at the
		// process that stops itself, and otherwise at the $! of the job.
		group bool
		want  string
	}{
		{"program group", "set -m; " + program + " & echo job=$!", true, ""},
		{"program", "set -m; " + program + " & echo job=$!", false, ""},
		{"program without job control", program + " & echo job=$!", false, ""},
		{"list group", "set -m; { " + program + "; echo after; } & echo job=$!", true, "after\n"},
		{"subshell group", "set -m; (" + subshell + "; echo after) & echo job=$!", true, "after\n"},
		{"subshell", "set -m; (" + subshell + "; echo after) & echo job=$!", false, "after\n"},
		{"subshell without job control", "(" + subshell + "; echo after) & echo job=$!", false, "after\n"},
	} {
		for name, args := range shells {
			sent, out, err := continueOutside(args, tt.script, tt.group)
			if err != nil {
				t.Errorf("%s: %s: after %d signals: %v", tt.name, name, sent, err)
				continue
			}
			if sent != outsideStops || out != tt.want {
				t.Errorf("%s: %s: %d signals for %d stops, and the output %q, want %q", tt.name, name, sent, outsideStops, out, tt.want)
			}
		}
	}
}

// self returns the path of the test binary, which runs as hail.
func self(t *testing.T) string {
	t.Helper()
	path, err := os.Executable()
	if err != nil {
		t.Skipf("finding the test binary: %v", err)
	}
	return path
}

// continueOutside runs script under the shell args. The first two lines of its
// output are "job=" with the $! of its job, and "stops=" with the process ID of
// the process that stops itself, in any order. continueOutside sends SIGCONT for
// each stop until the job ends. It returns the count of the signals, and the
// output after the two lines.
func continueOutside(args []string, script string, group bool) (int, string, error) {
	in, inW, err := os.Pipe()
	if err != nil {
		return 0, "", err
	}
	out, outW, err := os.Pipe()
	if err != nil {
		return 0, "", err
	}
	defer out.Close()
	// cat keeps the shell from its end, and from wait, which returns when the
	// job stops, until the test closes the pipe.
	argv := append([]string{args[0]}, args[1:]...)
	argv = append(argv, "-c", script+"; cat; wait")
	p, err := proc.Start(args[0], argv, &proc.Attr{
		Env: append(os.Environ(), asHail+"=1"), Files: []*os.File{in, outW, outW}, Setsid: true,
	})
	_ = in.Close()
	_ = outW.Close()
	if err != nil {
		_ = inW.Close()
		return 0, "", err
	}
	defer func() {
		killSession(p.Pid)
		_ = syscall.Kill(-p.Pid, syscall.SIGKILL)
		_, _ = p.Wait()
	}()
	defer inW.Close()
	ids := make(map[string]int)
	for range 2 {
		line, err := readLine(out)
		if err != nil {
			return 0, line, err
		}
		name, id, _ := strings.Cut(line, "=")
		if ids[name], err = strconv.Atoi(id); err != nil {
			return 0, line, err
		}
	}
	job, stops := ids["job"], ids["stops"]
	if job <= 1 || stops <= 1 {
		return 0, "", fmt.Errorf("the shell gave the process IDs %v", ids)
	}
	look, target := job, job
	if group {
		look, target = stops, -job
	}
	sent := 0
	for end := time.Now().Add(60 * time.Second); ; {
		state := stateOf(look)
		if state == 0 {
			// The shell took the end of the process. It can see the end later
			// than the test.
			break
		}
		if time.Now().After(end) {
			return sent, "", fmt.Errorf("the job did not end, and its state is %c", state)
		}
		if state != 'T' {
			continue
		}
		if err := syscall.Kill(target, syscall.SIGCONT); err != nil {
			return sent, "", err
		}
		sent++
	}
	_ = inW.Close()
	rest, err := io.ReadAll(out)
	return sent, string(rest), err
}

// TestOutsideStop stops a job of one command with SIGSTOP from another process to
// its $!, and makes it go on with SIGCONT (W320). The program of the job stops
// and goes on each time, as in bash, where it is the process of the job. Each
// second round sends SIGCONT at once, before the program can show its stop. The
// test also runs bash when bash 5.3 is on the path.
func TestOutsideStop(t *testing.T) {
	shells := map[string][]string{"hail": {self(t)}}
	if bash := findBash53(t); bash != "" {
		shells["bash"] = []string{bash, "--norc"}
	}
	for _, tt := range []struct{ name, script string }{
		{"job control", "set -m; "},
		{"no job control", ""},
	} {
		for name, args := range shells {
			t.Run(tt.name+" "+name, func(t *testing.T) { stopOutside(t, args, tt.script) })
		}
	}
}

// stopOutside does the rounds of TestOutsideStop with the shell args.
func stopOutside(t *testing.T, args []string, before string) {
	in, inW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer inW.Close()
	out, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	const script = `sh -c 'echo $$; exec sleep 100' & echo $!; read -r x; jobs; read -r x; jobs`
	argv := append([]string{args[0]}, args[1:]...)
	p, err := proc.Start(args[0], append(argv, "-c", before+script), &proc.Attr{
		Env: append(os.Environ(), asHail+"=1"), Files: []*os.File{in, outW, outW}, Setsid: true,
	})
	_ = in.Close()
	_ = outW.Close()
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		killSession(p.Pid)
		_ = syscall.Kill(-p.Pid, syscall.SIGKILL)
		_, _ = p.Wait()
	}()
	// The two process IDs come in any order. The program is not a child of
	// the shell alone: the $! of hail is its keeper.
	var pids []int
	for range 2 {
		line, err := readLine(out)
		if err != nil {
			t.Fatal(err)
		}
		pid, err := strconv.Atoi(line)
		if err != nil || pid <= 1 {
			t.Fatalf("the shell wrote %q, want a process ID", line)
		}
		pids = append(pids, pid)
	}
	job := pids[0]
	if data, _ := os.ReadFile("/proc/" + strconv.Itoa(job) + "/cmdline"); !strings.Contains(string(data), "keep") {
		job = pids[1]
	}
	send := func(sig syscall.Signal) {
		t.Helper()
		if err := syscall.Kill(job, sig); err != nil {
			t.Fatal(err)
		}
	}
	// reach waits until both processes are stopped, or both run.
	reach := func(when string, stopped bool) {
		t.Helper()
		var states [2]byte
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(100 * time.Microsecond) {
			states = [2]byte{stateOf(pids[0]), stateOf(pids[1])}
			if (states[0] == 'T') == stopped && (states[1] == 'T') == stopped {
				return
			}
		}
		t.Fatalf("%s: the processes have the states %c and %c", when, states[0], states[1])
	}
	for i := range outsideStops {
		send(syscall.SIGSTOP)
		if i%2 == 0 {
			reach(fmt.Sprintf("stop %d", i), true)
		}
		send(syscall.SIGCONT)
		reach(fmt.Sprintf("continue %d", i), false)
	}
	for _, step := range []struct {
		sig  syscall.Signal
		want string
	}{{syscall.SIGSTOP, "Stopped"}, {syscall.SIGCONT, "Running"}} {
		send(step.sig)
		reach(step.want, step.sig == syscall.SIGSTOP)
		// The shell can learn of the change a moment later.
		time.Sleep(100 * time.Millisecond)
		if _, err := inW.WriteString("\n"); err != nil {
			t.Fatal(err)
		}
		// Without job control, bash does not ask the system for stops.
		line, err := readLine(out)
		if err != nil || before != "" && !strings.Contains(line, step.want) {
			t.Errorf("jobs shows %q, %v, want %s", line, err, step.want)
		}
	}
}

// readLine reads one line of f, byte by byte.
func readLine(f *os.File) (string, error) {
	var line []byte
	var b [1]byte
	for len(line) < 100 {
		if _, err := io.ReadFull(f, b[:]); err != nil {
			return string(line), err
		}
		if b[0] == '\n' {
			break
		}
		line = append(line, b[0])
	}
	return string(line), nil
}

// stateOf returns the state of the process pid, as /proc gives it, or 0 when
// there is no such process.
func stateOf(pid int) byte {
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return 0
	}
	if i := strings.LastIndexByte(string(data), ')'); i >= 0 && i+2 < len(data) {
		return data[i+2]
	}
	return 0
}

// outsideSteps stop a job of each kind, make it go on with SIGCONT from another
// process, and show it with jobs.
var outsideSteps = []step{
	{send: "c() { sh -c 'kill -s CONT -- -$1' sh $(jobs -p); sleep 0.3; }" + keyEnter, expect: "test$ "},
	{send: "sleep 1" + keyEnter, expect: ""},
	{send: keyCtrlZ, expect: "test$ "},
	{send: "c; jobs; wait; echo end$((1+1))" + keyEnter, expect: "end2"},
	{send: "sleep 1 | sleep 1" + keyEnter, expect: ""},
	{send: keyCtrlZ, expect: "test$ "},
	{send: "c; jobs; wait; echo end$((1+1))" + keyEnter, expect: "end2"},
	{send: "(kill -STOP $BASHPID; echo sub$((1+1)); exec sleep 1)" + keyEnter, expect: "test$ "},
	{send: "c; jobs; wait; echo end$((1+1))" + keyEnter, expect: "end2"},
	{send: "(trap 'echo trap$((1+1))' CONT; kill -STOP $BASHPID; sleep 1) &" + keyEnter, expect: "test$ "},
	{send: "c; jobs; wait; echo end$((1+1))" + keyEnter, expect: "end2"},
	{send: "exit" + keyEnter, expect: ended},
}

// outsideWants are the texts that the output of outsideSteps holds, under hail
// and under bash. The state of the job is Running after the signal.
var outsideWants = []string{
	"Running                    sleep 1 &\r\n",
	"Running                    sleep 1 | sleep 1 &\r\n",
	"sub2\r\n",
	"exec sleep 1 ) &\r\n",
	"trap2\r\n",
}

// TestOutsideContinueJobs makes the jobs of an interactive shell go on with
// SIGCONT from another process, after Ctrl-Z or after the job stopped itself
// (W307). The same keys go to bash when bash 5.3 is on the path.
func TestOutsideContinueJobs(t *testing.T) {
	sessions := map[string]session{self(t): {name: "outside-continue", args: []string{"-i"}, steps: outsideSteps}}
	if bash := findBash53(t); bash != "" {
		sessions[bash] = session{name: "outside-continue-bash", args: []string{"--norc", "--noprofile", "-i"}, steps: outsideSteps}
	}
	for path, s := range sessions {
		rec, err := record(path, t.TempDir(), s)
		if err != nil {
			t.Errorf("%s: %v\nraw output: %q", s.name, err, rawOf(rec))
			continue
		}
		for _, want := range outsideWants {
			if !strings.Contains(string(rec.raw), want) {
				t.Errorf("%s: the output lacks %q:\n%q", s.name, want, rec.raw)
			}
		}
	}
}

// TestStoppedKeeperEnds ends a shell while a job of one command is stopped. The
// program stays, as in bash, and its keeper, which stopped with it, ends.
func TestStoppedKeeperEnds(t *testing.T) {
	const script = `sh -c 'kill -STOP $$' & for ((i = 0; i < 100000; i++)); do ` +
		`read -r _ _ state _ </proc/$!/stat; [ "$state" = T ] && break; done; echo $state`
	out, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	// Another shell leads the session. Otherwise the system ends the stopped
	// processes with SIGHUP when hail ends.
	p, err := proc.Start("/bin/sh", []string{"sh", "-c", `"$0" -c "$1"; echo end; exec sleep 60`, self(t), script}, &proc.Attr{
		Env: append(os.Environ(), asHail+"=1"), Files: []*os.File{nil, outW, outW}, Setsid: true,
	})
	_ = outW.Close()
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		killSession(p.Pid)
		_ = syscall.Kill(p.Pid, syscall.SIGKILL)
		_, _ = p.Wait()
	}()
	for _, want := range []string{"T", "end"} {
		if line, err := readLine(out); err != nil || line != want {
			t.Fatalf("the shell wrote %q, %v, want %s", line, err, want)
		}
	}
	var left string
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if left = sessionCommands(p.Pid); !strings.Contains(left, " keep") {
			break
		}
	}
	if strings.Contains(left, " keep") || !strings.Contains(left, "kill -STOP") {
		t.Errorf("after the shell, these processes stay, want the program and no keeper:\n%s", left)
	}
}

// sessionCommands returns the command lines of the processes in the session sid, other
// than its leader, one on each line.
func sessionCommands(sid int) string {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return ""
	}
	var out strings.Builder
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid == sid {
			continue
		}
		if s, err := unix.Getsid(pid); err == nil && s == sid {
			data, _ := os.ReadFile("/proc/" + e.Name() + "/cmdline")
			out.WriteString(strings.ReplaceAll(string(data), "\x00", " ") + "\n")
		}
	}
	return out.String()
}
