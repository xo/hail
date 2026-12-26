package nmap

import (
	"bytes"
	"context"
	"io"
	"io/fs"
	"net"
	"net/netip"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// began is the time at which each run on a fakeNet starts.
var began = time.Unix(1000000000, 0)

// sentProbe is a probe that the engine sent.
type sentProbe struct {
	addr netip.Addr
	probe
	at   time.Time
	wait time.Duration
	// try counts the probes of the same kind to the same host before this
	// one.
	try int
}

// reply is what a fakeNet answers. The zero value is silence.
type reply struct {
	after time.Duration
	out   outcome
	err   error
}

// event is an answer that is on its way.
type event struct {
	at  time.Time
	ctx context.Context
	a   answer
}

// fakeNet is a network and a clock in memory. The time passes only while the
// engine waits.
type fakeNet struct {
	t   *testing.T
	now time.Time
	// answer gives the answer to a probe.
	answer func(p sentProbe) reply
	// each runs before each wait, or is nil.
	each func()

	sent   []sentProbe
	tries  map[sentProbe]int
	events []event
	// most is the most probes that waited at the same time.
	most int
}

// newFake returns a network with the answers of answer.
func newFake(t *testing.T, answer func(p sentProbe) reply) *fakeNet {
	return &fakeNet{t: t, now: began, answer: answer, tries: make(map[sentProbe]int)}
}

func (n *fakeNet) Now() time.Time { return n.now }

func (n *fakeNet) Sleep(_ context.Context, d time.Duration) error {
	n.now = n.now.Add(d)
	return nil
}

func (n *fakeNet) start(ctx context.Context, a answer, addr netip.Addr, p probe, wait time.Duration) {
	key := sentProbe{addr: addr, probe: p}
	s := sentProbe{addr: addr, probe: p, at: n.now, wait: wait, try: n.tries[key]}
	n.tries[key]++
	n.sent = append(n.sent, s)
	r := n.answer(s)
	if r.out == silent && r.after == 0 || r.after > wait {
		r = reply{after: wait, out: silent}
	}
	a.out, a.err = r.out, r.err
	if r.out.alive() {
		a.rtt = r.after
	}
	e := event{n.now.Add(r.after), ctx, a}
	i := len(n.events)
	for i > 0 && n.events[i-1].at.After(e.at) {
		i--
	}
	n.events = slices.Insert(n.events, i, e)
	n.most = max(n.most, len(n.events))
}

func (n *fakeNet) next(ctx context.Context, d time.Duration) (answer, bool) {
	if n.each != nil {
		n.each()
	}
	if ctx.Err() != nil {
		return answer{}, false
	}
	// A probe that the engine gave up ends at once.
	i := max(slices.IndexFunc(n.events, func(e event) bool { return e.ctx.Err() != nil }), 0)
	if len(n.events) == 0 && d < 0 {
		n.t.Fatal("the engine waits for an answer that never comes")
	}
	if len(n.events) == 0 || d >= 0 && n.events[i].ctx.Err() == nil && n.events[i].at.After(n.now.Add(d)) {
		n.now = n.now.Add(d)
		return answer{}, false
	}
	e := n.events[i]
	n.events = slices.Delete(n.events, i, i+1)
	if e.ctx.Err() != nil {
		e.a.out = canceled
	} else if e.at.After(n.now) {
		n.now = e.at
	}
	return e.a, true
}

// ports returns the ports that the engine asked, in the order of the probes.
func (n *fakeNet) ports() []uint16 {
	var list []uint16
	for _, s := range n.sent {
		if !s.echo {
			list = append(list, s.port)
		}
	}
	return list
}

// testNames is the resolver of a test.
type testNames struct{}

func (testNames) Lookup(_ context.Context, _, host string) ([]string, error) {
	switch host {
	case "two.example":
		return []string{"192.0.2.1", "2001:db8::1", "192.0.2.77"}, nil
	case "one.example":
		return []string{"192.0.2.2"}, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
}

func (testNames) LookupAddr(_ context.Context, addr string) (string, error) {
	switch addr {
	case "192.0.2.1":
		return "ptr.example", nil
	case "192.0.2.3":
		return "bad\x1b[2J<&\"name", nil
	}
	return "", &net.DNSError{Err: "no such host", Name: addr, IsNotFound: true}
}

func (testNames) LookupCNAME(_ context.Context, host string) (string, error) { return host, nil }

// testSockets is how many sockets a run of a test can hold open. A build by
// TinyGo has no more.
const testSockets = 64

// limited is the part Sockets of a process that can hold open n files.
type limited struct {
	applet.Sockets
	n int
}

func (l limited) OpenFiles() (int, bool) { return l.n, true }

// etcServices is the file of the names of the ports in a test.
const etcServices = "ssh 22/tcp\ntelnet 23/tcp\ndomain 53/udp\nhttp 80/tcp www\nodd/name 81/tcp\nhttps 443/tcp\nhttp-alt 8080/tcp\n"

// result of a run of nmap.
type answerText struct {
	out, err string
	status   int
	fs       fs.FS
}

// runFake runs nmap on n. Its version is VERSION in the output.
func runFake(t *testing.T, ctx context.Context, n *fakeNet, stdin string, args ...string) answerText {
	t.Helper()
	mem := vfs.NewMem()
	for name, text := range map[string]string{
		"etc/services": etcServices,
		"w/list":       "# hosts\n192.0.2.1 192.0.2.2 # two\n\n\t192.0.2.3\n",
	} {
		dir, _, _ := strings.Cut(name, "/")
		if err := mem.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		f, err := mem.OpenFile(name, vfs.O_WRONLY|vfs.O_CREATE, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(f.(io.Writer), text); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	var out, errOut bytes.Buffer
	inv := &applet.Invocation{
		Args: append([]string{"nmap"}, args...), Stdin: strings.NewReader(stdin), Stdout: &out, Stderr: &errOut,
		FS: applettest.System(mem), Dir: "/w", Env: applet.Environ{"LC_ALL=C", "TZ=UTC0"}, Applet: "nmap",
		Host: applet.Host{Clock: n, Resolver: testNames{}, Sockets: limited{n: 4 * testSockets}},
	}
	res := run(ctx, inv, n)
	if len(n.events) > 0 {
		t.Errorf("%d probes still wait after the end", len(n.events))
	}
	return answerText{plainVersion(out.String()), plainVersion(errOut.String()), res.Status, mem}
}

// plainVersion returns s with VERSION in place of the version of hail.
func plainVersion(s string) string { return strings.ReplaceAll(s, applet.Version(), "VERSION") }

// file returns the text of the file name, which the run wrote.
func (a answerText) file(t *testing.T, name string) string {
	t.Helper()
	b, err := fs.ReadFile(a.fs, "w/"+name)
	if err != nil {
		t.Fatal(err)
	}
	return plainVersion(string(b))
}

// office is a network with three hosts. 192.0.2.1 answers an echo request
// and has the ports 22 and 80, 192.0.2.2 has a firewall and the port 443, and
// 192.0.2.3 is a host with a name that can harm a terminal. No other host
// answers.
func office(p sentProbe) reply {
	const ms = time.Millisecond
	switch p.addr.String() {
	case "192.0.2.1", "2001:db8::1":
		switch {
		case p.echo:
			return reply{after: 10 * ms, out: replied}
		case p.port == 22, p.port == 80:
			return reply{after: 12 * ms, out: opened}
		}
		return reply{after: 11 * ms, out: refused}
	case "192.0.2.2":
		switch {
		case p.port == 443 && !p.echo:
			return reply{after: 20 * ms, out: opened}
		case p.port == 81:
			return reply{after: 20 * ms, out: prohibited}
		}
	case "192.0.2.3":
		if !p.echo {
			return reply{after: 5 * ms, out: reset}
		}
	case "192.0.2.4":
		return reply{after: ms, out: noHost, err: syscall.EHOSTUNREACH}
	}
	return reply{}
}
