//go:build linux && !tinygo

package lsof

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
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
	"github.com/xo/hail/vfs"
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
	r := &recorder{tape: make(tape), procs: &applet.FileProcs{FS: vfs.OS()}}
	for _, s := range strings.Fields(os.Getenv(pidsVar)) {
		n, _ := strconv.Atoi(s)
		r.pids = append(r.pids, n)
	}
	name := os.Getenv(dirVar)
	if f, err := os.Open(name); err == nil {
		err = r.tape.readFrom(f)
		f.Close()
		if err != nil {
			return err
		}
	}
	inv := applet.Process(Lsof)
	inv.Args = append([]string{"lsof"}, args...)
	inv.FS = recordFS{r}
	inv.Host.Procs = r
	table := inv.Host.SocketTable
	inv.Host.SocketTable = recordSockets{r, table}
	inv.Host.Clock = &stillClock{now: sceneTime}
	inv.Host.Users = rootUsers{}
	status := Lsof.Run(context.Background(), inv).Status
	var b bytes.Buffer
	err := r.tape.writeTo(&b)
	if err == nil {
		err = os.WriteFile(name, b.Bytes(), 0o644)
	}
	if err != nil {
		return err
	}
	os.Exit(status)
	return nil
}

// recorder is a part Procs that keeps each answer of the system.
type recorder struct {
	tape  tape
	procs *applet.FileProcs
	pids  []int
}

func (r *recorder) PIDs() ([]int, error) {
	r.tape.add("pids", strings.Trim(fmt.Sprint(r.pids), "[]"), nil)
	return r.pids, nil
}

func (r *recorder) ReadFile(pid int, name string) ([]byte, error) {
	b, err := r.procs.ReadFile(pid, name)
	switch name {
	case "mountinfo":
		b = sceneMounts(b)
	case "locks":
		b = r.sceneLocks(b)
	}
	r.tape.add(procKey("file", pid, name), string(b), err)
	return b, err
}

// sceneMounts keeps the mounts of the scene, and nothing about the disks of
// the host.
func sceneMounts(b []byte) []byte {
	var out strings.Builder
	for line := range strings.Lines(string(b)) {
		f := strings.Fields(line)
		i := slices.Index(f, "-")
		if i > 5 && len(f) > i+2 && slices.Contains([]string{"/", "/proc", "/dev", sceneRoot, sceneDir + "/other"}, f[4]) {
			fmt.Fprintf(&out, "%s %s %s / %s rw - %s none rw\n", f[0], f[1], f[2], f[4], f[i+1])
		}
	}
	return []byte(out.String())
}

// sceneLocks keeps the locks of the processes of the scene.
func (r *recorder) sceneLocks(b []byte) []byte {
	var out strings.Builder
	for line := range strings.Lines(string(b)) {
		if f := strings.Fields(line); len(f) > 4 {
			if pid, err := strconv.Atoi(f[4]); err == nil && slices.Contains(r.pids, pid) {
				out.WriteString(line)
			}
		}
	}
	return []byte(out.String())
}

func (r *recorder) ReadLink(pid int, name string) (string, error) {
	s, err := r.procs.ReadLink(pid, name)
	r.tape.add(procKey("link", pid, name), s, err)
	return s, err
}

func (r *recorder) ReadDir(pid int, name string) ([]string, error) {
	names, err := r.procs.ReadDir(pid, name)
	r.tape.add(procKey("dir", pid, name), strings.Join(names, " "), err)
	return names, err
}

func (r *recorder) Stat(pid int, name string, follow bool) (fs.FileInfo, error) {
	info, err := r.procs.Stat(pid, name, follow)
	s, bad := encodeInfo(info, err)
	r.tape.add(procKey("stat", pid, name), s, bad)
	return info, err
}

func (r *recorder) Getxattr(pid int, name, attr string) ([]byte, error) {
	b, err := r.procs.Getxattr(pid, name, attr)
	r.tape.add(procKey("xattr", pid, name+" "+attr), string(b), err)
	return b, err
}

