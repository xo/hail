package ping

import (
	"bytes"
	"context"
	"errors"
	"net"
	"net/netip"
	"os"
	"regexp"
	"runtime"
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

// TestGolden runs the cases of ping and compares the answers with iputils.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Ping)
}

// names is the resolver of a test.
type names struct{}

func (names) Lookup(_ context.Context, network, host string) ([]string, error) {
	switch {
	case host == "host.example" && network != "ip6":
		return []string{"198.51.100.7"}, nil
	case host == "host.example", host == "six.example":
		return []string{"2001:db8::7"}, nil
	case host == "slow.example":
		return nil, &net.DNSError{Err: "timeout", Name: host, IsTimeout: true}
	}
	return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
}

func (names) LookupAddr(_ context.Context, addr string) (string, error) {
	switch addr {
	case "198.51.100.7":
		return "name.example", nil
	case "203.0.113.9":
		return "bad\x1b[2Jname", nil
	}
	return "", errors.New("no name")
}

func (names) LookupCNAME(_ context.Context, host string) (string, error) {
	if host == "host.example" {
		return "real.example", nil
	}
	return host, nil
}

// uid is the part Users of a user with the number of the value.
type uid int

func (u uid) IDs() (applet.IDs, error) { return applet.IDs{UID: int(u), EUID: int(u)}, nil }
func (uid) LookupUser(string, int, bool) (applet.User, error) {
	return applet.User{}, applet.ErrNotFound
}
func (uid) LookupGroup(string, int, bool) (applet.Group, error) {
	return applet.Group{}, applet.ErrNotFound
}

// start is the time of the first request of each test.
var start = time.Unix(1000000000, 123456000)

// reply returns the reply to r after d.
func reply(r applettest.PingRequest, d time.Duration) applettest.PingReply {
	return applettest.PingReply{After: d, Answer: applet.PingAnswer{
		Kind: applet.PingReply, From: r.Dst, Seq: r.Seq, TTL: 55, Data: r.Data,
	}}
}

// after answers each request with a reply after d.
func after(d time.Duration) func(applettest.PingRequest) []applettest.PingReply {
	return func(r applettest.PingRequest) []applettest.PingReply {
		return []applettest.PingReply{reply(r, d)}
	}
}

// failed answers each request with the message kind and code of router.
func failed(kind applet.PingKind, typ, code int, info uint32) func(applettest.PingRequest) []applettest.PingReply {
	return func(r applettest.PingRequest) []applettest.PingReply {
		return []applettest.PingReply{{After: time.Millisecond, Answer: applet.PingAnswer{
			Kind: kind, From: netip.MustParseAddr("203.0.113.9"), Seq: r.Seq, TTL: -1, Type: typ, Code: code, Info: info,
		}}}
	}
}

// run is a run of ping on the network net.
type testRun struct {
	net  *applettest.PingNet
	uid  uid
	env  []string
	args []string
	// signals are the signals of the run, or nil.
	signals *applettest.Signals
	six     bool
}

