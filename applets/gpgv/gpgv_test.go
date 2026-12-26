package gpgv

import (
	"bytes"
	"cmp"
	"compress/gzip"
	"crypto"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/internal/pgp/pgptest"
	"github.com/xo/hail/proc"
)

// TestMain lets the binary of the tests be the starter of the runs of the
// reference.
func TestMain(m *testing.M) {
	proc.RunStarter(os.Args)
	os.Exit(m.Run())
}

// TestGolden runs the cases of gpgv and compares the answers with gpgv of
// GnuPG.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Gpgv)
}

// readData returns the file name of testdata.
func readData(t testing.TB, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// check runs hail on the files of the case c.
func check(t testing.TB, dir string, c pgptest.Case) answer {
	t.Helper()
	return runHail(t, dir, nil, caseArgs(t, dir, c)...)
}

// trusts reports whether the answer a says in any way that a signature is
// good.
func trusts(a answer) bool {
	return a.status == 0 || len(good(a)) > 0 || strings.Contains(a.err, "Good signature")
}

// files holds signatures that gpg made, and the answers of hail. The
// reference gives the same ones, except for an algorithm that hail does not
// have.
var files = []struct {
	// ring is the keyring, or "" for ring.gpg and ring.kbx.
	ring, name string
	// want holds the status lines with an answer, by their names and the
	// key.
	want   string
	status int
}{
	{"", "bp.sig", "ERRSIG AB83F49A9F70E8F2", 2},
	{"", "bz.gpg", "GOODSIG A1A524BB427752B4, VALIDSIG 9950336AB6AE904BC982A5DBA1A524BB427752B4", 0},
	{"", "crit.sig", "BADSIG A1A524BB427752B4", 1},
	{"", "dsa.sig", "GOODSIG 7EE77668CA507EB6, VALIDSIG 52EE3F786670129E10506C6E7EE77668CA507EB6", 0},
	{"", "ed.asc", "GOODSIG A1A524BB427752B4, VALIDSIG 9950336AB6AE904BC982A5DBA1A524BB427752B4", 0},
	{"", "ed.clr", "GOODSIG A1A524BB427752B4, VALIDSIG 9950336AB6AE904BC982A5DBA1A524BB427752B4", 0},
	{"", "ed.gpg", "GOODSIG A1A524BB427752B4, VALIDSIG 9950336AB6AE904BC982A5DBA1A524BB427752B4", 0},
	{"", "ed.sig", "GOODSIG A1A524BB427752B4, VALIDSIG 9950336AB6AE904BC982A5DBA1A524BB427752B4", 0},
	{"", "ed448.sig", "", 2},
	{"", "exp.sig", "EXPKEYSIG 9A727B9088DC2A26, VALIDSIG 9E2B0E34250AEF6C9E143A3A9A727B9088DC2A26", 0},
	{"", "k1.sig", "ERRSIG 07C563D9B570802C", 2},
	{"", "md5.sig", "ERRSIG B8BB76EE946D5ECC", 2},
	{"", "nocomp.gpg", "GOODSIG A1A524BB427752B4, VALIDSIG 9950336AB6AE904BC982A5DBA1A524BB427752B4", 0},
	{"", "nota.sig", "GOODSIG A1A524BB427752B4, VALIDSIG 9950336AB6AE904BC982A5DBA1A524BB427752B4", 0},
	{"", "p256.sig", "GOODSIG A4F24A6FB5528C7C, VALIDSIG 66C4D435F268A5C489E06F8AA4F24A6FB5528C7C", 0},
	{"", "p384.sig", "GOODSIG CDD1FE00E5CB8384, VALIDSIG D93222C24FCD250FECD7EE99CDD1FE00E5CB8384", 0},
	{"", "p521.sig", "GOODSIG B9DC01A6844FDE9C, VALIDSIG C0FA0688B1DBACFA7D089DECB9DC01A6844FDE9C", 0},
	{"", "rev.sig", "GOODSIG A1D1ACDE9DD9A67C, VALIDSIG AA3983033AD9B42DF615B86BA1D1ACDE9DD9A67C", 0},
	{"", "revoked.gpg", "", 2},
	{"", "revsub.gpg", "", 2},
	{"", "rmd.sig", "GOODSIG A1A524BB427752B4, VALIDSIG 9950336AB6AE904BC982A5DBA1A524BB427752B4", 0},
	{"", "rsa.clr", "GOODSIG B8BB76EE946D5ECC, VALIDSIG F45DEE67B576FCFCE43B282BB8BB76EE946D5ECC", 0},
	{"", "rsa.gpg", "GOODSIG B8BB76EE946D5ECC, VALIDSIG F45DEE67B576FCFCE43B282BB8BB76EE946D5ECC", 0},
	{"", "rsa.sig", "GOODSIG B8BB76EE946D5ECC, VALIDSIG F45DEE67B576FCFCE43B282BB8BB76EE946D5ECC", 0},
	{"", "sha1.sig", "GOODSIG A1A524BB427752B4, VALIDSIG 9950336AB6AE904BC982A5DBA1A524BB427752B4", 0},
	{"", "sigexp.sig", "EXPSIG A1A524BB427752B4, VALIDSIG 9950336AB6AE904BC982A5DBA1A524BB427752B4", 1},
	{"", "sub.sig", "GOODSIG FF2A7CEF6A81427E, VALIDSIG 71F08EC2449E146BA40EB6E4FF2A7CEF6A81427E", 0},
	{"", "text.sig", "GOODSIG A1A524BB427752B4, VALIDSIG 9950336AB6AE904BC982A5DBA1A524BB427752B4", 0},
	{"", "two.clr", "GOODSIG A1A524BB427752B4, VALIDSIG 9950336AB6AE904BC982A5DBA1A524BB427752B4, GOODSIG B8BB76EE946D5ECC, VALIDSIG F45DEE67B576FCFCE43B282BB8BB76EE946D5ECC", 0},
	{"", "two.gpg", "GOODSIG A1A524BB427752B4, VALIDSIG 9950336AB6AE904BC982A5DBA1A524BB427752B4, GOODSIG B8BB76EE946D5ECC, VALIDSIG F45DEE67B576FCFCE43B282BB8BB76EE946D5ECC", 0},
	{"", "two.sig", "GOODSIG A1A524BB427752B4, VALIDSIG 9950336AB6AE904BC982A5DBA1A524BB427752B4, GOODSIG B8BB76EE946D5ECC, VALIDSIG F45DEE67B576FCFCE43B282BB8BB76EE946D5ECC", 0},
	{"", "zlib.gpg", "GOODSIG A1A524BB427752B4, VALIDSIG 9950336AB6AE904BC982A5DBA1A524BB427752B4", 0},
	{"revoked.gpg", "rev.sig", "REVKEYSIG A1D1ACDE9DD9A67C, VALIDSIG AA3983033AD9B42DF615B86BA1D1ACDE9DD9A67C", 0},
	{"revsub.gpg", "sub.sig", "REVKEYSIG FF2A7CEF6A81427E, VALIDSIG 71F08EC2449E146BA40EB6E4FF2A7CEF6A81427E", 0},
	{"revoked.gpg", "ed.sig", "ERRSIG A1A524BB427752B4", 2},
	{"revoked.gpg", "sub.sig", "ERRSIG FF2A7CEF6A81427E", 2},
}

// missing holds the files that need an algorithm that hail does not have.
var missing = []string{"bp.sig", "ed448.sig", "k1.sig"}

// answers returns the lines of a that hold an answer, as files has them.
func answers(a answer) string {
	var out []string
	for l := range strings.Lines(a.out) {
		w := strings.Fields(l)
		switch w[1] {
		case "GOODSIG", "BADSIG", "EXPSIG", "EXPKEYSIG", "REVKEYSIG", "ERRSIG", "VALIDSIG":
			out = append(out, w[1]+" "+w[2])
		}
	}
	return strings.Join(out, ", ")
}

// fileCase returns the case of the signature name with the keyring ring.
func fileCase(t testing.TB, ring, name string) pgptest.Case {
	t.Helper()
	c := pgptest.Case{Name: name + " " + ring, Ring: readData(t, ring), Sig: readData(t, name)}
	if ext := filepath.Ext(name); ext == ".sig" || ext == ".asc" {
		c.Msg = readData(t, "msg")
	}
	return c
}

// TestFiles checks files that gpg made, with the keyring as packets and as a
// keybox.
func TestFiles(t *testing.T) {
	for _, f := range files {
		rings := []string{f.ring}
		if f.ring == "" {
			rings = []string{"ring.gpg", "ring.kbx"}
		}
		for _, ring := range rings {
			c := fileCase(t, ring, f.name)
			t.Run(c.Name, func(t *testing.T) {
				a := check(t, t.TempDir(), c)
				if s := answers(a); s != f.want || a.status != f.status {
					t.Errorf("got %q and the status %d, want %q and %d\n%s%s", s, a.status, f.want, f.status, a.out, a.err)
				}
			})
		}
	}
}

// TestFilesReference compares the answers of TestFiles with gpgv.
func TestFilesReference(t *testing.T) {
	needReference(t)
	for _, f := range files {
		if slices.Contains(missing, f.name) {
			continue
		}
		c := fileCase(t, cmp.Or(f.ring, "ring.gpg"), f.name)
		t.Run(c.Name, func(t *testing.T) {
			out, errs, status := applettest.Reference(t, nil, append([]string{"gpgv"}, caseArgs(t, t.TempDir(), c)...)...)
			a := answer{string(out), errs, status}
			if s := answers(a); s != f.want || a.status != f.status {
				t.Errorf("the reference says %q and the status %d, and the table has %q and %d", s, a.status, f.want, f.status)
			}
		})
	}
}

// small returns a small case with a detached signature, with a signed
// message and with a cleartext message.
func small(t testing.TB) []pgptest.Case {
	t.Helper()
	k := pgptest.NewKey("small", pgptest.T0)
	ring := k.Block("Small <small@example.test>", 3)
	s := pgptest.Sig{Created: pgptest.T0 + pgptest.Day}
	sig := k.Sign(s, pgptest.Text)
	one := bytes.Join([][]byte{k.OnePass(0, crypto.SHA512, 1), pgptest.Literal('b', "", 0, pgptest.Text), sig}, nil)
	return []pgptest.Case{
		{Name: "detached", Ring: ring, Sig: sig, Msg: pgptest.Text},
		{Name: "detached in armor", Ring: ring, Sig: []byte(pgptest.Armor("PGP SIGNATURE", sig)), Msg: pgptest.Text},
		{Name: "message", Ring: ring, Sig: one},
		{Name: "cleartext", Ring: ring, Sig: []byte(k.Cleartext("one\n- two\nthree", s))},
	}
}

// TestChangedByte changes each byte of a signature and of a message. The run
// can still give the answer only when the change is outside of what the
// signature covers, and then the reference must give it too.
func TestChangedByte(t *testing.T) {
	dir := t.TempDir()
	for _, c := range small(t) {
		if a := check(t, dir, c); a.status != 0 || len(good(a)) != 2 {
			t.Fatalf("%s: %+v", c.Name, a)
		}
		t.Run(c.Name, func(t *testing.T) {
			for _, x := range []byte{0x01, 0x20, 0x80, 0xff} {
				for i := range c.Msg {
					d := c
					d.Msg = flip(c.Msg, i, x)
					if a := check(t, dir, d); trusts(a) || a.status != statusBad {
						t.Errorf("byte %d of the data changed by %#x: %+v", i, x, a)
					}
				}
				for i := range c.Sig {
					d := c
					d.Sig = flip(c.Sig, i, x)
					a := check(t, dir, d)
					if !trusts(a) {
						continue
					}
					if !harmless(c, d.Sig, i) {
						t.Errorf("byte %d of the signature changed by %#x: %+v", i, x, a)
					}
				}
			}
		})
	}
}

// flip returns b with the bits x changed in the byte i.
func flip(b []byte, i int, x byte) []byte {
	b = slices.Clone(b)
	b[i] ^= x
	return b
}

// harmless reports whether a change of the byte i of the signature file of c
// can keep the signature good. The new content is sig.
func harmless(c pgptest.Case, sig []byte, i int) bool {
	if c.Name == "detached in armor" || c.Name == "cleartext" {
		// A line feed of the armor can become another blank, and the kind
		// of the block has no meaning. The signed text of a cleartext
		// message has no blank at the end of a line.
		start := bytes.Index(c.Sig, []byte("-----BEGIN PGP SIGNATURE"))
		return i >= start && !bytes.ContainsRune([]byte(base64Text), rune(c.Sig[i])) || c.Name == "cleartext" && i < 5
	}
	// Of the packet of a signature, the part that is not hashed is only a
	// hint: the ID of the key, and the first two bytes of the hash. A number
	// starts with the count of its bits, and another count that needs as
	// many bytes gives the same number.
	first, second := len(sig)-2*34, len(sig)-34
	hint := first - 2 - 12
	return i >= hint && i < first+2 || i == second || i == second+1 ||
		c.Name == "message" && i < bytes.Index(c.Sig, pgptest.Text)
}

// base64Text holds the characters of base64.
const base64Text = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/="

// TestCut cuts each file at every length. Nothing that is cut is good.
func TestCut(t *testing.T) {
	dir := t.TempDir()
	for _, c := range small(t) {
		t.Run(c.Name, func(t *testing.T) {
			for n := range len(c.Sig) - 1 {
				d := c
				d.Sig = c.Sig[:n]
				if a := check(t, dir, d); trusts(a) {
					t.Errorf("the signature cut after %d bytes: %+v", n, a)
				}
			}
			for n := range c.Msg {
				d := c
				d.Msg = c.Msg[:n]
				if a := check(t, dir, d); trusts(a) {
					t.Errorf("the data cut after %d bytes: %+v", n, a)
				}
			}
			for n := range c.Ring {
				d := c
				d.Ring = c.Ring[:n]
				if a := check(t, dir, d); trusts(a) {
					t.Errorf("the keyring cut after %d bytes: %+v", n, a)
				}
			}
		})
	}
}

// TestSwappedKey gives the signature of one key the ID and the fingerprint of
// another one, and gives gpgv a keyring with another key.
func TestSwappedKey(t *testing.T) {
	a, b := pgptest.NewKey("a", pgptest.T0), pgptest.NewKey("b", pgptest.T0)
	s := pgptest.Sig{Created: pgptest.T0 + pgptest.Day}
	ring := append(a.Block("A", 3), b.Block("B", 3)...)
	sig := a.Sign(s, pgptest.Text)
	sig = bytes.ReplaceAll(sig, a.Fingerprint(), b.Fingerprint())
	sig = bytes.ReplaceAll(sig, a.ID(), b.ID())
	dir := t.TempDir()
	if r := check(t, dir, pgptest.Case{Ring: ring, Sig: sig, Msg: pgptest.Text}); trusts(r) || r.status != statusBad {
		t.Errorf("a signature with the name of another key: %+v", r)
	}
	r := check(t, dir, pgptest.Case{Ring: b.Block("B", 3), Sig: a.Sign(s, pgptest.Text), Msg: pgptest.Text})
	if trusts(r) || r.status != statusFault || !strings.Contains(r.out, "NO_PUBKEY") {
		t.Errorf("a keyring without the key: %+v", r)
	}
}

// TestDebian checks a real Release file of Debian with the keys of the
// archive. The keyrings are from the package debian-archive-keyring 2025.1,
// whose keys are under no copyright. debian/InRelease.gz is the file of the
// suite sid of 2026-12-24.
func TestDebian(t *testing.T) {
	z, err := gzip.NewReader(bytes.NewReader(readData(t, "debian/InRelease.gz")))
	if err != nil {
		t.Fatal(err)
	}
	release, err := io.ReadAll(z)
	if err != nil {
		t.Fatal(err)
	}
	const bookworm, trixie = "4CB50190207B4758A3F73A796ED0E7B82643E131", "B8E5F13176D2A7A75220028078DBA3BC47EF2265"
	ok := func(fp string) string { return "GOODSIG " + fp[24:] + ", VALIDSIG " + fp }
	for _, tt := range []struct {
		name, want string
		status     int
		rings      []string
		change     func([]byte) []byte
	}{
		{name: "both keys", want: ok(bookworm) + ", " + ok(trixie), rings: []string{"bookworm", "trixie"}},
		{name: "one key", want: "ERRSIG " + bookworm[24:] + ", " + ok(trixie), status: 2, rings: []string{"trixie"}},
		{name: "wrong key", want: "ERRSIG " + bookworm[24:] + ", ERRSIG " + trixie[24:], status: 2, rings: []string{"stable"}},
		{
			name: "changed file", want: "BADSIG " + bookworm[24:], status: 1, rings: []string{"bookworm", "trixie"},
			change: func(b []byte) []byte {
				return bytes.Replace(b, []byte("Suite: unstable"), []byte("Suite: unstablf"), 1)
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			b := release
			if tt.change != nil {
				b = tt.change(b)
			}
			file := filepath.Join(dir, "InRelease")
			if err := os.WriteFile(file, b, 0o600); err != nil {
				t.Fatal(err)
			}
			args := []string{"--homedir", dir, "--status-fd", "1", "--ignore-time-conflict", file}
			for _, r := range tt.rings {
				p, err := filepath.Abs(filepath.Join("testdata", "debian", r+".pgp"))
				if err != nil {
					t.Fatal(err)
				}
				args = append([]string{"--keyring", p}, args...)
			}
			if a := runHail(t, dir, nil, args...); answers(a) != tt.want || a.status != tt.status {
				t.Errorf("got %q and the status %d, want %q and %d\n%s", answers(a), a.status, tt.want, tt.status, a.err)
			}
		})
	}
}
