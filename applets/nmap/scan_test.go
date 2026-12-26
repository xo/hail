package nmap

import (
	"context"
	"errors"
	"net/netip"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// closedAll is a network where each host refuses each port after 10 ms.
func closedAll(sentProbe) reply { return reply{after: 10 * time.Millisecond, out: refused} }

// TestSockets checks that the engine never holds more sockets than a quarter
// of the limit of the process, also when a rate asks for more.
func TestSockets(t *testing.T) {
	for _, args := range []string{"-T5 -Pn -p-", "-T5 -Pn -p- --min-rate 1e6"} {
		n := newFake(t, closedAll)
		r := runFake(t, t.Context(), n, "", append(strings.Fields(args), "192.0.2.0/30")...)
		if r.status != 0 {
			t.Errorf("%s: status %d, %q", args, r.status, r.err)
		}
		if n.most != testSockets || len(n.sent) != 4*65535 {
			t.Errorf("%s: %d sockets at once and %d probes, and want %d and %d", args, n.most, len(n.sent), testSockets, 4*65535)
		}
	}
}

// TestPace checks the pauses and the rates of the options.
func TestPace(t *testing.T) {
	for _, tt := range []struct {
		args string
		// least and most hold the time of the scan of 20 ports.
		least, most time.Duration
		atOnce      int
	}{
		{"-T2", 19 * 400 * time.Millisecond, 9 * time.Second, 1},
		{"-T1", 19 * 15 * time.Second, 290 * time.Second, 1},
		{"-T0", 19 * 5 * time.Minute, 96 * time.Minute, 1},
		{"-T3", 0, 100 * time.Millisecond, 20},
		{"--scan-delay 1s", 19 * time.Second, 20 * time.Second, 1},
		{"--max-rate 10", 1700 * time.Millisecond, 2100 * time.Millisecond, 20},
		{"--max-parallelism 1", 200 * time.Millisecond, 210 * time.Millisecond, 1},
		{"--max-parallelism 1 --min-rate 100", 100 * time.Millisecond, 210 * time.Millisecond, 3},
	} {
		n := newFake(t, closedAll)
		r := runFake(t, t.Context(), n, "", append(strings.Fields(tt.args), "-Pn", "-n", "-p", "1-20", "192.0.2.1")...)
		took := n.now.Sub(began)
		if r.status != 0 || took < tt.least || took > tt.most || n.most > tt.atOnce {
			t.Errorf("%s: status %d, %v, %d at once, and want %v to %v and %d", tt.args, r.status, took, n.most, tt.least, tt.most, tt.atOnce)
		}
	}
}

// TestRetries checks how often the engine asks a silent port. A network that
// loses nothing gets one more probe, and one that loses packets gets more.
func TestRetries(t *testing.T) {
	silence := func(sentProbe) reply { return reply{} }
	// lossy answers the port 1 only at the fourth probe, and the others one
	// after the other before it.
	lossy := func(p sentProbe) reply {
		if p.try >= 4-int(p.port) {
			return reply{after: time.Millisecond, out: refused}
		}
		return reply{}
	}
	for _, tt := range []struct {
		name, args string
		answer     func(sentProbe) reply
		want       int
		state      string
	}{
		{"silence", "-T3", silence, 6, "1/filtered/"},
		{"no retry", "--max-retries 0", silence, 3, "1/filtered/"},
		{"loss", "-T3", lossy, 4 + 3 + 2, "1/closed/"},
		{"loss and one retry", "--max-retries 1", lossy, 2 + 2 + 2, "1/filtered/"},
	} {
		n := newFake(t, tt.answer)
		r := runFake(t, t.Context(), n, "", append(strings.Fields(tt.args), "-Pn", "-n", "-p", "1-3", "-oG", "-", "192.0.2.1")...)
		if len(n.sent) != tt.want || !strings.Contains(r.out, "Ports: "+tt.state) {
			t.Errorf("%s: %d probes, and want %d. The output is %q", tt.name, len(n.sent), tt.want, r.out)
		}
	}
}

// TestSlowRefusal checks the engine on Windows, which reports a refused
// connection only after two seconds.
func TestSlowRefusal(t *testing.T) {
	n := newFake(t, func(p sentProbe) reply { return reply{after: 2 * time.Second, out: refused} })
	p := templates[5].pace
	p.sockets, p.refusal = 100, 3*time.Second
	e := newScanner(p, n, n.Now)
	h := &hostScan{target: &target{addr: netip.MustParseAddr("192.0.2.1")}, probes: []probe{{port: 1}, {port: 2}}, order: []int32{0, 1}}
	if err := e.run(t.Context(), []*hostScan{h}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(h.found, []outcome{refused, refused}) || h.rtt.known || len(n.sent) != 2 {
		t.Errorf("the ports are %v after %d probes, and the time of an answer is %v", h.found, len(n.sent), h.rtt)
	}
}

// TestShortage checks that a probe that finds no socket goes out again, and
// that the scan ends when no socket comes back.
func TestShortage(t *testing.T) {
	n := newFake(t, nil)
	n.answer = func(p sentProbe) reply {
		if len(n.events) >= 8 {
			return reply{out: busy, err: syscall.EMFILE}
		}
		return closedAll(p)
	}
	r := runFake(t, t.Context(), n, "", "-Pn", "-n", "-p", "1-2000", "-oG", "-", "192.0.2.1")
	if r.status != 0 || !strings.Contains(r.out, "Ignored State: closed (2000)") {
		t.Errorf("status %d, %q, %q", r.status, r.out, r.err)
	}
	n = newFake(t, func(sentProbe) reply { return reply{out: busy, err: syscall.EMFILE} })
	r = runFake(t, t.Context(), n, "", "-Pn", "-n", "-p", "1-2000", "192.0.2.1")
	if r.status != 1 || !strings.HasPrefix(r.err, "nmap: the system gives no more sockets: ") || len(n.sent) > 200 {
		t.Errorf("status %d after %d probes, %q", r.status, len(n.sent), r.err)
	}
}

// TestNoAddress checks a host that the system has no address for.
func TestNoAddress(t *testing.T) {
	var gone error
	for no, o := range outcomes {
		if o == busy && noAddress(no) {
			gone = no
		}
	}
	if gone == nil {
		t.Skip("this system has no such error")
	}
	n := newFake(t, func(p sentProbe) reply {
		if p.addr.As4()[3] == 1 {
			return reply{out: busy, err: gone}
		}
		return closedAll(p)
	})
	r := runFake(t, t.Context(), n, "", "-Pn", "-n", "-p", "1-300", "-oG", "-", "192.0.2.1-2")
	if r.status != 0 || !strings.Contains(r.out, "filtered (300)") || !strings.Contains(r.out, "closed (300)") {
		t.Errorf("status %d, %q, %q", r.status, r.out, r.err)
	}
	if n.now.Sub(began) > time.Second || strings.Count(r.err, "\n") != 1 {
		t.Errorf("the scan took %v, and wrote %q", n.now.Sub(began), r.err)
	}
	// Many such hosts take no longer than one.
	n = newFake(t, func(sentProbe) reply { return reply{out: busy, err: gone} })
	r = runFake(t, t.Context(), n, "", "-sn", "-n", "192.0.2.0/24")
	if r.status != 0 || n.now.Sub(began) > time.Second || !strings.Contains(r.out, "(0 hosts up)") {
		t.Errorf("status %d after %v, %q, %q", r.status, n.now.Sub(began), r.out, r.err)
	}
}

// TestEmpty checks the time for a network where no host answers. The three
// probes to each of 256 hosts wait for a second, and the second three for two
// seconds. With testSockets sockets, this takes 36 seconds at best.
func TestEmpty(t *testing.T) {
	n := newFake(t, func(sentProbe) reply { return reply{} })
	r := runFake(t, t.Context(), n, "", "-sn", "-n", "192.0.2.0/24")
	if took := n.now.Sub(began); r.status != 0 || took > 38*time.Second {
		t.Errorf("status %d after %v", r.status, took)
	}
}

// TestNoEcho checks the search for hosts when the user cannot send ICMP.
func TestNoEcho(t *testing.T) {
	n := newFake(t, func(p sentProbe) reply {
		switch {
		case p.echo:
			return reply{out: noEcho, err: errors.ErrUnsupported}
		case p.addr.As4()[3] == 1 && p.port == 80:
			return reply{after: time.Millisecond, out: opened}
		}
		return reply{}
	})
	r := runFake(t, t.Context(), n, "", "-sn", "-n", "-oG", "-", "192.0.2.0/29")
	if r.status != 0 || r.err != "" || strings.Count(r.out, "Status: Up") != 1 {
		t.Errorf("status %d, %q, %q", r.status, r.out, r.err)
	}
	// With no port left to ask, no host can answer.
	r = runFake(t, t.Context(), newFake(t, n.answer), "", "-n", "-p", "22", "--exclude-ports", "80,443", "192.0.2.0/29")
	if r.status != 0 || !strings.Contains(r.out, "8 IP addresses (0 hosts up)") {
		t.Errorf("status %d, %q, %q", r.status, r.out, r.err)
	}
}

// TestOrder checks the order of the ports with and without -r.
func TestOrder(t *testing.T) {
	inOrder := func(args ...string) bool {
		n := newFake(t, closedAll)
		runFake(t, t.Context(), n, "", append(args, "-Pn", "-n", "-p", "1-1000", "192.0.2.1")...)
		if len(n.sent) != 1000 {
			t.Errorf("%v: %d probes", args, len(n.sent))
		}
		return slices.IsSorted(n.ports())
	}
	if !inOrder("-r") {
		t.Error("-r does not keep the order of the ports")
	}
	if inOrder() {
		t.Error("the ports of a scan without -r are in order")
	}
}

// TestCancel checks that a scan ends at once when its context ends.
func TestCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	n := newFake(t, func(sentProbe) reply { return reply{} })
	waits := 0
	n.each = func() {
		if waits++; waits == 3 {
			cancel()
		}
	}
	r := runFake(t, ctx, n, "", "-Pn", "-n", "-p-", "10.0.0.0/8")
	if r.status == 0 || n.now.Sub(began) > 10*time.Second {
		t.Errorf("status %d after %v, %q", r.status, n.now.Sub(began), r.err)
	}
}

// TestLoss checks that the engine asks more slowly when the network loses
// packets, and that a firewall alone does not slow it.
func TestLoss(t *testing.T) {
	addr := &target{addr: netip.MustParseAddr("192.0.2.1")}
	window := func(answer func(sentProbe) reply) float64 {
		n := newFake(t, answer)
		p := templates[3].pace
		p.sockets = 1000
		e := newScanner(p, n, n.Now)
		h := &hostScan{target: addr}
		for i := range 400 {
			h.probes, h.order = append(h.probes, probe{port: uint16(i)}), append(h.order, int32(i))
		}
		if err := e.run(t.Context(), []*hostScan{h}); err != nil {
			t.Fatal(err)
		}
		return e.window
	}
	first := templates[3].pace.begin
	silence := window(func(sentProbe) reply { return reply{} })
	if silence <= float64(first) {
		t.Errorf("a firewall makes the window %v", silence)
	}
	lost := window(func(p sentProbe) reply {
		if p.try == 0 {
			return reply{}
		}
		return closedAll(p)
	})
	if lost >= silence/2 {
		t.Errorf("a network that loses packets leaves the window at %v", lost)
	}
}
