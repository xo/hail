//go:build linux && !tinygo

package lsns

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"maps"
	"math/rand/v2"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

var record = flag.Bool("record", false, "write testdata/golden.yaml with the answers of lsns of util-linux")

// script puts the files of the test over those of the host, in a namespace.
const script = `for f in etc/passwd etc/nsswitch.conf run; do mount --bind "$0/$f" "/$f" || exit 99; done
export LD_PRELOAD="$1"; shift; cd / && mount --bind "$0/proc" /proc && exec "$@"`

// needReference skips the test when the program lsns on PATH is not the
// reference, or when the system gives this user no namespace. Ubuntu refuses
// one to a user without rights.
func needReference(t *testing.T) {
	t.Helper()
	if b, err := exec.Command("lsns", "--version").Output(); err != nil || strings.TrimSpace(string(b)) != "lsns from util-linux 2.42.4" {
		t.Skip("the program lsns on PATH is not lsns of util-linux 2.42.4")
	}
	if out, err := exec.Command("unshare", "-rmn", "true").CombinedOutput(); err != nil {
		t.Skipf("no namespace: %v: %s", err, out)
	}
}

// newShim compiles the library that stands for the kernel, and returns its
// path.
func newShim(t *testing.T) string {
	t.Helper()
	needReference(t)
	shim := filepath.Join(t.TempDir(), "shim.so")
	if b, err := exec.Command("cc", "-shared", "-fPIC", "-O", "-o", shim, "testdata/shim.c", "-ldl").CombinedOutput(); err != nil {
		t.Skipf("no library in place of the kernel: %v: %s", err, b)
	}
	return shim
}

