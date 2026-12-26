package mtr

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/proc"
	"github.com/xo/hail/vfs"
)

// TestMain lets the binary of the tests be the starter of the runs of the
// reference.
func TestMain(m *testing.M) {
	proc.RunStarter(os.Args)
	os.Exit(m.Run())
}

// TestGolden runs the cases of mtr and compares the answers with mtr 0.96.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Mtr)
}

// names is the resolver of a test.
type testNames struct{}

func (testNames) Lookup(_ context.Context, network, host string) ([]string, error) {
	if host == "target.example" && network != "ip6" {
		return []string{"198.51.100.7"}, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
}

func (testNames) LookupAddr(_ context.Context, addr string) (string, error) {
	switch addr {
	case "198.51.100.7":
		return "target.example", nil
	case "203.0.113.1":
		return "bad\x1b[2J<&,\"name", nil
	}
	return "", errors.New("no name")
}

func (testNames) LookupCNAME(_ context.Context, host string) (string, error) { return host, nil }

// uid is the part Users of the user with the number of the value.
type uid int

func (u uid) IDs() (applet.IDs, error) { return applet.IDs{UID: int(u), EUID: int(u)}, nil }
func (uid) LookupUser(string, int, bool) (applet.User, error) {
	return applet.User{}, applet.ErrNotFound
}
func (uid) LookupGroup(string, int, bool) (applet.Group, error) {
	return applet.Group{}, applet.ErrNotFound
}

// node is the part System of a host with the name node.
type node struct{ applet.System }

func (node) Uname() (applet.Uname, error) { return applet.Uname{Nodename: "node"}, nil }

// start is the time of the first request of each test.
var start = time.Unix(1000000000, 0)

// router returns the address of the router with the time to live ttl.
func router(ttl int) netip.Addr {
	return netip.AddrFrom4([4]byte{203, 0, 113, byte(ttl)})
}

// path answers as a way with n routers before the host. The router ttl
// answers after ttl times 10 ms, and those of silent do not answer.
func path(n int, silent ...int) func(applettest.PingRequest) []applettest.PingReply {
	return func(r applettest.PingRequest) []applettest.PingReply {
		if slices.Contains(silent, r.TTL) {
			return nil
		}
		a := applet.PingAnswer{Kind: applet.PingExceeded, Type: 11, From: router(r.TTL), Seq: r.Seq, TTL: -1}
		if r.TTL > n {
			a.Kind, a.Type, a.From, r.TTL = applet.PingReply, 0, r.Dst, n+1
		}
		return []applettest.PingReply{{After: time.Duration(r.TTL) * 10 * time.Millisecond, Answer: a}}
	}
}

// invocation returns an invocation of mtr on the network n, that writes to
// out and errOut.
func invocation(n *applettest.PingNet, u uid, out, errOut io.Writer, args ...string) *applet.Invocation {
	return &applet.Invocation{
		Args: append([]string{"mtr"}, args...), Stdin: strings.NewReader(""), Stdout: out, Stderr: errOut,
		FS: applettest.System(vfs.NewMem()), Dir: "/w", Env: applet.Environ{"LC_ALL=C", "TZ=UTC0"}, Applet: "mtr",
		Host: applet.Host{Clock: n, Pinger: n, Resolver: testNames{}, Users: u, System: node{}},
	}
}

// runArgs runs mtr with the words of args as root, and returns its output.
func runArgs(t *testing.T, n *applettest.PingNet, args string) (stdout, stderr string, status int) {
	t.Helper()
	var out, errOut bytes.Buffer
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	res := Mtr.Run(ctx, invocation(n, 0, &out, &errOut, strings.Fields(args)...))
	if opened, closed := n.Opened(); len(opened) != closed {
		t.Errorf("mtr opened %d sockets and closed %d", len(opened), closed)
	}
	return out.String(), errOut.String(), res.Status
}

// TestReports checks each form of the output on a network in memory, whose
// times do not change. The text is what mtr 0.96 wrote for the same
// answers.
func TestReports(t *testing.T) {
	const head = "Start: 2001-09-09T01:46:40+0000\n" +
		"HOST: node                        Loss%   Snt   Last   Avg  Best  Wrst StDev\n"
	for _, tt := range []struct{ name, args, want string }{
		{
			"a report", "-n -r -c 2 198.51.100.7", head +
				"  1.|-- 203.0.113.1                0.0%     2   10.0  10.0  10.0  10.0   0.0\n" +
				"  2.|-- ???                       100.0     2    0.0   0.0   0.0   0.0   0.0\n" +
				"  3.|-- 203.0.113.3                0.0%     2   30.0  30.0  30.0  30.0   0.0\n" +
				"  4.|-- 198.51.100.7               0.0%     2   40.0  40.0  40.0  40.0   0.0\n",
		},
		{
			"a wide report with names and addresses", "-w -b -c 1 target.example", "Start: 2001-09-09T01:46:40+0000\n" +
				"HOST: node                             Loss%   Snt   Last   Avg  Best  Wrst StDev\n" +
				"  1.|-- bad\\033[2J<&,\"name (203.0.113.1)  0.0%     1   10.0  10.0  10.0  10.0   0.0\n" +
				"  2.|-- ???                              100.0     1    0.0   0.0   0.0   0.0   0.0\n" +
				"  3.|-- 203.0.113.3                       0.0%     1   30.0  30.0  30.0  30.0   0.0\n" +
				"  4.|-- target.example (198.51.100.7)     0.0%     1   40.0  40.0  40.0  40.0   0.0\n",
		},
		{
			"the last routers", "-n -r -c 1 -f 3 -m 3 -o SRD 198.51.100.7", "Start: 2001-09-09T01:46:40+0000\n" +
				"HOST: node                          Snt   Rcv Drop\n" +
				"  3.|-- 203.0.113.3                   1     1    0\n",
		},
		{
			"CSV", "-C -c 1 -m 2 target.example", "Mtr_Version,Start_Time,Status,Host,Hop,Ip,Loss%,Snt, ,Last,Avg,Best,Wrst,StDev,\n" +
				"MTR.0.96,1000000000,OK,target.example,1,\"bad\\033[2J<&,\"\"name\",0.00,1,0,10.00,10.00,10.00,10.00,0.00\n" +
				"MTR.0.96,1000000000,OK,target.example,2,???,100.00,1,1,0.00,0.00,0.00,0.00,0.00\n",
		},
		{
			"XML", "-x -c 1 -m 1 -o LN target.example", "<?xml version=\"1.0\" encoding=\"UTF-8\" standalone=\"yes\"?>\n" +
				"<MTR SRC=\"node\" DST=\"target.example\" TOS=\"0x0\" PSIZE=\"64\" BITPATTERN=\"0x00\" TESTS=\"1\">\n" +
				"    <HUB COUNT=\"1\" HOST=\"bad\\033[2J&lt;&amp;,&quot;name\">\n" +
				"        <Loss>0.0%</Loss>\n        <Last>10.0</Last>\n    </HUB>\n</MTR>\n",
		},
		{
			"JSON", "-n -j -c 1 -m 1 -Q 16 -s -100 -B -1 -o LSN 198.51.100.7", "{\n    \"report\": {\n        \"mtr\": {\n" +
				"            \"src\": \"node\",\n            \"dst\": \"198.51.100.7\",\n            \"tos\": 16,\n            \"tests\": 1,\n" +
				"            \"psize\": \"rand(28-100)\",\n            \"bitpattern\": \"rand(0x00-FF)\"\n        },\n        \"hubs\": [\n            {\n" +
				"                \"count\": 1,\n                \"host\": \"203.0.113.1\",\n                \"Loss%\": 0.0,\n" +
				"                \"Snt\": 1,\n                \"Last\": 10.0\n            }\n        ]\n    }\n}\n",
		},
		{
			"raw", "-n -l -c 2 -m 3 198.51.100.7", "x 0 33000\nh 0 203.0.113.1\np 0 10000 33000\nx 1 33001\nx 2 33002\n" +
				"h 2 203.0.113.3\np 2 30000 33002\nx 0 33003\np 0 10000 33003\nx 1 33004\nx 2 33005\np 2 30000 33005\n",
		},
		{
			"split", "-n -p -c 1 198.51.100.7", "1 203.0.113.1 0 1 1 10 10 10\n2 ???\n3 203.0.113.3 0 1 1 30 30 30\n4 ???\n" +
				"4 198.51.100.7 0 1 1 40 40 40\n",
		},
		{"no cycles", "-n -r -c 0 198.51.100.7", head},
	} {
		n := applettest.NewPingNet(start)
		n.Answer = path(3, 2)
		stdout, stderr, status := runArgs(t, n, tt.args)
		if stdout != tt.want || stderr != "" || status != 0 {
			t.Errorf("%s: mtr wrote %q and %q with status %d\nwant        %q", tt.name, stdout, stderr, status, tt.want)
		}
		if strings.Contains(tt.args, "-j") && !json.Valid([]byte(stdout)) {
			t.Errorf("%s: %q is not JSON", tt.name, stdout)
		}
		if strings.Contains(tt.args, "-x") {
			if err := xml.Unmarshal([]byte(stdout), new(struct{})); err != nil {
				t.Errorf("%s: %v", tt.name, err)
			}
		}
	}
}

// TestOrder checks the order and the times of the requests, which end a
// cycle in the way of mtr 0.96.
func TestOrder(t *testing.T) {
	ttls := func(n *applettest.PingNet) (all []int) {
		for _, r := range n.Sent() {
			all = append(all, r.TTL)
		}
		return all
	}
	seq := func(from, to int) (s []int) {
		for i := from; i <= to; i++ {
			s = append(s, i)
		}
		return s
	}
	none := func(applettest.PingRequest) []applettest.PingReply { return nil }
	for _, tt := range []struct {
		args   string
		answer func(applettest.PingRequest) []applettest.PingReply
		want   []int
	}{
		// The answer of the host comes after the request for the next
		// router went out, in the first cycle only.
		{"-c 2", path(2), []int{1, 2, 3, 4, 1, 2, 3}},
		{"-c 1", none, seq(1, 14)},
		{"-c 1 -U 1", none, seq(1, 3)},
		{"-c 1 -f 4 -U 2", none, seq(4, 7)},
		{"-c 1 -m 3", none, seq(1, 3)},
		{"-c 1 -m 999 -U 999", none, seq(1, 255)},
		{"-c 1 -m 0", path(2), seq(1, 1)},
	} {
		n := applettest.NewPingNet(start)
		n.Answer = tt.answer
		runArgs(t, n, "-n -r 198.51.100.7 "+tt.args)
		if got := ttls(n); !slices.Equal(got, tt.want) {
			t.Errorf("%s: mtr sent %v, want %v", tt.args, got, tt.want)
		}
	}
	n := applettest.NewPingNet(start)
	n.Answer = path(5)
	runArgs(t, n, "-n -r -c 2 -i 1.2 -G 3 198.51.100.7")
	sent := n.Sent()
	// Ten requests in an interval first, and then one for each router.
	if a, b := sent[1].At.Sub(sent[0].At), sent[8].At.Sub(sent[7].At); a != 120*time.Millisecond || b != 200*time.Millisecond {
		t.Errorf("mtr waits %v in the first cycle and %v in the second one", a, b)
	}
	if got := n.Now().Sub(sent[len(sent)-1].At); got != 3200*time.Millisecond {
		t.Errorf("mtr ended %v after the last request, want 3.2s", got)
	}
}

// TestStatistics checks the statistics of a router against values from the
// formulas.
func TestStatistics(t *testing.T) {
	var h hop
	for i, ms := range []int{10, 20, 15, 45} {
		h.send()
		h.answer(i, time.Duration(ms)*time.Millisecond)
	}
	h.send()
	if h.lost() != 0 || h.loss() != 0 {
		t.Error("a request on its way counts as lost")
	}
	h.waiting = false
	want := "20.0%    1     4     5  45.0  10.0  22.5  45.0  15.5  19.2 30.0 11.2 30.0 43.5"
	if got := strings.TrimSpace(h.row(orderOf("LDRSNBAWVGJMXI"))); got != want {
		t.Errorf("row = %q, want %q", got, want)
	}
	for range 2 * keep {
		h.send()
	}
	if len(h.times) != keep {
		t.Errorf("mtr keeps %d times, want %d", len(h.times), keep)
	}
	// An answer to a request that is too old changes no time.
	h.answer(0, time.Second)
	if slices.Max(h.times) != noAnswer {
		t.Error("an old answer changed a time")
	}
}

// TestUnreachable checks where the list ends for a message that a host is
// unreachable, and that a router with two addresses shows both.
func TestUnreachable(t *testing.T) {
	message := func(code int) func(applettest.PingRequest) []applettest.PingReply {
		return func(r applettest.PingRequest) []applettest.PingReply {
			return []applettest.PingReply{{After: time.Millisecond, Answer: applet.PingAnswer{
				Kind: applet.PingUnreachable, Type: 3, Code: code, From: router(9), Seq: r.Seq, TTL: -1,
			}}}
		}
	}
	for code, want := range map[int]int{1: 1, 3: 30, 13: 1} {
		n := applettest.NewPingNet(start)
		n.Answer = message(code)
		stdout, _, _ := runArgs(t, n, "-n -r -c 1 198.51.100.7")
		if got := strings.Count(stdout, "203.0.113.9"); got != want {
			t.Errorf("code %d: mtr shows %d routers, want %d", code, got, want)
		}
	}
	n := applettest.NewPingNet(start)
	i := 0
	n.Answer = func(r applettest.PingRequest) []applettest.PingReply {
		i++
		return []applettest.PingReply{{After: time.Millisecond, Answer: applet.PingAnswer{Kind: applet.PingExceeded, From: router(i % 3), Seq: r.Seq}}}
	}
	stdout, _, _ := runArgs(t, n, "-n -r -c 3 -m 1 -o S -E 2 198.51.100.7")
	if want := "  1.|-- 203.0.113.0                   3\n        203.0.113.1\n        203.0.113.2\n"; !strings.HasSuffix(stdout, want) {
		t.Errorf("stdout = %q, want the end %q", stdout, want)
	}
}

// TestErrors checks the messages of errors, and the hosts of a file.
func TestErrors(t *testing.T) {
	refuse := func(call string, no syscall.Errno) func(applet.PingOptions) error {
		return func(applet.PingOptions) error { return applettest.PingError(call, no) }
	}
	for _, tt := range []struct {
		args   string
		open   func(applet.PingOptions) error
		stderr string
	}{
		{"-r 198.51.100.7", refuse("connect", syscall.ENETUNREACH), "mtr: udp socket connect failed: Network is unreachable\n"},
		{"-r -a 192.0.2.9 198.51.100.7", refuse("bind", syscall.EADDRNOTAVAIL), "mtr: Address not available\n"},
		{"-r -I x0 198.51.100.7", refuse("SO_BINDTODEVICE x0", syscall.ENODEV), "mtr: no such interface\n"},
		{"-r 198.51.100.7", refuse("socket", syscall.EPERM), "mtr: socket: Operation not permitted\n" +
			"mtr: this system lets only root send ICMP, and hail is never setuid root\n"},
		{"-r 198.51.100.7", func(applet.PingOptions) error { return errors.ErrUnsupported }, "mtr: unsupported operation on this system\n"},
		{"-r -a ::1 198.51.100.7", nil, "mtr: invalid local address\n"},
		{"-u 198.51.100.7", nil, "mtr: --udp is not in hail: UDP in place of ICMP\n"},
		{"-e 198.51.100.7", nil, "mtr: --mpls is not in hail: the labels of MPLS\n"},
	} {
		n := applettest.NewPingNet(start)
		n.RefuseOpen = tt.open
		_, stderr, status := runArgs(t, n, tt.args)
		if stderr != tt.stderr || status != 1 {
			t.Errorf("%s: stderr = %q with status %d, want %q", tt.args, stderr, status, tt.stderr)
		}
	}

	n := applettest.NewPingNet(start)
	n.RefuseSend = func(applettest.PingRequest) error { return applettest.PingError("sendmsg", syscall.EMSGSIZE) }
	if _, stderr, status := runArgs(t, n, "-r 198.51.100.7"); stderr != "mtr: sendmsg: Message too long\n" || status != 1 {
		t.Errorf("stderr = %q with status %d", stderr, status)
	}
	// A route that is gone loses the requests, and mtr goes on.
	n = applettest.NewPingNet(start)
	n.RefuseSend = func(applettest.PingRequest) error { return applettest.PingError("sendmsg", syscall.ENETUNREACH) }
	if _, stderr, status := runArgs(t, n, "-r -c 1 198.51.100.7"); stderr != "" || status != 0 || len(n.Sent()) != 14 {
		t.Errorf("stderr = %q with status %d after %d requests", stderr, status, len(n.Sent()))
	}

	var out, errOut bytes.Buffer
	n = applettest.NewPingNet(start)
	inv := invocation(n, 1000, &out, &errOut, "-r", "-i", "0.5", "198.51.100.7")
	if res := Mtr.Run(t.Context(), inv); res.Status != 1 || errOut.String() != "mtr: non-root users cannot request an interval < 1.0 seconds\n" {
		t.Errorf("stderr = %q with %+v", errOut.String(), res)
	}
	out.Reset()
	errOut.Reset()
	inv = invocation(n, 0, &out, &errOut, "-F", "-")
	inv.Env = append(inv.Env, "MTR_OPTIONS=-n -p -c 1 -m 1")
	inv.Stdin = strings.NewReader("198.51.100.7\n\nnosuch.example\n198.51.100.8\n")
	n.Answer = path(0)
	res := Mtr.Run(t.Context(), inv)
	if out.String() != "1 198.51.100.7 0 1 1 10 10 10\n1 198.51.100.8 0 1 1 10 10 10\n" || res.Status != 1 ||
		errOut.String() != "mtr: Failed to resolve host: nosuch.example: Name or service not known\n" {
		t.Errorf("stdout = %q, stderr = %q with %+v", out.String(), errOut.String(), res)
	}
}

// TestPackets checks the size and the data of the packets.
func TestPackets(t *testing.T) {
	for args, want := range map[string]int{
		"-s 100 198.51.100.7": 72, "-s 28 198.51.100.7": 0, "-s 28 2001:db8::1": 0, "-s 100 2001:db8::1": 52,
	} {
		n := applettest.NewPingNet(start)
		runArgs(t, n, "-n -r -c 1 -m 1 -B 7 "+args)
		if d := n.Sent()[0].Data; len(d) != want || bytes.Count(d, []byte{7}) != want {
			t.Errorf("%s: data = %x, want %d bytes", args, d, want)
		}
	}
	n := applettest.NewPingNet(start)
	runArgs(t, n, "-n -r -c 1 -s -60 -U 200 -m 200 198.51.100.7")
	low, high := 1000, 0
	for _, r := range n.Sent() {
		low, high = min(low, len(r.Data)), max(high, len(r.Data))
	}
	if low < 0 || high > 32 || low == high {
		t.Errorf("mtr sent from %d to %d bytes of data, want random sizes up to 32", low, high)
	}
}

// showing returns the lines of the last frame of the output of a console.
func showing(out string) string {
	if i := strings.LastIndex(out, "\x1b[H"); i >= 0 {
		out = out[i+len("\x1b[H"):]
	}
	if i := strings.Index(out, "\x1b[J"); i >= 0 {
		out = out[:i]
	}
	return regexp.MustCompile("\x1b\\[[0-9;]*[mK]").ReplaceAllString(out, "")
}

// screenRun runs mtr on a console, and gives it each key of keys at its
// time. It returns the frame before each key.
func screenRun(t *testing.T, n *applettest.PingNet, args string, keys ...string) []string {
	t.Helper()
	c := applettest.NewConsole(applet.WinSize{Rows: 24, Cols: 80})
	inv := invocation(n, 0, c, io.Discard, strings.Fields(args)...)
	inv.Stdin, inv.Host.Terms = c, c.Terms
	var frames []string
	for i, k := range keys {
		n.At(time.Duration(2000+100*i)*time.Millisecond, func() {
			frames = append(frames, showing(c.Output()))
			c.Type(k)
		})
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if res := Mtr.Run(ctx, inv); res != applet.Exit(0) {
		t.Errorf("%s: result = %+v, want the status 0", args, res)
	}
	out := c.Output()
	if !strings.HasPrefix(out, "\x1b[?1049h") || !strings.HasSuffix(out, "\x1b[?1049l") {
		t.Errorf("%s: mtr does not leave its screen: %q", args, out[max(len(out)-60, 0):])
	}
	if _, set := c.Mode(); set {
		t.Errorf("%s: mtr keeps the mode of the terminal", args)
	}
	return frames
}

// TestScreen checks the frames of the screen and its keys.
func TestScreen(t *testing.T) {
	n := applettest.NewPingNet(start)
	n.Answer = path(3, 2)
	frames := screenRun(t, n, "-n 198.51.100.7", "j", "d", "d", "d", "d", "?", "x", "o", "S", "\r", "p", "c", "q")
	want := "                             My traceroute  [v0.96]\n" +
		"node (192.0.2.1) -> 198.51.100.7 (198.51.100.7)        2001-09-09T01:46:41+0000\n" +
		"Keys:  Help   Display mode   Restart statistics   Order of fields   quit\n" +
		"                                       Packets               Pings\n" +
		" Host                                Loss%   Snt   Last   Avg  Best  Wrst StDev\n" +
		" 1. 203.0.113.1                       0.0%     3   10.0  10.0  10.0  10.0   0.0\n" +
		" 2. (waiting for reply)\n" +
		" 3. 203.0.113.3                       0.0%     2   30.0  30.0  30.0  30.0   0.0\n" +
		" 4. 198.51.100.7                      0.0%     2   40.0  40.0  40.0  40.0   0.0"
	if len(frames) != 13 {
		t.Fatalf("mtr took %d keys, want 13", len(frames))
	}
	trim := func(s string) string { return regexp.MustCompile(` +(\n|$)`).ReplaceAllString(s, "$1") }
	if got := trim(frames[0]); got != want {
		t.Errorf("the first frame is\n%s\nwant\n%s", got, want)
	}
	for i, texts := range [][]string{
		1:  {"Drop   Rcv    Avg Gmean Jttr Javg Jmax Jint"},
		2:  {"Last  50 pings", " 1. 203.0.113.1 ", "...", "Scale:  .:10 ms  1:11 ms  2:14 ms  3:17 ms  a:21 ms  b:26 ms  c:32 ms  >"},
		3:  {" 3. 203.0.113.3 ", "cc", ">>"},
		4:  {"\u28c0", "Scale:  \u28c0:10 ms"},
		5:  {"Jint"},
		6:  {"The keys of mtr:", "Press a key to go back."},
		7:  {"Host "},
		8:  {"Fields: LS NABWV", "  G  the geometric mean of the times"},
		9:  {"Fields: S\n"},
		10: {" Host                                                                       Snt\n"},
		11: {"Paused."},
	} {
		for _, text := range texts {
			if !strings.Contains(trim(frames[i]), trim(text)) {
				t.Errorf("the frame before key %d does not hold %q:\n%s", i, text, frames[i])
			}
		}
	}
	if strings.Contains(frames[12], "traceroute") {
		t.Errorf("the frame without a head is\n%s", frames[12])
	}
}

// TestQuestions checks the values that the user types, and that a wrong one
// changes nothing.
func TestQuestions(t *testing.T) {
	n := applettest.NewPingNet(start)
	n.Answer = path(3)
	keys := []string{
		"s", "9", "9", "\x7f", "6", "\r", // 96 bytes
		"b", "5", "\r", "Q", "8", "\r", "i", "2", "\r", "f", "2", "\r", "m", "3", "\r",
		"s", "1", "\r", "m", "x", "\r", "i", "0", "\r", "o", "Z", "\r", "b", "7", "\x1b", "a", "n", "n", "r", "+", "-",
		"i", "\x03",
	}
	screenRun(t, n, "-n 198.51.100.7", keys...)
	sent := n.Sent()
	last := sent[len(sent)-1]
	if len(last.Data) != 68 || last.Data[0] != 5 || last.TTL != 2 && last.TTL != 3 {
		t.Errorf("the last request is %+v", last)
	}
	if opened, _ := n.Opened(); len(opened) != 2 || opened[1].TOS != 8 {
		t.Errorf("the sockets have the options %+v", opened)
	}
}

// TestScroll checks the keys + and -, a small window, and the space bar
// after p.
func TestScroll(t *testing.T) {
	n := applettest.NewPingNet(start)
	n.Answer = path(20)
	c := applettest.NewConsole(applet.WinSize{Rows: 8, Cols: 60})
	inv := invocation(n, 0, c, io.Discard, "-n", "-i", "0.1", "198.51.100.7")
	inv.Stdin, inv.Host.Terms = c, c.Terms
	var frames []string
	for i, act := range []func(){
		func() { c.Type("+") }, func() { c.Type("-") }, func() { c.Type("p") }, func() { c.Resize(applet.WinSize{Rows: 10, Cols: 70}) },
		func() { c.Type(" ") }, func() { c.Hangup() },
	} {
		n.At(time.Duration(2+i)*time.Second, func() {
			frames = append(frames, showing(c.Output()))
			act()
		})
	}
	Mtr.Run(t.Context(), inv)
	if len(frames) != 6 {
		t.Fatalf("mtr gave %d frames, want 6", len(frames))
	}
	for i, want := range []string{" 1. ", " 6. ", " 1. ", " 1. ", " 1. ", " 1. "} {
		lines := strings.Split(frames[i], "\n")
		if rows := map[bool]int{true: 8, false: 10}[i < 4]; len(lines) != rows {
			t.Errorf("the frame %d has %d lines, want %d", i, len(lines), rows)
			continue
		}
		if !strings.HasPrefix(lines[5], want) {
			t.Errorf("the first router of the frame %d is %q, want %q", i, lines[5], want)
		}
	}
	if !strings.Contains(frames[4], "Paused.") || strings.Contains(frames[5], "Paused.") {
		t.Error("the space bar does not let mtr go on")
	}
}

// TestStop checks that mtr leaves its screen while its job is stopped.
func TestStop(t *testing.T) {
	n := applettest.NewPingNet(start)
	n.Answer = path(1)
	c := applettest.NewConsole(applet.WinSize{Rows: 24, Cols: 80})
	inv := invocation(n, 0, c, io.Discard, "-n", "198.51.100.7")
	inv.Stdin, inv.Host.Terms = c, c.Terms
	n.At(time.Second, func() {
		c.Stop()
		go func() {
			if err := c.WaitStopped(10 * time.Second); err != nil {
				t.Error(err)
			}
			if !strings.HasSuffix(c.Output(), "\x1b[?1049l") {
				t.Error("mtr stopped with its screen")
			}
			c.Type("q")
			c.Continue()
		}()
	})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if res := Mtr.Run(ctx, inv); res != applet.Exit(0) {
		t.Errorf("result = %+v, want the status 0", res)
	}
	if got := strings.Count(c.Output(), "\x1b[?1049h"); got != 2 {
		t.Errorf("mtr opened its screen %d times, want 2", got)
	}
}

// TestNoTerminal checks the message of the screen without a terminal.
func TestNoTerminal(t *testing.T) {
	n := applettest.NewPingNet(start)
	_, stderr, status := runArgs(t, n, "198.51.100.7")
	if want := "mtr: cannot use the terminal: Inappropriate ioctl for device: give -r for a report\n"; stderr != want || status != 1 {
		t.Errorf("stderr = %q with status %d, want %q", stderr, status, want)
	}
}

// changing matches the parts of the output that change from run to run.
var changing = regexp.MustCompile(`(?m)^Start: .*|,[0-9]{10},|( +[0-9]+\.[0-9]){5}$|(,[0-9]+\.[0-9]+){5}$|": [0-9]+\.[0-9]{1,4},?$|[0-9.]+</|^(p [0-9]+) [0-9]+`)

// TestReference runs mtr of the system and the applet with the same
// arguments to this host, and compares the output without its times.
func TestReference(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the reference runs on Linux only")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	runOne := func(cmd *applet.Command, args []string) (string, string, int) {
		var out, errOut bytes.Buffer
		inv := &applet.Invocation{
			Args: args, Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errOut, FS: vfs.OS(), Dir: t.TempDir(),
			Env: applet.Environ{"LC_ALL=C", "PATH=" + os.Getenv("PATH")}, Umask: 0o22, Host: applet.SystemHost(), Applet: "mtr",
			Runner: &applet.ProcessRunner{Umask: 0o22, Starter: self},
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if cmd != nil {
			res := cmd.Run(ctx, inv)
			return out.String(), errOut.String(), res.Status
		}
		res, err := inv.Runner.Run(ctx, inv, args)
		if err != nil {
			t.Skipf("no mtr on PATH: %v", err)
		}
		return out.String(), errOut.String(), res.Status
	}
	if v, _, _ := runOne(nil, []string{"mtr", "--version"}); v != "mtr 0.96\n" {
		t.Skipf("the mtr on PATH is %q", v)
	}
	for _, args := range []string{
		"-r 127.0.0.1", "-w ::1", "--json 127.0.0.1", "--xml 127.0.0.1", "--csv 127.0.0.1", "-r -o LDRS 127.0.0.1", "-r -I nosuch0 127.0.0.1",
	} {
		t.Run(args, func(t *testing.T) {
			t.Parallel()
			argv := append([]string{"mtr", "-n", "-c", "1", "-G", "0.2"}, strings.Fields(args)...)
			out, errOut, st := runOne(Mtr, argv)
			wantOut, wantErr, wantSt := runOne(nil, argv)
			if strings.Contains(errOut, "socket") || strings.Contains(wantErr, "socket") || strings.Contains(wantErr, "permitted") {
				t.Skipf("the system gives no socket of ICMP: %q", errOut+wantErr)
			}
			mask := func(s string) string { return changing.ReplaceAllString(s, "T") }
			if mask(out) != mask(wantOut) || errOut != wantErr || st != wantSt {
				t.Errorf("mtr wrote %q and %q with status %d\nwant      %q and %q with status %d", out, errOut, st, wantOut, wantErr, wantSt)
			}
		})
	}
}
