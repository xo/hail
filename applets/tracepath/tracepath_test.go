package tracepath

import (
	"bytes"
	"context"
	"errors"
	"net"
	"net/netip"
	"os"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/goccy/go-yaml"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
)

// testCase is a run of testdata/cases.yaml.
type testCase struct {
	Name    string
	Args    []string
	Answers []rule
}

// rule is one answer of the network. testdata/cases.yaml says what each
// field means.
type rule struct {
	TTL, Nth, Above, Below int
	More                   bool
	Type, Code, MTU, Back  int
	From                   string
	// After is the time to the answer in milliseconds, 1 without it.
	After int
}

// matches reports whether the rule r answers the packet nth of the size
// size with the time to live ttl.
func (r rule) matches(ttl, nth, size int) bool {
	return (r.TTL == ttl || r.More && ttl > r.TTL) && (r.Nth == 0 || r.Nth == nth) &&
		size > r.Above && (r.Below == 0 || size <= r.Below)
}

// back returns the time to live of the answer to a packet with the time to
// live ttl.
func (r rule) back(ttl int) int {
	if r.Back != 0 {
		return r.Back
	}
	return 65 - ttl
}

// answer returns the answer of the part Pinger for the rule r.
func (r rule) answer(q applettest.PingRequest) applettest.PingReply {
	a := applet.PingAnswer{Seq: q.Seq, From: q.Dst, Type: r.Type, Code: r.Code, Info: uint32(r.MTU), TTL: r.back(q.TTL)}
	if r.From != "" {
		a.From = netip.MustParseAddr(r.From)
	}
	switch six := q.Dst.Is6(); {
	case r.Type == -1, !six && r.Type == 0, six && r.Type == 129:
		a.Kind = applet.PingReply
	case !six && r.Type == 11, six && r.Type == 3:
		a.Kind = applet.PingExceeded
	case !six && r.Type == 3, six && r.Type <= 2:
		a.Kind = applet.PingUnreachable
	default:
		a.Kind = applet.PingOther
	}
	return applettest.PingReply{After: time.Duration(max(r.After, 1)) * time.Millisecond, Answer: a}
}

// hosts holds the names of the network of a test.
var hosts = map[string]string{
	"10.0.1.2": "a-router-with-a-name-that-is-longer-than-its-column.example",
	"10.0.2.2": "two.example",
	"10.9.0.3": "target.example",
}

// resolver finds the names of hosts.
type resolver struct{}

func (resolver) Lookup(_ context.Context, network, host string) ([]string, error) {
	for a, name := range hosts {
		if name == host && network != "ip6" {
			return []string{a}, nil
		}
	}
	return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
}

func (resolver) LookupAddr(_ context.Context, addr string) (string, error) {
	switch name, ok := hosts[addr]; {
	case addr == "10.0.99.2":
		return "bad\x1b[2Jname", nil
	case ok:
		return name, nil
	}
	return "", errors.New("no name")
}

func (resolver) LookupCNAME(_ context.Context, host string) (string, error) { return host, nil }

// headerSize returns the size of the headers of a packet to a.
func headerSize(a netip.Addr) int {
	if a.Is6() {
		return 48
	}
	return 28
}

// newNet returns a network that answers as rules say.
func newNet(rules []rule) *applettest.PingNet {
	n := applettest.NewPingNet(time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC))
	n.MTU = 1500
	count := make(map[int]int)
	n.Answer = func(q applettest.PingRequest) (replies []applettest.PingReply) {
		count[q.TTL]++
		for _, r := range rules {
			if r.matches(q.TTL, count[q.TTL], len(q.Data)+headerSize(q.Dst)) {
				replies = append(replies, r.answer(q))
			}
		}
		return replies
	}
	return n
}

// echo hides the part PathPinger of a network, as the systems other than
// Linux lack it.
type echo struct{ applet.Pinger }

