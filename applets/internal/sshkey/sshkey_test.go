package sshkey

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rsa"
	"errors"
	"fmt"
	"io/fs"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// keygen runs the ssh-keygen of the system, which must end with the status
// 0, and returns its standard output. Each path is in a folder of the test,
// and the environment holds no agent.
func keygen(t *testing.T, args ...string) string {
	t.Helper()
	out, errOut, status := applettest.Reference(t, nil, append([]string{"ssh-keygen"}, args...)...)
	if status != 0 && runtime.GOOS == "netbsd" {
		t.Skipf("the ssh-keygen of NetBSD 11.1 fails, also with keys of its own: %s", errOut)
	}
	if status != 0 {
		t.Fatalf("ssh-keygen %q = %d: %s%s", args, status, out, errOut)
	}
	return string(out)
}

// referenceHas says whether the OpenSSH of the system has a type of key whose
// name contains kind. The OpenSSH of FreeBSD 14.5 has no ML-DSA key. Without
// an ssh on PATH, the answer is true.
func referenceHas(t *testing.T, kind string) bool {
	t.Helper()
	if _, err := exec.LookPath("ssh"); err != nil {
		return true
	}
	out, _, _ := applettest.Reference(t, nil, "ssh", "-Q", "key")
	return strings.Contains(string(out), kind)
}

// invocation returns an invocation on the files of the system.
func invocation(dir string) *applet.Invocation {
	return &applet.Invocation{FS: vfs.OS(), Dir: dir, Umask: 0o22, Host: applet.SystemHost(), Env: applet.Environ{}}
}

// testKeys makes one key of each kind that the package writes.
func testKeys(t *testing.T) map[string]*Private {
	t.Helper()
	keys := map[string]*Private{}
	for _, k := range []struct {
		name string
		kind Kind
		bits int
	}{
		{"ed25519", KindED25519, 0},
		{"ecdsa256", KindECDSA, 256},
		{"ecdsa384", KindECDSA, 384},
		{"ecdsa521", KindECDSA, 521},
		{"rsa", KindRSA, 2048},
		{"mldsa", KindMLDSA44ED25519, 0},
	} {
		if k.kind == KindMLDSA44ED25519 && !referenceHas(t, "mldsa44") {
			continue
		}
		p, err := Generate(k.kind, k.bits)
		if err != nil {
			if k.kind == KindMLDSA44ED25519 {
				t.Logf("no ML-DSA key: %v", err)
				continue
			}
			t.Fatalf("Generate(%s) = %v", k.name, err)
		}
		p.Comment = "comment of " + k.name
		keys[k.name] = p
	}
	return keys
}