// do runs ping and returns its output and its status.
func (r testRun) do(t *testing.T) (stdout, stderr string, res applet.Result) {
	t.Helper()
	var out, errOut bytes.Buffer
	cmd := Ping
	if r.six {
		cmd = Ping6
	}
	inv := &applet.Invocation{
		Args: append([]string{cmd.Name}, r.args...), Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errOut,
		FS: applettest.System(vfs.NewMem()), Dir: "/w", Env: append(applet.Environ{"LC_ALL=C"}, r.env...), Applet: cmd.Name,
		Host: applet.Host{Clock: r.net, Pinger: r.net, Resolver: names{}, Users: r.uid},
	}
	if r.signals != nil {
		inv.Catcher = r.signals
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	res = cmd.Run(ctx, inv)
	if opened, closed := r.net.Opened(); len(opened) != closed {
		t.Errorf("ping opened %d sockets and closed %d", len(opened), closed)
	}
	return out.String(), errOut.String(), res
}

// TestOutput checks the output of whole runs on a network in memory, whose
// times do not change. The text is what ping of iputils 20250605 wrote for
// the same answers.
func TestOutput(t *testing.T) {
	const ms = time.Millisecond
	tests := []struct {
		name   string
		args   string
		answer func(applettest.PingRequest) []applettest.PingReply
		uid    uid
		six    bool
		env    []string
		stdout string
		stderr string
		status int
	}{
		{
			name: "three replies", args: "-c 3 198.51.100.7", answer: after(1234 * time.Microsecond), uid: 1000,
			stdout: "PING 198.51.100.7 (198.51.100.7) 56(84) bytes of data.\n" +
				"64 bytes from 198.51.100.7: icmp_seq=1 ttl=55 time=1.23 ms\n" +
				"64 bytes from 198.51.100.7: icmp_seq=2 ttl=55 time=1.23 ms\n" +
				"64 bytes from 198.51.100.7: icmp_seq=3 ttl=55 time=1.23 ms\n" +
				"\n--- 198.51.100.7 ping statistics ---\n" +
				"3 packets transmitted, 3 received, 0% packet loss, time 2000ms\n" +
				"rtt min/avg/max/mdev = 1.234/1.234/1.234/0.000 ms\n",
		},
		{
			name: "a name", args: "-c 1 host.example", answer: after(12345 * time.Microsecond), uid: 1000,
			stdout: "PING real.example (198.51.100.7) 56(84) bytes of data.\n" +
				"64 bytes from name.example (198.51.100.7): icmp_seq=1 ttl=55 time=12.3 ms\n" +
				"\n--- real.example ping statistics ---\n" +
				"1 packets transmitted, 1 received, 0% packet loss, time 0ms\n" +
				"rtt min/avg/max/mdev = 12.345/12.345/12.345/0.000 ms\n",
		},
		{
			name: "no names", args: "-n -c 1 host.example", answer: after(120 * ms), uid: 1000,
			stdout: "PING real.example (198.51.100.7) 56(84) bytes of data.\n" +
				"64 bytes from 198.51.100.7: icmp_seq=1 ttl=55 time=120 ms\n" +
				"\n--- real.example ping statistics ---\n" +
				"1 packets transmitted, 1 received, 0% packet loss, time 0ms\n" +
				"rtt min/avg/max/mdev = 120.000/120.000/120.000/0.000 ms\n",
		},
		{
			name: "names from the environment", args: "-c 1 host.example", answer: after(ms), uid: 1000, env: []string{"IPUTILS_PING_PTR_LOOKUP=0"},
			stdout: "PING real.example (198.51.100.7) 56(84) bytes of data.\n" +
				"64 bytes from 198.51.100.7: icmp_seq=1 ttl=55 time=1.00 ms\n" +
				"\n--- real.example ping statistics ---\n" +
				"1 packets transmitted, 1 received, 0% packet loss, time 0ms\n" +
				"rtt min/avg/max/mdev = 1.000/1.000/1.000/0.000 ms\n",
			stderr: "ping: WARNING: reverse DNS resolution (PTR lookup) disabled, enforce with -H\n",
		},
		{
			name: "the time before each line, and three digits", args: "-D -3 -c 1 198.51.100.7", answer: after(120 * ms), uid: 1000,
			stdout: "PING 198.51.100.7 (198.51.100.7) 56(84) bytes of data.\n" +
				"[1000000000.243456] 64 bytes from 198.51.100.7: icmp_seq=1 ttl=55 time=120.000 ms\n" +
				"\n--- 198.51.100.7 ping statistics ---\n" +
				"1 packets transmitted, 1 received, 0% packet loss, time 0ms\n" +
				"rtt min/avg/max/mdev = 120.000/120.000/120.000/0.000 ms\n",
		},
		{
			name: "no answer", args: "-c 2 -W 0.5 198.51.100.7", uid: 1000, status: 1,
			stdout: "PING 198.51.100.7 (198.51.100.7) 56(84) bytes of data.\n" +
				"\n--- 198.51.100.7 ping statistics ---\n" +
				"2 packets transmitted, 0 received, 100% packet loss, time 1000ms\n\n",
		},
		{
			name: "say what has no answer", args: "-O -c 3 -i 0.2 -W 0.5 198.51.100.7", uid: 1000, status: 1,
			stdout: "PING 198.51.100.7 (198.51.100.7) 56(84) bytes of data.\n" +
				"no answer yet for icmp_seq=1\nno answer yet for icmp_seq=2\n" +
				"\n--- 198.51.100.7 ping statistics ---\n" +
				"3 packets transmitted, 0 received, 100% packet loss, time 400ms\n\n",
		},
		{
			name: "quiet and a third lost", args: "-q -c 3 198.51.100.7", uid: 1000,
			answer: func(r applettest.PingRequest) []applettest.PingReply {
				if r.Seq == 2 {
					return nil
				}
				return []applettest.PingReply{reply(r, time.Duration(r.Seq)*ms)}
			},
			stdout: "PING 198.51.100.7 (198.51.100.7) 56(84) bytes of data.\n" +
				"\n--- 198.51.100.7 ping statistics ---\n" +
				"3 packets transmitted, 2 received, 33.3333% packet loss, time 2000ms\n" +
				"rtt min/avg/max/mdev = 1.000/2.000/3.000/1.000 ms\n",
		},
		{
			name: "a repeat", args: "-c 2 198.51.100.7", uid: 1000,
			answer: func(r applettest.PingRequest) []applettest.PingReply {
				return []applettest.PingReply{reply(r, ms), reply(r, 2*ms)}
			},
			stdout: "PING 198.51.100.7 (198.51.100.7) 56(84) bytes of data.\n" +
				"64 bytes from 198.51.100.7: icmp_seq=1 ttl=55 time=1.00 ms\n" +
				"64 bytes from 198.51.100.7: icmp_seq=1 ttl=55 time=2.00 ms (DUP!)\n" +
				"64 bytes from 198.51.100.7: icmp_seq=2 ttl=55 time=1.00 ms\n" +
				"\n--- 198.51.100.7 ping statistics ---\n" +
				"2 packets transmitted, 2 received, +1 duplicates, 0% packet loss, time 1000ms\n" +
				"rtt min/avg/max/mdev = 1.000/1.333/2.000/0.471 ms\n",
		},
		{
			name: "little data", args: "-s 8 -c 1 198.51.100.7", answer: after(ms), uid: 1000,
			stdout: "PING 198.51.100.7 (198.51.100.7) 8(36) bytes of data.\n" +
				"16 bytes from 198.51.100.7: icmp_seq=1 ttl=55\n" +
				"\n--- 198.51.100.7 ping statistics ---\n" +
				"1 packets transmitted, 1 received, 0% packet loss, time 0ms\n\n",
		},
		{
			name: "truncated", args: "-c 1 198.51.100.7", uid: 1000,
			answer: func(r applettest.PingRequest) []applettest.PingReply {
				r.Data = r.Data[:20]
				return []applettest.PingReply{reply(r, ms)}
			},
			stdout: "PING 198.51.100.7 (198.51.100.7) 56(84) bytes of data.\n" +
				"28 bytes from 198.51.100.7: icmp_seq=1 ttl=55 (truncated)\n" +
				"\n--- 198.51.100.7 ping statistics ---\n" +
				"1 packets transmitted, 1 received, 0% packet loss, time 0ms\n" +
				"rtt min/avg/max/mdev = 1.000/1.000/1.000/0.000 ms\n",
		},
		{
			name: "wrong data", args: "-c 1 -p ab -s 50 198.51.100.7", uid: 1000,
			answer: func(r applettest.PingRequest) []applettest.PingReply {
				r.Data[40] = 0xff
				return []applettest.PingReply{reply(r, ms)}
			},
			stdout: "PATTERN: 0xab\nPING 198.51.100.7 (198.51.100.7) 50(78) bytes of data.\n" +
				"58 bytes from 198.51.100.7: icmp_seq=1 ttl=55 time=1.00 ms\n" +
				"wrong data byte #40 should be 0xab but was 0xff\n" +
				"#16\t" + strings.Repeat("ab ", 24) + "ff " + strings.Repeat("ab ", 7) + "\n#48\tab ab \n" +
				"\n--- 198.51.100.7 ping statistics ---\n" +
				"1 packets transmitted, 1 received, 0% packet loss, time 0ms\n" +
				"rtt min/avg/max/mdev = 1.000/1.000/1.000/0.000 ms\n",
		},
		{
			name: "a router with a name that holds an escape", args: "-t 1 -c 1 host.example", uid: 1000, status: 1,
			answer: failed(applet.PingExceeded, 11, 0, 0),
			stdout: "PING real.example (198.51.100.7) 56(84) bytes of data.\n" +
				"From bad\\033[2Jname (203.0.113.9) icmp_seq=1 Time to live exceeded\n" +
				"\n--- real.example ping statistics ---\n" +
				"1 packets transmitted, 0 received, +1 errors, 100% packet loss, time 0ms\n\n",
		},
		{
			name: "a packet that is too large", args: "-M do -s 1472 -c 1 198.51.100.7", uid: 1000, status: 1,
			answer: failed(applet.PingUnreachable, 3, 4, 1400),
			stdout: "PING 198.51.100.7 (198.51.100.7) 1472(1500) bytes of data.\n" +
				"From 203.0.113.9 icmp_seq=1 Frag needed and DF set (mtu = 1400)\n" +
				"\n--- 198.51.100.7 ping statistics ---\n" +
				"1 packets transmitted, 0 received, +1 errors, 100% packet loss, time 0ms\n\n",
		},
		{
			name: "a flood", args: "-f -i 0.01 -c 3 198.51.100.7", uid: 1000,
			answer: func(r applettest.PingRequest) []applettest.PingReply {
				if r.Seq == 2 {
					return nil
				}
				return []applettest.PingReply{reply(r, ms)}
			},
			stdout: "PING 198.51.100.7 (198.51.100.7) 56(84) bytes of data.\n" +
				".\b \b..\b \b" +
				"\n--- 198.51.100.7 ping statistics ---\n" +
				"3 packets transmitted, 2 received, 33.3333% packet loss, time 20ms\n" +
				"rtt min/avg/max/mdev = 1.000/1.000/1.000/0.000 ms, ipg/ewma 10.000/1.000 ms\n",
		},
		{
			name: "a flood without an answer, by root", args: "-f -c 5 -W 0.1 198.51.100.7", status: 1,
			stdout: "PING 198.51.100.7 (198.51.100.7) 56(84) bytes of data.\n" +
				"....." +
				"\n--- 198.51.100.7 ping statistics ---\n" +
				"5 packets transmitted, 0 received, 100% packet loss, time 40ms\n\n",
		},
		{
			name: "a flood by a normal user", args: "-f 198.51.100.7", uid: 1000, status: 2,
			stdout: "PING 198.51.100.7 (198.51.100.7) 56(84) bytes of data.\n",
			stderr: "ping: cannot flood, minimal interval for user must be >= 2 ms, use -i 0.002 (or higher)\n",
		},
		{
			name: "many requests at once by a normal user", args: "-l 4 198.51.100.7", uid: 1000, status: 2,
			stderr: "ping: cannot set preload to value greater than 3: 4\n",
		},
		{
			name: "three requests at once", args: "-l 3 -c 4 198.51.100.7", answer: after(5 * ms), uid: 1000,
			stdout: "PING 198.51.100.7 (198.51.100.7) 56(84) bytes of data.\n" +
				"64 bytes from 198.51.100.7: icmp_seq=1 ttl=55 time=5.00 ms\n" +
				"64 bytes from 198.51.100.7: icmp_seq=2 ttl=55 time=5.00 ms\n" +
				"64 bytes from 198.51.100.7: icmp_seq=3 ttl=55 time=5.00 ms\n" +
				"64 bytes from 198.51.100.7: icmp_seq=4 ttl=55 time=5.00 ms\n" +
				"\n--- 198.51.100.7 ping statistics ---\n" +
				"4 packets transmitted, 4 received, 0% packet loss, time 1000ms\n" +
				"rtt min/avg/max/mdev = 5.000/5.000/5.000/0.000 ms, pipe 3\n",
		},
		{
			name: "the next request when the reply comes", args: "-A -q -c 5 198.51.100.7", answer: after(20 * ms),
			stdout: "PING 198.51.100.7 (198.51.100.7) 56(84) bytes of data.\n" +
				"\n--- 198.51.100.7 ping statistics ---\n" +
				"5 packets transmitted, 5 received, 0% packet loss, time 70ms\n" +
				"rtt min/avg/max/mdev = 20.000/20.000/20.000/0.000 ms, pipe 2, ipg/ewma 17.500/20.000 ms\n",
		},
		{
			name: "a time to end", args: "-w 2 -i 0.5 -q 198.51.100.7", answer: after(ms), uid: 1000,
			stdout: "PING 198.51.100.7 (198.51.100.7) 56(84) bytes of data.\n" +
				"\n--- 198.51.100.7 ping statistics ---\n" +
				"4 packets transmitted, 4 received, 0% packet loss, time 1500ms\n" +
				"rtt min/avg/max/mdev = 1.000/1.000/1.000/0.000 ms\n",
		},
		{
			name: "too few replies before the end", args: "-w 2 -c 9 -i 0.5 -q 198.51.100.7", answer: after(ms), uid: 1000, status: 1,
			stdout: "PING 198.51.100.7 (198.51.100.7) 56(84) bytes of data.\n" +
				"\n--- 198.51.100.7 ping statistics ---\n" +
				"4 packets transmitted, 4 received, 0% packet loss, time 1500ms\n" +
				"rtt min/avg/max/mdev = 1.000/1.000/1.000/0.000 ms\n",
		},
		{
			name: "an interface", args: "-I eth0 -c 1 -q 198.51.100.7", answer: after(ms), uid: 1000,
			stdout: "PING 198.51.100.7 (198.51.100.7) from 192.0.2.1 eth0: 56(84) bytes of data.\n" +
				"\n--- 198.51.100.7 ping statistics ---\n" +
				"1 packets transmitted, 1 received, 0% packet loss, time 0ms\n" +
				"rtt min/avg/max/mdev = 1.000/1.000/1.000/0.000 ms\n",
		},
		{
			name: "IPv6", args: "-c 1 host.example", answer: failed(applet.PingUnreachable, 1, 3, 0), uid: 1000, six: true, status: 1,
			stdout: "PING real.example (2001:db8::7) 56 data bytes\n" +
				"From bad\\033[2Jname (203.0.113.9) icmp_seq=1 Destination unreachable: Address unreachable\n" +
				"\n--- real.example ping statistics ---\n" +
				"1 packets transmitted, 0 received, +1 errors, 100% packet loss, time 0ms\n\n",
		},
		{name: "ping6 with IPv4", args: "127.0.0.1", six: true, status: 2, stderr: "ping6: 127.0.0.1: Address family for hostname not supported\n"},
		{name: "ping6 -4", args: "-4 localhost", six: true, status: 2, stderr: "ping6: only one -4 or -6 option may be specified\n"},
		{name: "DNS gives no answer", args: "slow.example", status: 2, stderr: "ping: slow.example: Temporary failure in name resolution\n"},
		{name: "no such name", args: "x\x1by", status: 2, stderr: "ping: x\x1by: Name or service not known\n"},
		{name: "a flag that is missing", args: "-R 127.0.0.1", status: 2, stderr: "ping: -R is not in hail: the record of the route\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			n := applettest.NewPingNet(start)
			n.Answer = tt.answer
			stdout, stderr, res := testRun{net: n, uid: tt.uid, args: strings.Fields(tt.args), six: tt.six, env: tt.env}.do(t)
			if stdout != tt.stdout {
				t.Errorf("stdout = %q\nwant     %q", stdout, tt.stdout)
			}
			if stderr != tt.stderr {
				t.Errorf("stderr = %q\nwant     %q", stderr, tt.stderr)
			}
			if res != applet.Exit(tt.status) {
				t.Errorf("result = %+v, want the status %d", res, tt.status)
			}
		})
	}
}