// recordSockets keeps the answers of the part SocketTable of the system.
type recordSockets struct {
	r     *recorder
	table applet.SocketTable
}

func (s recordSockets) ListSockets(ctx context.Context, q applet.SocketQuery) (*applet.SocketList, error) {
	list, err := s.table.ListSockets(ctx, q)
	var b []byte
	if err == nil {
		kept := make([]map[string]any, len(list.Sockets))
		for i := range list.Sockets {
			x := list.Sockets[i]
			// The applet does not read these, and they are long.
			x.Attrs, x.Raw, x.Cookie, x.RefCount, x.Flags = nil, nil, 0, 0, 0
			text, err := json.Marshal(x)
			if err == nil {
				d := json.NewDecoder(bytes.NewReader(text))
				d.UseNumber()
				err = d.Decode(&kept[i])
			}
			if err != nil {
				return nil, err
			}
			for k, v := range kept[i] {
				if v == nil || v == "" || v == json.Number("0") {
					delete(kept[i], k)
				}
			}
		}
		if b, err = json.Marshal(map[string]any{"Sockets": kept}); err != nil {
			return nil, err
		}
	}
	s.r.tape.add(socketKey(q), string(b), err)
	return list, err
}

// recordFS keeps the answers of the file system of the system.
type recordFS struct{ r *recorder }

func (f recordFS) Resolve(p string) (fs.FS, string, error) {
	fsys, name, err := vfs.OS().Resolve(p)
	return recordDir{fsys, f.r}, name, err
}

// recordDir is a file system of recordFS.
type recordDir struct {
	fs.FS
	r *recorder
}

func (d recordDir) Stat(name string) (fs.FileInfo, error) {
	info, err := fs.Stat(d.FS, name)
	s, bad := encodeInfo(info, err)
	d.r.tape.add(fileKey("stat", name), s, bad)
	return info, err
}

func (d recordDir) Lstat(name string) (fs.FileInfo, error) {
	info, err := fs.Lstat(d.FS, name)
	s, bad := encodeInfo(info, err)
	d.r.tape.add(fileKey("lstat", name), s, bad)
	return info, err
}

func (d recordDir) ReadLink(name string) (string, error) {
	s, err := fs.ReadLink(d.FS, name)
	d.r.tape.add(fileKey("link", name), s, err)
	return s, err
}

func (d recordDir) ReadDir(name string) ([]fs.DirEntry, error) {
	entries, err := fs.ReadDir(d.FS, name)
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = strconv.QuoteToASCII(e.Name())
	}
	b, bad := json.Marshal(names)
	d.r.tape.add(fileKey("dir", name), string(b), errors.Join(err, bad))
	return entries, err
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
	var runs []string
	readYAML(t, "cases.yaml", &runs)
	out, _ := play(t, runs)
	for _, p := range out.Runs {
		if p.Got != p.Want {
			t.Errorf("%s", difference(p.Got, p.Want))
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
					t.Errorf("%s", difference(p.Got, p.Want))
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
	var runs []string
	readYAML(t, "cases.yaml", &runs)
	out, dir := play(t, runs)
	var b strings.Builder
	fmt.Fprintf(&b, "pids: [%d, %d]\nanswers:\n", out.PIDs[0], out.PIDs[1])
	lines := func(name, s string) {
		if s == "" {
			return
		}
		fmt.Fprintf(&b, "  %s:\n", name)
		for l := range strings.SplitSeq(strings.TrimSuffix(s, "\n"), "\n") {
			fmt.Fprintf(&b, "  - %s\n", strconv.QuoteToASCII(l))
		}
	}
	for _, p := range out.Runs {
		fmt.Fprintf(&b, "- run: %s\n", strconv.QuoteToASCII(p.Want.Run))
		lines("stdout", p.Want.Stdout)
		lines("stderr", p.Want.Stderr)
		fmt.Fprintf(&b, "  status: %d\n", p.Want.Status)
	}
	if err := os.WriteFile("testdata/golden.yaml", []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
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
