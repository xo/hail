//go:build !js && !wasip1

package ss

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/goccy/go-yaml"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// The files of the system of the tests.
const (
	services = `# The services of the tests.
domain 53/tcp
domain 53/udp
ssh 22/tcp # The Secure Shell
ssh 22/udp
http 80/tcp www
https 443/tcp
https 443/udp
ipp 631/tcp
http-alt 8080/tcp webcache
afs 7000/tcp
afs 7000/udp
mdns 5353/udp
nim 1058/tcp
high 40001/tcp
`
	protocols = "ip 0 IP\nicmp 1 ICMP\ntcp 6 TCP\nudp 17 UDP\nipv6-icmp 58 IPv6-ICMP\n"
	hosts     = "127.0.0.1 localhost\n::1 localhost\n"
)

// tree returns the files of the system: those of /etc, and three processes
// that have sockets. links holds the symbolic links.
func tree() (files []applettest.File, links map[string]string) {
	links = map[string]string{
		"proc/2400/fd/0": "/dev/null", "proc/2400/fd/3": "socket:[101]", "proc/2400/fd/12": "socket:[107]", "proc/2400/fd/4": "socket:[802]",
		"proc/3100/fd/3": "socket:[101]", "proc/3100/fd/5": "socket:[103]", "proc/3100/fd/6": "socket:[103]", "proc/3100/fd/7": "socket:[601]",
		"proc/3100/task/3100/fd/3": "socket:[101]",
		"proc/2400/task/2400/fd/3": "socket:[101]",
		"proc/77/fd/1":             "pipe:[101]", "proc/77/fd/2": "socket:[911]", "proc/77/fd/9": "socket:[701]",
	}
	files = []applettest.File{
		{Path: "etc", Dir: true}, {Path: "etc/services", Data: services}, {Path: "etc/protocols", Data: protocols}, {Path: "etc/hosts", Data: hosts},
		{Path: "filter", Data: "# a filter\nsport = :22\n or dport = :22\n"}, {Path: "bad", Data: "sport\n"},
		{Path: "proc", Dir: true}, {Path: "proc/net", Dir: true},
		{Path: "proc/sys", Dir: true}, {Path: "proc/sys/net", Dir: true}, {Path: "proc/sys/net/ipv4", Dir: true},
		{Path: "proc/sys/net/ipv4/ip_local_port_range", Data: "32768\t60999\n"},
		{Path: "proc/net/sockstat", Data: "sockets: used 412\nTCP: inuse 23 orphan 1 tw 4 alloc 60 mem 8\nUDP: inuse 9 mem 6\nUDPLITE: inuse 3\nRAW: inuse 1\nFRAG: inuse 2 memory 0\n"},
		{Path: "proc/net/sockstat6", Data: "TCP6: inuse 11\nUDP6: inuse 5\nUDPLITE6: inuse 0\nRAW6: inuse 2\nFRAG6: inuse 0 memory 0\n"},
		{Path: "proc/net/snmp", Data: "Ip: Forwarding DefaultTTL\nIp: 1 64\nTcp: RtoAlgorithm RtoMin CurrEstab InSegs\nTcp: 1 200 17 900\n"},
		{Path: "proc/net/unix", Data: ""}, {Path: "proc/net/netlink", Data: ""}, {Path: "proc/net/packet", Data: ""},
	}
	for _, p := range []struct {
		pid   int
		name  string
		tasks map[int]string
	}{{77, "x \"y\"", nil}, {2400, "sshd", nil}, {3100, "nginx", nil}} {
		dir := fmt.Sprintf("proc/%d", p.pid)
		add := func(dir, name string, pid int) {
			files = append(files, applettest.File{Path: dir, Dir: true}, applettest.File{Path: dir + "/fd", Dir: true},
				applettest.File{Path: dir + "/stat", Data: fmt.Sprintf("%d (%s) S 1 1 1 0 -1 0\n", pid, name)},
				applettest.File{Path: dir + "/comm", Data: name + "\n"},
				applettest.File{Path: dir + "/status", Data: "Name:\t" + name + "\nUid:\t0\t0\t0\t0\n"})
		}
		add(dir, p.name, p.pid)
		files = append(files, applettest.File{Path: dir + "/task", Dir: true})
		add(fmt.Sprintf("%s/task/%d", dir, p.pid), p.name, p.pid)
		for tid, name := range p.tasks {
			add(fmt.Sprintf("%s/task/%d", dir, tid), name, tid)
		}
	}
	return files, links
}

