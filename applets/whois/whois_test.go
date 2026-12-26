package whois

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/proc"
	"github.com/xo/hail/regex"
	"github.com/xo/hail/vfs"
)

// TestMain lets the binary of the tests be the starter of the runs of the
// reference.
func TestMain(m *testing.M) {
	proc.RunStarter(os.Args)
	os.Exit(m.Run())
}

// TestGolden runs the cases of whois and compares the answers with the
// client of the whois package.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Whois)
}

// network is a network of the test. Each name has one address or more, and
// each address leads to a server of the test on 127.0.0.1. The servers write
// down the queries in log.
type network struct {
	t     *testing.T
	ctx   context.Context
	names map[string][]string

	mu sync.Mutex
	// routes gives the real address of the server at an address and a port.
	routes map[string]string
	log    []string
}

// newNetwork returns a network with no servers.
func newNetwork(t *testing.T) *network {
	t.Helper()
	switch runtime.GOOS {
	case "js", "wasip1", "wasip2":
		t.Skip("the build has no sockets")
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	return &network{t: t, ctx: ctx, names: make(map[string][]string), routes: make(map[string]string)}
}

// serve starts a server that answers each query with reply. It has the name
// name and the address addr of the network, and the port 43 unless name
// gives another one. It returns the port on 127.0.0.1.
func (n *network) serve(name, addr, reply string) string {
	n.t.Helper()
	return n.serveFunc(name, addr, func(c net.Conn) { _, _ = io.WriteString(c, reply) })
}

// serveFunc starts a server that answers each query with a call of f.
func (n *network) serveFunc(name, addr string, f func(net.Conn)) string {
	n.t.Helper()
	host, port, ok := strings.Cut(name, ":")
	if !ok {
		port = "43"
	}
	l, err := applet.SystemHost().Sockets.Listen(n.ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		n.t.Fatal(err)
	}
	n.names[host] = []string{addr}
	n.routes[net.JoinHostPort(addr, port)] = l.Addr().String()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			_ = c.SetDeadline(time.Now().Add(10 * time.Second))
			q, _ := bufio.NewReader(c).ReadString('\n')
			n.mu.Lock()
			n.log = append(n.log, name+" "+strings.TrimSuffix(q, "\r\n"))
			n.mu.Unlock()
			f(c)
			_ = c.Close()
		}
	}()
	_, real, _ := net.SplitHostPort(l.Addr().String())
	return real
}

// queries returns the queries that the servers got.
func (n *network) queries() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]string(nil), n.log...)
}

func (n *network) Lookup(_ context.Context, _, host string) ([]string, error) {
	if a := n.names[host]; len(a) > 0 {
		return a, nil
	}
	return nil, errors.New("no such host")
}

func (n *network) Dial(ctx context.Context, network, local, address string, timeout time.Duration) (net.Conn, error) {
	n.mu.Lock()
	n.log = append(n.log, "dial "+address)
	real, ok := n.routes[address]
	n.mu.Unlock()
	if !ok {
		return nil, errors.New("no route to " + address)
	}
	return applet.SystemHost().Sockets.Dial(ctx, network, local, real, timeout)
}

func (n *network) Listen(context.Context, string, string) (net.Listener, error) {
	return nil, errors.ErrUnsupported
}

func (n *network) ListenPacket(context.Context, string, string) (net.PacketConn, error) {
	return nil, errors.ErrUnsupported
}

// result is the end of a run of whois.
type result struct {
	status         int
	stdout, stderr string
}

// setup changes an invocation before its run.
type setup func(*applet.Invocation)

// env sets the environment of a run.
func env(kv ...string) setup {
	return func(inv *applet.Invocation) { inv.Env = kv }
}