// TestLastWait checks how long ping waits after its last request.
func TestLastWait(t *testing.T) {
	for _, tt := range []struct {
		name   string
		args   string
		answer func(applettest.PingRequest) []applettest.PingReply
		want   time.Duration
	}{
		{"no answer", "-c 1 198.51.100.7", nil, 10 * time.Second},
		{"-W", "-c 1 -W 3 198.51.100.7", nil, 3 * time.Second},
		{"two times the longest time", "-c 2 -W 60 198.51.100.7", func(r applettest.PingRequest) []applettest.PingReply {
			if r.Seq == 2 {
				return nil
			}
			return after(900 * time.Millisecond)(r)
		}, 2800 * time.Millisecond},
		{"at least the interval", "-c 2 -W 60 198.51.100.7", func(r applettest.PingRequest) []applettest.PingReply {
			if r.Seq == 2 {
				return nil
			}
			return after(time.Millisecond)(r)
		}, 2 * time.Second},
	} {
		n := applettest.NewPingNet(start)
		n.Answer = tt.answer
		testRun{net: n, uid: 1000, args: strings.Fields(tt.args)}.do(t)
		if got := n.Now().Sub(start); got != tt.want {
			t.Errorf("%s: ping ended after %v, want %v", tt.name, got, tt.want)
		}
	}
}

