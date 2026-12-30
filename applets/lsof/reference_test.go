//go:build linux && !tinygo

package lsof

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
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/openfiles/tapes"
)

var (
	record = flag.Bool("record", false, "write the files golden.yaml, open.tape and closed.tape of testdata from lsof on a scene")
	random = flag.Int("random", 0, "compare the applet with lsof on this many random runs")
	seed   = flag.Uint64("seed", 1, "the start of the random runs")
)

// needReference skips the test when the program lsof on PATH is not the
// release that the applet follows.
func needReference(t *testing.T) {
	t.Helper()
	b, err := exec.Command("lsof", "-v").CombinedOutput()
	if err != nil || !strings.Contains(string(b), "revision: "+release+"\n") {
		t.Skipf("the program lsof on PATH is not lsof %s", release)
	}
}

// pidsVar holds the processes of the scene, for the applet in it.
const pidsVar = "HAIL_LSOF_PIDS"

// runCases runs each command line under lsof and under the applet, and writes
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
		for i, prog := range [][]string{{"lsof"}, {sceneRoot + "/prog"}} {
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
			a := answer{Run: line, Stdout: stdout.String(), Stderr: maskUsage(stderr.String()), Status: cmd.ProcessState.ExitCode()}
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

// pair is what lsof and the applet answered to one command line.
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
	inv := applet.Process(Lsof)
	inv.Args = append([]string{"lsof"}, args...)
	tapes.NewRecorder(tp, pids, "/", "/proc", "/dev", sceneRoot, sceneDir+"/other").Attach(inv)
	inv.Host.Clock = tapes.NewClock(sceneTime)
	status := Lsof.Run(context.Background(), inv).Status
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

// TestLive compares the applet with lsof on real processes, which hold a file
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

// randomRun returns a random command line for the processes of the scene.
func randomRun(r *rand.Rand) string {
	pick := func(list ...string) string { return list[r.IntN(len(list))] }
	w := []string{pick("lsof", "lsof", "lsof", "C lsof", "closed lsof"), "-a", "-p", pick("MAIN", "MAIN", "MAIN,CHILD", "CHILD", "MAIN,99999")}
	add := func(n int, list ...string) {
		if r.IntN(n) == 0 {
			w = append(w, pick(list...))
		}
	}
	add(3, "-d 10-40", "-d 28-45,cwd", "-d ^mem", "-d ^10-30,^cwd", "-d txt,mem,DEL", "-d fd", "-d 300,61-70", "-d 5")
	add(4, "-i", "-i4", "-i6", "-iTCP", "-iUDP", "-i4TCP", "-i6UDP", "-i:22", "-iTCP:1-9000", "-i@127.0.0.1", "-i@[::1]:8080", "-iTCP:ssh -iUDP:domain", "-i:40000-40010")
	add(8, "-sTCP:LISTEN", "-sTCP:^LISTEN", "-sTCP:ESTABLISHED,CLOSE_WAIT", "-sTCP:TIME_WAIT")
	add(12, "-U", "-N", "+L2", "+L1", "-X")
	add(8, "-c wo", "-c ^wo", "-c a -c wo", "-c /^w/", "-u root", "-u ^root", "-g 0", "-g ^0", "-g 7")
	add(8, "reg", "/dev/null", "+d .", "+D sub", "usock", "fifo reg", "/mnt/w/other")
	for _, o := range []string{"-n", "-P", "-l", "-R", "-g", "-w", "-V", "-Q", "+L", "-H", "-o", "-o3", "+fg", "+fG", "-T", "-Tq", "-Tqs", "-Ts", "+c0", "+c12", "+c8", "-s", "-K"} {
		add(9, o)
	}
	add(5, "-F", "-F0", "-Fpcfn", "-FfatDin", "-J", "-j", "-t", "-FgRuLsokPT", "-J -Fpfnt")
	// lsof takes the word after an optional value for the value.
	return strings.Join(append(w, "-w"), " ")
}

// extra are the members of JSON that hail gives and lsof leaves out: the name
// of a socket of IP, and the state of a socket of the kind unix.
var extra = []struct {
	re   *regexp.Regexp
	with string
}{
	{regexp.MustCompile(`("type":"IPv[46]"[^{}]*),"name":"[^"]*"`), "$1"},
	{regexp.MustCompile(`("type":"unix"[^{}]*"tcp_info":\{)"state":"[A-Z]*"`), "$1"},
}

// sortMissing sorts the lines of -V about the files of a folder. lsof writes
// them in the order of its tables.
func sortMissing(s string) string {
	lines := strings.SplitAfter(s, "\n")
	is := func(l string) bool { return strings.HasPrefix(l, "lsof: no file use located: ") }
	if i := slices.IndexFunc(lines, is); i >= 0 {
		end := i
		for end < len(lines) && is(lines[end]) {
			end++
		}
		slices.Sort(lines[i:end])
	}
	return strings.Join(lines, "")
}

// TestReference compares the applet with lsof on random options, with the flag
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
			for _, e := range extra {
				p.Got.Stdout = e.re.ReplaceAllString(p.Got.Stdout, e.with)
			}
			p.Got.Stdout, p.Want.Stdout = sortMissing(p.Got.Stdout), sortMissing(p.Want.Stdout)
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

// TestRecord writes the answers of lsof to the cases, and what the system told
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
