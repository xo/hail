package gpgv

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/internal/pgp/pgptest"
	"github.com/xo/hail/vfs"
)

// answer is what a run of gpgv gave.
type answer struct {
	out, err string
	status   int
}

// runHail runs the applet in the folder dir.
func runHail(t testing.TB, dir string, stdin []byte, args ...string) answer {
	t.Helper()
	var out, errs bytes.Buffer
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	inv := &applet.Invocation{
		Args: append([]string{"gpgv"}, args...), Stdin: bytes.NewReader(stdin), Stdout: &out, Stderr: &errs,
		FS: vfs.OS(), Dir: dir, Env: applet.Environ{"LC_ALL=C"}, Umask: 0o22, Host: applet.SystemHost(),
	}
	res := Gpgv.Run(ctx, inv)
	return answer{out.String(), errs.String(), res.Status}
}

// needReference skips t when gpgv on PATH is not the reference. The gpgv of Git for
// Windows takes a path such as C:\ring for the name of a file in its folder.
func needReference(t testing.TB) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("gpgv of Git for Windows does not know the paths of Windows")
	}
	if out, _, _ := applettest.Reference(t, nil, "gpgv", "--version"); !bytes.HasPrefix(out, []byte("gpgv (GnuPG) 2.4.9\n")) {
		t.Skip("gpgv on PATH is not that of GnuPG 2.4.9")
	}
}