// TestSignals checks that SIGQUIT writes a short line and that SIGINT ends
// ping with its statistics.
func TestSignals(t *testing.T) {
	n := applettest.NewPingNet(start)
	n.Answer = after(2 * time.Millisecond)
	s := applettest.NewSignals()
	n.At(1500*time.Millisecond, func() { s.Send(applet.SIGQUIT) })
	n.At(2500*time.Millisecond, func() { s.Send(applet.SIGINT) })
	stdout, stderr, res := testRun{net: n, uid: 1000, args: []string{"-q", "198.51.100.7"}, signals: s}.do(t)
	want := "PING 198.51.100.7 (198.51.100.7) 56(84) bytes of data.\n" +
		"\n--- 198.51.100.7 ping statistics ---\n" +
		"3 packets transmitted, 3 received, 0% packet loss, time 2000ms\n" +
		"rtt min/avg/max/mdev = 2.000/2.000/2.000/0.000 ms\n"
	if stdout != want {
		t.Errorf("stdout = %q\nwant     %q", stdout, want)
	}
	if want := "\r2/2 packets, 0% loss, min/avg/ewma/max = 2.000/2.000/2.000/2.000 ms\n"; stderr != want {
		t.Errorf("stderr = %q\nwant     %q", stderr, want)
	}
	if res != applet.Exit(0) {
		t.Errorf("result = %+v, want the status 0", res)
	}
}

