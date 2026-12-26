//go:build !tinygo && !js && !wasip1

package drill

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/binary"
	"io/fs"
	"os"
	"strings"
	"testing"

	"codeberg.org/miekg/dns"
	"codeberg.org/miekg/dns/rdata"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/internal/dnsclient/dnstest"
	"github.com/xo/hail/proc"
	"github.com/xo/hail/vfs"
)

// TestMain lets the binary of the tests be the starter of the runs of the
// reference.
func TestMain(m *testing.M) {
	proc.RunStarter(os.Args)
	os.Exit(m.Run())
}

// TestCases runs the cases without a server in testdata/applets (D51).
func TestCases(t *testing.T) {
	applettest.Golden(t, Drill)
}

// TestGolden compares drill with the recorded answers of drill of ldns 1.9.2.
func TestGolden(t *testing.T) {
	dnstest.Golden(t, Drill)
}

// FuzzDrill prints answers of a hostile server (D55).
func FuzzDrill(f *testing.F) {
	dnstest.Fuzz(f, Drill, []string{
		"@192.0.2.1 example.test",
		"@192.0.2.1 -V 5 -a -D example.test",
		"@192.0.2.1 -s -Q example.test",
		"@192.0.2.1 -s example.test dnskey",
		"@192.0.2.1 -S example.test",
		"@192.0.2.1 -S example.test soa",
		"@192.0.2.1 -T example.test",
		"@192.0.2.1 example.test axfr",
	})
}

// runOn runs drill with the server sock on the files of m.
func runOn(t *testing.T, m vfs.Namespace, sock applet.Sockets, args ...string) (stdout, stderr string, status int) {
	t.Helper()
	var o, e bytes.Buffer
	host := applet.SystemHost()
	host.Sockets, host.NameServers = sock, nil
	res := Drill.Run(t.Context(), &applet.Invocation{
		Args: append([]string{"drill"}, args...), Stdin: strings.NewReader(""), Stdout: &o, Stderr: &e,
		FS: m, Dir: "/", Env: applet.Environ{"TZ=UTC"}, Host: host, Applet: "drill",
	})
	return o.String(), e.String(), res.Status
}

// newServer returns the server of the tests without sockets.
func newServer(t *testing.T) *dnstest.Server {
	t.Helper()
	s, err := dnstest.New()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// TestFiles writes a query and an answer to files, and reads them again.
func TestFiles(t *testing.T) {
	m := vfs.NewMem()
	sock := &dnstest.Canned{Answer: newServer(t).Answer}
	if stdout, stderr, st := runOn(t, m, sock, "@192.0.2.1", "-q", "q", "mx", "example.test"); stdout+stderr != "" || st != 0 || len(sock.Dials) != 0 {
		t.Errorf("-q: status %d, %q, %q, %q", st, stdout, stderr, sock.Dials)
	}
	read := func(name string) []string {
		fsys, p, err := m.Resolve("/" + name)
		if err != nil {
			t.Fatal(err)
		}
		b, err := fs.ReadFile(fsys, p)
		if err != nil {
			t.Fatal(err)
		}
		return strings.SplitAfter(string(b), "\n")
	}
	const head = ";  0  1  2  3  4  5  6  7  8  9 10 11 12 13 14 15 16 17 18 19\n"
	l := read("q")
	// The ID takes the first two bytes.
	if l[0] != head || l[2][6:] != " 01 00 00 01 00 00 00 00 00 00 07 65 78 61 6d 70 6c 65\t;\t   1-  20\n" || l[3] != " 04 74 65 73 74 00 00 0f 00 01\n" {
		t.Errorf("the file of the query is %q", l)
	}
	want, stderr, st := runOn(t, m, sock, "@192.0.2.1", "-f", "q", "-w", "a")
	if st != 0 || stderr != "" || !strings.Contains(want, "10 mail.example.test.") {
		t.Fatalf("-f: status %d, %q, %q", st, want, stderr)
	}
	// The message has no server and no time when it comes from the file.
	got, stderr, st := runOn(t, m, sock, "-i", "a")
	i, j := strings.Index(want, ";; Query time"), strings.Index(got, ";; Query time")
	if st != 0 || stderr != "" || i < 0 || j < 0 || got[:j] != want[:i] || !strings.Contains(got, "WHEN: Thu Jan  1 00:00:00 1970\n") {
		t.Errorf("-i: status %d, %q, %q, want %q", st, got, stderr, want)
	}
}

// signer is a key that signs records of a zone.
type signer struct {
	key  *dns.DNSKEY
	priv ed25519.PrivateKey
}

// newSigner returns a key of the zone made from the byte seed.
func newSigner(zone string, seed byte) *signer {
	priv := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{seed}, ed25519.SeedSize))
	return &signer{&dns.DNSKEY{
		Hdr: dns.Header{Name: zone, Class: dns.ClassINET, TTL: 60},
		DNSKEY: rdata.DNSKEY{
			Flags: 257, Protocol: 3, Algorithm: dns.ED25519,
			PublicKey: base64.StdEncoding.EncodeToString(priv.Public().(ed25519.PublicKey)),
		},
	}, priv}
}