// runReference runs the reference on s, for the case run.
func runReference(t *testing.T, shim, run string, s *scene, env, args []string) answer {
	t.Helper()
	dir := t.TempDir()
	files := s.files()
	for _, name := range slices.Sorted(maps.Keys(files)) {
		to := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
			t.Fatal(err)
		}
		var err error
		if strings.HasSuffix(name, "/") {
			err = os.Symlink(files[name], to)
		} else {
			err = os.WriteFile(to, []byte(files[name]), 0o644)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "unshare", append([]string{"-rmn", "sh", "-c", script, dir, shim}, args...)...)
	cmd.Env = append([]string{"PATH=" + os.Getenv("PATH"), "LC_ALL=C.UTF-8"}, env...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	status := cmd.ProcessState.ExitCode()
	if ctx.Err() != nil || status == 99 || status < 0 || status > 128 {
		t.Fatalf("%s: %v: %s", run, err, stderr.String())
	}
	return newAnswer(run, stdout.String(), stderr.String(), status)
}

// TestRecord writes the answers of the reference to the cases, with the flag
// -record.
func TestRecord(t *testing.T) {
	if !*record {
		t.Skip("the flag -record is not there")
	}
	shim := newShim(t)
	var runs []string
	readYAML(t, "cases.yaml", &runs)
	b := []byte("# The answers of lsns of util-linux 2.42.4 to cases.yaml, which TestRecord\n# writes. Do not edit.\n")
	lines := func(name string, list []string) {
		if len(list) > 0 {
			b = fmt.Appendf(b, "  %s:\n", name)
		}
		for _, l := range list {
			b = fmt.Appendf(b, "  - %q\n", l)
		}
	}
	for _, run := range runs {
		s, env, args := split(run)
		a := runReference(t, shim, run, s, env, args)
		b = fmt.Appendf(b, "- run: %q\n", run)
		lines("stdout", a.Stdout)
		lines("stderr", a.Stderr)
		b = fmt.Appendf(b, "  status: %d\n", a.Status)
	}
	if err := os.WriteFile(filepath.Join("testdata", "golden.yaml"), b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestRandom compares lsns with the reference on random systems.
func TestRandom(t *testing.T) {
	if testing.Short() {
		t.Skip("short")
	}
	shim := newShim(t)
	r := rand.New(rand.NewPCG(287, 0))
	for i := range 40 {
		s := randomScene(r)
		args := []string{"lsns"}
		for range r.IntN(3) {
			args = append(args, []string{"-n", "-W", "-u", "-l", "-P", "-T", "-Tparent", "-Tprocess", "-t" + kinds[r.IntN(len(kinds))], "--output-all"}[r.IntN(10)])
		}
		switch r.IntN(6) {
		case 0:
			args = append(args, "-r")
		case 1:
			// The reference writes only the first mount in JSON.
			args = append(args, "-J", "-o", "NS,TYPE,PID,PPID,NPROCS,UID,USER,PNS,ONS,NETNSID,COMMAND")
		case 2:
			// The reference cannot filter the processes of one namespace.
			ids := slices.Sorted(maps.Keys(s.ns))
			args = append(args, fmt.Sprint(ids[r.IntN(len(ids))]))
		default:
			args = append(args, "-Q", randomFilter(r, s, 2))
		}
		env := []string{fmt.Sprintf("HAIL_COLS=%d", 30+r.IntN(120))}
		run := fmt.Sprintf("the system %d, %s: %s", i, env[0], strings.Join(args, " "))
		stdout, stderr, st := runScene(t, s, env, args)
		compare(t, newAnswer(run, stdout, stderr, st), runReference(t, shim, run, s, env, args))
	}
}

// randomFilter returns a filter for the namespaces of s.
func randomFilter(r *rand.Rand, s *scene, depth int) string {
	pick := func(list ...string) string { return list[r.IntN(len(list))] }
	if depth > 0 {
		switch r.IntN(4) {
		case 0:
			return "!(" + randomFilter(r, s, depth-1) + ")"
		case 1:
			return randomFilter(r, s, depth-1) + pick(" && ", " || ") + randomFilter(r, s, depth-1)
		}
	}
	op := pick("==", "!=", "<", "<=", ">", ">=")
	ids := slices.Sorted(maps.Keys(s.ns))
	switch r.IntN(6) {
	case 0:
		return pick("NS", "PNS", "ONS") + op + fmt.Sprint(ids[r.IntN(len(ids))])
	case 1:
		return pick("PID", "PPID") + op + fmt.Sprint(s.procs[r.IntN(len(s.procs))].pid)
	case 2:
		return pick("NPROCS", "UID") + op + pick("0", "1", "2.5", "7")
	case 3:
		return pick("TYPE", "USER", "COMMAND", "PATH", "NSFS", "NETNSID") + pick(" =~ ", " !~ ") + pick("'net|user'", "'bob'", "'word'", "'[0-9]$'", "'^$'")
	case 4:
		return pick("", "!") + pick("NSFS", "PATH", "PPID", "UID", "NETNSID", "COMMAND")
	}
	return "TYPE" + pick("==", "!=") + pick("'user'", "'net'", "'pid'", "'mnt'")
}

// randomScene returns a system with a tree of user namespaces, and others that
// they own.
func randomScene(r *rand.Rand) *scene {
	s := &scene{ns: make(map[int64]testNS), passwd: "root:x:0:0::/root:/bin/sh\nbob:x:7:7::/:/bin/sh\n"}
	ids := r.Perm(200)
	next := func() int64 {
		id := int64(1000 + ids[0])
		ids = ids[1:]
		return id
	}
	pick := func(list []int64) int64 { return list[r.IntN(len(list))] }
	users, pids := []int64{next()}, []int64{next()}
	s.ns[users[0]] = testNS{"user", hidden, hidden, 0, -1}
	s.ns[pids[0]] = testNS{"pid", users[0], hidden, 0, -1}
	for range r.IntN(6) {
		id, up := next(), pick(users)
		s.ns[id] = testNS{"user", up, up, r.IntN(9), -1}
		users = append(users, id)
	}
	for range r.IntN(5) {
		id := next()
		s.ns[id] = testNS{"pid", pick(users), pick(pids), 0, -1}
		pids = append(pids, id)
	}
	byKind := map[string][]int64{"user": users, "pid": pids}
	for range 3 + r.IntN(12) {
		id, kind := next(), []string{"mnt", "net", "net", "uts", "ipc", "cgroup", "time"}[r.IntN(7)]
		s.ns[id] = testNS{kind, pick(users), hidden, 0, r.IntN(4) - 1}
		byKind[kind] = append(byKind[kind], id)
	}
	for i := range 1 + r.IntN(8) {
		p := testProc{pid: 1 + i*r.IntN(50) + i, uid: r.IntN(9), comm: "name", cmd: strings.Repeat("word ", r.IntN(12))}
		if len(s.procs) > 0 {
			p.pid = s.procs[len(s.procs)-1].pid + 1 + r.IntN(400)
			p.ppid = s.procs[r.IntN(len(s.procs))].pid
		}
		p.cmd = strings.TrimSpace(p.cmd)
		for _, kind := range slices.Sorted(maps.Keys(byKind)) {
			if r.IntN(5) > 0 {
				p.ns = append(p.ns, pick(byKind[kind]))
			}
		}
		for range r.IntN(3) {
			if nets := byKind["net"]; len(nets) > 0 {
				p.socks = append(p.socks, pick(nets))
			}
		}
		s.procs = append(s.procs, p)
	}
	all := slices.Sorted(maps.Keys(s.ns))
	for i := range r.IntN(5) {
		s.mounts = append(s.mounts, testMount{pick(all), fmt.Sprintf("/run/ns/%d", i)})
	}
	return s
}

// liveScript makes namespaces that a process, a mount and a socket keep, and
// writes the answers of the reference and of the program $0 to the folder $1.
// The other arguments are the command lines.
const liveScript = `dir=$1; shift
mount -t tmpfs none /mnt || exit 99
: > /mnt/one; : > /mnt/two; : > "/mnt/a b"
unshare --net=/mnt/one true && unshare --uts="/mnt/a b" true && mount --bind /mnt/one /mnt/two || exit 99
sleep 60 & unshare -n sleep 60 & net=$!
unshare -Ui sleep 60 & user=$!
unshare -Urp --fork sleep 60 &
LSNS_TEST=socket "$0" > /mnt/ready &
i=0
until [ -s /mnt/ready ] && [ "$(cat /proc/[0-9]*/comm | grep -cx sleep)" = 4 ]; do
	i=$((i + 1)); [ $i -lt 200 ] || exit 99; sleep 0.05
done
i=0
for run; do
	i=$((i + 1)); eval "set -- $run"
	lsns "$@" > "$dir/$i.want" 2>&1; echo "status $?" >> "$dir/$i.want"
	LSNS_TEST=run "$0" "$@" > "$dir/$i.got" 2>&1; echo "status $?" >> "$dir/$i.got"
done
kill $(jobs -p)
exit 0
`

// TestMain lets the test binary be lsns, or a process with a socket in a
// namespace of the network that it left, for liveScript.
func TestMain(m *testing.M) {
	switch os.Getenv("LSNS_TEST") {
	case "run":
		inv := &applet.Invocation{
			Args: append([]string{"lsns"}, os.Args[1:]...), Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr,
			FS: vfs.OS(), Dir: "/", Env: applet.Environ(os.Environ()), Host: applet.SystemHost(),
		}
		os.Exit(Lsns.Run(context.Background(), inv).Status)
	case "socket":
		if err := holdSocket(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	os.Exit(m.Run())
}

// holdSocket opens a socket in a new namespace of the network, goes back to
// the first one, and waits.
func holdSocket() error {
	runtime.LockOSThread()
	old, err := os.Open("/proc/thread-self/ns/net")
	if err != nil {
		return err
	}
	defer old.Close()
	if err := unix.Unshare(unix.CLONE_NEWNET); err != nil {
		return err
	}
	l, err := net.ListenUDP("udp4", &net.UDPAddr{})
	if err != nil {
		return err
	}
	defer l.Close()
	if err := unix.Setns(int(old.Fd()), unix.CLONE_NEWNET); err != nil {
		return err
	}
	fmt.Println("ready")
	time.Sleep(time.Minute)
	return nil
}

// TestLive compares lsns with the reference on the namespaces of the system,
// in a namespace of processes where nothing changes.
func TestLive(t *testing.T) {
	needReference(t)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	runs := []string{
		"", "--output-all", "-T", "-Tparent", "-T --output-all", "-Tparent -r --output-all", "-P", "-P -T", "-t net", "-t net -W", "-t uts -o NS,NSFS,TYPE", "-t user -T", "-t pid -Tparent",
		"-J -o NS,TYPE,PATH,NPROCS,PID,PPID,COMMAND,UID,USER,NETNSID,PNS,ONS", "-p $net", "-p $user -T", "-n -p 1", "-Q 'NPROCS == 1'", "-T -Q 'TYPE != \"user\"'", "-P -Q 'NSFS =~ \"one\"'", `"$(stat -Lc %i /proc/$net/ns/net)"`, `"$(stat -Lc %i /proc/$user/ns/user)" -J`, "1",
	}
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "unshare", append([]string{"-Urmnpf", "--kill-child", "--mount-proc", "sh", "-c", liveScript, self, dir}, runs...)...)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "LC_ALL=C.UTF-8"}
	switch out, err := cmd.CombinedOutput(); {
	case cmd.ProcessState != nil && cmd.ProcessState.ExitCode() == 99:
		t.Skipf("no namespaces: %s", out)
	case err != nil:
		t.Fatalf("%v: %s", err, out)
	}
	for i, run := range runs {
		read := func(name string) answer {
			b, err := os.ReadFile(filepath.Join(dir, fmt.Sprintf("%d.%s", i+1, name)))
			if err != nil {
				t.Fatal(err)
			}
			return newAnswer("lsns "+run, string(b), "", 0)
		}
		if i == 0 {
			t.Logf("lsns:\n%s", strings.Join(read("want").Stdout, "\n"))
		}
		compare(t, read("got"), read("want"))
	}
}