// TestSendErrors checks the errors of a socket that does not open and of a
// request that does not go out.
func TestSendErrors(t *testing.T) {
	open := func(call string, no syscall.Errno) func(applet.PingOptions) error {
		return func(applet.PingOptions) error { return applettest.PingError(call, no) }
	}
	for _, tt := range []struct {
		name   string
		open   func(applet.PingOptions) error
		stderr string
	}{
		{"no route", open("connect", syscall.ENETUNREACH), "ping: connect: Network is unreachable\n"},
		{"a wrong source", open("bind", syscall.EADDRNOTAVAIL), "ping: bind: Cannot assign requested address\n"},
		{"no root", open("socket", syscall.EPERM), "ping: socket: Operation not permitted\n" +
			"ping: => this system lets only root send ICMP, and hail is never setuid root\n"},
		{"a broadcast address", open("connect", syscall.EACCES), "ping: Do you want to ping broadcast? Then -b. If not, check your local firewall rules\n"},
		{"no ICMP", func(applet.PingOptions) error { return errors.ErrUnsupported }, "ping: unsupported operation on this system\n"},
	} {
		n := applettest.NewPingNet(start)
		n.RefuseOpen = tt.open
		_, stderr, res := testRun{net: n, uid: 1000, args: []string{"-c", "1", "198.51.100.7"}}.do(t)
		if stderr != tt.stderr || res != applet.Exit(2) {
			t.Errorf("%s: stderr = %q with %+v, want %q", tt.name, stderr, res, tt.stderr)
		}
	}

	n := applettest.NewPingNet(start)
	n.RefuseSend = func(applettest.PingRequest) error { return applettest.PingError("sendmsg", syscall.EMSGSIZE) }
	stdout, stderr, res := testRun{net: n, uid: 1000, args: []string{"-c", "2", "198.51.100.7"}}.do(t)
	if want := strings.Repeat("ping: sendmsg: Message too long\n", 2); stderr != want {
		t.Errorf("stderr = %q, want %q", stderr, want)
	}
	if !strings.Contains(stdout, "2 packets transmitted, 0 received, +2 errors, 100% packet loss, time 1000ms\n") || res != applet.Exit(1) {
		t.Errorf("stdout = %q with %+v", stdout, res)
	}
}

