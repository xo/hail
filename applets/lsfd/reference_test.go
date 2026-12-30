//go:build linux && !tinygo

package lsfd

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/openfiles/tapes"
)

var (
	record = flag.Bool("record", false, "write the files golden.yaml, open.tape and closed.tape of testdata from lsfd on a scene")
	random = flag.Int("random", 0, "compare the applet with lsfd on this many random runs")
	seed   = flag.Uint64("seed", 1, "the start of the random runs")
)

// needReference skips the test when the program lsfd on PATH is not the
// release that the applet follows.
func needReference(t *testing.T) {
	t.Helper()
	b, err := exec.Command("lsfd", "-V").CombinedOutput()
	if err != nil || strings.TrimSpace(string(b)) != "lsfd from util-linux "+release {
		t.Skipf("the program lsfd on PATH is not lsfd %s", release)
	}
}

// pidsVar holds the processes of the scene, for the applet in it.
const pidsVar = "HAIL_LSFD_PIDS"

// runCases runs each command line under lsfd and under the applet, and writes
// the answers and the tapes into the folder dir.
func runCases(dir string, pids [2]int) error {
	b, err := os.ReadFile(filepath.Join(dir, "cases"))
	if err != nil {
		return err
	}
	var results []pair
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		c := parseCase(line, pids)
		var p pair
		for i, prog := range [][]string{{"lsfd"}, {sceneRoot + "/prog"}} {
			argv := append(prog, c.args...)
			if c.closed {
				argv = append([]string{"setpriv", "--bounding-set", "-all", "--inh-caps", "-all"}, argv...)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
			cmd.Dir = sceneDir
			cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "LC_ALL=" + c.locale, "TZ=UTC"}
			if i == 1 {
				cmd.Env = append(cmd.Env, roleVar+"=applet", dirVar+"="+filepath.Join(dir, tapeName(c.closed)), fmt.Sprintf("%s=%d %d", pidsVar, pids[0], pids[1]))
			}
			var stdout, stderr bytes.Buffer
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			err := cmd.Run()
			late := ctx.Err() != nil
			cancel()
			a := answer{Run: line, Stdout: stdout.String(), Stderr: stderr.String(), Status: cmd.ProcessState.ExitCode()}
			if late || a.Status < 0 || a.Status == 99 {
				return fmt.Errorf("%s: %v: %.300s", strings.Join(argv, " "), err, a.Stderr)
			}
			if i == 0 {
				p.Want = a
			} else {
				p.Got = a
			}
		}
		results = append(results, p)
	}
	out, err := json.Marshal(outcome{PIDs: pids, Runs: results})
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "results"), out, 0o644)
}

// pair is what lsfd and the applet answered to one command line.
type pair struct{ Want, Got answer }

// outcome is what a scene gives.
type outcome struct {
	PIDs [2]int
	Runs []pair
}

// playApplet runs the applet in the scene, and adds what the system told it to
// a tape.
func playApplet(args []string) error {
	tp := make(tapes.Tape)
	var pids []int
	for _, s := range strings.Fields(os.Getenv(pidsVar)) {
		n, _ := strconv.Atoi(s)
		pids = append(pids, n)
	}
	name := os.Getenv(dirVar)
	if f, err := os.Open(name); err == nil {
		err = tp.Read(f)
		f.Close()
		if err != nil {
			return err
		}
	}
	inv := applet.Process(Lsfd)
	inv.Args = append([]string{"lsfd"}, args...)
	tapes.NewRecorder(tp, pids, "/", "/proc", "/dev", sceneRoot, sceneDir+"/other", sceneDir+"/pts").Attach(inv)
	status := Lsfd.Run(context.Background(), inv).Status
	var b bytes.Buffer
	err := tp.Write(&b)
	if err == nil {
		err = os.WriteFile(name, b.Bytes(), 0o644)
	}
	if err != nil {
		return err
	}
	os.Exit(status)
	return nil
}

// play plays the scene for the command lines runs, and returns what both
// programs answered and the folder with the tapes.
func play(t *testing.T, runs []string) (outcome, string) {
	t.Helper()
	needReference(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "cases"), []byte(strings.Join(runs, "\n")), 0o644); err != nil {
		t.Fatal(err)
	}
	enter(t, dir)
	b, err := os.ReadFile(filepath.Join(dir, "results"))
	if err != nil {
		t.Fatal(err)
	}
	var out outcome
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out, dir
}

// TestLive compares the applet with lsfd on real processes, which hold a file
// of each kind.
func TestLive(t *testing.T) {
	runs := tapes.Cases(t)
	out, _ := play(t, runs)
	for _, p := range out.Runs {
		if p.Got != p.Want {
			t.Errorf("%s", tapes.Difference(p.Got, p.Want))
		}
	}
	t.Logf("%d runs", len(out.Runs))
}

// TestColumns compares the names, the order and the types of the columns with
// those of lsfd.
func TestColumns(t *testing.T) {
	needReference(t)
	names := func(s string) (list []string) {
		for line := range strings.Lines(s) {
			f := strings.Fields(line)
			list = append(list, strings.Join(f[:min(2, len(f))], " "))
		}
		return list
	}
	want, err := exec.Command("lsfd", "-H").Output()
	if err != nil {
		t.Fatal(err)
	}
	if got := names(replay(t, nil, "lsfd -H", [2]int{}).Stdout); !slices.Equal(got, names(string(want))) {
		t.Errorf("got %q\nwant %q", got, names(string(want)))
	}
}