// TestPrivate writes each kind of key in each format, with and without a
// passphrase, and reads it back. OpenSSH reads each file too.
func TestPrivate(t *testing.T) {
	dir := t.TempDir()
	inv := invocation(dir)
	for name, k := range testKeys(t) {
		for _, o := range []MarshalOptions{
			{},
			{Passphrase: []byte("secret one"), Rounds: 2},
			{Passphrase: []byte("secret one"), Rounds: 1, Cipher: "aes128-cbc"},
			{Passphrase: []byte("secret one"), Rounds: 1, Cipher: "aes192-ctr"},
			{Passphrase: []byte("secret one"), Rounds: 1, Cipher: "aes256-gcm@openssh.com"},
			{Format: FormatPEM},
			{Format: FormatPEM, Passphrase: []byte("secret one")},
			{Format: FormatPKCS8},
			{Format: FormatPKCS8, Passphrase: []byte("secret one")},
		} {
			t.Run(fmt.Sprintf("%s/%d-%s-%d", name, o.Format, o.Cipher, len(o.Passphrase)), func(t *testing.T) {
				p := filepath.Join(dir, strings.ReplaceAll(t.Name(), "/", "_"))
				err := SavePrivate(inv, p, k, o)
				if name == "ed25519" && o.Format == FormatPEM {
					if !errors.Is(err, ErrFormat) {
						t.Fatalf("SavePrivate = %v, expected %v", err, ErrFormat)
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				got, err := LoadPrivate(inv, p, o.Passphrase, nil)
				if err != nil {
					t.Fatal(err)
				}
				if !Equal(got.Public(), k.Public()) {
					t.Error("another key came back")
				}
				if got.HasComment && got.Comment != k.Comment {
					t.Errorf("comment %q, expected %q", got.Comment, k.Comment)
				}
				if len(o.Passphrase) > 0 {
					for _, pass := range []string{"", "wrong one"} {
						if _, err := LoadPrivate(inv, p, []byte(pass), nil); !errors.Is(err, ErrPassphrase) {
							t.Errorf("passphrase %q = %v, expected %v", pass, err, ErrPassphrase)
						}
					}
				}
				if name == "ed25519" && o.Format == FormatPKCS8 {
					// The OpenSSH 9.6 of Ubuntu 24.04 and that of macOS cannot
					// read such a key. With a passphrase, macOS names the
					// passphrase as the cause.
					_, errText, _ := applettest.Reference(t, nil, "ssh-keygen", "-y", "-P", string(o.Passphrase), "-f", p)
					if strings.Contains(errText, "invalid format") || runtime.GOOS == "darwin" && strings.Contains(errText, "incorrect passphrase") {
						t.Skipf("the OpenSSH of the system cannot read the format: %s", errText)
					}
				}
				out := keygen(t, "-y", "-P", string(o.Passphrase), "-f", p)
				if !strings.HasPrefix(out, Text(k.Public())) {
					t.Errorf("ssh-keygen -y = %q, expected %q", out, Text(k.Public()))
				}
			})
		}
	}
}

// TestReadReference reads the keys that ssh-keygen writes.
func TestReadReference(t *testing.T) {
	dir := t.TempDir()
	inv := invocation(dir)
	for i, args := range [][]string{
		{"-t", "ed25519"},
		{"-t", "ecdsa", "-b", "256"},
		{"-t", "ecdsa", "-b", "384", "-m", "PEM"},
		{"-t", "ecdsa", "-b", "521", "-m", "PKCS8"},
		{"-t", "rsa", "-b", "1024", "-m", "PEM"},
		{"-t", "rsa", "-b", "2048"},
		{"-t", "rsa", "-b", "2048", "-m", "PKCS8"},
		{"-t", "mldsa44-ed25519"},
		{"-t", "ed25519", "-Z", "aes256-cbc", "-a", "3"},
		{"-t", "ed25519", "-Z", "aes128-gcm@openssh.com", "-a", "3"},
	} {
		for _, pass := range []string{"", "a passphrase"} {
			t.Run(strings.Join(append(args, pass), " "), func(t *testing.T) {
				if args[1] == "mldsa44-ed25519" {
					if !referenceHas(t, "mldsa44") {
						t.Skip("the OpenSSH of the system has no such key")
					}
					if _, err := Generate(KindMLDSA44ED25519, 0); err != nil {
						t.Skip(err)
					}
				}
				p := filepath.Join(dir, fmt.Sprintf("k%d-%d", i, len(pass)))
				keygen(t, append(slices.Clone(args), "-q", "-N", pass, "-C", "the comment", "-f", p)...)
				k, err := LoadPrivate(inv, p, []byte(pass), nil)
				if err != nil {
					t.Fatal(err)
				}
				pub, comment, err := LoadPublic(inv, p+".pub")
				if err != nil {
					t.Fatal(err)
				}
				if !Equal(pub, k.Public()) || comment != "the comment" {
					t.Errorf("the public key or the comment %q differs", comment)
				}
				for _, h := range []Hash{MD5, SHA1, SHA256, SHA384, SHA512} {
					got := fmt.Sprintf("%d %s %s (%s)\n%s\n", Bits(pub), Fingerprint(pub, h), comment, TypeName(pub), RandomArt(pub, h))
					if want := keygen(t, "-lv", "-E", string(h), "-f", p+".pub"); got != want {
						t.Errorf("fingerprint:\n%s\nexpected:\n%s", got, want)
					}
				}
				want := keygen(t, "-B", "-f", p+".pub")
				if got := fmt.Sprintf("%d %s %s (%s)\n", Bits(pub), BubbleBabble(pub), comment, TypeName(pub)); got != want {
					t.Errorf("bubblebabble %q, expected %q", got, want)
				}
			})
		}
	}
}

// TestModes checks that a private key has the mode 0600, over a file that
// is there and open for others too, and that a key that is open for others
// is refused.
func TestModes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows keeps only the read-only flag of a file")
	}
	dir := t.TempDir()
	inv := invocation(dir)
	k, err := Generate(KindED25519, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []fs.FileMode{0, 0o600, 0o644, 0o666} {
		p := filepath.Join(dir, fmt.Sprintf("k%o", mode))
		if mode != 0 {
			if err := os.WriteFile(p, bytes.Repeat([]byte("old text\n"), 1000), mode); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(p, mode); err != nil {
				t.Fatal(err)
			}
		}
		if err := SavePrivate(inv, p, k, MarshalOptions{}); err != nil {
			t.Fatal(err)
		}
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if got := fi.Mode().Perm(); got != 0o600 {
			t.Errorf("a file with the mode %o got the mode %o, expected 600", mode, got)
		}
		if _, err := LoadPrivate(inv, p, nil, nil); err != nil {
			t.Error(err)
		}
	}
	for _, mode := range []fs.FileMode{0o640, 0o604, 0o610, 0o601, 0o644} {
		p := filepath.Join(dir, "k600")
		if err := os.Chmod(p, mode); err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		if _, err := LoadPrivate(inv, p, nil, &Log{W: &out}); !errors.Is(err, ErrPermissions) {
			t.Errorf("mode %o = %v, expected %v", mode, err, ErrPermissions)
		}
		if want := fmt.Sprintf("Permissions 0%o for '%s' are too open.\r\n", mode, p); !strings.Contains(out.String(), want) {
			t.Errorf("the warning %q does not hold %q", out.String(), want)
		}
	}
}

// TestDamagedPrivate checks keys whose parts do not belong together.
func TestDamagedPrivate(t *testing.T) {
	a, b := testKeys(t), testKeys(t)
	ak, bk := a["ed25519"].Key.(ed25519.PrivateKey), b["ed25519"].Key.(ed25519.PrivateKey)
	mixed := append(bytes.Clone(ak[:32]), bk[32:]...)
	msg := AppendString(nil, ssh.KeyAlgoED25519)
	msg = AppendString(msg, []byte(bk[32:]))
	msg = AppendString(msg, mixed)
	if _, _, err := NewReader(msg).ReadPrivate(); !errors.Is(err, ErrFormat) {
		t.Errorf("a mixed Ed25519 key = %v, expected %v", err, ErrFormat)
	}
	ek, fk := *a["ecdsa256"].Key.(*ecdsa.PrivateKey), b["ecdsa256"].Key.(*ecdsa.PrivateKey)
	pub, _ := fk.PublicKey.Bytes()
	d, _ := ek.Bytes()
	msg = AppendString(nil, "ecdsa-sha2-nistp256")
	msg = AppendString(msg, "nistp256")
	msg = AppendString(msg, pub)
	msg = AppendString(msg, append([]byte{0}, d...))
	if _, _, err := NewReader(msg).ReadPrivate(); !errors.Is(err, ErrFormat) {
		t.Errorf("a mixed ECDSA key = %v, expected %v", err, ErrFormat)
	}
	r1, r2 := a["rsa"].Key.(*rsa.PrivateKey), b["rsa"].Key.(*rsa.PrivateKey)
	if _, err := newRSA(r1.N, bigInt(r1.E), r2.D, r1.Primes[0], r1.Primes[1]); !errors.Is(err, ErrFormat) {
		t.Errorf("a mixed RSA key = %v, expected %v", err, ErrFormat)
	}
	good, err := MarshalPrivate(a["ed25519"], MarshalOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for i := range good {
		bad := bytes.Clone(good)
		bad[i] ^= 1
		if k, err := ParsePrivate(bad, nil); err == nil && !Equal(k.Public(), a["ed25519"].Public()) {
			t.Fatalf("the change of byte %d gives another key", i)
		}
	}
	for i := range len(good) - len(markEnd) {
		if _, err := ParsePrivate(good[:i], nil); err == nil {
			t.Fatalf("the first %d bytes of a key are a key", i)
		}
	}
}

// TestAgentPrivate checks the form of a private key for an agent, with and
// without a certificate.
func TestAgentPrivate(t *testing.T) {
	keys := testKeys(t)
	ca, err := keys["ed25519"].Signer()
	if err != nil {
		t.Fatal(err)
	}
	for name, k := range keys {
		c := &ssh.Certificate{Key: k.Public(), CertType: ssh.UserCert, KeyId: "id", ValidPrincipals: []string{"a"}, ValidBefore: Forever}
		if err := SignCert(c, ca, ""); err != nil {
			t.Fatalf("%s: SignCert = %v", name, err)
		}
		for _, cert := range []*ssh.Certificate{nil, c} {
			b, err := appendPrivateCert(nil, k.Key, cert)
			if err != nil {
				t.Fatal(err)
			}
			r := NewReader(b)
			got, gotCert, err := r.ReadPrivate()
			if err != nil {
				t.Fatalf("%s: ReadPrivate = %v", name, err)
			}
			if !Equal((&Private{Key: got}).Public(), k.Public()) || (gotCert == nil) != (cert == nil) || len(r.Rest()) != 0 {
				t.Errorf("%s: another key came back", name)
			}
		}
		other := testKeys(t)[name]
		b, err := appendPrivateCert(nil, other.Key, c)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := NewReader(b).ReadPrivate(); err == nil {
			t.Errorf("%s: a certificate of another key was taken", name)
		}
	}
}

// TestCert checks that a certificate with a damaged signature is refused,
// and that OpenSSH reads a certificate of SignCert.
func TestCert(t *testing.T) {
	dir := t.TempDir()
	inv := invocation(dir)
	keys := testKeys(t)
	for name, k := range keys {
		ca, err := k.Signer()
		if err != nil {
			t.Fatal(err)
		}
		c := &ssh.Certificate{
			Key: keys["ed25519"].Public(), Serial: 7, CertType: ssh.HostCert, KeyId: "an id",
			ValidPrincipals: []string{"a.example", "b.example"}, ValidAfter: 100, ValidBefore: 200,
		}
		if err := SignCert(c, ca, ""); err != nil {
			t.Fatal(err)
		}
		if got, err := ParseBlob(c.Marshal()); err != nil || !Equal(got, c) {
			t.Fatalf("%s: ParseBlob = %v", name, err)
		}
		p := filepath.Join(dir, name+"-cert.pub")
		if err := SavePublic(inv, p, c, "c"); err != nil {
			t.Fatal(err)
		}
		if out := keygen(t, "-L", "-f", p); !strings.Contains(out, "Key ID: \"an id\"\n") || !strings.Contains(out, "b.example\n") {
			t.Errorf("%s: ssh-keygen -L = %q", name, out)
		}
		c.KeyId = "another id"
		if _, err := ParseBlob(c.Marshal()); !errors.Is(err, ErrSignature) {
			t.Errorf("%s: a changed certificate = %v, expected %v", name, err, ErrSignature)
		}
	}
	c := &ssh.Certificate{CertType: ssh.UserCert, ValidPrincipals: []string{"ann", "b*"}, ValidAfter: 100, ValidBefore: 200}
	for _, test := range []struct {
		host, patterns bool
		now            uint64
		name           string
		ok             bool
	}{
		{false, false, 100, "ann", true},
		{false, false, 199, "", true},
		{false, false, 200, "ann", false},
		{false, false, 99, "ann", false},
		{true, false, 100, "ann", false},
		{false, false, 100, "bob", false},
		{false, true, 100, "bob", true},
	} {
		if err := CheckAuthority(c, test.host, test.patterns, test.now, test.name); (err == nil) != test.ok {
			t.Errorf("CheckAuthority(%+v) = %v", test, err)
		}
	}
}

// TestMatch checks the patterns.
func TestMatch(t *testing.T) {
	for _, test := range []struct {
		s, list string
		exp     int
	}{
		{"", "", 0}, {"a", "", 0}, {"a", "a", 1}, {"a", "b", 0}, {"a", "a,b", 1}, {"abc", "a?c", 1},
		{"abc", "*", 1}, {"", "*", 1}, {"abc", "a*d", 0}, {"abc", "*,!abc", -1}, {"abc", "!abd,*", 1},
		{"abc", "!abd", 0}, {"aXbXc", "a*b*c", 1}, {"a.example", "*.example,!b.example", 1},
	} {
		if got := MatchList(test.s, test.list, false); got != test.exp {
			t.Errorf("MatchList(%q, %q) = %d, expected %d", test.s, test.list, got, test.exp)
		}
	}
	start := time.Now()
	if Match(strings.Repeat("a", 5000), strings.Repeat("*a", 500)+"b") || time.Since(start) > 10*time.Second {
		t.Errorf("a pattern with many stars took %v", time.Since(start))
	}
	for _, test := range []struct {
		addr, list string
		ok, bad    bool
	}{
		{"10.1.2.3", "10.0.0.0/8", true, false}, {"11.1.2.3", "10.0.0.0/8,::1", false, false},
		{"::1", "10.0.0.0/8,::1", true, false}, {"::ffff:10.1.2.3", "10.0.0.0/8", true, false},
		{"10.1.2.3", "10.0.0.1/8", false, true}, {"10.1.2.3", "10.0.0.0/33", false, true},
		{"10.1.2.3", "10.0.0.300", false, true}, {"10.1.2.3", "10.0.0.0/8,", false, true}, {"10.1.2.3", "host", false, true},
	} {
		ok, err := MatchAddrs(netip.MustParseAddr(test.addr), test.list)
		if ok != test.ok || errors.Is(err, ErrEntry) != test.bad {
			t.Errorf("MatchAddrs(%s, %q) = %t, %v", test.addr, test.list, ok, err)
		}
	}
}

// TestKnownHosts checks the search in known_hosts.
func TestKnownHosts(t *testing.T) {
	keys := testKeys(t)
	k1, k2 := keys["ed25519"].Public(), keys["ecdsa256"].Public()
	hashed, err := FormatHostLine("Hashed.example", "10.0.0.9", k1, true)
	if err != nil {
		t.Fatal(err)
	}
	text := "# a comment\n\n" +
		"one.example,10.0.0.1 " + Text(k1) + " note\n" +
		"@revoked * " + Text(k2) + "\n" +
		"@cert-authority *.ca.example " + Text(k1) + "\n" +
		"@bad x " + Text(k1) + "\n" +
		"[port.example]:2222 " + Text(k1) + "\n" + hashed
	find := func(host string, k ssh.PublicKey) (HostStatus, int) {
		t.Helper()
		var lines []*HostLine
		err := ReadKnownHosts(strings.NewReader(text), HostQuery{Host: host, OnlyMatched: true, ParseKey: true}, func(l *HostLine) error {
			if l.Status == LineMatched {
				lines = append(lines, l)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		st, l := CheckHostKey(lines, k)
		if l == nil {
			return st, 0
		}
		return st, l.Number
	}
	ca, err := keys["ed25519"].Signer()
	if err != nil {
		t.Fatal(err)
	}
	cert := &ssh.Certificate{Key: keys["rsa"].Public(), CertType: ssh.HostCert, ValidPrincipals: []string{"x.ca.example"}, ValidBefore: Forever}
	if err := SignCert(cert, ca, ""); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		host string
		key  ssh.PublicKey
		st   HostStatus
		line int
	}{
		{"one.example", k1, HostOK, 3},
		{"ONE.example", k1, HostOK, 3},
		{"10.0.0.1", k1, HostOK, 3},
		{"one.example", keys["rsa"].Public(), HostChanged, 3},
		{"one.example", k2, HostRevoked, 4},
		{"two.example", k1, HostNew, 0},
		{"port.example", k1, HostNew, 0},
		{HostPort("port.example", 2222), k1, HostOK, 7},
		{"hashed.example", k1, HostOK, 8},
		{"10.0.0.9", k1, HostOK, 9},
		{"x.ca.example", cert, HostOK, 5},
		{"y.example", cert, HostNew, 0},
		{"x.ca.example", k1, HostNew, 0},
	} {
		if st, line := find(test.host, test.key); st != test.st || line != test.line {
			t.Errorf("%s: %d on line %d, expected %d on line %d", test.host, st, line, test.st, test.line)
		}
	}
	for _, bad := range []string{"|1|x", "|1|!!|x", "|2|a|b", "|1|YQ==|YQ=="} {
		if _, err := MatchKnownHost("a", bad); !errors.Is(err, ErrFormat) {
			t.Errorf("MatchKnownHost(%q) = %v, expected %v", bad, err, ErrFormat)
		}
	}
	p := filepath.Join(t.TempDir(), "kh")
	if err := os.WriteFile(p, []byte(hashed), 0o600); err != nil {
		t.Fatal(err)
	}
	if out := keygen(t, "-F", "hashed.example", "-f", p); !strings.Contains(out, "found: line 1") {
		t.Errorf("ssh-keygen -F = %q", out)
	}
}

// TestAuthorizedKeys checks the options of authorized_keys.
func TestAuthorizedKeys(t *testing.T) {
	k, err := Generate(KindED25519, 0)
	if err != nil {
		t.Fatal(err)
	}
	key := Text(k.Public())
	all := DefaultAuthOptions()
	with := func(f func(*AuthOptions)) *AuthOptions {
		o := all
		f(&o)
		return &o
	}
	for _, test := range []struct {
		options string
		exp     *AuthOptions
		err     string
	}{
		{"", &all, ""},
		{"restrict", &AuthOptions{Restricted: true}, ""},
		{"restrict,pty", &AuthOptions{Restricted: true, PTY: true}, ""},
		{"no-pty,No-X11-Forwarding", with(func(o *AuthOptions) { o.PTY, o.X11Forwarding = false, false }), ""},
		{`command="echo \"a b\", c"`, with(func(o *AuthOptions) { o.HasCommand, o.Command = true, `echo "a b", c` }), ""},
		{`command=""`, with(func(o *AuthOptions) { o.HasCommand = true }), ""},
		{`from="10.0.0.0/8,!10.1.1.1",cert-authority,principals="a,b"`, with(func(o *AuthOptions) {
			o.From, o.CertAuthority, o.Principals = "10.0.0.0/8,!10.1.1.1", true, "a,b"
		}), ""},
		{`environment="A=1",environment="A=2",environment="B=3"`, with(func(o *AuthOptions) { o.Env = []string{"A=1", "B=3"} }), ""},
		{`permitopen="a:1",permitopen="[::1]:*",permitlisten="80"`, with(func(o *AuthOptions) {
			o.PermitOpen, o.PermitListen = []string{"a:1", "[::1]:*"}, []string{"*:80"}
		}), ""},
		{`expiry-time="20300101Z",expiry-time="20290101Z"`, with(func(o *AuthOptions) { o.ValidBefore = 1861920000 }), ""},
		{`tunnel="1"`, with(func(o *AuthOptions) { o.Tunnel = "1" }), ""},
		{"no-touch-required,verify-required", with(func(o *AuthOptions) { o.NoTouch, o.Verify = true, true }), ""},
		{"frob", nil, "unknown key option"},
		{"no-restrict", nil, "unknown key option"},
		{"pty,", nil, "unexpected end-of-options"},
		{"ptyx", nil, "unknown key option"},
		{"command=x", nil, "missing start quote"},
		{`command="a",command="b"`, nil, `multiple "command" clauses`},
		{`permitopen="a"`, nil, "invalid permission port"},
		{`permitopen="a:0"`, nil, "invalid permission port"},
		{`permitopen="a:99999"`, nil, "invalid permission port"},
		{`environment="A B=1"`, nil, "invalid environment string"},
		{`expiry-time="soon"`, nil, "invalid expires time"},
		{`tunnel="x"`, nil, "invalid tun device"},
	} {
		a, err := ParseAuthorizedKey(strings.TrimLeft(test.options+" "+key+" the comment\n", " "), time.UTC)
		if test.err != "" {
			if err == nil || err.Error() != test.err {
				t.Errorf("%s: %v, expected %s", test.options, err, test.err)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", test.options, err)
			continue
		}
		if got, want := fmt.Sprintf("%+v", a.Options), fmt.Sprintf("%+v", *test.exp); got != want {
			t.Errorf("%s:\n%s\nexpected:\n%s", test.options, got, want)
		}
		if a.Comment != "the comment" || !Equal(a.Key, k.Public()) || a.OptionText != test.options {
			t.Errorf("%s: comment %q, options %q", test.options, a.Comment, a.OptionText)
		}
	}
	for _, s := range []string{"", "# x", "  \n"} {
		if a, err := ParseAuthorizedKey(s, time.UTC); a != nil || err != nil {
			t.Errorf("ParseAuthorizedKey(%q) = %v, %v", s, a, err)
		}
	}
	for _, s := range []string{`command="a ` + key, "x", key[:30]} {
		if a, err := ParseAuthorizedKey(s, time.UTC); err == nil {
			t.Errorf("ParseAuthorizedKey(%q) = %v", s, a)
		}
	}
}

// TestTimes checks the times and the lengths of time.
func TestTimes(t *testing.T) {
	for _, test := range []struct {
		s   string
		exp int64
		ok  bool
	}{
		{"0", 0, true}, {"90", 90, true}, {"1h30m", 5400, true}, {"2w", 1209600, true}, {"1d2h3m4s", 93784, true},
		{"1.5", 1, true}, {"1.5m", 0, false}, {"", 0, false}, {"m", 0, false}, {"1x", 0, false}, {"-1", 0, false},
		{"99999999999", 0, false}, {"4000w", 0, false},
	} {
		if got, ok := ParseDuration(test.s); ok != test.ok || got != test.exp {
			t.Errorf("ParseDuration(%q) = %d, %t, expected %d, %t", test.s, got, ok, test.exp, test.ok)
		}
	}
	for _, test := range []struct {
		n   uint64
		exp string
	}{{0, "00:00:00"}, {3661, "01:01:01"}, {93784, "1d02h03m"}, {1209600, "02w0d00h"}} {
		if got := FormatDuration(test.n); got != test.exp {
			t.Errorf("FormatDuration(%d) = %q, expected %q", test.n, got, test.exp)
		}
	}
	zone := time.FixedZone("X", 3600)
	for _, test := range []struct {
		s   string
		exp uint64
		ok  bool
	}{
		{"19700102", 82800, true}, {"19700102Z", 86400, true}, {"197001020001UTC", 86460, true},
		{"19700102000101z", 86461, true}, {"1970", 0, false}, {"19701302", 0, false}, {"1970010x", 0, false}, {"Z", 0, false},
	} {
		if got, ok := ParseTime(test.s, zone); ok != test.ok || got != test.exp {
			t.Errorf("ParseTime(%q) = %d, %t, expected %d, %t", test.s, got, ok, test.exp, test.ok)
		}
	}
	if got := FormatValidity(0, 86400, zone); got != "before 1970-01-02T01:00:00" {
		t.Errorf("FormatValidity = %q", got)
	}
}

// TestSignature signs a message and checks the signature, in each
// direction with OpenSSH.
func TestSignature(t *testing.T) {
	dir := t.TempDir()
	inv := invocation(dir)
	const text = "a message\n"
	msg := filepath.Join(dir, "msg")
	if err := os.WriteFile(msg, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, k := range testKeys(t) {
		s, err := k.Signer()
		if err != nil {
			t.Fatal(err)
		}
		for _, hash := range []string{"sha256", "sha512"} {
			sig, err := SignMessage(k.Public(), SignWith(s), strings.NewReader(text), "file", hash, nil)
			if err != nil {
				t.Fatalf("%s: SignMessage = %v", name, err)
			}
			p := filepath.Join(dir, name+hash)
			if err := os.WriteFile(p+".sig", sig, 0o600); err != nil {
				t.Fatal(err)
			}
			out, errOut, status := applettest.Reference(t, []byte(text), "ssh-keygen", "-Y", "check-novalidate", "-n", "file", "-s", p+".sig")
			if status != 0 {
				t.Errorf("%s: ssh-keygen -Y check-novalidate = %d: %s%s", name, status, out, errOut)
			}
			if err := SavePrivate(inv, p, k, MarshalOptions{}); err != nil {
				t.Fatal(err)
			}
			_ = os.Remove(msg + ".sig")
			keygen(t, "-Y", "sign", "-n", "file", "-O", "hashalg="+hash, "-f", p, msg)
			theirs, err := os.ReadFile(msg + ".sig")
			if err != nil {
				t.Fatal(err)
			}
			for _, b := range [][]byte{sig, theirs} {
				m, _, err := ParseMessageSignature(b, nil)
				if err != nil {
					t.Fatal(err)
				}
				if err := m.Verify(strings.NewReader(text), "file", nil); err != nil {
					t.Errorf("%s: Verify = %v", name, err)
				}
				if err := m.Verify(strings.NewReader(text), "other", nil); !errors.Is(err, ErrSignature) {
					t.Errorf("%s: another namespace = %v", name, err)
				}
				if err := m.Verify(strings.NewReader("other"), "file", nil); !errors.Is(err, ErrSignature) {
					t.Errorf("%s: another message = %v", name, err)
				}
			}
		}
	}
}

// TestSecrets checks that no error text holds a passphrase.
func TestSecrets(t *testing.T) {
	k := testKeys(t)["rsa"]
	for _, f := range []Format{FormatOpenSSH, FormatPEM, FormatPKCS8} {
		b, err := MarshalPrivate(k, MarshalOptions{Format: f, Passphrase: []byte("open sesame"), Rounds: 1})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = ParsePrivate(b, []byte("hocus pocus")); err == nil || strings.Contains(err.Error(), "pocus") {
			t.Errorf("format %d: the error is %v", f, err)
		}
	}
}

// FuzzPrivate checks that no file makes ParsePrivate panic, and that a key
// that it takes comes back from MarshalPrivate.
func FuzzPrivate(f *testing.F) {
	for _, kind := range []Kind{KindED25519, KindECDSA} {
		k, err := Generate(kind, 256)
		if err != nil {
			f.Fatal(err)
		}
		for _, o := range []MarshalOptions{{}, {Format: FormatPKCS8}, {Format: FormatPEM}, {Format: FormatPKCS8, Passphrase: []byte("12345")}} {
			if b, err := MarshalPrivate(k, o); err == nil {
				f.Add(b, "")
				f.Add(b, "12345")
			}
		}
	}
	f.Fuzz(func(t *testing.T, b []byte, pass string) {
		if e, err := openEnvelope(b); err == nil {
			r := NewReader(e.kdfOptions)
			if _ = r.Bytes(); r.Uint32() > 4 {
				t.Skip("too many rounds")
			}
		}
		if bytes.Contains(b, []byte("ENCRYPTED")) && pass != "" && len(b) > 4096 {
			t.Skip("too long")
		}
		k, err := ParsePrivate(b, []byte(pass))
		if err != nil {
			return
		}
		out, err := MarshalPrivate(k, MarshalOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if k2, err := ParsePrivate(out, nil); err != nil || !Equal(k.Public(), k2.Public()) {
			t.Fatalf("the key does not come back: %v", err)
		}
	})
}

// FuzzText checks that no line and no message makes the parsers panic.
func FuzzText(f *testing.F) {
	k, err := Generate(KindED25519, 0)
	if err != nil {
		f.Fatal(err)
	}
	s, err := k.Signer()
	if err != nil {
		f.Fatal(err)
	}
	c := &ssh.Certificate{Key: k.Public(), CertType: ssh.HostCert, ValidPrincipals: []string{"a"}, ValidBefore: Forever}
	if err := SignCert(c, s, ""); err != nil {
		f.Fatal(err)
	}
	sig, err := SignMessage(k.Public(), SignWith(s), strings.NewReader("x"), "file", "sha512", nil)
	if err != nil {
		f.Fatal(err)
	}
	priv, err := appendPrivateCert(nil, k.Key, c)
	if err != nil {
		f.Fatal(err)
	}
	f.Add(Text(k.Public()) + " x")
	f.Add("@revoked |1|" + strings.Repeat("A", 27) + "=|" + strings.Repeat("A", 27) + "= " + Text(c))
	f.Add(`command="a\"",from="x",permitopen="[::1]:1",tunnel="any:1",expiry-time="20300101" ` + Text(k.Public()))
	f.Add(`a,b namespaces="x",valid-after="20200101" ` + Text(k.Public()))
	f.Add(string(sig))
	f.Add(string(priv))
	f.Fuzz(func(t *testing.T, s string) {
		_, _ = ParseAuthorizedKey(s, time.UTC)
		_ = ReadKnownHosts(strings.NewReader(s), HostQuery{Host: "a", ParseKey: true}, func(*HostLine) error { return nil })
		_, _, _ = ParseMessageSignature([]byte(s), nil)
		a := &AllowedSigners{Zone: time.UTC, Log: &Log{}}
		for l := range strings.Lines(s) {
			_, _ = a.parse(1, l, "")
		}
		_, _, _ = NewReader([]byte(s)).ReadPrivate()
		_, _ = ParseDuration(s)
		_, _ = ParseTime(s, time.UTC)
		_, _ = MatchAddrs(netip.Addr{}, s)
		_ = MatchList(s, s, true)
	})
}