// TestBroadcast checks that -b opens a socket for a broadcast address, and
// the limit of its interval.
func TestBroadcast(t *testing.T) {
	n := applettest.NewPingNet(start)
	n.RefuseOpen = func(o applet.PingOptions) error {
		if !o.Broadcast {
			return applettest.PingError("connect", syscall.EACCES)
		}
		return nil
	}
	n.Answer = after(time.Millisecond)
	_, stderr, res := testRun{net: n, uid: 1000, args: []string{"-b", "-c", "1", "198.51.100.255"}}.do(t)
	if stderr != "WARNING: pinging broadcast address\n" || res != applet.Exit(0) {
		t.Errorf("stderr = %q with %+v", stderr, res)
	}
	_, stderr, res = testRun{net: n, uid: 1000, args: []string{"-b", "-i", "0.5", "198.51.100.255"}}.do(t)
	if !strings.Contains(stderr, "minimal interval for broadcast ping for user must be >= 1000 ms") || res != applet.Exit(2) {
		t.Errorf("stderr = %q with %+v", stderr, res)
	}
}

// TestOptions checks what the flags ask of the socket and of each request.
func TestOptions(t *testing.T) {
	n := applettest.NewPingNet(start)
	n.Answer = after(time.Millisecond)
	args := "-t 9 -Q 0x10 -M probe -e 77 -L -s 100 -I eth1 -I 192.0.2.9 -p 0a1 -W 4 -c 2 198.51.100.7"
	testRun{net: n, uid: 1000, args: strings.Fields(args)}.do(t)
	opened, _ := n.Opened()
	want := applet.PingOptions{
		Dst: netip.MustParseAddr("198.51.100.7"), Source: netip.MustParseAddr("192.0.2.9"), Interface: "eth1",
		TOS: 16, PathMTU: applet.PathMTUProbe, ID: 77, NoLoop: true, Size: 100, Wait: 4 * time.Second,
	}
	if len(opened) != 1 || opened[0] != want {
		t.Errorf("options = %+v, want %+v", opened, want)
	}
	sent := n.Sent()
	if len(sent) != 2 {
		t.Fatalf("ping sent %d requests, want 2", len(sent))
	}
	for i, r := range sent {
		if r.TTL != 9 || int(r.Seq) != i+1 || len(r.Data) != 100 {
			t.Errorf("request %d = %+v", i, r)
		}
		if !bytes.Equal(r.Data[16:20], []byte{0x0a, 0x01, 0x0a, 0x01}) {
			t.Errorf("data = %x", r.Data)
		}
	}
	// The data starts with the time of the request.
	if s := sent[0].Data[:16]; !bytes.Equal(s, []byte{0x00, 0xca, 0x9a, 0x3b, 0, 0, 0, 0, 0x40, 0xe2, 0x01, 0, 0, 0, 0, 0}) {
		t.Errorf("the time of the request = %x", s)
	}
}