// caseArgs writes the files of c into dir, and returns the arguments of a run
// that checks them.
func caseArgs(t testing.TB, dir string, c pgptest.Case) []string {
	t.Helper()
	args := []string{"--homedir", dir, "--status-fd", "1", "--keyring", filepath.Join(dir, "ring"), filepath.Join(dir, "sig")}
	files := map[string][]byte{"ring": c.Ring, "sig": c.Sig}
	if c.Msg != nil {
		files["msg"] = c.Msg
		args = append(args, filepath.Join(dir, "msg"))
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return args
}

// good returns the lines of the status that say that a signature is good.
func good(a answer) []string {
	var out []string
	for l := range strings.Lines(a.out) {
		// The name in the line does not say what is trusted, and hail
		// escapes more of it.
		if strings.HasPrefix(l, "[GNUPG:] GOODSIG ") {
			l = strings.Join(strings.Fields(l)[:3], " ")
		}
		if strings.HasPrefix(l, "[GNUPG:] GOODSIG ") || strings.HasPrefix(l, "[GNUPG:] VALIDSIG ") {
			out = append(out, l)
		}
	}
	return out
}

// unsafe returns what hail trusts and the reference does not: a line of a
// good signature, or an exit status of 0.
func unsafe(hail, ref answer) []string {
	if strings.Contains(ref.err, "there is a bug at") && hail.status != 0 {
		// The reference stops at a fault of its own, and hail reads on.
		return nil
	}
	if strings.Contains(ref.err, "bz2lib inflate problem") {
		// The bzip2 of Go takes some data that libbz2 refuses. The signature
		// covers the text that comes out, so this changes no trust.
		return nil
	}
	var out []string
	refs := good(ref)
	for _, l := range good(hail) {
		if i := slices.Index(refs, l); i >= 0 {
			refs = slices.Delete(refs, i, i+1)
		} else {
			out = append(out, l)
		}
	}
	if hail.status == 0 && ref.status != 0 {
		out = append(out, "exit status 0")
	}
	return out
}

// noise matches the lines of the reference that hail leaves out.
var noise = regexp.MustCompile(`(?m)^gpgv: invalid root packet.*\n`)

// normal returns the text s without noise and without a line that follows
// itself.
func normal(s string) string {
	var out []string
	for l := range strings.Lines(noise.ReplaceAllString(s, "")) {
		if len(out) == 0 || out[len(out)-1] != l {
			out = append(out, l)
		}
	}
	return strings.Join(out, "")
}

// The cases where hail and the reference do not say the same, although the
// reference says that a signature is good, each with its reason.
var differs = map[string]string{
	"user ID in UTF-8":           "hail escapes U+2028 in a status line (D82)",
	"user ID in Latin-1":         "hail escapes a byte that is no UTF-8 (D82)",
	"notation that is not text":  "hail escapes a byte that is no UTF-8 (D82)",
	"notation that is too short": "hail writes the message once",
	"signature by the primary key, and a subkey with a cut back signature": "hail has its own message",
	"good and a cut packet": "hail has its own message",

	"good and garbage":                              "hail trusts nothing in a broken file",
	"message and garbage":                           "hail trusts nothing in a broken file",
	"keyring with a compressed packet of no length": "hail takes no data in a keyring",
	"armor without an end":                          "hail wants the whole block of armor",
	"cleartext and the header of the end":           "hail wants the whole block of armor",

	"key and good":                   "hail takes no other packet in a detached signature",
	"good and key":                   "hail takes no other packet in a detached signature",
	"message with a trust packet":    "hail takes no other packet in a message",
	"message with an unknown packet": "hail takes no other packet in a message",
	"good and user ID":               "hail takes no other packet in a detached signature",
	"good and unknown packet":        "hail takes no other packet in a detached signature",
	"signature that holds a message": "hail takes no other packet in a detached signature",

	"revocation after the user ID":                                       "hail takes a revocation at any place",
	"revocation with an unknown hash":                                    "hail does not use a key with a revocation that it cannot check",
	"subkey with a revocation with an unknown hash":                      "hail does not use a key with a revocation that it cannot check",
	"designated revoker without a self signature, and garbage":           "hail takes a revocation by a key without a good self signature",
	"designated revoker with a short subpacket":                          "hail takes a revocation by a key without a good self signature",
	"designated revoker with a broken block":                             "hail takes a revocation that it cannot check",
	"revocation with MD5":                                                "hail takes a revocation with any hash",
	"revocation with an unknown critical subpacket":                      "hail takes a revocation that says more",
	"subkey revoked by MD5":                                              "hail takes a revocation with any hash",
	"two copies of a key, first revoked and with a wrong length in bits": "hail takes no key with a wrong length",
	"armor with more on its first line":                                  "hail takes no signature from broken armor",
	"armor without an empty line":                                        "hail takes no signature from broken armor",
	"armor with a bad character":                                         "hail takes no signature from broken armor",
	"cleartext and a text block":                                         "hail takes no signature from broken armor",
	"key with more bytes":                                                "hail does not take a key with bytes after its numbers",
	"newer self signature has expired":                                   "hail does not take the rights from a self signature that has expired",
}

// ours holds the cases that hail takes and the reference does not. There is
// one: GnuPG 2.4 does not have the algorithm Ed25519 of RFC 9580.
var ours = map[string]bool{"Ed25519 of RFC 9580": true}

// TestReference compares the applet with the reference on each case of
// pgptest. Where neither says that a signature is good, the messages can
// differ, because hail stops at the first fault of a broken file.
func TestReference(t *testing.T) {
	needReference(t)
	for _, c := range pgptest.Cases() {
		t.Run(c.Name, func(t *testing.T) {
			dir := t.TempDir()
			args := caseArgs(t, dir, c)
			out, errs, status := applettest.Reference(t, nil, append([]string{"gpgv"}, args...)...)
			ref := answer{string(out), errs, status}
			got := runHail(t, dir, nil, args...)
			bad := unsafe(got, ref)
			if ours[c.Name] {
				if len(bad) == 0 {
					t.Errorf("the reference takes the case too, so it is no exception")
				}
				return
			}
			for _, l := range bad {
				t.Errorf("hail says %q, and the reference does not", l)
			}
			same := normal(got.out) == normal(ref.out) && got.status == ref.status && normal(got.err) == normal(ref.err)
			_, listed := differs[c.Name]
			// gpgv skips most of these packets. hail stops at some of them, and
			// does not name a picture.
			if strings.Contains(c.Name, "packet of the type") || strings.HasPrefix(c.Name, "signature on a picture") {
				listed = !same
			}
			refuse := len(good(got))+len(good(ref)) == 0 && got.status != 0 && ref.status != 0
			switch {
			case same && listed:
				t.Errorf("the case is the same, and is listed as different")
			case !same && !listed && !refuse:
				t.Errorf("got %d\n%s%s\nwant %d\n%s%s", got.status, normal(got.out), normal(got.err), ref.status, normal(ref.out), normal(ref.err))
			}
		})
	}
}
