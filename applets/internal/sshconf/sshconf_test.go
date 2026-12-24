package sshconf

import (
	"bytes"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"net/netip"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func TestParseLine(t *testing.T) {
	for _, c := range []struct {
		in, key string
		args    []string
		ok, bad bool
	}{
		{in: ""}, {in: "  # a comment"},
		{in: "Port 22", key: "port", args: []string{"22"}, ok: true},
		{in: "\tHost  a  b # c", key: "host", args: []string{"a", "b"}, ok: true},
		{in: "User=me", key: "user", args: []string{"me"}, ok: true},
		{in: "User = me", key: "user", args: []string{"me"}, ok: true},
		{in: `IdentityFile "a b"`, key: "identityfile", args: []string{"a b"}, ok: true},
		{in: `User "a`, key: "user", ok: true, bad: true},
	} {
		l, ok := ParseLine(c.in)
		if ok != c.ok || ok && (l.Key() != c.key || (l.Err != nil) != c.bad || !c.bad && !slices.Equal(l.Args, c.args)) {
			t.Errorf("ParseLine(%q) = %+v, %t", c.in, l, ok)
		}
	}
}

func TestMatch(t *testing.T) {
	for _, c := range []struct {
		s, pattern string
		want       bool
	}{
		{"abc", "abc", true}, {"abc", "a*", true}, {"abc", "*c", true}, {"abc", "a?c", true}, {"abc", "a?", false},
		{"", "*", true}, {"", "?", false}, {"abc", "", false}, {"aXbXc", "a*X*c", true}, {"a*c", "a*c", true}, {"[a]", "[a]", true},
	} {
		if got := Match(c.s, c.pattern); got != c.want {
			t.Errorf("Match(%q, %q) = %t", c.s, c.pattern, got)
		}
	}
	// A long pattern takes a time that grows slowly.
	if Match(strings.Repeat("a", 2000), strings.Repeat("a*", 1000)+"b") {
		t.Error("a long pattern matched")
	}
	for _, c := range []struct {
		addr, list string
		want       Verdict
		ok         bool
	}{
		{"10.1.2.3", "10.0.0.0/8", Matched, true}, {"11.1.2.3", "10.0.0.0/8", NoMatch, true},
		{"10.1.2.3", "10.0.0.0/8,!10.1.2.3", Negated, true}, {"10.1.2.3", "!10.1.2.3,*", Negated, true},
		{"10.1.2.3", "10.1.*", Matched, true}, {"::1", "::1", Matched, true}, {"fe80::1", "fe80::/10", Matched, true},
		{"10.1.2.3", "10.0.0.0/33", NoMatch, false},
	} {
		if v, ok := MatchAddr(c.addr, c.list); ok != c.ok || ok && v != c.want {
			t.Errorf("MatchAddr(%q, %q) = %v, %t", c.addr, c.list, v, ok)
		}
	}
}

func TestParseForward(t *testing.T) {
	for _, c := range []struct {
		in              string
		dynamic, remote bool
		want            Forward
		ok              bool
	}{
		{"1:h:2", false, false, Forward{Listen: Endpoint{Port: 1}, Connect: Endpoint{Host: "h", Port: 2}}, true},
		{"a:1:h:2", false, false, Forward{Listen: Endpoint{Host: "a", Port: 1}, HasBind: true, Connect: Endpoint{Host: "h", Port: 2}}, true},
		{":1:h:2", false, false, Forward{Listen: Endpoint{Port: 1}, HasBind: true, Connect: Endpoint{Host: "h", Port: 2}}, true},
		{"[::1]:1:[::2]:2", false, false, Forward{Listen: Endpoint{Host: "::1", Port: 1}, HasBind: true, Connect: Endpoint{Host: "::2", Port: 2}}, true},
		{"/a:/b", false, false, Forward{Listen: Endpoint{Path: "/a"}, Connect: Endpoint{Path: "/b"}}, true},
		{"1:/b", false, false, Forward{Listen: Endpoint{Port: 1}, Connect: Endpoint{Path: "/b"}}, true},
		{"1", true, false, Forward{Listen: Endpoint{Port: 1}, Dynamic: true}, true},
		{"0:h:2", false, true, Forward{Listen: Endpoint{Port: 0}, Connect: Endpoint{Host: "h", Port: 2}}, true},
		{"1", false, true, Forward{Listen: Endpoint{Port: 1}, Dynamic: true}, true},
		{in: "x"}, {in: "1:h"}, {in: "1:h:x"}, {in: "70000:h:1"}, {in: "a:b:c:d:e"}, {in: ""}, {in: "0:h:2"},
	} {
		got, ok := ParseForward(c.in, c.dynamic, c.remote)
		if ok != c.ok || ok && got != c.want {
			t.Errorf("ParseForward(%q, %t, %t) = %+v, %t, want %+v", c.in, c.dynamic, c.remote, got, ok, c.want)
		}
	}
	for in, want := range map[string]Endpoint{"h:1": {Host: "h", Port: 1}, "[::1]:2": {Host: "::1", Port: 2}, "h:*": {Host: "h"}, "*:3": {Host: "*", Port: 3}} {
		if got, ok := ParseHostPort(in, true); !ok || got != want {
			t.Errorf("ParseHostPort(%q) = %+v, %t", in, got, ok)
		}
	}
	// A port of 0 must not become the port "*".
	for _, in := range []string{"h:0", "h", "h:x", ":1", ""} {
		if got, ok := ParseHostPort(in, true); ok {
			t.Errorf("ParseHostPort(%q) = %+v", in, got)
		}
	}
}

func TestParseTime(t *testing.T) {
	for in, want := range map[string]time.Duration{"0": 0, "90": 90 * time.Second, "1m30": 90 * time.Second, "2H": 2 * time.Hour, "1w2d": 9 * 24 * time.Hour} {
		if got, ok := ParseTime(in); !ok || got != want {
			t.Errorf("ParseTime(%q) = %v, %t", in, got, ok)
		}
	}
	for _, in := range []string{"", "x", "-1", "1x", "99999999999999999999", "9999999999w"} {
		if got, ok := ParseTime(in); ok {
			t.Errorf("ParseTime(%q) = %v", in, got)
		}
	}
}

func TestAlgorithms(t *testing.T) {
	// SHA-1 and DSA are not in the default.
	if got := Algorithms(PublicKeys, ""); len(got) == 0 || slices.Contains(got, "ssh-rsa") || slices.Contains(got, "ssh-dss") {
		t.Errorf("the default algorithms of keys are %q", got)
	}
	all := Algorithms(Ciphers, "+aes128-ctr")
	if len(all) == 0 || !slices.Contains(all, "aes128-ctr") {
		t.Errorf("+ gives %q", all)
	}
	if got := Algorithms(Ciphers, "-aes*"); slices.ContainsFunc(got, func(s string) bool { return strings.HasPrefix(s, "aes") }) || len(got) == 0 {
		t.Errorf("- gives %q", got)
	}
	if got := Algorithms(Ciphers, "^aes256-ctr"); len(got) == 0 || got[0] != "aes256-ctr" {
		t.Errorf("^ gives %q", got)
	}
	if got := Algorithms(Ciphers, "aes256-ctr,nope"); len(got) > 1 {
		t.Errorf("a list with an unknown name gives %q", got)
	}
}

// TestParsePrivate reads a key of each type, which ssh-keygen of OpenSSH
// made.
func TestParsePrivate(t *testing.T) {
	for _, name := range []string{"ed25519", "ecdsa", "rsa"} {
		data, err := os.ReadFile("testdata/keys/" + name)
		if err != nil {
			t.Fatal(err)
		}
		line, err := os.ReadFile("testdata/keys/" + name + ".pub")
		if err != nil {
			t.Fatal(err)
		}
		want, _, _, _, err := ssh.ParseAuthorizedKey(line)
		if err != nil {
			t.Fatal(err)
		}
		s, err := ParsePrivate(data, nil)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if !bytes.Equal(s.PublicKey().Marshal(), want.Marshal()) {
			t.Errorf("%s: the public key differs", name)
		}
		sig, err := s.Sign(rand.Reader, []byte("data"))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if err := want.Verify([]byte("data"), sig); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	data, err := os.ReadFile("testdata/keys/locked")
	if err != nil {
		t.Fatal(err)
	}
	var missing *ssh.PassphraseMissingError
	if _, err := ParsePrivate(data, nil); !errors.As(err, &missing) || missing.PublicKey == nil {
		t.Errorf("a key with a passphrase gives %v", err)
	}
	if _, err := ParsePrivate([]byte("no key"), nil); err == nil {
		t.Error("text is a key")
	}
}

// FuzzParsePrivate reads a damaged key. With the tag tinygo it runs the
// reader of that build. A key that is accepted has a public key.
func FuzzParsePrivate(f *testing.F) {
	for _, name := range []string{"ed25519", "ecdsa", "rsa", "locked"} {
		data, err := os.ReadFile("testdata/keys/" + name)
		if err != nil {
			f.Fatal(err)
		}
		block, _ := pem.Decode(data)
		f.Add(block.Bytes)
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		data := pem.EncodeToMemory(&pem.Block{Type: "OPENSSH PRIVATE KEY", Bytes: raw})
		s, err := ParsePrivate(data, nil)
		if err == nil && s.PublicKey() == nil {
			t.Error("a signer without a public key")
		}
	})
}

// FuzzLines reads lines of a configuration, which a user can take from
// another person.
func FuzzLines(f *testing.F) {
	for _, s := range []string{"Host a b\n Port 22\n", "Match user \"a b\" host=x\n", "User='x\\'y'\n", "ConnectTimeout 1m30\n", "\"\n", "a=\n", "LocalForward 1:[::1]:2\n"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		for _, l := range Lines("f", []byte(s)) {
			if l.Err == nil && l.Keyword == "" {
				t.Errorf("a line without a keyword: %+v", l)
			}
			Criteria(l.Args)
			for _, a := range l.Args {
				if d, ok := ParseTime(a); ok && d < 0 {
					t.Errorf("ParseTime(%q) = %v", a, d)
				}
				for _, e := range []bool{false, true} {
					if fw, ok := ParseForward(a, e, !e); ok && (fw.Listen.Port < 0 || fw.Listen.Port > 65535 || fw.Connect.Port < 0 || fw.Connect.Port > 65535) {
						t.Errorf("ParseForward(%q) = %+v", a, fw)
					}
				}
				ParseHostPort(a, true)
				MatchAddr("10.0.0.1", a)
				MatchWords(a, l.Args)
				if p, err := netip.ParsePrefix(a); err == nil && p.IsValid() && p.Contains(netip.MustParseAddr("10.0.0.1")) && p.Masked() == p {
					if v, ok := MatchAddr("10.0.0.1", a); !ok || v != Matched {
						t.Errorf("MatchAddr(10.0.0.1, %q) = %v, %t", a, v, ok)
					}
				}
			}
		}
	})
}