// TestErrorText checks the text of each message of ICMP and ICMPv6.
func TestErrorText(t *testing.T) {
	hop := netip.MustParseAddr("192.0.2.254")
	for _, tt := range []struct {
		six        bool
		typ, code  int
		want       string
		withoutHop bool
	}{
		{typ: 3, code: 0, want: "Destination Net Unreachable"},
		{typ: 3, code: 4, want: "Frag needed and DF set (mtu = 7)"},
		{typ: 3, code: 15, want: "Precedence Cutoff"},
		{typ: 3, code: 16, want: "Dest Unreachable, Bad Code: 16"},
		{typ: 4, want: "Source Quench"},
		{typ: 5, code: 1, want: "Redirect Host(New nexthop: 192.0.2.254)"},
		{typ: 5, code: 9, want: "Redirect, Bad Code: 9(New nexthop: 192.0.2.254)"},
		{typ: 11, code: 0, want: "Time to live exceeded"},
		{typ: 11, code: 1, want: "Frag reassembly time exceeded"},
		{typ: 11, code: 2, want: "Time exceeded, Bad Code: 2"},
		{typ: 12, want: "Parameter problem: pointer = 7"},
		{typ: 99, want: "Bad ICMP type: 99"},
		{six: true, typ: 1, code: 0, want: "Destination unreachable: No route"},
		{six: true, typ: 1, code: 7, want: "Destination unreachable: Unknown code 7"},
		{six: true, typ: 2, want: "Packet too big: mtu=7"},
		{six: true, typ: 3, code: 1, want: "Time exceeded: Defragmentation failure"},
		{six: true, typ: 3, code: 2, want: "Time exceeded: code 2"},
		{six: true, typ: 4, code: 0, want: "Parameter problem: Wrong header field at 7"},
		{six: true, typ: 4, code: 3, want: "Parameter problem: code 3 at 7"},
		{six: true, typ: 99, want: "unknown icmp type: 99"},
	} {
		text := errorText4
		if tt.six {
			text = errorText6
		}
		if got := text(applet.PingAnswer{Type: tt.typ, Code: tt.code, Info: 7, NextHop: hop}); got != tt.want {
			t.Errorf("type %d code %d = %q, want %q", tt.typ, tt.code, got, tt.want)
		}
	}
}

