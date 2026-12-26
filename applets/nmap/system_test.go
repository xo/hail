package nmap

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/proc"
	"github.com/xo/hail/vfs"
)

// TestMain lets the binary of the tests be the starter of the runs of the
// reference.
func TestMain(m *testing.M) {
	proc.RunStarter(os.Args)
	os.Exit(m.Run())
}

// runSystem runs args on the real network: the applet, or the program on PATH
// when cmd is nil. ok is false when there is no such program.
func runSystem(ctx context.Context, t *testing.T, cmd *applet.Command, env []string, args ...string) (r answerText, ok bool) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	inv := &applet.Invocation{
		Args: args, Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errOut, FS: vfs.OS(), Dir: dir,
		Env: append(applet.Environ{"LC_ALL=C", "PATH=" + os.Getenv("PATH")}, env...), Umask: 0o22, Host: applet.SystemHost(), Applet: "nmap",
		Runner: &applet.ProcessRunner{Umask: 0o22, Starter: self},
	}
	ctx, cancel := context.WithTimeout(ctx, 50*time.Second)
	defer cancel()
	var res applet.Result
	if cmd != nil {
		res = cmd.Run(ctx, inv)
	} else if res, err = inv.Runner.Run(ctx, inv, args); err != nil {
		return answerText{}, false
	}
	status := res.Status
	if res.Signal != 0 {
		status = 128 + int(res.Signal)
	}
	return answerText{out: plainVersion(out.String()), err: plainVersion(errOut.String()), status: status}, true
}

