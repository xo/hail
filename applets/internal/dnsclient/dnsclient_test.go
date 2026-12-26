//go:build !tinygo && !js && !wasip1

package dnsclient_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"reflect"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"codeberg.org/miekg/dns"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	. "github.com/xo/hail/applets/internal/dnsclient"
	"github.com/xo/hail/applets/internal/dnsclient/dnstest"
	"github.com/xo/hail/vfs"
)

// TestParseName checks the names that a command line gives, and their text.
func TestParseName(t *testing.T) {
	label63 := strings.Repeat("a", 63)
	for _, c := range []struct {
		in, want string
		abs      bool
		err      error
	}{
		{"example.test", "example.test.", false, nil},
		{"example.test.", "example.test.", true, nil},
		{".", ".", true, nil},
		{`a\.b.test`, `a\.b.test.`, false, nil},
		{`\097.test`, "a.test.", false, nil},
		{`a\027b`, `a\027b.`, false, nil},
		{`a$b;c"d`, `a\$b\;c\"d.`, false, nil},
		{label63 + ".test", label63 + ".test.", false, nil},
		{"", "", false, ErrNoName},
		{"a..b", "", false, ErrEmptyLabel},
		{".a", "", false, ErrEmptyLabel},
		{label63 + "a", "", false, ErrLabelTooLong},
		{strings.Repeat("abcdefg.", 32), "", false, ErrNameTooLong},
		{`a\999`, "", false, ErrBadEscape},
		{`a\`, "", false, ErrBadEscape},
	} {
		n, abs, err := ParseName(c.in)
		if !errors.Is(err, c.err) || (err == nil) != (c.err == nil) {
			t.Errorf("ParseName(%q) gives the error %v, want %v", c.in, err, c.err)
			continue
		}
		if err != nil {
			if !errors.Is(err, ErrName) {
				t.Errorf("ParseName(%q): %v does not wrap ErrName", c.in, err)
			}
			continue
		}
		if n.String() != c.want || abs != c.abs {
			t.Errorf("ParseName(%q) = %q, %v, want %q, %v", c.in, n.String(), abs, c.want, c.abs)
		}
	}
}

// TestNameParts checks the parts of a name and how two names compare.
func TestNameParts(t *testing.T) {
	name := func(s string) Name {
		n, _, err := ParseName(s)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	n := name("WWW.Example.test")
	if n.Labels() != 3 || n.Parent().String() != "Example.test." || Root.Parent() != Root {
		t.Errorf("%q has %d labels and the parent %q", n, n.Labels(), n.Parent())
	}
	if !n.Equal(name("www.example.TEST")) || n.Equal(name("example.test")) {
		t.Error("Equal is wrong")
	}
	for zone, want := range map[string]bool{".": true, "test": true, "EXAMPLE.test": true, "ample.test": false, "a.www.example.test": false} {
		if n.Within(name(zone)) != want {
			t.Errorf("%q within %q is not %v", n, zone, want)
		}
	}
	if j, err := name("a").Join(name("b.c")); err != nil || j.String() != "a.b.c." {
		t.Errorf("Join gives %q, %v", j, err)
	}
	if _, err := name(strings.Repeat("abcdefg.", 20)).Join(name(strings.Repeat("abcdefg.", 20))); !errors.Is(err, ErrNameTooLong) {
		t.Errorf("Join of two long names gives %v", err)
	}
	if n.Host() != "WWW.Example.test" || Root.Host() != "." || name("a(b)").LDNS() != `a\(b\).` {
		t.Errorf("the texts are %q, %q and %q", n.Host(), Root.Host(), name("a(b)").LDNS())
	}
}

// TestASCIIName checks Punycode with names of RFC 3492 and of the root.
func TestASCIIName(t *testing.T) {
	for in, want := range map[string]string{
		"example.test":      "example.test",
		"Bücher.example":    "xn--bcher-kva.example",
		"bücher.example.":   "xn--bcher-kva.example.",
		"例え。テスト":            "xn--r8jz45g.xn--zckzah",
		"пример.испытание":  "xn--e1afmkfd.xn--80akhbyknj4f",
		"ليهمابتكلموشعربي؟": "xn--egbpdaj6bu4bxfgehfvwxn",
		"他们为什么不说中文":         "xn--ihqwcrb4cv8a8dqg056pqjye",
		"3年b組金八先生":          "xn--3b-ww4c5e180e575a65lsy2b",
	} {
		if got, err := ASCIIName(in); err != nil || got != want {
			t.Errorf("ASCIIName(%q) = %q, %v, want %q", in, got, err, want)
		}
	}
	if _, err := ASCIIName("a\xffb"); !errors.Is(err, ErrName) {
		t.Errorf("a name that is not UTF-8 gives %v", err)
	}
}

// TestNames checks the names of the types, the classes and the codes, and
// that each name reads back as its number.
func TestNames(t *testing.T) {
	for _, n := range []*Names{BIND, LDNS} {
		for i := range 1 << 16 {
			typ := uint16(i)
			if got, ok := n.ParseType(strings.ToLower(n.Type(typ))); !ok || got != typ {
				t.Errorf("the type %d has the name %q, which reads as %d", i, n.Type(typ), got)
			}
			if got, ok := ParseClass(strings.ToLower(Class(typ))); !ok || got != typ {
				t.Errorf("the class %d has the name %q, which reads as %d", i, Class(typ), got)
			}
		}
		for _, s := range []string{"", "BOGUS", "TYPE", "TYPE65536", "TYPE-1", "TYPE1x"} {
			if got, ok := n.ParseType(s); ok {
				t.Errorf("%q reads as the type %d", s, got)
			}
		}
	}
	for i := range 16 {
		if got, ok := ParseOpcode(Opcode(i)); ok && got != i {
			t.Errorf("the opcode %d reads as %d", i, got)
		}
	}
	for rc, want := range map[int]string{0: "NOERROR", 3: "NXDOMAIN", 5: "REFUSED", 11: "RESERVED11", 16: "BADVERS", 23: "BADCOOKIE", 4000: "4000"} {
		if got := Rcode(rc); got != want {
			t.Errorf("the response code %d is %q, want %q", rc, got, want)
		}
	}
}

// TestDurations checks the two forms of a time in seconds.
func TestDurations(t *testing.T) {
	for v, want := range map[uint32][2]string{
		0:          {"0 seconds", "0s"},
		1:          {"1 second", "1s"},
		90061:      {"1 day 1 hour 1 minute 1 second", "1d1h1m1s"},
		604800:     {"1 week", "1w"},
		4294967295: {"7101 weeks 3 days 6 hours 28 minutes 15 seconds", "7101w3d6h28m15s"},
	} {
		if got := [2]string{LongDuration(v), ShortDuration(v)}; got != want {
			t.Errorf("%d seconds are %q, want %q", v, got, want)
		}
	}
}

// fakeServers is the part NameServers of a host.
type fakeServers struct {
	addrs []netip.Addr
	err   error
}

func (f fakeServers) NameServers() ([]netip.Addr, error) { return f.addrs, f.err }

// TestReadConf checks the servers of the system, from the file and from the
// host.
func TestReadConf(t *testing.T) {
	addr := netip.MustParseAddr
	for text, want := range map[string]Conf{
		"": {Ndots: 1},
		"# a comment\n; another\nnameserver 192.0.2.1 # first\nnameserver 2001:db8::1\n": {Servers: []netip.Addr{addr("192.0.2.1"), addr("2001:db8::1")}, Ndots: 1},
		"nameserver fe80::1%lo\n":                         {Servers: []netip.Addr{addr("fe80::1%lo")}, Ndots: 1},
		"search a.test b.test\ndomain c.test\n":           {Search: []string{"c.test"}, Ndots: 1},
		"domain c.test\nsearch a.test b.test\n":           {Search: []string{"a.test", "b.test"}, Ndots: 1},
		"options ndots:3 timeout:7 attempts:4 rotate x:y": {Ndots: 3, Timeout: 7, Attempts: 4},
		"options ndots:99 timeout:99 attempts:99":         {Ndots: 15, Timeout: 30, Attempts: 5},
		"options ndots:-1 timeout:x\nnameserver\n":        {Ndots: 1},
	} {
		mem := vfs.NewMem()
		if err := applettest.MakeTree(mem, ".", []applettest.File{{Path: "etc", Dir: true}, {Path: "etc/resolv.conf", Data: text}}, 0); err != nil {
			t.Fatal(err)
		}
		got, err := ReadConf(&applet.Invocation{FS: mem, Dir: "/"})
		if err != nil || !reflect.DeepEqual(*got, want) {
			t.Errorf("%q gives %+v, %v, want %+v", text, got, err, want)
		}
		if text != "" && strings.HasPrefix(text, "#") {
			got, err = ReadConf(&applet.Invocation{FS: vfs.NewMem(), Dir: "/"})
			if err != nil || len(got.Servers) != 0 {
				t.Errorf("no file gives %+v, %v", got, err)
			}
		}
	}
	mem := vfs.NewMem()
	if err := applettest.MakeTree(mem, ".", []applettest.File{{Path: "etc", Dir: true}, {Path: "etc/resolv.conf", Data: "nameserver x\n"}}, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadConf(&applet.Invocation{FS: mem, Dir: "/"}); !errors.Is(err, ErrConf) {
		t.Errorf("a wrong address gives %v", err)
	}
	host := applet.Host{NameServers: fakeServers{addrs: []netip.Addr{addr("192.0.2.9")}}}
	if got, err := ReadConf(&applet.Invocation{FS: mem, Dir: "/", Host: host}); err != nil || len(got.Servers) != 1 || got.Servers[0] != addr("192.0.2.9") {
		t.Errorf("the host gives %+v, %v", got, err)
	}
	host.NameServers = fakeServers{err: errors.ErrUnsupported}
	if _, err := ReadConf(&applet.Invocation{FS: mem, Dir: "/", Host: host}); !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("a host without servers gives %v", err)
	}
}

// TestCheck checks which message answers a query.
func TestCheck(t *testing.T) {
	n, _, _ := ParseName("a.test")
	other, _, _ := ParseName("b.test")
	q := &Query{ID: 7, Question: &Question{Name: n, Type: TypeA, Class: ClassIN}}
	msg := func(id uint16, qs ...Question) *Message { return &Message{ID: id, Question: qs} }
	for i, c := range []struct {
		m    *Message
		want Fault
	}{
		{nil, ShortMessage},
		{msg(8, *q.Question), OtherID},
		{msg(7, *q.Question), NoFault},
		{msg(7), NoFault},
		{msg(7, Question{other, TypeA, ClassIN}), OtherQuestion},
		{msg(7, Question{n, TypeAAAA, ClassIN}), OtherQuestion},
		{msg(7, Question{n, TypeA, 3}), OtherQuestion},
		{msg(7, *q.Question, Question{other, TypeA, ClassIN}), OtherQuestion},
	} {
		if got := Check(q, c.m); got != c.want {
			t.Errorf("%d: Check gives %d, want %d", i, got, c.want)
		}
	}
}

// TestReason checks the texts of the faults of a connection.
func TestReason(t *testing.T) {
	for want, err := range map[string]error{
		"timed out":             ErrTimeout,
		"end of file":           io.EOF,
		"connection refused":    &net.OpError{Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)},
		"host unreachable":      syscall.EHOSTUNREACH,
		"network unreachable":   syscall.ENETUNREACH,
		"address not available": syscall.EADDRNOTAVAIL,
		"connection reset":      syscall.ECONNRESET,
	} {
		if runtime.GOOS == "windows" && errors.As(err, new(syscall.Errno)) {
			continue
		}
		if got := Reason(err); got != want {
			t.Errorf("Reason(%v) = %q, want %q", err, got, want)
		}
	}
}

// TestCertError checks the texts of the faults of a certificate.
func TestCertError(t *testing.T) {
	for p, want := range map[applet.CertProblem]string{
		applet.CertUnknownIssuer: "unable to get local issuer certificate",
		applet.CertExpired:       "certificate has expired",
		applet.CertNotYetValid:   "certificate is not yet valid",
		applet.CertHostname:      "hostname mismatch",
	} {
		if got := (&CertError{Problem: p}).Error(); got != want {
			t.Errorf("the fault %d is %q, want %q", p, got, want)
		}
	}
}

// TestReceiveCancels checks that a wait for a server ends with the context.
func TestReceiveCancels(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	sock := applet.SystemHost().Sockets
	pc, err := sock.ListenPacket(ctx, "udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	inv := &applet.Invocation{Host: applet.SystemHost()}
	c, err := (&Client{Inv: inv}).Dial(ctx, netip.MustParseAddrPort(pc.LocalAddr().String()), UDP, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err := c.Receive(ctx, 20*time.Millisecond); !errors.Is(err, ErrTimeout) {
		t.Errorf("no answer gives %v", err)
	}
	if _, err := c.Receive(ctx, 0); !errors.Is(err, ErrTimeout) {
		t.Errorf("no time gives %v", err)
	}
	time.AfterFunc(20*time.Millisecond, cancel)
	start := time.Now()
	if _, err := c.Receive(ctx, 10*time.Second); !errors.Is(err, context.Canceled) {
		t.Errorf("the end of the context gives %v", err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("the wait took %s after the end of the context", d)
	}
	if err := c.Send(t.Context(), make([]byte, 65536), time.Second); !errors.Is(err, ErrFormat) {
		t.Errorf("a message that is too long gives %v", err)
	}
}

// answers returns the messages of the server of the tests for each of its
// names, as seeds.
func answers(tb testing.TB) [][]byte {
	tb.Helper()
	s, err := dnstest.New()
	if err != nil {
		tb.Fatal(err)
	}
	var out [][]byte
	for _, q := range s.Questions() {
		n, _, err := ParseName(q.Name)
		if err != nil {
			tb.Fatal(err)
		}
		b, err := (&Query{ID: 1, Question: &Question{Name: n, Type: q.Type, Class: ClassIN}, EDNS: &EDNS{Size: 1232, Flags: FlagDO}}).Pack()
		if err != nil {
			tb.Fatal(err)
		}
		out = append(out, s.Answer(b)...)
	}
	return out
}

// styles are the forms that show the records of a message.
var styles = []Style{
	{Split: 56}, {Split: 44, Multiline: true, Comments: true}, {NoCrypto: true}, {Unknown: true},
	{LDNS: true}, {ExpandAAAA: true, Comments: true},
}

// checkMessage reads b and prints it in each form. It fails on a control
// character, and on a text or a memory that is not in proportion to b.
func checkMessage(tb testing.TB, b []byte) {
	tb.Helper()
	m, err := Read(b)
	if m == nil {
		if len(b) >= 12 {
			tb.Fatalf("no message, and the error %v", err)
		}
		return
	}
	if err != nil && !errors.Is(err, ErrFormat) {
		tb.Fatalf("the error %v does not wrap ErrFormat", err)
	}
	if m.Extra < 0 || m.Extra > len(b) {
		tb.Fatalf("%d extra bytes of %d", m.Extra, len(b))
	}
	_ = m.ClassFault()
	for _, q := range m.Question {
		checkText(tb, q.Name.String(), 0)
	}
	records := [][]Record{m.Answer, m.Authority, m.Additional}
	for _, rs := range records {
		for i := range rs {
			r := &rs[i]
			checkText(tb, r.Name.String()+r.Name.LDNS(), 0)
			data := len(r.Data())
			for _, st := range styles {
				names := BIND
				if st.LDNS {
					names = LDNS
				}
				checkText(tb, r.Text(names, st), data)
			}
			if n, ok := r.Target(); ok && len(n) > 255 {
				tb.Fatalf("a target of %d bytes", len(n))
			}
		}
	}
}

// checkText fails on a character that a terminal acts on, and on a text that
// is much longer than the data of size bytes.
func checkText(tb testing.TB, s string, size int) {
	tb.Helper()
	if i := strings.IndexFunc(s, func(r rune) bool { return r != '\n' && r != '\t' && (r < ' ' || r > '~') }); i >= 0 {
		tb.Fatalf("%q holds the control character %q", s, s[i])
	}
	if most := 4096 + 40*size; len(s) > most {
		tb.Fatalf("a text of %d bytes for %d bytes of data", len(s), size)
	}
}

// TestReadDamaged reads each answer of the server of the tests after a cut at
// each length and with each byte changed.
func TestReadDamaged(t *testing.T) {
	for _, b := range answers(t) {
		checkMessage(t, b)
		for i := range b {
			checkMessage(t, b[:i:i])
			for _, x := range []byte{0x01, 0x80, 0xff} {
				c := bytes.Clone(b)
				c[i] ^= x
				checkMessage(t, c)
			}
		}
	}
}

// TestReadBombs reads long messages that expand as much as they can, and
// bounds the memory of each.
func TestReadBombs(t *testing.T) {
	header := func(counts ...uint16) []byte {
		b := []byte{0, 1, 0x80, 0}
		for _, c := range counts {
			b = binary.BigEndian.AppendUint16(b, c)
		}
		return b
	}
	// The question is the longest name, and each record points at it.
	long := bytes.Repeat([]byte("\x3f"+strings.Repeat("\x1b", 63)), 3)
	long = append(append(long, "\x3d"+strings.Repeat("\x1b", 61)...), 0)
	pointers := append(header(1, 0xffff, 0, 0), append(long, 0, 1, 0, 1)...)
	ns := bytes.Clone(pointers)
	for len(pointers)+12 <= 65535 {
		pointers = append(pointers, 0xc0, 12, 0, 16, 0, 1, 0, 0, 0, 0, 0, 0)
	}
	for len(ns)+14 <= 65535 {
		ns = append(ns, 0xc0, 12, 0, 2, 0, 1, 0, 0, 0, 0, 0, 2, 0xc0, 12)
	}
	// A chain of pointers, where each name starts at the one before it.
	chain := header(0, 0xffff, 0, 0)
	last := 12
	chain = append(chain, 0, 0, 1, 0, 1, 0, 0, 0, 0, 0, 0)
	for len(chain)+12 <= 16383 {
		at := len(chain)
		chain = append(chain, byte(0xc0|last>>8), byte(last), 0, 1, 0, 1, 0, 0, 0, 0, 0, 0)
		last = at
	}
	// The data of one record is pointers alone.
	data := func(typ uint16, start string) []byte {
		b := append(header(1, 1, 0, 0), append(bytes.Clone(long), 0, 1, 0, 1)...)
		n := (65535 - len(b) - 12 - len(start)) / 2
		b = append(b, 0xc0, 12)
		b = binary.BigEndian.AppendUint16(b, typ)
		b = append(b, 0, 1, 0, 0, 0, 0)
		b = binary.BigEndian.AppendUint16(b, uint16(len(start)+2*n))
		b = append(b, start...)
		return append(b, bytes.Repeat([]byte{0xc0, 12}, n)...)
	}
	counts := header(0xffff, 0xffff, 0xffff, 0xffff)
	for name, b := range map[string][]byte{
		"pointers": pointers, "ns": ns, "chain": chain, "counts": counts,
		"hip": data(55, "\x01\x02\x00\x01hk"), "txt": data(16, ""), "https": data(65, "\x00\x01"), "nsec": data(47, ""), "null": data(10, ""),
	} {
		t.Run(name, func(t *testing.T) {
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			start := time.Now()
			checkMessage(t, b)
			runtime.ReadMemStats(&after)
			// This counts all that the reader and the six forms allocate.
			if used := after.TotalAlloc - before.TotalAlloc; used > 256<<20 {
				t.Errorf("%d bytes of memory for a message of %d bytes", used, len(b))
			}
			if d := time.Since(start); d > 10*time.Second {
				t.Errorf("the message took %s", d)
			}
		})
	}
}

// FuzzRead reads messages that a hostile server can send, and prints them
// (D55).
func FuzzRead(f *testing.F) {
	for _, b := range answers(f) {
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		if len(b) > 65535 {
			return
		}
		checkMessage(t, b)
	})
}

// FuzzParseName reads names of a command line. The text of a name reads back
// as the same name.
func FuzzParseName(f *testing.F) {
	for _, s := range []string{"example.test", `a\.b\027.`, ".", "bücher", strings.Repeat("a.", 127)} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if a, err := ASCIIName(s); err == nil {
			s = a
		}
		n, _, err := ParseName(s)
		if err != nil {
			return
		}
		checkText(t, n.String(), 0)
		again, abs, err := ParseName(n.String())
		if err != nil || !abs || again != n {
			t.Fatalf("%q reads as %q, %v, %v", n.String(), again, abs, err)
		}
	})
}

// signedAnswers returns answers with keys and signatures of the server of the
// tests.
func signedAnswers(tb testing.TB) [][]byte {
	tb.Helper()
	s, err := dnstest.New()
	if err != nil {
		tb.Fatal(err)
	}
	var out [][]byte
	for _, c := range []struct {
		name string
		typ  uint16
	}{
		{"signed.test", TypeDNSKEY}, {"www.signed.test", TypeA}, {"expired.signed.test", TypeA},
		{"bogus.signed.test", TypeA}, {"signed.test", TypeDS}, {"test", TypeDNSKEY},
	} {
		n, _, err := ParseName(c.name)
		if err != nil {
			tb.Fatal(err)
		}
		q := &Query{Flags: FlagRD, Question: &Question{n, c.typ, ClassIN}, EDNS: &EDNS{Size: 4096, Flags: FlagDO}}
		b, err := q.Pack()
		if err != nil {
			tb.Fatal(err)
		}
		out = append(out, s.Answer(b)...)
	}
	return out
}

// verifyAll checks each signature of the messages with each key, and returns
// the faults in their order.
func verifyAll(ms []*Message, now time.Time) []error {
	var keys []*dns.DNSKEY
	for _, m := range ms {
		for i := range m.Answer {
			if k, ok := m.Answer[i].RR.(*dns.DNSKEY); ok {
				keys = append(keys, k)
			}
		}
	}
	var out []error
	for _, m := range ms {
		for i := range m.Answer {
			s, ok := m.Answer[i].Signature()
			if !ok {
				continue
			}
			set := Set(m.Answer, m.Answer[i].Name, s.TypeCovered)
			for _, k := range keys {
				if err := Verify(&m.Answer[i], set, k, now); !errors.Is(err, ErrSigKey) {
					out = append(out, err)
				}
			}
		}
	}
	return out
}

// TestVerify checks the signatures of the server of the tests at some times.
func TestVerify(t *testing.T) {
	var ms []*Message
	for _, b := range signedAnswers(t) {
		m, err := Read(b)
		if err != nil {
			t.Fatal(err)
		}
		ms = append(ms, m)
	}
	// The order is the one of signedAnswers.
	for _, c := range []struct {
		year int
		want []error
	}{
		{2026, []error{nil, nil, ErrSigExpired, ErrSigBogus, nil, nil}},
		{2020, []error{nil, nil, nil, ErrSigBogus, nil, nil}},
		{2019, []error{ErrSigEarly, ErrSigEarly, ErrSigEarly, ErrSigBogus, ErrSigEarly, ErrSigEarly}},
		{2038, []error{ErrSigExpired, ErrSigExpired, ErrSigExpired, ErrSigBogus, ErrSigExpired, ErrSigExpired}},
	} {
		got := verifyAll(ms, time.Date(c.year, 6, 1, 0, 0, 0, 0, time.UTC))
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("in %d: %v, want %v", c.year, got, c.want)
		}
	}
	key, ok := ms[0].Answer[0].RR.(*dns.DNSKEY)
	if !ok {
		t.Fatal("no key")
	}
	set := Set(ms[1].Answer, ms[1].Answer[0].Name, TypeA)
	if err := Verify(&ms[1].Answer[0], set, key, time.Now()); !errors.Is(err, ErrSigKey) {
		t.Errorf("a record A is a signature: %v", err)
	}
	for _, s := range Signatures(ms[1].Answer, ms[1].Answer[0].Name, TypeA) {
		if err := Verify(s, set[:1], key, time.Now()); !errors.Is(err, ErrSigBogus) {
			t.Errorf("a set without one of its records: %v", err)
		}
		if err := Verify(s, nil, key, time.Now()); !errors.Is(err, ErrSigKey) {
			t.Errorf("no records: %v", err)
		}
	}
}

// TestAnchors reads the keys that a user trusts.
func TestAnchors(t *testing.T) {
	const key = "signed.test. 3600 IN DNSKEY 257 3 15 7UkoxijRwsbq6QM4kFmVYSlZJzpcY/k2NsFGFKyHN9E="
	k, ok, err := ParseAnchor(key)
	if !ok || err != nil {
		t.Fatal(ok, err)
	}
	sha1, sha256 := Digests(k.Key)
	for _, c := range []struct {
		line   string
		ok     bool
		trusts bool
	}{
		{key, true, true},
		{strings.ToLower(key[:12]) + key[12:], true, true},
		{sha1.String(), true, true},
		{sha256.String(), true, true},
		{strings.Replace(key, "257", "256", 1), true, false},
		{strings.Replace(key, "signed", "other", 1), true, false},
		{strings.Replace(sha256.String(), " 2 ", " 9 ", 1), true, false},
		{". IN DS 8433 15 2 00", true, false},
		{"a.test. IN A 192.0.2.1", false, false},
	} {
		a, ok, err := ParseAnchor(c.line)
		if ok != c.ok || err != nil {
			t.Errorf("%q: %t, %v", c.line, ok, err)
			continue
		}
		if ok && Trusts([]Anchor{a}, k.Key) != c.trusts {
			t.Errorf("%q: the trust is %t", c.line, !c.trusts)
		}
	}
	if _, _, err := ParseAnchor("a.test. IN DNSKEY ("); err == nil {
		t.Error("half a record is right")
	}
}

// FuzzVerify checks the signatures of messages that a hostile server sends
// (D55). The first right key set stands before each one.
func FuzzVerify(f *testing.F) {
	bs := signedAnswers(f)
	for _, b := range bs {
		f.Add(b)
	}
	first, err := Read(bs[0])
	if err != nil {
		f.Fatal(err)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		if len(b) > 4096 {
			return
		}
		m, err := Read(b)
		if m == nil || err != nil {
			return
		}
		verifyAll([]*Message{first, m}, time.Unix(1<<30, 0))
		for i := range m.Answer {
			if k, ok := m.Answer[i].RR.(*dns.DNSKEY); ok {
				Digests(k)
			}
		}
	})
}
