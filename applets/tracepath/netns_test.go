//go:build linux && !tinygo

package tracepath

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/goccy/go-yaml"
	"golang.org/x/sys/unix"

	"github.com/xo/hail/applet"
)

// This file runs tracepath on a real network of this host only: an interface
// tun in a namespace of its own, whose routers are the rules of
// testdata/cases.yaml. No packet leaves the namespace.

// record asks TestRecord to write the answers of iputils to
// testdata/golden.yaml.
var record = flag.Bool("record", false, "write the answers of the reference to testdata")

// version is the first line of tracepath -V of the reference.
const version = "tracepath from iputils 20250605"

// inside is the variable of the environment that says that the process has
// the namespace. Its value is the program that runs: hail or iputils.
const inside = "HAIL_TRACEPATH_NET"

// inNamespace runs the test t again in a namespace, with the program
// program. It skips the test where this user gets no namespace.
func inNamespace(t *testing.T, program string) {
	t.Helper()
	// The two runs of this file mostly wait for routers with no answer.
	t.Parallel()
	if out, err := exec.Command("unshare", "-rnm", "ip", "link").CombinedOutput(); err != nil {
		t.Skipf("no namespace: %v: %s", err, out)
	}
	if _, err := os.Stat("/dev/net/tun"); err != nil {
		t.Skip(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	args := []string{"-rnm", os.Args[0], "-test.run=^" + t.Name() + "$", "-test.v"}
	if *record {
		args = append(args, "-record")
	}
	cmd := exec.CommandContext(ctx, "unshare", args...)
	cmd.Env = append(os.Environ(), inside+"="+program, "LC_ALL=C")
	out, err := cmd.CombinedOutput()
	switch {
	case err != nil:
		t.Errorf("%v\n%s", err, out)
	case bytes.Contains(out, []byte("--- SKIP")):
		t.Skipf("%s", out)
	}
}

// TestRecord writes the answers of iputils to testdata/golden.yaml, with the
// flag -record. Without the flag it compares them with the file, when
// tracepath on PATH is the reference.
func TestRecord(t *testing.T) {
	if os.Getenv(inside) == "" {
		b, err := exec.Command("tracepath", "-V").Output()
		if line, _, _ := strings.Cut(string(b), "\n"); err != nil || line != version {
			t.Skipf("tracepath on PATH is not %s", version)
		}
		inNamespace(t, "iputils")
		return
	}
	n := openTun(t)
	var list []result
	for _, c := range readCases(t) {
		list = append(list, n.run(t, c, reference))
	}
	if !*record {
		golden := readGolden(t)
		for _, r := range list {
			equal(t, r, golden[r.Name])
		}
		return
	}
	b, err := yaml.Marshal(list)
	if err != nil {
		t.Fatal(err)
	}
	head := "# The answers of " + version + " to cases.yaml, which the flag\n# -record writes. Do not edit.\n"
	if err := os.WriteFile("testdata/golden.yaml", append([]byte(head), b...), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestNamespace runs the applet through the socket of UDP of Linux, and
// compares the answers with those of iputils.
func TestNamespace(t *testing.T) {
	if os.Getenv(inside) == "" {
		inNamespace(t, "hail")
		return
	}
	n := openTun(t)
	golden := readGolden(t)
	for _, c := range readCases(t) {
		t.Run(c.Name, func(t *testing.T) {
			equal(t, n.run(t, c, hail), golden[c.Name])
		})
	}
}

// program runs tracepath with args.
type program func(ctx context.Context, args []string) (stdout, stderr string, status int, err error)

// reference runs tracepath of iputils.
func reference(ctx context.Context, args []string) (stdout, stderr string, status int, err error) {
	var out, msg bytes.Buffer
	cmd := exec.CommandContext(ctx, "tracepath", args...)
	cmd.Stdout, cmd.Stderr = &out, &msg
	err = cmd.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() >= 0 {
		err = nil
	}
	return out.String(), msg.String(), cmd.ProcessState.ExitCode(), err
}

// hail runs the applet on the system itself.
func hail(ctx context.Context, args []string) (stdout, stderr string, status int, err error) {
	var out, msg bytes.Buffer
	res := Tracepath.Run(ctx, &applet.Invocation{
		Args: append([]string{"tracepath"}, args...), Stdin: strings.NewReader(""), Stdout: &out, Stderr: &msg,
		Applet: "tracepath", Env: applet.Environ{"LC_ALL=C"}, Host: applet.SystemHost(),
	})
	return out.String(), msg.String(), res.Status, ctx.Err()
}

// tun is the network behind an interface tun.
type tun struct {
	fd int

	mu    sync.Mutex
	rules []rule
	count map[int]int
	sent  []string
}

// openTun makes the interface tun of the namespace, gives it addresses, and
// answers the packets that go to it.
func openTun(t *testing.T) *tun {
	t.Helper()
	fd, err := unix.Open("/dev/net/tun", unix.O_RDWR|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { _ = unix.Close(fd) })
	r, err := unix.NewIfreq("hail0")
	if err != nil {
		t.Fatal(err)
	}
	r.SetUint16(unix.IFF_TUN | unix.IFF_NO_PI)
	if err := unix.IoctlIfreq(fd, unix.TUNSETIFF, r); err != nil {
		t.Skip(err)
	}
	for _, args := range []string{
		"link set lo up", "addr add 10.0.0.1/24 dev hail0", "addr add fd00::1/64 dev hail0 nodad",
		"link set hail0 up mtu 1500", "route add default dev hail0", "-6 route add default dev hail0",
	} {
		if out, err := exec.Command("ip", strings.Fields(args)...).CombinedOutput(); err != nil {
			t.Skipf("ip %s: %v: %s", args, err, out)
		}
	}
	// The names of the hosts come from a file.
	var b []byte
	for a, name := range hosts {
		b = fmt.Appendf(b, "%s %s\n", a, name)
	}
	for name, text := range map[string]string{"/etc/hosts": string(b), "/etc/nsswitch.conf": "hosts: files\n"} {
		tmp := t.TempDir() + "/file"
		if err := os.WriteFile(tmp, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := unix.Mount(tmp, name, "", unix.MS_BIND, ""); err != nil {
			t.Skipf("%s: %v", name, err)
		}
	}
	n := &tun{fd: fd}
	go n.serve()
	return n
}

// run runs the case c with the program p.
func (n *tun) run(t *testing.T, c testCase, p program) result {
	t.Helper()
	n.mu.Lock()
	n.rules, n.count, n.sent = c.Answers, make(map[int]int), nil
	n.mu.Unlock()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	stdout, stderr, status, err := p(ctx, c.Args)
	if err != nil {
		t.Fatalf("%s: %v: %s", c.Name, err, stderr)
	}
	r := result{Name: c.Name, Stdout: lines(stdout), Status: status}
	for _, l := range lines(stderr) {
		// iputils writes an empty line after a message.
		if l != "" {
			r.Stderr = append(r.Stderr, l)
		}
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	r.Sent = slices.Clone(n.sent)
	return r
}

// serve answers the packets of the interface until it closes.
func (n *tun) serve() {
	b := make([]byte, 1<<16)
	for {
		size, err := unix.Read(n.fd, b)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return
		}
		n.packet(b[:size])
	}
}

// udp is the number of the protocol UDP.
const udp = 17

// packet answers the packet b.
func (n *tun) packet(b []byte) {
	var src, dst netip.Addr
	var ttl int
	head := b
	switch {
	case len(b) >= 28 && b[0]>>4 == 4 && b[9] == udp:
		src, dst, ttl, head = netip.AddrFrom4([4]byte(b[12:16])), netip.AddrFrom4([4]byte(b[16:20])), int(b[8]), b[int(b[0]&0xf)*4:]
	case len(b) >= 48 && b[0]>>4 == 6 && b[6] == udp:
		src, dst, ttl, head = netip.AddrFrom16([16]byte(b[8:24])), netip.AddrFrom16([16]byte(b[24:40])), int(b[7]), b[40:]
	default:
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	n.sent = append(n.sent, sent(ttl, len(b), int(binary.BigEndian.Uint16(head[2:]))))
	n.count[ttl]++
	for _, r := range n.rules {
		if !r.matches(ttl, n.count[ttl], len(b)) {
			continue
		}
		from := dst
		if r.From != "" {
			from = netip.MustParseAddr(r.From)
		}
		proto, msg := byte(1), r.message(b, head, from, src)
		switch {
		case r.Type == -1:
			proto = udp
		case src.Is6():
			proto = 58
		}
		_, _ = unix.Write(n.fd, ipPacket(from, src, proto, byte(r.back(ttl)), msg))
	}
}

// message returns the answer of the rule r to the packet b with the header
// of UDP head.
func (r rule) message(b, head []byte, from, to netip.Addr) []byte {
	if r.Type == -1 {
		// The sum 0 says that there is none.
		m := []byte{head[2], head[3], head[0], head[1], 0, 12, 0, 0}
		return append(m, "hail"...)
	}
	m := []byte{byte(r.Type), byte(r.Code), 0, 0, 0, 0, 0, 0}
	binary.BigEndian.PutUint16(m[6:], uint16(r.MTU))
	if from.Is4() {
		m = append(m, b[:28]...)
		binary.BigEndian.PutUint16(m[2:], sum(m))
		return m
	}
	m = append(m, b[:min(len(b), 600)]...)
	// The sum covers the addresses, the length and the protocol too.
	pseudo := slices.Concat(from.AsSlice(), to.AsSlice(), []byte{0, 0, byte(len(m) >> 8), byte(len(m)), 0, 0, 0, 58}, m)
	binary.BigEndian.PutUint16(m[2:], sum(pseudo))
	return m
}

// ipPacket returns the message msg of the protocol proto in a packet of IP.
func ipPacket(from, to netip.Addr, proto, ttl byte, msg []byte) []byte {
	if from.Is6() {
		b := []byte{0x60, 0, 0, 0, byte(len(msg) >> 8), byte(len(msg)), proto, ttl}
		return slices.Concat(b, from.AsSlice(), to.AsSlice(), msg)
	}
	size := 20 + len(msg)
	b := slices.Concat([]byte{0x45, 0, byte(size >> 8), byte(size), 0, 0, 0, 0, ttl, proto, 0, 0}, from.AsSlice(), to.AsSlice())
	binary.BigEndian.PutUint16(b[10:], sum(b))
	return append(b, msg...)
}

// sum returns the sum of the Internet of b.
func sum(b []byte) uint16 {
	var n uint32
	for i, c := range b {
		if i%2 == 0 {
			n += uint32(c) << 8
		} else {
			n += uint32(c)
		}
	}
	for n > 0xffff {
		n = n&0xffff + n>>16
	}
	return ^uint16(n)
}