// result is what a run gives.
type result struct {
	// Name is the name of the case.
	Name string
	// Stdout and Stderr hold the lines of the output, with the times
	// masked.
	Stdout, Stderr []string `yaml:",omitempty"`
	Status         int
	// Sent holds the time to live, the size and the port of each packet.
	Sent []string `yaml:",omitempty"`
}

// times matches a time with the blanks before it.
var times = regexp.MustCompile(` *[0-9]+\.[0-9]{3}ms`)

// lines returns the lines of s with each time masked, so that its columns
// stay.
func lines(s string) []string {
	if s == "" {
		return nil
	}
	s = times.ReplaceAllStringFunc(s, func(m string) string { return strings.Repeat("#", len(m)) })
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}

// runOn runs tracepath with args on the network n through the part pinger.
func runOn(t *testing.T, n *applettest.PingNet, pinger applet.Pinger, args ...string) (stdout, stderr string, res applet.Result) {
	t.Helper()
	var out, msg bytes.Buffer
	inv := &applet.Invocation{
		Args: append([]string{"tracepath"}, args...), Stdin: strings.NewReader(""), Stdout: &out, Stderr: &msg,
		Applet: "tracepath", Env: applet.Environ{"LC_ALL=C"},
		Host: applet.Host{Pinger: pinger, Clock: n, Resolver: resolver{}},
	}
	res = Tracepath.Run(t.Context(), inv)
	return out.String(), msg.String(), res
}

// readCases reads testdata/cases.yaml.
func readCases(t *testing.T) []testCase {
	t.Helper()
	var cases []testCase
	readYAML(t, "testdata/cases.yaml", &cases)
	return cases
}

// readYAML reads the file name into to.
func readYAML(t *testing.T, name string, to any) {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	if err := yaml.Unmarshal(b, to); err != nil {
		t.Fatal(err)
	}
}

// readGolden reads the answers of iputils by the name of the case.
func readGolden(t *testing.T) map[string]result {
	t.Helper()
	var list []result
	readYAML(t, "testdata/golden.yaml", &list)
	m := make(map[string]result)
	for _, r := range list {
		m[r.Name] = r
	}
	return m
}

// equal compares the answer got with that of iputils.
func equal(t *testing.T, got, want result) {
	t.Helper()
	b, err := yaml.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	w, err := yaml.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(b, w) {
		t.Errorf("got:\n%s\nwant:\n%s", b, w)
	}
}

// TestGolden compares the answers to testdata/cases.yaml with those of
// tracepath of iputils. The network answers as the part of Linux does.
func TestGolden(t *testing.T) {
	golden := readGolden(t)
	for _, c := range readCases(t) {
		t.Run(c.Name, func(t *testing.T) {
			want, ok := golden[c.Name]
			if !ok {
				t.Fatal("no answer of iputils: run the test with -record")
			}
			n := newNet(c.Answers)
			stdout, stderr, res := runOn(t, n, n, c.Args...)
			got := result{Name: c.Name, Stdout: lines(stdout), Stderr: lines(stderr), Status: res.Status}
			for _, q := range n.Sent() {
				if size := len(q.Data) + headerSize(q.Dst); size <= n.MTU {
					got.Sent = append(got.Sent, sent(q.TTL, size, q.Port))
				}
			}
			equal(t, got, want)
		})
	}
}

// sent returns the text of a packet in the golden file.
func sent(ttl, size, port int) string {
	return "ttl " + strconv.Itoa(ttl) + " size " + strconv.Itoa(size) + " port " + strconv.Itoa(port)
}

// row returns a line of the output for the host host with the time ms.
func row(ttl, host, ms, rest string) string {
	return " " + ttl + ":  " + host + strings.Repeat(" ", 51-len(host)) + strings.Repeat(" ", 8-len(ms)) + ms + "ms " + rest + "\n"
}

