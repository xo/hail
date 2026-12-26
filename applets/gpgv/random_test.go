package gpgv

import (
	"bytes"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/internal/pgp/pgptest"
)

// goodCases returns the cases that the random test changes: files that gpg
// made, and cases of pgptest.
func goodCases(t testing.TB) []pgptest.Case {
	t.Helper()
	read := func(name string) []byte {
		b, err := os.ReadFile(filepath.Join("testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	var out []pgptest.Case
	msg := read("msg")
	for _, ring := range []string{"ring.gpg", "ring.kbx"} {
		for _, name := range []string{
			"rsa.sig", "dsa.sig", "ed.sig", "ed.asc", "p256.sig", "p384.sig", "p521.sig", "sub.sig", "two.sig",
			"text.sig", "nota.sig", "rmd.sig", "sha1.sig", "exp.sig", "rev.sig",
		} {
			out = append(out, pgptest.Case{Name: name + " " + ring, Ring: read(ring), Sig: read(name), Msg: msg})
		}
		for _, name := range []string{"rsa.gpg", "ed.gpg", "two.gpg", "nocomp.gpg", "zlib.gpg", "bz.gpg", "ed.clr", "rsa.clr", "two.clr"} {
			out = append(out, pgptest.Case{Name: name + " " + ring, Ring: read(ring), Sig: read(name)})
		}
	}
	for _, c := range pgptest.Cases() {
		// These would be a third of the cases, and are all alike.
		if !strings.Contains(c.Name, "packet of the type") {
			out = append(out, c)
		}
	}
	return out
}

// change returns b with one to three random changes: other bits, other
// bytes, bytes that are gone, twice there or in another place.
func change(r *rand.Rand, b []byte) []byte {
	b = slices.Clone(b)
	for range 1 + r.IntN(3) {
		if len(b) == 0 {
			return b
		}
		i := r.IntN(len(b))
		n := min(1+r.IntN(1+r.IntN(80)), len(b)-i)
		switch r.IntN(8) {
		case 0, 1, 2:
			b[i] ^= 1 << r.IntN(8)
		case 3:
			b[i] = byte(r.IntN(256))
		case 4:
			b = slices.Delete(b, i, i+n)
		case 5:
			b = slices.Insert(b, i, slices.Clone(b[i:i+n])...)
		case 6:
			j := r.IntN(len(b))
			b = slices.Insert(b, j, slices.Clone(b[i:i+n])...)
		case 7:
			b = slices.Insert(b, i, []byte{' ', '\t', '\r', '\n', '-', 0, 0x80, 0xff}[r.IntN(8)])
		}
	}
	return b
}

// runs returns how many random runs the test does: few in a normal run, and
// HAIL_GPGV_RUNS for a long one.
func runs(t testing.TB) int {
	t.Helper()
	if n, err := strconv.Atoi(os.Getenv("HAIL_GPGV_RUNS")); err == nil {
		return n
	}
	return 3000
}

// TestRandom changes good files at random. Whenever hail trusts something
// then, the reference must trust it too.
func TestRandom(t *testing.T) {
	needReference(t)
	cases := goodCases(t)
	seed := uint64(1)
	if n, err := strconv.ParseUint(os.Getenv("HAIL_GPGV_SEED"), 10, 64); err == nil {
		seed = n
	}
	r := rand.New(rand.NewPCG(seed, 290))
	dir := t.TempDir()
	trusted := 0
	for n := range runs(t) {
		c := cases[r.IntN(len(cases))]
		if ours[c.Name] {
			continue
		}
		switch k := r.IntN(8); {
		case k < 3:
			c.Ring = change(r, c.Ring)
		case k == 3 && c.Msg != nil:
			c.Msg = change(r, c.Msg)
		case k == 4 && strings.HasPrefix(c.Name, "two cleartext"), k == 5:
			// Another signature, or another message, in the same file.
			o := cases[r.IntN(len(cases))]
			c.Sig = bytes.Join([][]byte{c.Sig, o.Sig}, nil)
		default:
			c.Sig = change(r, c.Sig)
		}
		args := caseArgs(t, dir, c)
		got := runHail(t, dir, nil, args...)
		if len(good(got)) == 0 && got.status != 0 {
			continue
		}
		trusted++
		out, errs, status := applettest.Reference(t, nil, append([]string{"gpgv"}, args...)...)
		if bad := unsafe(got, answer{string(out), errs, status}); len(bad) > 0 {
			keep := filepath.Join(os.TempDir(), "gpgv-"+strconv.FormatUint(seed, 10)+"-"+strconv.Itoa(n))
			t.Errorf("run %d of the case %q: hail says %q, and the reference does not: %s", n, c.Name, bad, keep)
			if err := os.MkdirAll(keep, 0o700); err != nil {
				t.Fatal(err)
			}
			caseArgs(t, keep, c)
		}
	}
	t.Logf("hail trusted %d of the runs", trusted)
}

// flipped names the cases of pgptest whose files TestFlippedBit changes.
var flipped = map[string]bool{
	"armor": true, "message in armor": true, "cleartext": true, "two cleartext messages": true,
	"good subkey": true, "subkey without a back signature": true, "subkey revoked by MD5": true,
	"two bindings, newer has expired": true, "subkey with its revocation before the binding": true,
	"revoked key": true, "revoked by its designated revoker": true, "two copies of a key, first revoked": true,
	"expired key and a signature after": true, "newer self signature has expired": true,
	"user ID of another key": true, "two user IDs, only primary has the right": true,
	"newest user ID is revoked and has no right": true, "direct signature and a user ID without one": true,
	"message with two signatures": true, "message with one good signature and one of no key": true,
	"message in the old order of two": true, "nested message": true, "good and garbage": true,
}

// TestFlippedBit changes each bit of a keyring and of a signature, one at a
// time. Whenever hail trusts something then, the reference must trust it
// too. The test takes some minutes, so it only runs with HAIL_GPGV_RUNS.
func TestFlippedBit(t *testing.T) {
	if os.Getenv("HAIL_GPGV_RUNS") == "" {
		t.Skip("HAIL_GPGV_RUNS is not set")
	}
	needReference(t)
	dir := t.TempDir()
	for _, c := range pgptest.Cases() {
		if !flipped[c.Name] {
			continue
		}
		ring, sig := c.Ring, c.Sig
		for i := range 8 * (len(ring) + len(sig)) {
			c.Ring, c.Sig = slices.Clone(ring), slices.Clone(sig)
			if at := i / 8; at < len(ring) {
				c.Ring[at] ^= 1 << (i % 8)
			} else {
				c.Sig[at-len(ring)] ^= 1 << (i % 8)
			}
			args := caseArgs(t, dir, c)
			got := runHail(t, dir, nil, args...)
			if len(good(got)) == 0 && got.status != 0 {
				continue
			}
			out, errs, status := applettest.Reference(t, nil, append([]string{"gpgv"}, args...)...)
			if bad := unsafe(got, answer{string(out), errs, status}); len(bad) > 0 {
				t.Errorf("bit %d of the case %q: hail says %q, and the reference does not:\n%s", i, c.Name, bad, errs)
			}
		}
	}
}