// runWhois runs args with the applet on the network n, or on the network of
// the system when n is nil. The files are in memory.
func runWhois(t *testing.T, n *network, args []string, setups ...setup) result {
	t.Helper()
	var stdout, stderr bytes.Buffer
	host := applet.SystemHost()
	if n != nil {
		host.Sockets, host.Resolver = n, n
	}
	inv := &applet.Invocation{
		Args: append([]string{"whois"}, args...), Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr,
		FS: applettest.System(vfs.NewMem()), Dir: "/", Env: applet.Environ{"LC_ALL=C.UTF-8"},
		Umask: 0o22, Host: host, Applet: "whois",
	}
	for _, f := range setups {
		f(inv)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	res := Whois.Run(ctx, inv)
	if res.Signal != 0 {
		return result{128 + int(res.Signal), stdout.String(), stderr.String()}
	}
	return result{res.Status, stdout.String(), stderr.String()}
}

// The answers of the servers of the tests, in the form of the real ones.
const (
	ianaCom = "% IANA WHOIS server\r\n\r\ndomain:       COM\r\n\r\nwhois:        whois.verisign-grs.com\r\n"
	ianaIP  = "% IANA WHOIS server\r\n\r\nrefer:        whois.apnic.net\r\n\r\ninetnum:      1.0.0.0 - 1.255.255.255\r\nwhois:        whois.apnic.net\r\n"
	ianaNo  = "% IANA WHOIS server\r\n% This query returned 0 objects.\r\n%\r\n% You queried for zz but this server does not have\r\n"
	thin    = "   Domain Name: EXAMPLE.COM\r\n   Registrar WHOIS Server: whois.registrar.example\r\n>>> Last update of whois database: now <<<\r\n\r\nNOTICE: legal text\r\n"
	thinOut = "   Domain Name: EXAMPLE.COM\n   Registrar WHOIS Server: whois.registrar.example\n>>> Last update of whois database: now <<<\n\nNOTICE: legal text\n"
)

// The addresses of the servers of the tests. No packet goes to them.
const (
	addrIANA      = "192.0.32.59"
	addrRegistry  = "198.51.100.1"
	addrRegistrar = "198.51.100.2"
	addrOther     = "198.51.100.3"
)

// com returns a network with whois.iana.org, the registry of com with the
// answer registry, and a registrar.
func com(t *testing.T, registry string) *network {
	n := newNetwork(t)
	n.serve(hostIANA, addrIANA, ianaCom)
	n.serve(hostVerisign, addrRegistry, registry)
	n.serve("whois.registrar.example", addrRegistrar, "Domain Name: example.com\r\nRegistrant Name: x\r\nRegistrar WHOIS Server: whois.other.example\r\n")
	return n
}

// TestDomain follows a domain from whois.iana.org to the registry and then
// to the registrar.
func TestDomain(t *testing.T) {
	registrar := "Domain Name: example.com\nRegistrant Name: x\nRegistrar WHOIS Server: whois.other.example\n"
	first := []string{
		"dial " + addrIANA + ":43", hostIANA + " com",
		"dial " + addrRegistry + ":43", hostVerisign + " domain example.com",
	}
	both := append(append([]string(nil), first...), "dial "+addrRegistrar+":43", "whois.registrar.example example.com")
	for _, c := range []struct {
		name     string
		registry string
		args     []string
		want     result
		queries  []string
	}{
		{"a thin registry", thin, []string{"Example.COM."}, result{0, thinOut + registrar, ""}, both},
		{"a word of the registry", thin, []string{"domain", "example.com"}, result{0, thinOut + registrar, ""}, both},
		{"no recursion", thin, []string{"--no-recursion", "example.com"}, result{0, thinOut, ""}, first},
		{"no legal text", thin, []string{"-H", "example.com"}, result{0, strings.TrimSuffix(thinOut, "\nNOTICE: legal text\n") + registrar, ""}, both},
		{"verbose", "x\n", []string{"--verbose", "example.com"}, result{1, "Using server whois.iana.org.\nQuery string: \"com\"\n\n" +
			"Using server whois.verisign-grs.com.\nQuery string: \"domain example.com\"\n\nx\n", ""}, first},
		{"no such domain", "No match for \"EXAMPLE.COM\".\r\n", []string{"example.com"}, result{1, "No match for \"EXAMPLE.COM\".\n", ""}, first},
		{"a whole record", "Registrar WHOIS Server: whois.registrar.example\nRegistrant Organization: x\n", []string{"example.com"},
			result{1, "Registrar WHOIS Server: whois.registrar.example\nRegistrant Organization: x\n", ""}, first},
		{"a registrar that is a flag", "Registrar WHOIS Server: -evil.example\n", []string{"example.com"},
			result{1, "Registrar WHOIS Server: -evil.example\n", ""}, first},
		{"a registrar with a port", "Registrar WHOIS Server: whois.registrar.example:25\n", []string{"example.com"},
			result{1, "Registrar WHOIS Server: whois.registrar.example:25\n", ""}, first},
		{"a registrar that is the registry", "Registrar WHOIS Server: WHOIS.VERISIGN-GRS.COM\n", []string{"example.com"},
			result{1, "Registrar WHOIS Server: WHOIS.VERISIGN-GRS.COM\n", ""}, first},
		{"a registrar that is not there", "Registrar WHOIS Server: whois.gone.example\n", []string{"example.com"},
			result{2, "Registrar WHOIS Server: whois.gone.example\n", "getaddrinfo(whois.gone.example): Name or service not known\n"}, first},
	} {
		t.Run(c.name, func(t *testing.T) {
			n := com(t, c.registry)
			if got := runWhois(t, n, c.args); got != c.want {
				t.Errorf("whois %q:\n got %+v\nwant %+v", c.args, got, c.want)
			}
			if got := n.queries(); !reflect.DeepEqual(got, c.queries) {
				t.Errorf("whois %q: queries\n got %q\nwant %q", c.args, got, c.queries)
			}
		})
	}
}

// TestNumber checks what whois.iana.org gets for an address and an AS
// number, and that the whole object goes to the registry only.
func TestNumber(t *testing.T) {
	for _, c := range []struct{ object, iana, query string }{
		{"1.1.1.1", "1.0.0.0", "1.1.1.1"},
		{"1.1.1.0/24", "1.0.0.0", "1.1.1.0/24"},
		{"::ffff:1.1.1.1", "1.0.0.0", "::ffff:1.1.1.1"},
		{"2001:DB8:1:2::3", "2001:db8::", "2001:db8:1:2::3"},
		{"2001:db8:1::/48", "2001:db8::", "2001:db8:1::/48"},
		{"AS13335", "AS13335", "as13335"},
	} {
		n := newNetwork(t)
		n.serve(hostIANA, addrIANA, ianaIP)
		n.serve(hostAPNIC, addrRegistry, "inetnum: x\n")
		if got, want := runWhois(t, n, []string{c.object}), (result{0, "inetnum: x\n", ""}); got != want {
			t.Errorf("whois %s = %+v, want %+v", c.object, got, want)
		}
		want := []string{"dial " + addrIANA + ":43", hostIANA + " " + c.iana, "dial " + addrRegistry + ":43", hostAPNIC + " " + c.query}
		if got := n.queries(); !reflect.DeepEqual(got, want) {
			t.Errorf("whois %s: queries %q, want %q", c.object, got, want)
		}
	}
}

// TestNoServer checks an object for which whois.iana.org names no server.
func TestNoServer(t *testing.T) {
	private := "inetnum: 10.0.0.0 - 10.255.255.255\nstatus: RESERVED\n"
	for _, c := range []struct {
		reply string
		args  []string
		want  result
	}{
		{private, []string{"10.0.0.1"}, result{1, private, ""}},
		{ianaNo, []string{"example.zz"}, result{1, unknownObject, ""}},
		{"", []string{"example.zz"}, result{1, unknownObject, ""}},
		{"domain: ZZ\nwhois: -x\n", []string{"example.zz"}, result{1, "domain: ZZ\nwhois: -x\n", ""}},
	} {
		n := newNetwork(t)
		n.serve(hostIANA, addrIANA, c.reply)
		if got := runWhois(t, n, c.args); got != c.want {
			t.Errorf("whois %q = %+v, want %+v", c.args, got, c.want)
		}
	}
	if got, want := runWhois(t, newNetwork(t), []string{"example.com"}), (result{2, "", "getaddrinfo(whois.iana.org): Name or service not known\n"}); got != want {
		t.Errorf("without whois.iana.org: %+v, want %+v", got, want)
	}
}

// TestIANA checks -I and a word that can be a top-level domain, which both
// show the answer of whois.iana.org.
func TestIANA(t *testing.T) {
	refer := "refer: whois.verisign-grs.com\n"
	for _, c := range []struct {
		reply   string
		args    []string
		want    result
		queries []string
	}{
		{refer, []string{"-I", "example.com"}, result{0, refer + thinOut, ""}, []string{hostIANA + " example.com", hostVerisign + " example.com"}},
		{"whois: whois.verisign-grs.com\n", []string{"-I", "example.com"}, result{0, "whois: whois.verisign-grs.com\n" + thinOut, ""},
			[]string{hostIANA + " example.com", hostVerisign + " example.com"}},
		{"domain: EXAMPLE.COM\n", []string{"-I", "example.com"}, result{1, "domain: EXAMPLE.COM\n", ""}, []string{hostIANA + " example.com"}},
		{ianaCom, []string{"com"}, result{0, strings.ReplaceAll(ianaCom, "\r", ""), ""}, []string{hostIANA + " com"}},
		{refer, []string{"com"}, result{0, refer + "\n\nFound a referral to whois.verisign-grs.com.\n\n" + thinOut, ""},
			[]string{hostIANA + " com", hostVerisign + " com"}},
		{"refer: whois.iana.org\n", []string{"com"}, result{0, "refer: whois.iana.org\n", ""}, []string{hostIANA + " com"}},
	} {
		n := com(t, thin)
		n.serve(hostIANA, addrIANA, c.reply)
		if got := runWhois(t, n, c.args); got != c.want {
			t.Errorf("whois %q with %q:\n got %+v\nwant %+v", c.args, c.reply, got, c.want)
		}
		var got []string
		for _, q := range n.queries() {
			if !strings.HasPrefix(q, "dial ") {
				got = append(got, q)
			}
		}
		if !reflect.DeepEqual(got, c.queries) {
			t.Errorf("whois %q with %q: queries %q, want %q", c.args, c.reply, got, c.queries)
		}
	}
}

// TestReferral follows the line ReferralServer of ARIN.
func TestReferral(t *testing.T) {
	for _, c := range []struct {
		line   string
		label  string // "" when the applet does not follow the line
		status int
	}{
		{"rwhois://rwhois.example.net:4321", "rwhois.example.net:4321", 0},
		{"RWHOIS://rwhois.example.net:4321/", "rwhois.example.net:4321", 0},
		{"whois://rwhois.example.net", "rwhois.example.net", 0},
		{"rwhois.example.net", "rwhois.example.net", 0},
		{"whois://rwhois.example.net:43", "rwhois.example.net:43", 0},
		{"whois://198.51.100.3", "198.51.100.3", 0},
		{"rwhois.example.net:4321", "", 0},
		{"whois://rwhois.example.net:25", "", 0},
		{"whois://rwhois.example.net:0", "", 0},
		{"whois://rwhois.example.net:99999", "", 0},
		{"whois://rwhois.example.net:x", "", 0},
		{"http://rwhois.example.net/", "", 0},
		{"whois://-rwhois.example.net", "", 0},
		{"whois://rwhois.example.net\x1b[31m", "", 0},
		{"whois://user@rwhois.example.net", "", 0},
		{"whois://localhost", "", 0},
		{"whois://whois.arin.net", "", 0},
		{"whois://", "", 0},
	} {
		n := newNetwork(t)
		record := "NetRange: x\nReferralServer:  " + c.line + "\n"
		n.serve(hostARIN, addrRegistry, record)
		n.serve("rwhois.example.net", addrOther, "customer\n")
		n.serve("rwhois.example.net:4321", addrOther, "customer\n")
		want := result{0, record, ""}
		if c.label != "" {
			want.stdout += "\n\nFound a referral to " + c.label + ".\n\ncustomer\n"
		}
		if got := runWhois(t, n, []string{"-h", hostARIN, "8.8.8.8"}); got != want {
			t.Errorf("%q:\n got %+v\nwant %+v", c.line, got, want)
		}
	}
}

// TestPrivateReferral checks that a server on the internet cannot lead the
// applet into a private network, and that a server in one can.
func TestPrivateReferral(t *testing.T) {
	for _, c := range []struct {
		name    string
		first   string
		addrs   []string
		refused bool
	}{
		{"loopback", addrRegistry, []string{"127.0.0.1"}, true},
		{"private", addrRegistry, []string{"10.0.0.1", "192.168.1.1", "fd00::1"}, true},
		{"one public address", addrRegistry, []string{"10.0.0.1", addrOther}, false},
		{"from a private server", "10.0.0.9", []string{"10.0.0.1"}, false},
	} {
		n := newNetwork(t)
		n.serve(hostARIN, c.first, "ReferralServer: whois://in.example.net\n")
		n.serve("in.example.net", c.addrs[len(c.addrs)-1], "inside\n")
		n.names["in.example.net"] = c.addrs
		want := result{0, "ReferralServer: whois://in.example.net\n\n\nFound a referral to in.example.net.\n\ninside\n", ""}
		if c.refused {
			want.status = 1
			want.stdout = strings.TrimSuffix(want.stdout, "inside\n")
			want.stderr = "whois: the referral to in.example.net leads into a private network, so it is not followed\n"
		}
		if got := runWhois(t, n, []string{"-h", hostARIN, "8.8.8.8"}); got != want {
			t.Errorf("%s:\n got %+v\nwant %+v", c.name, got, want)
		}
		for _, q := range n.queries() {
			if c.first == addrRegistry && strings.HasPrefix(q, "dial 10.") {
				t.Errorf("%s: %s", c.name, q)
			}
		}
	}
}

// TestLoop checks two servers that name each other.
func TestLoop(t *testing.T) {
	n := newNetwork(t)
	n.serve(hostIANA, addrIANA, "refer: whois.arin.net\n")
	n.serve(hostARIN, addrRegistry, "ReferralServer: whois://whois.iana.org\n")
	want := result{0, "refer: whois.arin.net\n\n\nFound a referral to whois.arin.net.\n\nReferralServer: whois://whois.iana.org\n", ""}
	if got := runWhois(t, n, []string{"-h", hostIANA, "com"}); got != want {
		t.Errorf("a loop:\n got %+v\nwant %+v", got, want)
	}
}

// TestManyReferrals checks the limit on a server that names itself with
// another port each time.
func TestManyReferrals(t *testing.T) {
	n := newNetwork(t)
	n.serveFunc(hostARIN, addrRegistry, func(c net.Conn) {
		_, _ = fmt.Fprintf(c, "ReferralServer: whois://whois.arin.net:%d\n", 5000+len(n.queries()))
	})
	real := n.routes[net.JoinHostPort(addrRegistry, "43")]
	for p := range 100 {
		n.routes[net.JoinHostPort(addrRegistry, strconv.Itoa(5000+p))] = real
	}
	got := runWhois(t, n, []string{"-h", hostARIN, "8.8.8.8"})
	if c := strings.Count(got.stdout, "ReferralServer"); got.status != 1 || c != maxServers {
		t.Errorf("%d answers and status %d, want %d answers and status 1", c, got.status, maxServers)
	}
	if want := "whois: stopped after 5 servers, because each one names another\n"; got.stderr != want {
		t.Errorf("stderr %q, want %q", got.stderr, want)
	}
}

// TestDefaults checks the server for the objects that whois.iana.org does
// not know.
func TestDefaults(t *testing.T) {
	for _, c := range []struct {
		args []string
		env  string
		want string
	}{
		{[]string{"FOO-BAR"}, "", hostARIN + " foo-bar"},
		{[]string{"FOO-BAR"}, "WHOIS_SERVER=whois.registrar.example", "whois.registrar.example foo-bar"},
		{[]string{"XY1-RIPE"}, "WHOIS_SERVER=whois.registrar.example", hostRIPE + " --charset UTF-8 xy1-ripe"},
		{[]string{"AS-FOO"}, "", hostRIPE + " --charset UTF-8 as-foo"},
		{[]string{"!FOO"}, "", hostNSI + " !FOO"},
		{[]string{"XY1-AP"}, "", hostAPNIC + " xy1-ap"},
		{[]string{"-r", "example.com"}, "", hostRIPE + " -r --charset UTF-8 example.com"},
		{[]string{"-q", "version"}, "", hostRIPE + " -q version --charset UTF-8 "},
		{[]string{"-h", "WHOIS.RIPE.NET.", "foo"}, "", hostRIPE + " --charset UTF-8 foo"},
	} {
		n := newNetwork(t)
		for i, host := range []string{hostARIN, hostRIPE, hostAPNIC, hostNSI, "whois.registrar.example"} {
			n.serve(host, fmt.Sprintf("198.51.100.%d", i+1), "ok\n")
		}
		got := runWhois(t, n, c.args, env("LC_ALL=C", c.env))
		if want := (result{0, "ok\n", ""}); got != want {
			t.Errorf("whois %q = %+v, want %+v", c.args, got, want)
		}
		if q := n.queries(); q[len(q)-1] != c.want {
			t.Errorf("whois %q: query %q, want %q", c.args, q[len(q)-1], c.want)
		}
	}
}

// TestLine checks the query for each server that has a syntax of its own.
// The answers of whois 5.6.6 are from a run in a namespace with servers of
// the test on 2026-12-26. The applet leaves out the flag -V with the
// version of the client that the reference sends to a server of the RIPE
// kind.
func TestLine(t *testing.T) {
	for _, c := range []struct {
		host, object string
		flags        []string
		want         string
		warn         bool
	}{
		{hostARIN, "8.8.8.8", nil, "n + 8.8.8.8", false},
		{hostARIN, "8.8.8.0/24", nil, "r + = 8.8.8.0/24", false},
		{hostARIN, "2001:db8::/32", nil, "r + = 2001:db8::/32", false},
		{hostARIN, "as15169", nil, "a 15169", false},
		{hostARIN, "foo-arin", nil, "foo-arin", false},
		{hostARIN, "n 8.8.8.8", nil, "n 8.8.8.8", false},
		{hostARIN, "8.8.8", nil, "8.8.8", false},
		{hostARIN, "8.8.8.8", []string{"-r"}, "-r n + 8.8.8.8", true},
		{hostRIPE, "193.0.0.1", []string{"-r", "-T person"}, "-r -T person --charset UTF-8 193.0.0.1", false},
		{hostAPNIC, "1.1.1.1", []string{"-r"}, "-r 1.1.1.1", false},
		{hostAFRINIC, "1.1.1.1", []string{"-r"}, "-r 1.1.1.1", false},
		{hostLACNIC, "1.1.1.1", []string{"-r"}, "-r 1.1.1.1", true},
		{hostDENIC, "example.de", nil, "-T dn,ace example.de", false},
		{hostDENIC, "example.de", []string{"-r"}, "-r example.de", true},
		{hostDENIC, "192.0.2.1", nil, "192.0.2.1", false},
		{hostDENIC, "foo bar.de", nil, "foo bar.de", false},
		{hostPunktum, "example.dk", nil, "--charset=utf-8 --show-handles example.dk", false},
		{hostDKHM, "example.dk", nil, "--charset=utf-8 --show-handles example.dk", false},
		{hostJPNIC, "as2500", nil, "AS 2500/e", false},
		{hostJPNIC, "1.1.1.1", nil, "1.1.1.1/e", false},
		{hostJPRS, "example.jp", nil, "example.jp/e", false},
		{hostJPRS, "example.jp/e", nil, "example.jp/e", false},
		{"whois.example", "", []string{"-t person"}, "-t person ", true},
	} {
		got, warn := line(server{host: c.host, explicit: true}, c.object, c.flags)
		if got != c.want || warn != c.warn {
			t.Errorf("%s %q %q = %q, %v, want %q, %v", c.host, c.object, c.flags, got, warn, c.want, c.warn)
		}
	}
	if got, _ := line(server{host: hostVerisign, explicit: true}, "example.com", nil); got != "example.com" {
		t.Errorf("the registry of com with -h got %q", got)
	}
}

// TestConfig checks /etc/whois.conf.
func TestConfig(t *testing.T) {
	conf := func(text string) setup {
		return func(inv *applet.Invocation) {
			mem := vfs.NewMem()
			if err := mem.Mkdir("etc", 0o755); err != nil {
				t.Fatal(err)
			}
			if err := applettest.MakeTree(mem, "etc", []applettest.File{{Path: "whois.conf", Data: text}}, 0o22); err != nil {
				t.Fatal(err)
			}
			inv.FS = applettest.System(mem)
		}
	}
	good := "# a comment\n\n\\.COM$\twhois.registrar.example\n^10\\. whois.registrar.example\n"
	for _, c := range []struct {
		conf string
		args []string
		want result
	}{
		{good, []string{"EXAMPLE.com"}, result{0, "ok\n", ""}},
		{good, []string{"10.0.0.1"}, result{0, "ok\n", ""}},
		{good, []string{"foo", "bar"}, result{1, unknownObject, ""}},
		{good + "one two three\n", []string{"foo"}, result{2, "", "Cannot parse this line: one two three\n"}},
		{"nothing\n", []string{"foo"}, result{2, "", "Cannot parse this line: nothing\n"}},
		{"( whois.registrar.example\n", []string{"foo"}, result{2, "", "Invalid regular expression '(': Unmatched ( or \\(\n"}},
		{strings.Repeat("x", 2*maxLine), []string{"foo"}, result{2, "", "/etc/whois.conf: bufio.Scanner: token too long\n"}},
		{good, []string{"-h", "whois.other.example", "example.com"}, result{0, "other\n", ""}},
	} {
		n := newNetwork(t)
		n.serve("whois.registrar.example", addrRegistrar, "ok\n")
		n.serve("whois.other.example", addrOther, "other\n")
		if got := runWhois(t, n, c.args, conf(c.conf)); got != c.want {
			t.Errorf("whois %q with %.60q:\n got %+v\nwant %+v", c.args, c.conf, got, c.want)
		}
	}
}

// TestTerminal checks that an answer sends no control character to a
// terminal, and that a pipe gets the bytes as they are (D82).
func TestTerminal(t *testing.T) {
	reply := "a\tb \x1b[31mred\x07\r\ncaf\xc3\xa9 caf\xe9 \xc2\x9b1m \xe2\x80\xae\nend"
	raw := strings.ReplaceAll(reply, "\r", "") + "\n"
	shown := "a\tb \\033[31mred\\007\ncaf\xc3\xa9 caf\\351 \\302\\2331m \\342\\200\\256\nend\n"
	n := newNetwork(t)
	n.serve("whois.other.example", addrOther, reply)
	args := []string{"-h", "whois.other.example", "foo"}
	if got, want := runWhois(t, n, args), (result{0, raw, ""}); got != want {
		t.Errorf("a pipe:\n got %+v\nwant %+v", got, want)
	}
	got := runWhois(t, n, args, func(inv *applet.Invocation) {
		inv.Host.Terms = applettest.NewTerms(applet.WinSize{Rows: 24, Cols: 80}, inv.Stdout)
	})
	if want := (result{0, shown, ""}); got != want {
		t.Errorf("a terminal:\n got %+v\nwant %+v", got, want)
	}
}

// clock is a clock that goes on by step at each look.
type clock struct {
	now  time.Time
	step time.Duration
}

func (c *clock) Now() time.Time {
	c.now = c.now.Add(c.step)
	return c.now
}

func (c *clock) Sleep(context.Context, time.Duration) error {
	return nil
}

// TestLimits checks a server that never ends its answer, a server that does
// not answer, and the end of a run by its context.
func TestLimits(t *testing.T) {
	n := newNetwork(t)
	stop := make(chan struct{})
	t.Cleanup(func() { close(stop) })
	n.serveFunc("whois.slow.example", addrOther, func(c net.Conn) {
		_, _ = io.WriteString(c, "first\n")
		select {
		case <-stop:
		case <-time.After(10 * time.Second):
		}
	})
	n.serveFunc("whois.endless.example", addrRegistry, func(c net.Conn) {
		// The bound holds when the applet does not stop.
		for range 1 << 16 {
			if _, err := io.WriteString(c, "more\n"); err != nil {
				return
			}
		}
	})
	// The clock starts in the past, so that the deadline of a read is over.
	past := func(inv *applet.Invocation) { inv.Host.Clock = &clock{now: time.Now().Add(-2 * idleTimeout)} }
	if got := runWhois(t, n, []string{"-h", "whois.slow.example", "foo"}, past); got.status != 2 || got.stderr != "Timeout.\n" && !strings.HasPrefix(got.stderr, "write: ") {
		t.Errorf("a slow server: %+v", got)
	}
	fast := func(inv *applet.Invocation) { inv.Host.Clock = &clock{now: time.Now(), step: maxTime / 4} }
	got := runWhois(t, n, []string{"-h", "whois.endless.example", "foo"}, fast)
	if got.status != 2 || got.stderr != "Timeout.\n" || len(got.stdout) > 1<<18 {
		t.Errorf("an endless server: status %d, stderr %q, %d bytes", got.status, got.stderr, len(got.stdout))
	}

	r := &timedReader{inv: &applet.Invocation{Host: applet.SystemHost()}, end: time.Now().Add(time.Hour)}
	if _, err := r.Read(make([]byte, 1)); err == nil || err.Error() != "The answer is larger than 256 MB." {
		t.Errorf("a large answer: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(200*time.Millisecond, cancel)
	host := applet.SystemHost()
	host.Sockets, host.Resolver = n, n
	inv := &applet.Invocation{Args: []string{"whois", "-h", "whois.slow.example", "foo"}, Stdout: io.Discard, Stderr: io.Discard,
		FS: applettest.System(vfs.NewMem()), Dir: "/", Host: host, Applet: "whois"}
	start := time.Now()
	if res := Whois.Run(ctx, inv); res.Status == 0 && res.Signal == 0 {
		t.Errorf("a canceled run = %+v", res)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("a canceled run took %v", d)
	}
}

// failWriter fails each write with err.
type failWriter struct {
	err error
}

func (w failWriter) Write([]byte) (int, error) {
	return 0, w.err
}

// TestWriteError checks an output that takes no data.
func TestWriteError(t *testing.T) {
	n := newNetwork(t)
	n.serve("whois.other.example", addrOther, "x\n")
	args := []string{"-h", "whois.other.example", "foo"}
	got := runWhois(t, n, args, func(inv *applet.Invocation) { inv.Stdout = failWriter{fs.ErrInvalid} })
	if got.status != 1 || !strings.HasPrefix(got.stderr, "whois: write error: ") {
		t.Errorf("a failed write: %+v", got)
	}
}

// TestNoSockets checks a host that has no sockets, such as WASI.
func TestNoSockets(t *testing.T) {
	none := func(inv *applet.Invocation) { inv.Host.Sockets, inv.Host.Resolver = nil, nil }
	for _, c := range []struct{ host, want string }{
		{"whois.other.example", "getaddrinfo(whois.other.example): Operation not supported\n"},
		{"192.0.2.1", "connect: Operation not supported\n"},
	} {
		if got, want := runWhois(t, nil, []string{"-h", c.host, "foo"}, none), (result{2, "", c.want}); got != want {
			t.Errorf("whois -h %s = %+v, want %+v", c.host, got, want)
		}
	}
}

// TestLongLine checks that a line longer than a chunk comes out whole.
func TestLongLine(t *testing.T) {
	n := newNetwork(t)
	text := strings.Repeat("x", 3*chunk+7)
	n.serve("whois.other.example", addrOther, text+"\nend\n")
	got := runWhois(t, n, []string{"-h", "whois.other.example", "foo"})
	if want := text + "\nend\n"; got.status != 0 || got.stdout != want {
		t.Errorf("a long line: status %d and %d bytes, want %d", got.status, len(got.stdout), len(want))
	}
}

// TestUsage checks the usage errors. They end with a line that points to
// --help, where the reference prints its help.
func TestUsage(t *testing.T) {
	hint := "Try 'whois --help' for more information.\n"
	for _, c := range []struct {
		args []string
		env  string
		want result
	}{
		{nil, "", result{1, "", "whois: missing object\n" + hint}},
		{[]string{"-z", "foo"}, "", result{1, "", "whois: invalid option -- 'z'\n" + hint}},
		{[]string{"--bogus"}, "", result{1, "", "whois: unrecognized option '--bogus'\n" + hint}},
		{[]string{"--ver"}, "", result{1, "", "whois: option '--ver' is ambiguous; possibilities: '--version' '--verbose'\n" + hint}},
		{[]string{"--h"}, "", result{1, "", "whois: option '--h' is ambiguous; possibilities: '--help' '--host'\n" + hint}},
		{[]string{"--host"}, "", result{1, "", "whois: option '--host' requires an argument\n" + hint}},
		{[]string{"-T"}, "", result{1, "", "whois: option requires an argument -- 'T'\n" + hint}},
		{[]string{"foo"}, "WHOIS_OPTIONS=--bogus", result{1, "", "whois: unrecognized option '--bogus'\n" + hint}},
	} {
		if got := runWhois(t, newNetwork(t), c.args, env(c.env)); got != c.want {
			t.Errorf("whois %q = %+v, want %+v", c.args, got, c.want)
		}
	}
	got := runWhois(t, newNetwork(t), []string{"--help"})
	if got.status != 0 || got.stderr != "" || !strings.Contains(got.stdout, "--no-recursion") {
		t.Errorf("whois --help = %+v", got)
	}
}

// TestPublic checks which addresses a referral can lead to.
func TestPublic(t *testing.T) {
	for s, want := range map[string]bool{
		"1.1.1.1": true, "192.0.32.59": true, "2620:0:2d0:200::59": true, "::ffff:1.1.1.1": true, "64:ff9b::101:101": true, "2002:101:101::1": true,
		"127.0.0.1": false, "10.1.2.3": false, "172.16.0.1": false, "192.168.0.1": false, "169.254.169.254": false, "100.64.0.1": false,
		"0.0.0.0": false, "0.1.2.3": false, "224.0.0.1": false, "255.255.255.255": false, "240.0.0.1": false, "192.0.0.1": false, "198.18.0.1": false,
		"::": false, "::1": false, "fe80::1": false, "fd00::1": false, "ff02::1": false, "::ffff:10.0.0.1": false, "64:ff9b::a00:1": false, "2002:a00:1::1": false,
		"fec0::1": false, "::10.0.0.1": false,
	} {
		if got := public(netip.MustParseAddr(s)); got != want {
			t.Errorf("public(%s) = %v, want %v", s, got, want)
		}
	}
}

// FuzzReferral checks that no text of an answer gives a server whose name
// looks like a flag or holds a character that a name does not have.
func FuzzReferral(f *testing.F) {
	for _, s := range []string{"whois://a.b:43", "rwhois://[2001:db8::1]:4321", "-a.b", "a.b\x00", "whois://[::1", "whois://[::1]x", "a..b", "1.2.3.4", "fe80::1%-x"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		for _, get := range []func(string) (server, bool){bareServer, referralServer} {
			r, ok := get(s)
			if !ok {
				continue
			}
			_, err := netip.ParseAddr(r.host)
			if err != nil && !validName(r.host) || r.host[0] == '-' || !printable(r.label()) || !ascii(r.host) || strings.ContainsAny(r.host, " %") {
				t.Errorf("%q gives the server %q", s, r.host)
			}
			if p, err := strconv.Atoi(r.port); err != nil || p != 43 && p < 1024 {
				t.Errorf("%q gives the port %q", s, r.port)
			}
			if !r.referral {
				t.Errorf("%q gives a server that is not marked as a referral", s)
			}
		}
	})
}

// FuzzVisible checks that no byte that visible returns is a control
// character.
func FuzzVisible(f *testing.F) {
	for _, s := range []string{"plain", "\x1b[0m", "\xc2\x9b", "\xff", "caf\u00e9", "\u202e"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if v := visible(s); !printable(v) {
			t.Errorf("visible(%q) = %q", s, v)
		}
	})
}

// reference reports whether the pinned release of the whois package is on
// PATH.
func reference(t *testing.T) bool {
	t.Helper()
	if runtime.GOOS != "linux" {
		return false
	}
	for _, d := range filepath.SplitList(os.Getenv("PATH")) {
		if _, err := os.Stat(filepath.Join(d, "whois")); err == nil {
			out, _, _ := applettest.Reference(t, nil, "whois", "--version")
			return strings.Contains(string(out), " "+applet.Known("whois").Release+".")
		}
	}
	return false
}

// TestReference runs the reference and the applet against the same server
// on 127.0.0.1, and compares the answers and the queries.
func TestReference(t *testing.T) {
	n := newNetwork(t)
	if !reference(t) {
		t.Skip("the pinned release of whois is not on PATH")
	}
	for _, reply := range []string{
		"", "one\r\ntwo\r\n", "no end", "\r\n\r\nblank\r\n\r\n", "refer: whois.example.net\n", "ReferralServer: whois://whois.example.net\n", thin,
	} {
		port := n.serve("server", "127.0.0.1", reply)
		for _, args := range [][]string{
			{"example.com"}, {"--verbose", "EXAMPLE.COM."}, {"-H", "192.0.2.1"}, {"-r", "-T", "person", "FOO"}, {"--no-recursion", "as1"}, {"-q", "sources"}, {"a", "B", "C"},
		} {
			argv := append([]string{"whois", "-h", "127.0.0.1", "-p", port}, args...)
			if args[0] == "-H" && reply == thin {
				// The reference hides only the texts that it knows.
				continue
			}
			before := len(n.queries())
			stdout, stderr, status := applettest.Reference(t, nil, argv...)
			middle := len(n.queries())
			want := result{status, string(stdout), stderr}
			got := runWhois(t, nil, argv[1:], env("LC_ALL=C"))
			if got != want {
				t.Errorf("%q with %q:\n got %+v\nwant %+v", argv, reply, got, want)
			}
			q := n.queries()
			if a, b := q[before:middle], q[middle:]; !reflect.DeepEqual(a, b) {
				t.Errorf("%q: the reference sent %q and the applet %q", argv, a, b)
			}
		}
	}
}

// TestSearchLimit checks that whois asks no server when a line of
// /etc/whois.conf takes too many steps (D120).
func TestSearchLimit(t *testing.T) {
	old := regex.SetDefaultLimit(1)
	defer regex.SetDefaultLimit(old)
	n := newNetwork(t)
	got := runWhois(t, n, []string{"foo"}, func(inv *applet.Invocation) {
		mem := vfs.NewMem()
		if err := mem.Mkdir("etc", 0o755); err != nil {
			t.Fatal(err)
		}
		files := []applettest.File{{Path: "whois.conf", Data: `(.)\1 whois.registrar.example`}}
		if err := applettest.MakeTree(mem, "etc", files, 0o22); err != nil {
			t.Fatal(err)
		}
		inv.FS = applettest.System(mem)
	})
	if want := (result{2, "", "Invalid regular expression '(.)\\1': the regular expression takes too many steps\n"}); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}