// TestOutput checks what the golden file does not hold: the times, and what
// hail does in another way than iputils. docs/APPLETS.md lists each
// difference.
func TestOutput(t *testing.T) {
	const local = " 1?: [LOCALHOST]                      pmtu 1500\n"
	one := rule{TTL: 1, Type: 11, From: "10.0.1.2", After: 5}
	first := local + row("1", "10.0.1.2", "5.000", "") + row("1", "10.0.1.2", "5.000", "")
	host := rule{TTL: 1, More: true, Type: 3, Code: 3, After: 1234}
	tests := []struct {
		name  string
		rules []rule
		args  string
		want  string
	}{
		{
			"a time of a second", []rule{one, {TTL: 2, Type: 3, Code: 3, After: 999}}, "-n 10.9.0.3",
			first + row("2", "10.9.0.3", "999.000", "reached") + "     Resume: pmtu 1500 hops 2 back 2 \n",
		},
		{
			"an answer after a second try has the time of its own packet",
			[]rule{one, {TTL: 2, Nth: 1, Type: 11, From: "10.0.2.2", After: 1500}, {TTL: 3, Type: 3, Code: 3}}, "-n 10.9.0.3",
			first + row("2", "10.0.2.2", "1500.000", "") + row("3", "10.9.0.3", "1.000", "reached") + "     Resume: pmtu 1500 hops 3 back 3 \n",
		},
		{
			"a late answer of the router before is not of this one",
			[]rule{one, {TTL: 1, Nth: 1, Type: 11, From: "10.0.1.2", After: 1200}, {TTL: 2, Nth: 3, Type: 11, From: "10.0.2.2"}, {TTL: 3, Type: 3, Code: 3}}, "-n 10.9.0.3",
			first + row("2", "10.0.2.2", "1.000", "") + row("3", "10.9.0.3", "1.000", "reached") + "     Resume: pmtu 1500 hops 3 back 3 \n",
		},
		{
			"a router that gives no MTU",
			[]rule{one, {TTL: 2, Above: 1423, Type: 3, Code: 4, From: "10.0.1.2", Back: 64}, {TTL: 2, Below: 1423, Type: 11, From: "10.0.2.2"}, {TTL: 3, Type: 3, Code: 3}}, "-n 10.9.0.3",
			first + row("2", "10.0.1.2", "1.000", "pmtu 1423") + row("2", "10.0.2.2", "1.000", "") + row("3", "10.9.0.3", "1.000", "reached") + "     Resume: pmtu 1423 hops 3 back 3 \n",
		},
		{
			"a router that gives no MTU and no other answer",
			[]rule{one, {TTL: 2, Above: 1423, Type: 3, Code: 4, From: "10.0.1.2", Back: 64}, {TTL: 3, Type: 3, Code: 3}}, "-n 10.9.0.3",
			first + row("2", "10.0.1.2", "1.000", "pmtu 1423") + " 2:  no reply\n" + row("3", "10.9.0.3", "1.000", "reached") + "     Resume: pmtu 1423 hops 3 back 3 \n",
		},
		{
			"a control character in a name", []rule{{TTL: 1, Type: 11, From: "10.0.99.2"}, {TTL: 2, Type: 3, Code: 3}}, "-l 100 10.9.0.3",
			row("1", `bad\033[2Jname`, "1.000", "") + row("2", "target.example", "1.000", "reached") + "     Resume: pmtu 100 hops 2 back 2 \n",
		},
		{
			"a redirect", []rule{{TTL: 1, Type: 5, From: "10.0.1.2"}, {TTL: 1, Type: 3, Code: 3, After: 2}}, "-n -l 100 10.9.0.3",
			row("1", "10.9.0.3", "2.000", "reached") + "     Resume: pmtu 100 hops 1 back 1 \n",
		},
		{
			"a host that is slower than the wait", []rule{host}, "-n -l 100 -m 1 10.9.0.3",
			row("1", "10.9.0.3", "1234.000", "reached") + "     Resume: pmtu 100 hops 1 back 1 \n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			n := newNet(tt.rules)
			stdout, stderr, res := runOn(t, n, n, strings.Fields(tt.args)...)
			if stdout != tt.want || stderr != "" || res.Status != 0 {
				t.Errorf("status %d, stderr %q\ngot:\n%s\nwant:\n%s", res.Status, stderr, stdout, tt.want)
			}
		})
	}
}