// randomFilter returns an expression over the columns of lsfd.
func randomFilter(r *rand.Rand) string {
	pick := func(list ...string) string { return list[r.IntN(len(list))] }
	switch r.IntN(8) {
	case 0:
		return randomFilter(r) + pick(" and ", " or ", " && ") + randomFilter(r)
	case 1:
		return pick("not ", "!") + "(" + randomFilter(r) + ")"
	case 2, 3:
		return "FD " + pick("==", ">", "<", ">=", "!=") + " " + strconv.Itoa(r.IntN(120))
	case 4:
		return pick("STTYPE", "TYPE") + pick(" == ", " != ", " =~ ") + `"` + pick("REG", "SOCK", "CHR", "DIR", "FIFO", "UNKN", "UNIX", "TCP", "ERROR", "eventfd") + `"`
	case 5:
		return "ASSOC " + pick("==", "!=", "=~") + ` "` + pick("cwd", "exe", "mem", "shm", "1", "20", "net") + `"`
	case 6:
		return pick("DELETED", "KTHREAD", "SOCK.LISTENING", "MNTID", "UNIX.PATH", "SIZE", "INODE", "FD", "MAPLEN", "UID", "BPF-MAP.ID", "INOTIFY.INODES")
	}
	return pick("NAME", "KNAME", "XMODE", "SOURCE", "FLAGS", "SOCK.STATE", "TCP.LADDR", "COMMAND") + pick(" =~ ", " !~ ") + `"` + pick("mnt", "^/", "D", "m$", "sock", "tmpfs", "rdwr", "listen", "127", "w.r", "[0-9]$") + `"`
}

// mainAlone chooses the first process without its pidfd of the other one. The
// reference does not name the command of a process that it does not list.
const mainAlone = "$MAIN -Q 'not (PIDFD.PID == $CHILD)'"

// randomRun returns a random command line for the processes of the scene.
func randomRun(r *rand.Rand) string {
	pick := func(list ...string) string { return list[r.IntN(len(list))] }
	w := []string{pick("lsfd", "lsfd", "lsfd", "C lsfd", "closed lsfd"), "-p", pick("$MAIN,$CHILD", "$MAIN,$CHILD", "$CHILD", "'$CHILD $MAIN,99999'", mainAlone, mainAlone)}
	add := func(n int, list ...string) {
		if r.IntN(n) == 0 {
			w = append(w, pick(list...))
		}
	}
	quote := func(s string) string { return "'" + s + "'" }
	if r.IntN(3) > 0 {
		names := make([]string, 1+r.IntN(8))
		for i := range names {
			// The reference leaves OWNER empty, fails for an empty mask of
			// signals, and gives SOCK.NETNS of a socket without an address only
			// next to some other columns.
			for names[i] == "" || names[i] == "OWNER" || names[i] == "SIGNALFD.MASK" || names[i] == "SOCK.NETNS" {
				names[i] = columns[r.IntN(len(columns))].Name
			}
		}
		w = append(w, "-o", pick("", "", "+")+strings.Join(names, ","))
	}
	add(3, "-J", "-r")
	add(4, "-n")
	add(8, "-u")
	add(3, "-l")
	add(5, "-i", "-i4", "-i6", "--inet=4", "--inet")
	if r.IntN(2) == 0 {
		w = append(w, "-Q", quote(randomFilter(r)))
	}
	add(5, "--summary", "--summary=append", "--summary=only", "--summary=never")
	if r.IntN(6) == 0 {
		w = append(w, "-C", quote("some "+pick("a", "b:c")+":"+randomFilter(r)))
	}
	add(15, "--debug-filter", "--dump-counters", "-Q 'FOO and BAR'", "-Q 'FD =='", "-o FOO", "-o PID,,FD", "-i5", "-C x", "--summary=x", "--hyperlink=x", "--hyperlink")
	return strings.Join(w, " ")
}

// TestReference compares the applet with lsfd on random options, with the flag
// -random.
func TestReference(t *testing.T) {
	if *random == 0 {
		t.Skip("the flag -random is not there")
	}
	r := rand.New(rand.NewPCG(*seed, 0))
	bad, all := 0, 0
	for all < *random {
		runs := make([]string, min(*random-all, 200))
		for i := range runs {
			runs[i] = randomRun(r)
		}
		out, _ := play(t, runs)
		for _, p := range out.Runs {
			if p.Got != p.Want {
				if bad++; bad <= 12 {
					t.Errorf("%s", tapes.Difference(p.Got, p.Want))
				}
			}
		}
		all += len(runs)
	}
	t.Logf("%d of %d runs differ", bad, all)
}

// TestRecord writes the answers of lsfd to the cases, and what the system told
// the applet, with the flag -record.
func TestRecord(t *testing.T) {
	if !*record {
		t.Skip("the flag -record is not there")
	}
	runs := tapes.Cases(t)
	out, dir := play(t, runs)
	answers := make([]answer, len(out.Runs))
	for i, p := range out.Runs {
		answers[i] = p.Want
	}
	tapes.WriteGolden(t, out.PIDs, answers)
	for _, closed := range []bool{false, true} {
		text, err := os.ReadFile(filepath.Join(dir, tapeName(closed)))
		if err == nil {
			err = os.WriteFile("testdata/"+tapeName(closed), text, 0o644)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}