// fakeTable gives the sockets of a dump.
type fakeTable struct{ d dumps }

// ListSockets decodes the messages of the kind of q, as the reader of Linux
// does.
func (f fakeTable) ListSockets(_ context.Context, q applet.SocketQuery) (*applet.SocketList, error) {
	out := &applet.SocketList{Has: ^(applet.SocketOwners | applet.SocketAutoPort)}
	key := map[applet.SocketKind][2]int{
		applet.SocketUnix: {1, 0}, applet.SocketPacket: {17, 0}, applet.SocketNetlink: {16, 255}, applet.SocketVsock: {40, 0}, applet.SocketXDP: {44, 0},
		applet.SocketTCP: {0, 6}, applet.SocketUDP: {0, 17}, applet.SocketRaw: {0, 255}, applet.SocketSCTP: {0, 132}, applet.SocketMPTCP: {0, 262},
	}[q.Kind]
	if q.Kind.Inet() {
		key[0] = map[int]int{4: 2, 6: 10}[q.Family]
	}
	var err error
	out.Sockets, _, err = applet.DecodeSocketDump(q.Kind, f.d[key])
	out.Sockets = slices.DeleteFunc(out.Sockets, func(x applet.Socket) bool { return !wanted(&x, q.States) })
	return out, err
}

// wanted reports whether the mask of states mask asks for the socket x. The
// kernel gives a socket of TCP that is only bound as closed, and chooses the
// associations of SCTP by the states that are not those of an end point. The
// function wanted of shim.c does the same.
func wanted(x *applet.Socket, mask uint32) bool {
	switch x.Kind {
	case applet.SocketPacket, applet.SocketNetlink, applet.SocketXDP:
		return true
	case applet.SocketSCTP:
		if x.State != applet.SocketListening {
			return mask&^(listenState|closedState) != 0
		}
	case applet.SocketTCP:
		if x.State == applet.SocketClosed && mask&(1<<applet.SocketBoundInactive) != 0 {
			return true
		}
	}
	return mask&(1<<x.State) != 0
}

// fakeNet has one link, lo.
type fakeNet struct{}

func (fakeNet) Dump(applet.NetKind, int) (*applet.NetObjects, error) {
	return &applet.NetObjects{Links: []applet.Link{{Index: 1, Name: "lo"}}}, nil
}

func (fakeNet) Change(applet.NetChange) error { return errors.ErrUnsupported }

func (fakeNet) NSID(any) (int32, error) { return 0, errors.ErrUnsupported }

// resolver knows localhost alone.
type resolver struct{}