// TestEcho runs tracepath on a system that has only echo requests.
func TestEcho(t *testing.T) {
	const local = " 1?: [LOCALHOST]                      pmtu 1500\n"
	first := local + row("1", "10.0.1.2", "1.000", "") + row("1", "10.0.1.2", "1.000", "")
	one := rule{TTL: 1, Type: 11, From: "10.0.1.2"}
	n := newNet([]rule{one, {TTL: 2, Above: 1000, Type: 3, Code: 4, From: "10.0.1.2"}, {TTL: 2, Below: 1000, Type: 11, From: "10.0.2.2"}, {TTL: 3, Type: 0}})
	stdout, stderr, res := runOn(t, n, echo{n}, "-n", "10.9.0.3")
	want := first + row("2", "10.0.1.2", "1.000", "pmtu 1000") + row("2", "10.0.2.2", "1.000", "") +
		row("3", "10.9.0.3", "1.000", "reached") + "     Resume: pmtu 1000 hops 3 back 3 \n"
	if stdout != want || stderr != "" || res.Status != 0 {
		t.Errorf("status %d, stderr %q\ngot:\n%s\nwant:\n%s", res.Status, stderr, stdout, want)
	}
	for _, q := range n.Sent() {
		if size := len(q.Data) + 28; size > n.MTU || q.Port != 0 {
			t.Errorf("a packet has %d bytes and the port %d", size, q.Port)
		}
	}
	// The answer of a host of IPv6 on Windows has no hop limit.
	n = newNet([]rule{{TTL: 1, Type: 129, Back: -1}})
	stdout, _, _ = runOn(t, n, echo{n}, "-n", "-l", "1400", "fd09::3")
	if want := row("1", "fd09::3", "1.000", "reached") + "     Resume: pmtu 1400 hops 1 \n"; stdout != want {
		t.Errorf("got:\n%s\nwant:\n%s", stdout, want)
	}
	for _, args := range [][]string{{"-p", "80", "10.9.0.3"}, {"10.9.0.3/80"}} {
		_, stderr, res = runOn(t, n, echo{n}, args...)
		if want := "tracepath: this system finds a path with ICMP, which has no ports\n"; stderr != want || res.Status != 1 {
			t.Errorf("%q gives %q and the status %d", args, stderr, res.Status)
		}
	}
}

// TestOpenErrors checks the messages of a socket that does not open.
func TestOpenErrors(t *testing.T) {
	tests := []struct {
		err            error
		stdout, stderr string
		status         int
	}{
		{applettest.PingError("connect", syscall.ENETUNREACH), " 1:  send failed\n     Resume: pmtu 65535 \n", "", 0},
		{applettest.PingError("socket", syscall.EPERM), "", "tracepath: socket: Operation not permitted: only root can send ICMP on this system\n", 1},
		{applettest.PingError("socket", syscall.EMFILE), "", "tracepath: socket: Too many open files\n", 1},
		{errors.ErrUnsupported, "", "tracepath: unsupported operation on this system\n", 1},
	}
	for _, tt := range tests {
		n := newNet(nil)
		n.RefuseOpen = func(applet.PingOptions) error { return tt.err }
		stdout, stderr, res := runOn(t, n, echo{n}, "10.9.0.3")
		if runtime.GOOS == "windows" {
			// The texts of the errors are those of the system.
			stderr, tt.stderr = "", ""
		}
		if stdout != tt.stdout || stderr != tt.stderr || res.Status != tt.status {
			t.Errorf("%v gives %q, %q and the status %d", tt.err, stdout, stderr, res.Status)
		}
	}
}

