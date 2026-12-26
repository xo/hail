//go:build !tinygo && !js && !wasip1

package dig

import (
	"context"
	"encoding/binary"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/internal/dnsclient/dnstest"
	"github.com/xo/hail/proc"
)

// TestMain lets the binary of the tests be the starter of the runs of the
// reference.
func TestMain(m *testing.M) {
	proc.RunStarter(os.Args)
	os.Exit(m.Run())
}

// TestCases runs the cases without a server in testdata/applets (D51).
func TestCases(t *testing.T) {
	applettest.Golden(t, Dig)
}

// TestGolden compares dig with the recorded answers of dig of BIND 9.20.32.
func TestGolden(t *testing.T) {
	dnstest.Golden(t, Dig)
}

// FuzzDig prints answers of a hostile server (D55).
func FuzzDig(f *testing.F) {
	dnstest.Fuzz(f, Dig, []string{
		"@192.0.2.1 +tries=1 example.test",
		"@192.0.2.1 +tries=1 +multiline +ttlunits +identify example.test",
		"@192.0.2.1 +tries=1 +yaml +nobesteffort example.test",
		"@192.0.2.1 +tries=1 +short +unknownformat example.test",
		"@192.0.2.1 +tries=1 +trace example.test",
		"@192.0.2.1 +tries=1 +nssearch example.test",
		"@192.0.2.1 +tries=1 axfr example.test",
		"@192.0.2.1 +tries=1 +dns64prefix",
	})
}

// FuzzParse reads command lines. No server answers, so each ends soon.
func FuzzParse(f *testing.F) {
	for _, s := range []string{
		"-x 192.0.2.1 +noall +answer", "-tmx -c in -p 53 -b 192.0.2.1#5 example.test", "+subnet=1.2.3.4/33 +ednsopt=65001:00",
		"+edns=1 +ednsflags=0x1 +padding=512 a.test", "ixfr=3 +split=5 +domain=a..b", "+https=/x +https-get a.test",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		sock := &dnstest.Canned{Answer: func([]byte) [][]byte { return nil }}
		args := append([]string{"+tries=1", "@192.0.2.1"}, strings.Fields(s)...)
		// A number of retries that is very large is right, and so the run needs
		// an end.
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		_, _, st := dnstest.Run(ctx, Dig, sock, "", args...)
		switch st {
		case 0, statusUsage, statusBatch, statusNoReply, statusFatal:
		default:
			if ctx.Err() == nil {
				t.Fatalf("%q ends with the status %d", args, st)
			}
		}
	})
}

// TestTooManyReferrals stops a trace that never ends.
func TestTooManyReferrals(t *testing.T) {
	// Each answer refers to the server localhost for a zone one label longer.
	labels, queries := 0, 0
	sock := &dnstest.Canned{Answer: func(q []byte) [][]byte {
		queries++
		b := append([]byte(nil), q...)
		b[2] |= 0x80
		b[11] = 0
		end := 12
		for b[end] > 0 {
			end += 1 + int(b[end])
		}
		b = b[:end+5]
		section := 9
		owner := "\x00"
		if end > 12 {
			labels++
			owner = strings.Repeat("\x01a", min(labels, 100)) + "\x00"
		} else {
			section = 7
		}
		b[section] = 1
		b = append(b, owner...)
		b = append(b, 0, 2, 0, 1, 0, 0, 0, 9)
		b = binary.BigEndian.AppendUint16(b, 11)
		return [][]byte{append(b, "\x09localhost\x00"...)}
	}}
	_, stderr, st := dnstest.Run(t.Context(), Dig, sock, "", "@192.0.2.1", "+trace", strings.Repeat("a.", 101))
	if st != statusFatal || !strings.Contains(stderr, "too many lookups") || queries != maxReferrals+1 {
		t.Errorf("status %d, %d queries, %q", st, queries, stderr)
	}
}

// TestCancel ends dig while it waits for a server.
func TestCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	s, err := dnstest.Start(t.Context(), applet.SystemHost().Sockets, 0)
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(100*time.Millisecond, cancel)
	start := time.Now()
	_, _, st := dnstest.Run(ctx, Dig, applet.SystemHost().Sockets, "", "@127.0.0.1", "-p", fmt.Sprint(s.Port), "timeout.odd.test")
	if d := time.Since(start); st == 0 || d > 4*time.Second {
		t.Errorf("status %d after %s", st, d)
	}
}