// sign returns set and its signature.
func (s *signer) sign(t *testing.T, set ...dns.RR) []dns.RR {
	t.Helper()
	sig := dns.NewRRSIG(s.key.Hdr.Name, dns.ED25519, s.key.KeyTag(), 1577836800, 2114380800)
	if err := sig.Sign(s.priv, set, new(dns.SignOption)); err != nil {
		t.Fatal(err)
	}
	return append(set, sig)
}

// rr returns the record of the line s.
func rr(t *testing.T, s string) dns.RR {
	t.Helper()
	r, err := dns.New(s)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// TestChaseForged runs a chase against servers that forge one step of the
// chain. None of them leads to the trusted key of the root.
func TestChaseForged(t *testing.T) {
	root, zone, thief := newSigner(".", 1), newSigner("a.test.", 2), newSigner("a.test.", 9)
	zsk := newSigner("a.test.", 3)
	zsk.key.Flags = 256
	other := newSigner("other.", 4)
	www := rr(t, "www.a.test. 60 IN A 192.0.2.1")
	for _, c := range []struct {
		name string
		// key, ds and data answer for the keys of the zone, for its DS, and
		// for the name.
		key, ds, data []dns.RR
		status        int
	}{
		{"right", zone.sign(t, zone.key), root.sign(t, zone.key.ToDS(dns.SHA256)), zone.sign(t, www), 0},
		{"a key that signs keys", zone.sign(t, zone.key, zsk.key), root.sign(t, zone.key.ToDS(dns.SHA256)), zsk.sign(t, www), 0},
		{"another key", thief.sign(t, thief.key), root.sign(t, zone.key.ToDS(dns.SHA256)), thief.sign(t, www), 29},
		{"another key beside the right one", thief.sign(t, zone.key, thief.key), root.sign(t, zone.key.ToDS(dns.SHA256)), thief.sign(t, www), 29},
		{"a DS that the zone signed", thief.sign(t, thief.key), thief.sign(t, thief.key.ToDS(dns.SHA256)), thief.sign(t, www), 29},
		{"a DS without a signature", thief.sign(t, thief.key), []dns.RR{thief.key.ToDS(dns.SHA256)}, thief.sign(t, www), 29},
		{"a DS with a signature of other data", thief.sign(t, thief.key),
			append([]dns.RR{thief.key.ToDS(dns.SHA256)}, root.sign(t, zone.key.ToDS(dns.SHA256))[1:]...), thief.sign(t, www), 35},
		{"other data", zone.sign(t, zone.key), root.sign(t, zone.key.ToDS(dns.SHA256)),
			append([]dns.RR{rr(t, "www.a.test. 60 IN A 192.0.2.2")}, zone.sign(t, www)[1:]...), 35},
		{"a signer outside of the name", zone.sign(t, zone.key), root.sign(t, zone.key.ToDS(dns.SHA256)), other.sign(t, www), 29},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := vfs.NewMem()
			if err := applettest.MakeTree(m, ".", []applettest.File{{Path: "key", Data: root.key.String() + "\n"}}, 0o22); err != nil {
				t.Fatal(err)
			}
			sock := &dnstest.Canned{Answer: func(b []byte) [][]byte {
				q := &dns.Msg{Data: append(binary.BigEndian.AppendUint16(nil, uint16(len(b))), b...)}
				if err := q.Unpack(); err != nil {
					t.Error(err)
					return nil
				}
				r := &dns.Msg{ID: q.ID, Question: q.Question}
				r.Response = true
				name := q.Question[0].Header().Name
				switch typ := dns.RRToType(q.Question[0]); {
				case typ == dns.TypeDNSKEY && name == ".":
					r.Answer = root.sign(t, root.key)
				case typ == dns.TypeDNSKEY && name == "a.test.":
					r.Answer = c.key
				case typ == dns.TypeDNSKEY && name == "other.":
					r.Answer = other.sign(t, other.key)
				case typ == dns.TypeDS && name == "a.test.":
					r.Answer = c.ds
				case typ == dns.TypeA:
					r.Answer = c.data
				}
				if err := r.Pack(); err != nil {
					t.Error(err)
				}
				return [][]byte{r.Data[2:]}
			}}
			stdout, stderr, st := runOn(t, m, sock, "@192.0.2.1", "-S", "-k", "key", "www.a.test")
			if st != c.status || stderr != "" || strings.Contains(stdout, "Chase successful") != (c.status == 0) {
				t.Errorf("status %d, want %d, %q\n%s", st, c.status, stderr, stdout)
			}
		})
	}
}

