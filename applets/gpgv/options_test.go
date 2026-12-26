package gpgv

import (
	"bytes"
	"compress/flate"
	"context"
	"crypto"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/pgp/pgptest"
	"github.com/xo/hail/vfs"
)

// descriptors holds the descriptors above 2 of a test.
type descriptors map[int]any

// Descriptor returns the descriptor fd.
func (d descriptors) Descriptor(fd int) (any, bool) {
	f, ok := d[fd]
	return f, ok
}

// invocation returns a run of gpgv in dir, and its outputs.
func invocation(dir string, args ...string) (inv *applet.Invocation, out, errs *bytes.Buffer) {
	out, errs = new(bytes.Buffer), new(bytes.Buffer)
	return &applet.Invocation{
		Args: append([]string{"gpgv"}, args...), Stdin: strings.NewReader(""), Stdout: out, Stderr: errs,
		FS: vfs.OS(), Dir: dir, Env: applet.Environ{"LC_ALL=C"}, Umask: 0o22, Host: applet.SystemHost(),
	}, out, errs
}

// TestDescriptors gives the status lines, the messages, the signature, the
// data and the output descriptors of their own.
func TestDescriptors(t *testing.T) {
	dir := t.TempDir()
	c := small(t)[0]
	caseArgs(t, dir, c)
	inv, out, errs := invocation(dir, "--keyring", "./ring", "--status-fd=3", "--logger-fd=4", "--enable-special-filenames", "--", "-&5", "-&6")
	var status, log bytes.Buffer
	inv.Descriptors = descriptors{3: &status, 4: &log, 5: bytes.NewReader(c.Sig), 6: bytes.NewReader(c.Msg)}
	res := Gpgv.Run(context.Background(), inv)
	if res.Status != 0 || out.Len() != 0 || errs.Len() != 0 {
		t.Errorf("status %d, %q, %q", res.Status, out, errs)
	}
	if !strings.Contains(status.String(), "[GNUPG:] GOODSIG ") || !strings.Contains(log.String(), "gpgv: Good signature from ") {
		t.Errorf("status lines %q, messages %q", &status, &log)
	}

	// The output of a signed message, and a descriptor that is not there.
	msg := small(t)[2]
	inv, _, errs = invocation(dir, "--keyring", "./ring", "--enable-special-filenames", "--output=-&3", "--", "-&4")
	var data bytes.Buffer
	inv.Descriptors = descriptors{3: &data, 4: bytes.NewReader(msg.Sig)}
	if res := Gpgv.Run(context.Background(), inv); res.Status != 0 || data.String() != string(pgptest.Text) {
		t.Errorf("--output to a descriptor: status %d, %q, %q", res.Status, &data, errs)
	}
	inv, _, _ = invocation(dir, "--keyring", "./ring", "--enable-special-filenames", "--", "-&5", "-&6")
	if res := Gpgv.Run(context.Background(), inv); res.Status != statusFault {
		t.Errorf("descriptors that are not there: status %d", res.Status)
	}
	// Without the option, -&5 is the name of a file.
	inv, _, _ = invocation(dir, "--keyring", "./ring", "--", "-&5", "msg")
	if res := Gpgv.Run(context.Background(), inv); res.Status != statusFault {
		t.Errorf("-&5 without --enable-special-filenames: status %d", res.Status)
	}
}

// failing is a writer that fails after n bytes.
type failing struct{ n int }

// Write writes p.
func (f *failing) Write(p []byte) (int, error) {
	if len(p) > f.n {
		return 0, errors.New("no space")
	}
	f.n -= len(p)
	return len(p), nil
}

// TestStatusError checks that a run whose status lines are cut does not end
// with 0, wherever the cut is.
func TestStatusError(t *testing.T) {
	dir := t.TempDir()
	caseArgs(t, dir, small(t)[0])
	for n := 0; n < 300; n += 20 {
		inv, _, _ := invocation(dir, "--keyring", "./ring", "--status-fd=3", "sig", "msg")
		inv.Descriptors = descriptors{3: &failing{n}}
		if res := Gpgv.Run(context.Background(), inv); res.Status == 0 {
			t.Errorf("the status lines fail after %d bytes, and the status is 0", n)
		}
	}
	// The same for the data of --output.
	caseArgs(t, dir, small(t)[2])
	inv, _, _ := invocation(dir, "--keyring", "./ring", "--enable-special-filenames", "--output=-&3", "sig")
	inv.Descriptors = descriptors{3: &failing{3}}
	if res := Gpgv.Run(context.Background(), inv); res.Status == 0 {
		t.Error("the output fails, and the status is 0")
	}
}

// TestLogFile writes the messages into a file twice.
func TestLogFile(t *testing.T) {
	dir := t.TempDir()
	caseArgs(t, dir, small(t)[0])
	for range 2 {
		inv, _, errs := invocation(dir, "--keyring", "./ring", "--log-file", "log", "sig", "msg")
		if res := Gpgv.Run(context.Background(), inv); res.Status != 0 || errs.Len() != 0 {
			t.Fatalf("status %d, %q", res.Status, errs)
		}
	}
	b, err := os.ReadFile(filepath.Join(dir, "log"))
	if err != nil {
		t.Fatal(err)
	}
	line := regexp.MustCompile(`(?m)^\d{4}-\d\d-\d\d \d\d:\d\d:\d\d gpgv\[\d+\] Good signature from "Small `)
	if n := len(line.FindAll(b, -1)); n != 2 {
		t.Errorf("the log file has %d lines with the answer:\n%s", n, b)
	}
}

