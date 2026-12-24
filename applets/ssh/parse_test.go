package ssh

import (
	"bytes"
	"crypto/ed25519"
	"io"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

// fixedKey returns the public key of a fixed seed.
func fixedKey(t testing.TB, seed byte) ssh.PublicKey {
	t.Helper()
	s, err := ssh.NewSignerFromSigner(ed25519.NewKeyFromSeed(bytes.Repeat([]byte{seed}, ed25519.SeedSize)))
	if err != nil {
		t.Fatal(err)
	}
	return s.PublicKey()
}

func TestLookup(t *testing.T) {
	line := string(ssh.MarshalAuthorizedKey(fixedKey(t, 1)))
	for _, c := range []struct {
		hosts, name string
		want        int
	}{
		{"h", "h", 1}, {"H", "h", 1}, {"a,h", "h", 1}, {"*.example.com", "x.example.com", 1}, {"*.example.com,!x.example.com", "x.example.com", 0},
		{"[h]:22", "h", 0}, {"[h]:2222", "[h]:2222", 1}, {"h", "[h]:2222", 0}, {"other", "h", 0},
		{knownhosts.HashHostname("h"), "h", 1}, {knownhosts.HashHostname("i"), "h", 0}, {"|1|bad|bad", "h", 0},
		{"@revoked h", "h", 1}, {"@cert-authority *", "h", 1}, {"@unknown h", "h", 0},
	} {
		data := "# comment\nbroken line\n\n" + c.hosts + " " + line
		if got := lookup("f", []byte(data), c.name); len(got) != c.want || c.want == 1 && got[0].line != 4 {
			t.Errorf("lookup of %q in %q = %+v", c.name, c.hosts, got)
		}
	}
}

// FuzzLookup reads files known_hosts.
func FuzzLookup(f *testing.F) {
	line := string(ssh.MarshalAuthorizedKey(fixedKey(f, 1)))
	f.Add("h "+line, "h")
	f.Add(knownhosts.HashHostname("h")+" "+line+"@revoked * "+line, "h")
	f.Add("|1||\n@\n@revoked", "")
	f.Fuzz(func(t *testing.T, data, name string) {
		for _, k := range lookup("f", []byte(data), name) {
			if k.key == nil || k.line == 0 {
				t.Errorf("a line without a key: %+v", k)
			}
		}
	})
}

// both joins a reader and a writer.
type both struct {
	io.Reader
	io.Writer
}

// FuzzSocks reads requests of SOCKS.
func FuzzSocks(f *testing.F) {
	f.Add([]byte("\x05\x01\x00\x05\x01\x00\x03\x04host\x00\x50"))
	f.Add([]byte("\x05\x01\x00\x05\x01\x00\x04" + strings.Repeat("\x01", 18)))
	f.Add([]byte("\x04\x01\x00\x50\x00\x00\x00\x01user\x00host\x00"))
	f.Fuzz(func(t *testing.T, data []byte) {
		var out bytes.Buffer
		e, reply, err := socks(both{bytes.NewReader(data), &out})
		if err != nil {
			return
		}
		if e.Port < 1 || e.Port > 65535 || len(e.Host) > maxName || reply == nil {
			t.Errorf("socks(%q) = %+v", data, e)
		}
	})
}

func TestDestination(t *testing.T) {
	for _, c := range []struct {
		in, dest, port string
		ok             bool
	}{
		{"h", "h", "", true}, {"u@h", "u@h", "", true}, {"ssh://u@h:1/", "u@h", "1", true}, {"ssh://[::1]:2", "::1", "2", true},
		{"ssh://h:x", "", "", false}, {"ssh://", "", "", false}, {"::1", "::1", "", true},
	} {
		if dest, port, ok := splitDestination(c.in); dest != c.dest || port != c.port || ok != c.ok {
			t.Errorf("splitDestination(%q) = %q, %q, %t", c.in, dest, port, ok)
		}
	}
	for _, h := range []string{"-oProxyCommand=x", "a b", "a;b", "$(x)", "a\nb", "`x`"} {
		if validHost(h) {
			t.Errorf("validHost(%q)", h)
		}
	}
}