// TestChaseBounds ends a chase on answers with many signatures.
func TestChaseBounds(t *testing.T) {
	zone := newSigner("a.test.", 2)
	www := rr(t, "www.a.test. 60 IN A 192.0.2.1")
	set := zone.sign(t, www)
	set[1].(*dns.RRSIG).Signature = strings.Repeat("A", 86) + "=="
	for i := range maxChecks {
		c := set[1].Clone().(*dns.RRSIG)
		c.OrigTTL += uint32(i) + 1
		set = append(set, c)
	}
	sock := &dnstest.Canned{Answer: func(b []byte) [][]byte {
		q := &dns.Msg{Data: append(binary.BigEndian.AppendUint16(nil, uint16(len(b))), b...)}
		if err := q.Unpack(); err != nil {
			return nil
		}
		r := &dns.Msg{ID: q.ID, Question: q.Question, Answer: set}
		if dns.RRToType(q.Question[0]) != dns.TypeA {
			r.Answer = zone.sign(t, zone.key)
		}
		if err := r.Pack(); err != nil {
			t.Error(err)
		}
		return [][]byte{r.Data[2:]}
	}}
	_, stderr, st := runOn(t, vfs.NewMem(), sock, "@192.0.2.1", "-t", "-S", "www.a.test")
	if want := "Error: error sending query: the chain has too many keys and signatures\n"; st != 1 || stderr != want {
		t.Errorf("status %d, %q, want %q", st, stderr, want)
	}
}

// TestTrace starts a trace at the servers of the system, and follows servers
// without an address in the referral.
func TestTrace(t *testing.T) {
	s := newServer(t)
	sock := &dnstest.Canned{Answer: s.Answer}
	stdout, stderr, st := runOn(t, vfs.NewMem(), sock, "@192.0.2.1", "-4", "-T", "www.trace.test")
	want := ".\t518400\tIN\tNS\tlocalhost.\ntest.\t172800\tIN\tNS\tlocalhost.\ntrace.test.\t86400\tIN\tNS\tlocalhost.\nwww.trace.test.\t300\tIN\tA\t192.0.2.77\n"
	if stdout != want || stderr != "" || st != 0 {
		t.Errorf("status %d, %q, %q, want %q", st, stdout, stderr, want)
	}
	if d := sock.Dials[len(sock.Dials)-1]; d != "udp4 127.0.0.1:53" {
		t.Errorf("the last server is %s", d)
	}
	// A server that names nothing below its own zone ends the trace.
	loop := &dnstest.Canned{Answer: func(q []byte) [][]byte {
		as := s.Answer([]byte("\x00\x01\x00\x00\x00\x01\x00\x00\x00\x00\x00\x00\x00\x00\x02\x00\x01"))
		b := append(bytes.Clone(q[:2]), as[0][2:]...)
		if q[12] != 0 {
			return nil
		}
		return [][]byte{b}
	}}
	if _, stderr, st := runOn(t, vfs.NewMem(), loop, "@192.0.2.1", "-T", "a.test"); st != 1 || !strings.HasPrefix(stderr, "Warning: No root server") {
		t.Errorf("status %d, %q", st, stderr)
	}
}

// TestShuffle keeps every server.
func TestShuffle(t *testing.T) {
	sock := &dnstest.Canned{Answer: func([]byte) [][]byte { return nil }}
	m := vfs.NewMem()
	if err := applettest.MakeTree(m, ".", []applettest.File{{Path: "conf", Data: "nameserver 192.0.2.1\nnameserver 192.0.2.2\nnameserver 2001:db8::1\n"}}, 0o22); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		opt  string
		want int
	}{{"-t", 9}, {"-4", 6}, {"-6", 3}} {
		sock.Dials = nil
		if _, _, st := runOn(t, m, sock, "-c", "conf", c.opt, "a.test"); st != 1 || len(sock.Dials) != c.want {
			t.Errorf("%s: status %d, %d connections, want %d", c.opt, st, len(sock.Dials), c.want)
		}
	}
	sock.Dials = nil
	runOn(t, m, sock, "-c", "conf", "-z", "a.test")
	if want := "udp4 192.0.2.1:53"; sock.Dials[0] != want || sock.Dials[3] != "udp4 192.0.2.2:53" {
		t.Errorf("-z dials %q", sock.Dials)
	}
}

// TestHelp checks the help, the version and the options that the applet does
// not have.
func TestHelp(t *testing.T) {
	sock := &dnstest.Canned{}
	for _, a := range []string{"-h", "--help"} {
		stdout, stderr, st := dnstest.Run(t.Context(), Drill, sock, "", a)
		if st != 0 || stderr != "" || !strings.HasPrefix(stdout, "Usage: drill ") {
			t.Errorf("%s: status %d, %q, %q", a, st, stdout, stderr)
		}
		for _, o := range "46abcDdfhIikopQqrSsTtuVvwxz" {
			if !strings.Contains(stdout, "-"+string(o)) {
				t.Errorf("the help does not name -%c", o)
			}
		}
	}
	for _, a := range []string{"-v", "--version"} {
		if stdout, _, st := dnstest.Run(t.Context(), Drill, sock, "", a); st != 0 || !strings.Contains(stdout, "1.9.2") {
			t.Errorf("%s: status %d, %q", a, st, stdout)
		}
	}
	for _, a := range [][]string{{"-y", "k:YWJj"}, {"-TD"}, {"-S", "-T"}} {
		if _, stderr, st := dnstest.Run(t.Context(), Drill, sock, "", append(a, "a.test")...); st != 1 || !strings.HasPrefix(stderr, "drill: ") {
			t.Errorf("%s: status %d, %q", a, st, stderr)
		}
	}
}