// TestUsage checks the command lines that are not right. iputils gives them
// the same status.
func TestUsage(t *testing.T) {
	for _, args := range [][]string{nil, {"-z", "10.9.0.3"}, {"-m"}, {"10.9.0.3", "10.9.0.4"}} {
		n := newNet(nil)
		stdout, stderr, res := runOn(t, n, n, args...)
		if stdout != "" || !strings.HasPrefix(stderr, "tracepath: ") || res.Status != usageStatus {
			t.Errorf("%q gives %q, %q and the status %d", args, stdout, stderr, res.Status)
		}
	}
}

// TestHostileMTU checks that a router that names another MTU in each answer
// does not hold tracepath.
func TestHostileMTU(t *testing.T) {
	n := newNet(nil)
	n.Answer = func(q applettest.PingRequest) []applettest.PingReply {
		return []applettest.PingReply{rule{Type: 3, Code: 4, MTU: 1000 + int(q.Seq)%2, From: "10.0.1.2"}.answer(q)}
	}
	stdout, _, res := runOn(t, n, n, "-n", "-m", "2", "10.9.0.3")
	if res.Status != 0 || !strings.Contains(stdout, "Too many hops") {
		t.Errorf("status %d, stdout %q", res.Status, stdout)
	}
	if got := len(n.Sent()); got > 2*maxRounds+2 {
		t.Errorf("tracepath sent %d packets", got)
	}
}

// TestInterrupt checks that the end of the context ends tracepath.
func TestInterrupt(t *testing.T) {
	n := newNet(nil)
	ctx, cancel := context.WithCancel(t.Context())
	n.At(1500*time.Millisecond, cancel)
	var out bytes.Buffer
	inv := &applet.Invocation{
		Args: []string{"tracepath", "-n", "10.9.0.3"}, Stdin: strings.NewReader(""), Stdout: &out, Stderr: &out,
		Host: applet.Host{Pinger: n, Clock: n},
	}
	res := Tracepath.Run(ctx, inv)
	if want := applet.Canceled(ctx); res != want {
		t.Errorf("result = %+v, want %+v", res, want)
	}
	if want := " 1?: [LOCALHOST]                      pmtu 1500\n"; out.String() != want {
		t.Errorf("output = %q, want %q", out.String(), want)
	}
	if _, closed := n.Opened(); closed != 1 {
		t.Errorf("%d sockets are closed", closed)
	}
}

// TestLoopback finds the path to this host on the system that runs the
// test.
func TestLoopback(t *testing.T) {
	for _, addr := range []string{"127.0.0.1", "::1"} {
		t.Run(addr, func(t *testing.T) {
			var out, msg bytes.Buffer
			inv := &applet.Invocation{
				Args: []string{"tracepath", "-n", addr}, Stdin: strings.NewReader(""), Stdout: &out, Stderr: &msg, Host: applet.SystemHost(),
			}
			res := Tracepath.Run(t.Context(), inv)
			if res.Status != 0 || strings.Contains(out.String(), "send failed") {
				reasons := []string{"only root", "don't fragment", "not supported", "unsupported"}
				if addr == "::1" || slices.ContainsFunc(reasons, func(s string) bool { return strings.Contains(msg.String(), s) }) {
					t.Skipf("no path to %s: %s%s", addr, out.String(), msg.String())
				}
				t.Fatalf("status %d\n%s%s", res.Status, out.String(), msg.String())
			}
			got := out.String()
			if !regexp.MustCompile(`(?m)^ 1:  `+regexp.QuoteMeta(addr)+` +[0-9]+\.[0-9]{3}ms reached$`).MatchString(got) ||
				!regexp.MustCompile(`(?m)^     Resume: pmtu [1-9][0-9]+ hops 1 (back 1 )?$`).MatchString(got) {
				t.Errorf("output:\n%s", got)
			}
			t.Log(got)
		})
	}
}