// TestServerByName asks a server that the resolver of the host knows, and one
// that it does not know.
func TestServerByName(t *testing.T) {
	s, err := dnstest.New()
	if err != nil {
		t.Fatal(err)
	}
	sock := &dnstest.Canned{Answer: s.Answer}
	stdout, stderr, st := dnstest.Run(t.Context(), Dig, sock, "", "@localhost", "+nocmd", "+noall", "+stats", "example.test")
	if st != 0 || !strings.Contains(stdout, "SERVER: 127.0.0.1#53(localhost) (UDP)") {
		t.Errorf("status %d, %q, %q", st, stdout, stderr)
	}
	_, stderr, st = dnstest.Run(t.Context(), Dig, sock, "", "@other.test", "example.test")
	if want := "dig: couldn't get address for 'other.test': failure\n"; st != statusUsage || stderr != want {
		t.Errorf("status %d, %q, want %q", st, stderr, want)
	}
	for transport, want := range map[string]string{"+tcp": "tcp4 192.0.2.1:53", "+notcp": "udp4 192.0.2.1:53", "+http-plain": "tcp4 192.0.2.1:80"} {
		sock.Dials = nil
		dnstest.Run(t.Context(), Dig, sock, "", "@192.0.2.1", "+tries=1", transport, "example.test")
		if len(sock.Dials) != 1 || sock.Dials[0] != want {
			t.Errorf("%s dials %q, want %q", transport, sock.Dials, want)
		}
	}
}

// TestCookie checks that a cookie of another client does not count as good.
func TestCookie(t *testing.T) {
	s, err := dnstest.New()
	if err != nil {
		t.Fatal(err)
	}
	for change, want := range map[bool]string{false: " (good)\n", true: " (bad)\n"} {
		sock := &dnstest.Canned{Answer: func(q []byte) [][]byte {
			as := s.Answer(q)
			if change {
				// The option is the last one: 8 bytes of the client, and 16
				// of the server.
				as[0][len(as[0])-24] ^= 1
			}
			return as
		}}
		stdout, _, _ := dnstest.Run(t.Context(), Dig, sock, "", "@192.0.2.1", "cookie.example.test")
		if !strings.Contains(stdout, want) {
			t.Errorf("no %q in %q", want, stdout)
		}
	}
}

// TestHelp checks -h, --help and the options that the applet does not have.
func TestHelp(t *testing.T) {
	sock := &dnstest.Canned{}
	for _, a := range []string{"-h", "--help"} {
		stdout, stderr, st := dnstest.Run(t.Context(), Dig, sock, "", a)
		if st != 0 || stderr != "" || !strings.HasPrefix(stdout, "Usage: dig ") {
			t.Errorf("%s: status %d, %q, %q", a, st, stdout, stderr)
		}
		for _, o := range plusOptions() {
			if name := "+" + o.name; !strings.Contains(stdout, name) && !undocumented[o.name] {
				t.Errorf("the help does not name %s", name)
			}
		}
	}
	for _, a := range []string{"+proxy", "+tls-certfile=x", "+tls-keyfile=x", "+topdown", "+sigchase"} {
		if _, stderr, st := dnstest.Run(t.Context(), Dig, sock, "", a, "a.test"); st != statusUsage || !strings.HasPrefix(stderr, "dig: ") {
			t.Errorf("%s: status %d, %q", a, st, stderr)
		}
	}
}

// undocumented holds the options that the help does not name: other names of
// an option, old options, and options that the applet refuses.
var undocumented = map[string]bool{
	"aaonly": true, "defname": true, "sigchase": true, "topdown": true, "trusted-key": true,
	"vc": true, "recurse": true, "mapped": true, "idnin": true, "idnout": true,
	"proxy": true, "proxy-plain": true, "tls-certfile": true, "tls-keyfile": true,
	"https-post": true, "http-plain-post": true, "showbadcookie": true, "showbadvers": true,
}