// changing matches the parts of the output that change from run to run.
var changing = regexp.MustCompile(`time=[0-9.]+ ms|time [0-9]+ms|= [0-9./]+ ms|\[[0-9.]+\]`)

// TestReference runs ping of the system and the applet with the same
// arguments to this host, and compares the output without its times.
func TestReference(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("iputils runs on Linux only")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	host := applet.SystemHost()
	runOne := func(t *testing.T, cmd *applet.Command, args []string) (string, string, int) {
		var out, errOut bytes.Buffer
		inv := &applet.Invocation{
			Args: args, Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errOut, FS: vfs.OS(), Dir: t.TempDir(),
			Env: applet.Environ{"LC_ALL=C", "PATH=" + os.Getenv("PATH")}, Umask: 0o22, Host: host, Applet: "ping",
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
			t.Skipf("no ping on PATH: %v", err)
		}
		return out.String(), errOut.String(), res.Status
	}
	if v, _, _ := runOne(t, nil, []string{"ping", "-V"}); !strings.HasPrefix(v, "ping from iputils ") {
		t.Skipf("the ping on PATH is not of iputils: %q", v)
	}
	for _, args := range []string{
		"-c 2 -i 0.01 127.0.0.1", "-c 1 ::1", "-q -c 3 -i 0.01 127.0.0.1", "-D -c 1 127.0.0.1", "-c 1 -s 0 127.0.0.1",
		"-c 1 -s 65507 127.0.0.1", "-c 1 -p a5 127.0.0.1", "-I lo -c 1 127.0.0.1", "-I ::1 -c 1 ::1", "-a -c 1 127.0.0.1",
		"-O -l 3 -c 3 127.0.0.1", "-c 1 -t 3 -M do 127.0.0.1", "-c 1 0", "-c 1 127.1", "-I nosuch0 -c 1 127.0.0.1",
		"-I 192.0.2.77 -c 1 127.0.0.1", "-c 1 -w 3 127.0.0.1", "-c 1 fe80::1%nosuch0",
	} {
		t.Run(args, func(t *testing.T) {
			argv := append([]string{"ping"}, strings.Fields(args)...)
			out, errOut, st := runOne(t, Ping, argv)
			wantOut, wantErr, wantSt := runOne(t, nil, argv)
			if strings.Contains(wantErr, "socket") || strings.Contains(errOut, "socket") {
				t.Skipf("the system gives no socket of ICMP: %q", wantErr)
			}
			mask := func(s string) string { return changing.ReplaceAllString(s, "T") }
			if mask(out) != mask(wantOut) || errOut != wantErr || st != wantSt {
				t.Errorf("ping wrote %q and %q with status %d\nwant       %q and %q with status %d", out, errOut, st, wantOut, wantErr, wantSt)
			}
		})
	}
}