// TestNested puts a signed message into more and more compressed packets.
// hail reads a few of them, and none after its limit.
func TestNested(t *testing.T) {
	c := small(t)[2]
	dir := t.TempDir()
	for depth := 1; depth <= maxDepth+3; depth++ {
		var b bytes.Buffer
		b.WriteByte(1)
		w, err := flate.NewWriter(&b, flate.BestCompression)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(c.Sig); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		c.Sig = pgptest.Packet(8, b.Bytes())
		a := check(t, dir, c)
		if ok := depth <= maxDepth; trusts(a) != ok {
			t.Errorf("%d packets inside each other: %+v", depth, a)
		}
	}
}

// TestManySignatures gives gpgv more signatures than it checks, and a keyring
// with more signatures than it reads.
func TestManySignatures(t *testing.T) {
	c := small(t)[0]
	dir := t.TempDir()
	d := c
	d.Sig = bytes.Repeat(c.Sig, maxSignatures+1)
	if a := check(t, dir, d); trusts(a) {
		t.Errorf("too many signatures: status %d", a.status)
	}
	k := pgptest.NewKey("small", pgptest.T0)
	user := k.User("Small <small@example.test>", pgptest.Sig{Type: 0x13, Created: pgptest.T0})
	d = c
	d.Ring = append(bytes.Clone(c.Ring), bytes.Repeat(user, 20000)...)
	if a := check(t, dir, d); trusts(a) {
		t.Errorf("a keyring with too many parts: status %d", a.status)
	}
}

// TestCancel ends a run that reads an endless standard input.
func TestCancel(t *testing.T) {
	dir := t.TempDir()
	caseArgs(t, dir, small(t)[0])
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	inv, _, _ := invocation(dir, "--keyring", "./ring", "sig", "-")
	in := &zeros{cancel: cancel}
	inv.Stdin = in
	if res := Gpgv.Run(ctx, inv); res.Status == 0 {
		t.Error("a run that was stopped has the status 0")
	}
	if in.reads > 20 {
		t.Errorf("the run read %d times", in.reads)
	}
}

// zeros is an input of zero bytes. It stops the run at the tenth read, and
// ends after 1,000 reads in any case.
type zeros struct {
	cancel context.CancelFunc
	reads  int
}

// Read fills p.
func (z *zeros) Read(p []byte) (int, error) {
	switch z.reads++; {
	case z.reads == 10:
		z.cancel()
	case z.reads > 1000:
		return 0, io.EOF
	}
	clear(p)
	return len(p), nil
}

// TestTerminal checks that no control character of a file reaches the
// output (D82).
func TestTerminal(t *testing.T) {
	bad := "\x1b]0;x\x07\x9b\u202e\r\x00"
	k := pgptest.NewKey("bad", pgptest.T0)
	s := pgptest.Sig{Created: pgptest.T0 + 1, Hashed: []pgptest.Sub{
		{Type: 28, Data: []byte(bad)}, {Type: 26, Data: []byte(bad)},
		{Type: 20, Data: append([]byte{0x80, 0, 0, 0, 0, 3, 0, byte(len(bad))}, "a@b"+bad...)},
	}}
	ring := k.Block(bad, 3)
	lit := pgptest.Literal('b', bad, 0, pgptest.Text)
	sig := k.Sign(s, pgptest.Text)
	cases := []pgptest.Case{
		{Ring: ring, Sig: sig, Msg: pgptest.Text},
		{Ring: ring, Sig: sig, Msg: []byte("x")},
		{Ring: ring, Sig: bytes.Join([][]byte{k.OnePass(0, crypto.SHA512, 1), lit, sig}, nil)},
		{Ring: ring, Sig: []byte("-----BEGIN PGP SIGNATURE-----\n" + bad + "\n\n")},
		{Ring: ring, Sig: []byte("-----BEGIN PGP SIGNATURE-----\nComment: " + bad + "\n\nAAAA\n-----END PGP SIGNATURE-----\n")},
		{Ring: ring, Sig: []byte("-----BEGIN PGP SIGNED MESSAGE-----\n\n-" + bad + "\n")},
	}
	for i, c := range cases {
		dir := t.TempDir()
		args := append([]string{"--verbose", "--weak-digest", "SHA1"}, caseArgs(t, dir, c)...)
		a := runHail(t, dir, nil, args...)
		for _, x := range a.out + a.err {
			if x < ' ' && x != '\n' || x >= 0x7f {
				t.Errorf("case %d: the output holds %q:\n%q\n%q", i, x, a.out, a.err)
				break
			}
		}
	}
	for _, args := range [][]string{{"--" + bad}, {"-" + bad}, {"--weak-digest", bad}, {"--keyring", bad, "x" + bad}, {"--homedir", "/" + bad, "x"}} {
		if a := runHail(t, t.TempDir(), nil, args...); strings.ContainsAny(a.out+a.err, "\x1b\x07\x9b\r\x00") {
			t.Errorf("the output for the arguments %q holds a control character: %q", args, a.err)
		}
	}
}