func (resolver) Lookup(_ context.Context, network, host string) ([]string, error) {
	if host != "localhost" {
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	return map[string][]string{"ip": {"127.0.0.1", "::1"}, "ip4": {"127.0.0.1"}, "ip6": {"::1"}}[network], nil
}

func (resolver) LookupCNAME(context.Context, string) (string, error) {
	return "", errors.ErrUnsupported
}

func (resolver) LookupAddr(_ context.Context, addr string) (string, error) {
	if addr != "127.0.0.1" && addr != "::1" {
		return "", &net.DNSError{Err: "no such host", Name: addr, IsNotFound: true}
	}
	return "localhost", nil
}

// answer is what a run of ss gives.
type answer struct {
	Run, Stdout, Stderr string
	Status              int
}

// golden is an answer in golden.yaml. It holds lines, because a block of YAML
// does not keep the spaces at the end of a line.
type golden struct {
	Run    string   `yaml:"run"`
	Stdout []string `yaml:"stdout,omitempty"`
	Stderr []string `yaml:"stderr,omitempty"`
	Status int      `yaml:"status"`
}

// split returns the variables and the arguments of the command line run. A
// backslash takes the next character as it is, and ” is an empty word.
func split(run string) (env, args []string) {
	for _, w := range strings.Fields(run) {
		if w == "''" {
			w = ""
		}
		w = strings.ReplaceAll(w, "\\", "")
		if len(args) == 0 && strings.Contains(w, "=") {
			env = append(env, w)
			continue
		}
		args = append(args, w)
	}
	return env, args
}

// invocation returns the call of ss with the command line run and the
// sockets d.
func invocation(t *testing.T, d dumps, run string) *applet.Invocation {
	t.Helper()
	files, links := tree()
	mem := vfs.NewMem()
	if err := applettest.MakeTree(mem, ".", files, 0o22); err != nil {
		t.Fatal(err)
	}
	for name, target := range links {
		if err := mem.Symlink(target, name); err != nil {
			t.Fatal(err)
		}
	}
	env, args := split(run)
	return &applet.Invocation{
		Args: args, Applet: "ss", FS: mem, Dir: "/", Env: append(applet.Environ{"LC_ALL=C.UTF-8"}, env...), Stdin: strings.NewReader("sport = :80\n"),
		Host: applet.Host{SocketTable: fakeTable{d}, NetConfig: fakeNet{}, Procs: &applet.FileProcs{FS: mem}, Resolver: resolver{}},
	}
}

// runSS runs the applet with the command line run on the sockets d.
func runSS(t *testing.T, d dumps, run string) answer {
	t.Helper()
	var stdout, stderr bytes.Buffer
	inv := invocation(t, d, run)
	inv.Stdout, inv.Stderr = &stdout, &stderr
	res := Ss.Run(t.Context(), inv)
	return answer{Run: run, Stdout: stdout.String(), Stderr: maskUsage(stderr.String()), Status: res.Status}
}

// maskUsage replaces the usage of a program, which is its own (D53).
func maskUsage(s string) string {
	if i := strings.Index(s, "Usage:"); i >= 0 {
		return s[:i] + "USAGE\n"
	}
	return s
}

// readYAML reads a file of testdata.
func readYAML(t *testing.T, name string, to any) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	if err := yaml.UnmarshalWithOptions(b, to, yaml.Strict()); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
}

// TestGolden runs the command lines of testdata/cases.yaml on the sockets of
// scene, and compares the answers with those of ss of iproute2 7.4.0 in
// testdata/golden.yaml. [TestRecord] writes that file.
func TestGolden(t *testing.T) {
	var runs []string
	readYAML(t, "cases.yaml", &runs)
	var answers []golden
	readYAML(t, "golden.yaml", &answers)
	want := make(map[string]answer)
	for _, a := range answers {
		want[a.Run] = answer{Run: a.Run, Stdout: text(a.Stdout), Stderr: text(a.Stderr), Status: a.Status}
	}
	d := scene()
	for _, run := range runs {
		t.Run(run, func(t *testing.T) {
			w, ok := want[run]
			if !ok {
				t.Fatal("no answer of the reference: run go test -run TestRecord -record")
			}
			if got := runSS(t, d, run); got != w {
				t.Error(difference(got, w))
			}
		})
	}
}

// text returns the text of lines.
func text(lines []string) string {
	var b strings.Builder
	for _, l := range lines {
		b.WriteString(l + "\n")
	}
	return b.String()
}

// difference returns the lines of got and want that differ.
func difference(got, want answer) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s: status %d, want %d\n", got.Run, got.Status, want.Status)
	for _, x := range [][2]string{{got.Stdout, want.Stdout}, {got.Stderr, want.Stderr}} {
		g, w := strings.SplitAfter(x[0], "\n"), strings.SplitAfter(x[1], "\n")
		n := 0
		for i := 0; i < max(len(g), len(w)) && n < 8; i++ {
			var a, c string
			if i < len(g) {
				a = g[i]
			}
			if i < len(w) {
				c = w[i]
			}
			if a != c && (i == 0 || strings.Join(strings.Fields(a), " ") != strings.Join(strings.Fields(c), " ")) {
				n++
				fmt.Fprintf(&b, " got %q\nwant %q\n", a, c)
			}
		}
	}
	return b.String()
}