// listen opens a listener that takes each connection and closes it. The part
// Sockets gives it, because the package net of TinyGo has no listeners.
func listen(t *testing.T, network, addr string) (net.Listener, error) {
	t.Helper()
	l, err := applet.SystemHost().Sockets.Listen(context.Background(), network, addr)
	if err != nil {
		return nil, err
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	t.Cleanup(func() {
		_ = l.Close()
		<-done
	})
	return l, nil
}

// TestListeners scans listeners of this test on 127.0.0.1 and ::1, and ports
// that nothing listens on.
func TestListeners(t *testing.T) {
	for _, tt := range []struct {
		host string
		args []string
	}{{"127.0.0.1", nil}, {"::1", []string{"-6"}}} {
		t.Run(tt.host, func(t *testing.T) {
			var open, closed []string
			for i := range 4 {
				l, err := listen(t, "tcp", net.JoinHostPort(tt.host, "0"))
				if err != nil {
					t.Skipf("this system has no sockets here: %v", err)
				}
				_, port, err := net.SplitHostPort(l.Addr().String())
				if err != nil {
					t.Fatal(err)
				}
				if i%2 == 0 {
					open = append(open, port)
					continue
				}
				_ = l.Close()
				closed = append(closed, port)
			}
			for _, search := range [][]string{nil, {"-Pn"}} {
				args := slices.Concat([]string{"nmap", "-n", "-oG", "-", "-p", strings.Join(append(open, closed...), ",")}, search, tt.args, []string{tt.host})
				r, _ := runSystem(t.Context(), t, Nmap, nil, args...)
				if r.status != 0 || r.err != "" {
					t.Fatalf("%v: status %d, %q", args, r.status, r.err)
				}
				for _, p := range open {
					if !strings.Contains(r.out, p+"/open/tcp/") {
						t.Errorf("%v: the port %s is not open in %q", args, p, r.out)
					}
				}
				for _, p := range closed {
					if !strings.Contains(r.out, p+"/closed/tcp/") {
						t.Errorf("%v: the port %s is not closed in %q", args, p, r.out)
					}
				}
			}
		})
	}
}

// TestStop checks that a scan of the real network ends at once when its
// context ends.
func TestStop(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	from := time.Now()
	r, _ := runSystem(ctx, t, Nmap, nil, "nmap", "-n", "-Pn", "-T0", "-p", "1-9", "127.0.0.1")
	if took := time.Since(from); took > 10*time.Second || r.status == 0 {
		t.Errorf("status %d after %v", r.status, took)
	}
}

// TestOutcomes checks what an error of the system means.
func TestOutcomes(t *testing.T) {
	for _, tt := range []struct {
		err  error
		want outcome
	}{
		{os.ErrDeadlineExceeded, silent},
		{&net.OpError{Op: "dial", Err: os.ErrDeadlineExceeded}, silent},
		{errors.New("other"), failed},
		{fmt.Errorf("x: %w", applet.ErrNotFound), failed},
	} {
		if got := outcomeOf(tt.err); got != tt.want {
			t.Errorf("%v is %s, and want %s", tt.err, reasons[got], reasons[tt.want])
		}
	}
	for no, want := range outcomes {
		if got := outcomeOf(&net.OpError{Op: "dial", Err: os.NewSyscallError("connect", no)}); got != want {
			t.Errorf("%v is %s, and want %s", no, reasons[got], reasons[want])
		}
	}
	if got := echoError(fmt.Errorf("ICMP: %w", errors.ErrUnsupported)); got != noEcho {
		t.Errorf("a system without ICMP gives %s", reasons[got])
	}
	if runtime.GOOS == "windows" || len(outcomes) == 0 {
		return
	}
	if got := echoError(os.NewSyscallError("socket", syscall.EPERM)); got != noEcho {
		t.Errorf("a user without rights for ICMP gets %s", reasons[got])
	}
	if got := echoError(os.NewSyscallError("sendmsg", syscall.EHOSTUNREACH)); got != noHost {
		t.Errorf("a host with no way to it gives %s", reasons[got])
	}
}

// inside is the variable that tells TestInside that it runs in a network
// namespace of its own.
const inside = "HAIL_NMAP_INSIDE"

// TestReference runs TestInside in a network namespace of its own, so that
// the reference and the applet scan only the listeners of the test.
func TestReference(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("namespaces are a feature of Linux")
	}
	v, ok := runSystem(t.Context(), t, nil, nil, "nmap", "--version")
	if !ok || !strings.HasPrefix(v.out, "Nmap version 7.993 ") {
		t.Skip("nmap 7.993 is not on PATH")
	}
	if r, ok := runSystem(t.Context(), t, nil, nil, "unshare", "-rn", "ip", "link", "set", "lo", "up"); !ok || r.status != 0 {
		t.Skipf("this host gives no network namespace: %q", r.err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	r, ok := runSystem(t.Context(), t, nil, []string{inside + "=1"}, "unshare", "-rn", self, "-test.run=^TestInside$", "-test.v")
	if !ok || r.status != 0 || !strings.Contains(r.out, "--- PASS: TestInside") {
		t.Errorf("status %d\n%s%s", r.status, r.out, r.err)
	}
}

// changes hold the parts that differ between two runs or between the two
// programs, and what the test puts in their place.
var changes = []struct {
	re *regexp.Regexp
	to string
}{
	// the names of the programs, and the option that makes the reference
	// connect for a user that is root in the namespace
	{regexp.MustCompile(`Nmap 7\.993|nmap of hail VERSION`), "PROGRAM"},
	{regexp.MustCompile(` \( (connect scan, )?https://\S+ \)`), ""},
	{regexp.MustCompile(` version="[^"]*"( xmloutputversion)`), "$1"},
	{regexp.MustCompile(` (--|-&#45;)unprivileged`), ""},
	// lines that hail does not write (D93)
	{regexp.MustCompile(`(?m)^(Read data files from: .*|<\?xml-stylesheet .*|Some closed ports may be reported .*)\n`), ""},
	{regexp.MustCompile(`(?s)<hosthint>.*?</hosthint>\n`), ""},
	// the times
	{regexp.MustCompile(`[A-Z][a-z]{2} [A-Z][a-z]{2} [ 0-9]{2} \d\d:\d\d:\d\d \d{4}`), "DATE"},
	{regexp.MustCompile(`\d{4}-\d\d-\d\d \d\d:\d\d(:\d\d)? \S+`), "DATE"},
	{regexp.MustCompile(` at \d\d:\d\d\b`), " at TIME"},
	{regexp.MustCompile(`(start|time|starttime|endtime)="\d+"`), `$1="T"`},
	{regexp.MustCompile(`elapsed="[0-9.]+"`), `elapsed="T"`},
	{regexp.MustCompile(`[0-9.]+(s elapsed| seconds)`), "T$1"},
	{regexp.MustCompile(`for \d+s\n`), "for T\n"},
	{regexp.MustCompile(` \([0-9.]+s latency\)`), ""},
	{regexp.MustCompile(`(?m)^<times .*\n`), ""},
	// hail also sends an echo request to find a host
	{regexp.MustCompile(`(Host is up, received )[a-z-]+`), "${1}REASON"},
	{regexp.MustCompile(`(<status state="up" reason=")(syn-ack|conn-refused|echo-reply)`), "${1}REASON"},
	{regexp.MustCompile(`(Initiating Ping Scan at TIME\nScanning .*\[)[23]`), "${1}N"},
	// the names of the ports, which the normal form shows for ports whose
	// name is the same in each list
	{regexp.MustCompile(`(/tcp//)[^/]*///`), "${1}NAME///"},
	// the order in which the programs find the ports
	{regexp.MustCompile(`(?m)^Discovered open port .*\n`), ""},
	{regexp.MustCompile(`(?m)^Note: .*\n`), "NOTE\n"},
}

// TestInside compares the applet with nmap 7.993 on listeners in a network
// namespace. The arguments hold -n, because the reference aborts when no
// server of DNS answers.
func TestInside(t *testing.T) {
	if os.Getenv(inside) == "" {
		t.Skip("TestReference runs this test")
	}
	for _, args := range []string{"link set lo up", "addr add 10.9.0.1/24 dev lo"} {
		if r, ok := runSystem(t.Context(), t, nil, nil, append([]string{"ip"}, strings.Fields(args)...)...); !ok || r.status != 0 {
			t.Fatalf("ip %s: %q", args, r.err)
		}
	}
	for _, port := range []int{22, 80} {
		for network, host := range map[string]string{"tcp4": "0.0.0.0", "tcp6": "::1"} {
			if _, err := listen(t, network, net.JoinHostPort(host, strconv.Itoa(port))); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, args := range []string{
		"-p 22,23,25,80 10.9.0.1",
		"-p 22,23,25,80 -oG - 10.9.0.1",
		"-p 22,23,25,80 -oX - 10.9.0.1",
		"-p 22,23,25,80 -oN - 10.9.0.1",
		"-p 1-1000 10.9.0.0/30",
		"-p 1-1000 -oG - 10.9.0.0/30",
		"-p 1-1000 -oX - 10.9.0.0/30",
		"-p 100-200 10.9.0.1",
		"-p 100-200 -oG - 10.9.0.1",
		"-p 100-200 -oX - 10.9.0.1",
		"-p- 10.9.0.1",
		"-p 100-125 -oG - 10.9.0.1",
		"-p 100-124 -oG - -v 10.9.0.1",
		"-v -p 22,23 10.9.0.1",
		"-v -p 22,23 -oG - 10.9.0.0/31",
		"-v -p 22,23 -oX - 10.9.0.0/31",
		"-vv -p 22,23 10.9.0.1",
		"-vv -p 22,1000-1099 10.9.0.1",
		"--reason -p 22,23 10.9.0.0/31",
		"--open -p 22,23 10.9.0.0/31",
		"--open -p 23 10.9.0.0/31",
		"--open -p 22,23 -oG - 10.9.0.0/31",
		"--open -p 22,23 -oX - 10.9.0.0/31",
		"-Pn -p 22,23 10.9.0.1",
		"-Pn -p 22,23 -oX - 10.9.0.1",
		"-6 -p 22,23 ::1",
		"-6 -p 22,23 -oG - ::1",
		"-6 -p 22,23 -oX - ::1",
		"-p 22 10.8.0.1",
		"-v -p 22 10.8.0.1",
		"-v -p 22 -oG - 10.8.0.1",
		"-v -p 22 -oX - 10.8.0.1",
		"-Pn -p 22,23 --reason 10.8.0.1",
		"-Pn -p 1-100 -oX - 10.8.0.1",
		"-sn 10.9.0.0/30",
		"-sn -oG - 10.9.0.0/30",
		"-sn -oX - 10.9.0.0/30",
		"-sn -v 10.9.0.0/31 10.8.0.1",
		"-sL 10.9.0.0/30",
		"-sL -oG - 10.9.0.0/30",
		"-sL -oX - 10.9.0.0/30",
		"-sL -oG - 10.9.0-1,3.7-8",
		"-sL -oG - --exclude 10.9.0.1,10.9.0.4/30 10.9.0.0/29",
		"-r -p 22,23 -T4 --max-retries 1 --host-timeout 1m -oG - 10.9.0.1",
		"-p T:22,23 -oX - 10.9.0.1",
		"-p 20-30 --exclude-ports 24-29 -oG - 10.9.0.1",
	} {
		t.Run(args, func(t *testing.T) {
			plain := func(r answerText) string {
				s := r.out
				for _, c := range changes {
					s = c.re.ReplaceAllString(s, c.to)
				}
				return fmt.Sprintf("%sstatus %d\n", s, r.status)
			}
			words := append([]string{"-n", "-sT"}, strings.Fields(args)...)
			if strings.Contains(args, "-s") {
				words = slices.Delete(words, 1, 2)
			}
			got, _ := runSystem(t.Context(), t, Nmap, nil, append([]string{"nmap"}, words...)...)
			want, _ := runSystem(t.Context(), t, nil, nil, append([]string{"nmap", "--unprivileged"}, words...)...)
			if g, w := plain(got), plain(want); g != w {
				t.Errorf("hail wrote\n%s\nand the reference wrote\n%s\nThe errors are %q and %q", g, w, got.err, want.err)
			}
		})
	}
}
