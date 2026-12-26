//go:build linux && !tinygo

package ss

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applets/internal/sockets/sockettest"
)

var (
	record = flag.Bool("record", false, "write testdata/golden.yaml with the answers of ss of iproute2")
	random = flag.Int("random", 0, "compare the applet with ss of iproute2 on this many random runs")
	shown  = flag.Int("shown", 12, "show this many of the runs that differ")
	seed   = flag.Uint64("seed", 1, "the start of the random runs")
)

// release is the release of the reference.
const release = "ss utility, iproute2-7.4.0"

// needReference skips the test when the program ss on PATH is not the
// reference.
func needReference(t *testing.T) {
	t.Helper()
	b, err := exec.Command("ss", "-V").CombinedOutput()
	if err != nil || strings.TrimSpace(string(b)) != release {
		t.Skipf("the program ss on PATH is not %s", release)
	}
}

// reference runs ss of iproute2 on the sockets of a test.
type reference struct{ dir, shim string }

// newReference compiles the shim, and writes the files of the system. It
// skips the test when a program is not there or is another release.
func newReference(t *testing.T) *reference {
	t.Helper()
	needReference(t)
	r := &reference{dir: t.TempDir()}
	r.shim = filepath.Join(r.dir, "shim.so")
	if b, err := exec.Command("cc", "-shared", "-fPIC", "-o", r.shim, "testdata/shim.c", "-ldl").CombinedOutput(); err != nil {
		t.Skipf("cc: %v: %s", err, b)
	}
	var err error
	files, links := tree()
	for _, f := range files {
		name := filepath.Join(r.dir, f.Path)
		if f.Dir {
			err = os.MkdirAll(name, 0o755)
		} else {
			err = os.WriteFile(name, []byte(f.Data), 0o644)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	// The reference lists the descriptors in the order of the folder.
	for _, name := range slices.SortedFunc(maps.Keys(links), func(a, b string) int { return cmp.Or(len(a)-len(b), strings.Compare(a, b)) }) {
		if err := os.Symlink(links[name], filepath.Join(r.dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	return r
}

// script puts the files of the test over those of the host, in a namespace.
const script = `for f in services protocols hosts; do mount --bind "$0/etc/$f" "/etc/$f" || exit 99; done
export LD_PRELOAD="$1" SS_TEST_DUMPS="$0/dumps" PROC_ROOT="$0/proc"; shift; cd "$0" && exec "$@"`

// run runs the reference with the command line run on the sockets d.
func (r *reference) run(t *testing.T, d dumps, run string) answer {
	t.Helper()
	dir := filepath.Join(r.dir, "dumps")
	if err := errors.Join(os.RemoveAll(dir), os.Mkdir(dir, 0o755)); err != nil {
		t.Fatal(err)
	}
	for k, b := range d {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%d.%d", k[0], k[1])), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	env, args := split(run)
	cmd := exec.CommandContext(ctx, "unshare", append([]string{"-rmn", "sh", "-c", script, r.dir, r.shim}, args...)...)
	cmd.Env = append([]string{"PATH=" + os.Getenv("PATH"), "LC_ALL=C.UTF-8"}, env...)
	cmd.Stdin = strings.NewReader("sport = :80\n")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	status := cmd.ProcessState.ExitCode()
	if ctx.Err() != nil || status == 99 || status < 0 {
		t.Fatalf("%s: %v: %s", run, err, stderr.String())
	}
	errOut := cgroupNoise.ReplaceAllString(maskUsage(stderr.String()), "")
	// The reference puts a stray t before umem with -O. It also counts in the
	// width of the column, so the other rows can end with one space more.
	out := strings.ReplaceAll(stdout.String(), " tumem(", " umem(")
	return answer{Run: run, Stdout: out, Stderr: errOut, Status: status}
}

// cgroupNoise is what the reference says about each control group that is
// gone, beside the text cgroup:unreachable. The applet does not say it twice.
var cgroupNoise = regexp.MustCompile("(?m)^(Invalid cgroup2 ID|Failed to open cgroup2 by ID)\n")

// TestRecord writes the answers of the reference to the cases, with the flag
// -record.
func TestRecord(t *testing.T) {
	if !*record {
		t.Skip("the flag -record is not there")
	}
	r := newReference(t)
	var runs []string
	readYAML(t, "cases.yaml", &runs)
	d := scene()
	var b strings.Builder
	lines := func(name, s string) {
		if s == "" {
			return
		}
		fmt.Fprintf(&b, "  %s:\n", name)
		for l := range strings.SplitSeq(strings.TrimSuffix(s, "\n"), "\n") {
			fmt.Fprintf(&b, "  - %q\n", l)
		}
	}
	for _, run := range runs {
		a := r.run(t, d, run)
		fmt.Fprintf(&b, "- run: %q\n", run)
		lines("stdout", a.Stdout)
		lines("stderr", a.Stderr)
		fmt.Fprintf(&b, "  status: %d\n", a.Status)
	}
	if err := os.WriteFile(filepath.Join("testdata", "golden.yaml"), []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

// randomRun returns a random command line.
func randomRun(r *rand.Rand) string {
	var w []string
	if r.IntN(3) == 0 {
		w = append(w, fmt.Sprintf("COLUMNS=%d", 1+r.IntN(260)))
	}
	w = append(w, "ss")
	for _, o := range []string{"-n", "-r", "-o", "-e", "-m", "-i", "-p", "-H", "-Q", "-O", "--tos", "--cgroup", "--inet-sockopt", "-4", "-6"} {
		if r.IntN(5) == 0 {
			w = append(w, o)
		}
	}
	if r.IntN(6) == 0 {
		w = append(w, "-pT")
	}
	w = append(w, []string{"", "", "-a", "-a", "-a", "-a", "-l", "-B"}[r.IntN(8)])
	kinds := []string{"-t", "-u", "-w", "-x", "-0", "-M", "-S", "--vsock", "--xdp", "-f netlink", "-A all", "-A inet", "-A unix_dgram", "-A vsock_stream", "-A all,!tcp"}
	n := r.IntN(3)
	if n == 0 {
		w = append(w, "-n")
	}
	kind := ""
	for range n {
		k := kinds[r.IntN(len(kinds))]
		w = append(w, k)
		if strings.HasPrefix(k, "-A") || k == "-M" || k == "-S" {
			// The reference names a port of SCTP or MPTCP after the
			// protocol that it listed before.
			w = append(w, "-n")
		}
		if v, ok := map[string]string{"-x": "unix", "-0": "link", "--vsock": "vsock", "-f netlink": "netlink", "--xdp": "xdp"}[k]; ok {
			kind = v
		}
	}
	for range max(0, r.IntN(6)-3) {
		states := []string{"established", "listening", "closed", "connected", "bucket", "big", "synchronized", "syn-recv", "close-wait", "all", "time-wait"}
		w = append(w, []string{"state", "exclude"}[r.IntN(2)], states[r.IntN(len(states))])
	}
	if r.IntN(3) == 0 && kind != "xdp" {
		if kind == "" {
			kind = []string{"", "", "", "unix", "link", "netlink", "vsock", "inet", "inet6"}[r.IntN(9)]
			if strings.Contains(strings.Join(w, " "), "-4") || strings.Contains(strings.Join(w, " "), "-6") {
				kind = ""
			}
		}
		w = append(w, randomFilter(r, kind, 3)...)
	}
	return strings.Join(strings.Fields(strings.Join(w, " ")), " ")
}

// randomFilter returns the words of a random expression, whose addresses have
// the kind kind. The kinds do not mix: the reference then keeps the last one.
func randomFilter(r *rand.Rand, kind string, depth int) []string {
	if depth > 0 {
		switch r.IntN(6) {
		case 0:
			return append(append(randomFilter(r, kind, depth-1), []string{"and", "or", "&&", "||", ""}[r.IntN(5)]), randomFilter(r, kind, depth-1)...)
		case 1:
			return append([]string{"not"}, randomFilter(r, kind, depth-1)...)
		case 2:
			return append(append([]string{`\(`}, randomFilter(r, kind, depth-1)...), `\)`)
		}
	}
	ops := []string{"=", "!=", `\>`, `\<`, `\>=`, `\<=`, "eq", "neq", "gt", "lt", "geq", "leq", ""}
	var ports, addrs []string
	switch kind {
	case "unix":
		ports, addrs = []string{"unix:*"}, []string{"unix:/run/*", "unix:@*", "unix:", "unix:*", "unix:/tmp/a*"}
	case "link":
		ports, addrs = []string{"link:lo", "link:200", "link:*"}, []string{"link:arp", "link:ip:lo", "link:*", "link:all", "link:4660"}
	case "netlink":
		ports, addrs = []string{"netlink:kernel", "netlink:2400", "netlink:*"}, []string{"netlink:*", "netlink:rtnl", "netlink:0:2400", "netlink:rtnl:kernel", "netlink:4"}
	case "vsock":
		// The reference does not compare the context.
		ports, addrs = []string{"vsock:1024", "vsock:*"}, []string{"vsock:*:1024", "vsock:*"}
	case "inet":
		ports, addrs = []string{"inet:22", "inet:*"}, []string{"inet:127.0.0.1", "inet:*", "inet:127/8", "inet:*:22"}
	case "inet6":
		ports, addrs = []string{"inet6:22", "inet6:*"}, []string{"inet6:[::1]", "inet6:*", "inet6:[::1]:22"}
	default:
		ports = []string{":22", "80", ":443", "1024", ":40001", "0", ":1", "*", ":6000", "58"}
		addrs = []string{"127.0.0.1", "127/8", "127.0.0.1:22", "*:22", "*", ":80", "10.0.0.0/8:443", "localhost"}
	}
	port, addr := ports[r.IntN(len(ports))], addrs[r.IntN(len(addrs))]
	if strings.HasSuffix(port, "*") {
		// The reference compares the port * as the number -1.
		ops = []string{"=", "!="}
	}
	switch r.IntN(8) {
	case 0, 1:
		return []string{"sport", ops[r.IntN(len(ops))], port}
	case 2:
		return []string{"dport", ops[r.IntN(len(ops))], port}
	case 3, 4:
		return []string{"src", addr}
	case 5:
		return []string{"dst", addr}
	case 6:
		return [][]string{{"dev", "lo"}, {"dev", "!=", "lo"}, {"dev", "=", "if200"}, {"dev", "200"}}[r.IntN(4)]
	}
	return [][]string{{"fwmark", "=", "0"}, {"fwmark", "51"}, {"fwmark", "!=", "0x1/0x3"}, {"autobound"}}[r.IntN(4)]
}

// TestReference compares the applet with the reference on random sockets and
// random options, with the flag -random.
func TestReference(t *testing.T) {
	if *random == 0 {
		t.Skip("the flag -random is not there")
	}
	ref := newReference(t)
	bad := 0
	for i := range *random {
		n := *seed + uint64(i)
		r := rand.New(rand.NewPCG(n, 0))
		d, run := randomDumps(r), randomRun(r)
		got, want := runSS(t, d, run), ref.run(t, d, run)
		if got != want {
			if bad++; bad <= *shown {
				t.Errorf("seed %d: %s", n, difference(got, want))
			}
		}
	}
	t.Logf("%d of %d runs differ", bad, *random)
}

// TestLive compares the applet with the reference on real sockets, in a
// namespace of the network.
func TestLive(t *testing.T) {
	needReference(t)
	// The table of netlink holds the socket of ss itself, which is another one
	// in each run.
	sockettest.Live(t, Ss, []string{
		"ss -n", "ss -an -A all,!netlink", "ss -tulpn", "ss -tan6", "ss -xanp", "ss -xl", "ss -wane", "ss -tanemp", "ss -tuane --cgroup --tos --inet-sockopt",
		"ss -tan state established ( dport = :22 or sport = :443 )", "ss -tan autobound", "ss -tuan not autobound", "ss -xa src unix:@hail*",
		"ss -tn src 127.0.0.0/8 and not dport = 22", "ss -tan state listening", "ss -4", "ss -uan src [::1]",
	})
}
