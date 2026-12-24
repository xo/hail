package sshkeygen

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/proc"
	"github.com/xo/hail/vfs"
)

// TestMain lets the binary of the tests be the starter of the runs of the
// reference.
func TestMain(m *testing.M) {
	proc.RunStarter(os.Args)
	os.Exit(m.Run())
}

// TestGolden runs the cases of ssh-keygen and compares the answers with
// OpenSSH.
func TestGolden(t *testing.T) {
	applettest.Golden(t, SshKeygen)
}

// testUsers is a database of users where the user of the process has the
// home directory home, so that no test finds the real one.
type testUsers struct {
	applet.Users
	home string
}

func (u testUsers) LookupUser(string, int, bool) (applet.User, error) {
	return applet.User{Name: "tester", Home: u.home}, nil
}

// runApplet runs the applet with args in the folder dir of the system, and
// returns its output and its status.
func runApplet(t testing.TB, dir, stdin string, args ...string) (string, string, int) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	inv := &applet.Invocation{
		Args: append([]string{"ssh-keygen"}, args...), Stdin: strings.NewReader(stdin), Stdout: &stdout, Stderr: &stderr,
		FS: vfs.OS(), Dir: dir, Env: applet.Environ{"HOME=" + dir, "TZ=UTC", "USER=tester"}, Umask: 0o22,
		Host: applet.SystemHost(), Applet: "ssh-keygen", Direct: true,
	}
	inv.Host.Users = testUsers{Users: inv.Host.Users, home: dir}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	res := SshKeygen.Run(ctx, inv)
	return stdout.String(), stderr.String(), res.Status
}

// ok runs the applet, which must end with the status 0.
func ok(t *testing.T, dir, stdin string, args ...string) string {
	t.Helper()
	out, errOut, st := runApplet(t, dir, stdin, args...)
	if st != 0 {
		t.Fatalf("ssh-keygen %q = %d: %s%s", args, st, out, errOut)
	}
	return out
}

// reference runs the ssh-keygen of the system, which must end with the
// status 0. args holds the path of each file, because the reference runs
// in the folder of the tests.
func reference(t *testing.T, stdin string, args ...string) string {
	t.Helper()
	out, errOut, st := applettest.Reference(t, []byte(stdin), append([]string{"ssh-keygen"}, args...)...)
	if st != 0 && runtime.GOOS == "netbsd" {
		t.Skipf("the ssh-keygen of NetBSD 11.1 fails, also with keys of its own: %s", errOut)
	}
	if st != 0 {
		t.Fatalf("the reference ssh-keygen %q = %d: %s%s", args, st, out, errOut)
	}
	return string(out)
}

// TestGenerate makes a key of each type and format, and compares what the
// applet and the reference read from it.
func TestGenerate(t *testing.T) {
	for _, tt := range []struct {
		name string
		args []string
	}{
		{"ed25519", []string{"-t", "ed25519"}},
		{"ecdsa", []string{"-t", "ecdsa"}},
		{"ecdsa521", []string{"-t", "ecdsa", "-b", "521"}},
		{"rsa", []string{"-t", "rsa", "-b", "2048"}},
		{"rsa pem", []string{"-t", "rsa", "-b", "2048", "-m", "PEM"}},
		{"ecdsa pkcs8", []string{"-t", "ecdsa", "-m", "PKCS8"}},
	} {
		for _, pass := range []string{"", "a secret"} {
			t.Run(tt.name+"/"+pass, func(t *testing.T) {
				dir := t.TempDir()
				p := filepath.Join(dir, "key")
				out := ok(t, dir, "", append(tt.args, "-N", pass, "-C", "a comment", "-f", p)...)
				if !strings.Contains(out, "Your identification has been saved in "+p) || pass != "" && strings.Contains(out, pass) {
					t.Errorf("output = %q", out)
				}
				if fi, err := os.Stat(p); err != nil || runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
					t.Errorf("mode = %v, %v", fi.Mode(), err)
				}
				pub, err := os.ReadFile(p + ".pub")
				if err != nil {
					t.Fatal(err)
				}
				got := ok(t, dir, "", "-y", "-P", pass, "-f", p)
				want := reference(t, "", "-y", "-P", pass, "-f", p)
				if got != want || !strings.HasPrefix(string(pub), strings.TrimSpace(got)) {
					t.Errorf("public key:\n%s\nreference:\n%s\nfile:\n%s", got, want, pub)
				}
				if a, b := ok(t, dir, "", "-lv", "-f", p+".pub"), reference(t, "", "-lv", "-f", p+".pub"); a != b {
					t.Errorf("fingerprint:\n%s\nreference:\n%s", a, b)
				}
			})
		}
	}
}

// TestDefaultFile answers the question for the name of the file with an
// empty line, which takes the default in the home directory.
func TestDefaultFile(t *testing.T) {
	dir := t.TempDir()
	if runtime.GOOS == "windows" {
		t.Skip("the home directory has a drive letter")
	}
	out := ok(t, dir, "\n", "-N", "", "-C", "c")
	p := filepath.Join(dir, ".ssh", "id_ed25519")
	if !strings.Contains(out, "Enter file in which to save the key ("+p+"): ") {
		t.Errorf("output = %q", out)
	}
	if fi, err := os.Stat(filepath.Dir(p)); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("folder = %v, %v", fi, err)
	}
	if _, err := os.Stat(p); err != nil {
		t.Error(err)
	}
	if out := ok(t, dir, "\n", "-l"); !strings.Contains(out, " c (ED25519)") {
		t.Errorf("fingerprint = %q", out)
	}
}

// TestPassphrase changes the passphrase and the comment of a key.
func TestPassphrase(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "key")
	reference(t, "", "-q", "-t", "ed25519", "-N", "first", "-C", "old", "-f", p)
	want := ok(t, dir, "", "-y", "-P", "first", "-f", p)
	ok(t, dir, "", "-p", "-P", "first", "-N", "second", "-f", p)
	if got := reference(t, "", "-y", "-P", "second", "-f", p); got != want {
		t.Errorf("key = %q, want %q", got, want)
	}
	if _, errOut, st := runApplet(t, dir, "", "-y", "-P", "first", "-f", p); st == 0 || strings.Contains(errOut, "first") {
		t.Errorf("the old passphrase = %d, %q", st, errOut)
	}
	ok(t, dir, "", "-c", "-C", "new", "-P", "second", "-f", p)
	if got := reference(t, "", "-y", "-P", "second", "-f", p); !strings.HasSuffix(got, " new\n") {
		t.Errorf("comment = %q", got)
	}
	ok(t, dir, "", "-p", "-P", "second", "-N", "", "-f", p)
	reference(t, "", "-y", "-P", "", "-f", p)
	if fi, err := os.Stat(p); err != nil || runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, %v", fi, err)
	}
}

// TestOverwrite asks before it writes on a file, and keeps it on "n".
func TestOverwrite(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "key")
	ok(t, dir, "", "-q", "-N", "", "-f", p)
	old, _ := os.ReadFile(p)
	if _, _, st := runApplet(t, dir, "n\n", "-N", "", "-f", p); st != 1 {
		t.Errorf("status = %d, want 1", st)
	}
	if now, _ := os.ReadFile(p); !bytes.Equal(old, now) {
		t.Error("the file changed")
	}
	if err := os.Chmod(p, 0o644); err != nil {
		t.Fatal(err)
	}
	ok(t, dir, "y\n", "-N", "", "-f", p)
	now, _ := os.ReadFile(p)
	if bytes.Equal(old, now) {
		t.Error("the file did not change")
	}
	if fi, err := os.Stat(p); err != nil || runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, %v", fi, err)
	}
}

// TestCertificate signs a certificate with the applet and lets the
// reference print it, and the other way.
func TestCertificate(t *testing.T) {
	dir := t.TempDir()
	ca, user := filepath.Join(dir, "ca"), filepath.Join(dir, "user")
	ok(t, dir, "", "-q", "-t", "ecdsa", "-N", "", "-C", "ca", "-f", ca)
	ok(t, dir, "", "-q", "-t", "ed25519", "-N", "", "-C", "user", "-f", user)
	args := [][]string{
		{"-s", ca, "-I", "an id", "-n", "alice,bob", "-V", "20200101:20300101", "-z", "7", user + ".pub"},
		{"-s", ca, "-I", "x", "-O", "clear", "-O", "force-command=/bin/true", "-O", "source-address=10.0.0.0/8", "-O", "permit-pty", "-V", "always:forever", user + ".pub"},
		{"-h", "-s", ca, "-I", "host", "-n", "h.example", "-V", "20200101:forever", user + ".pub"},
	}
	cert := user + "-cert.pub"
	for _, a := range args {
		ok(t, dir, "", a...)
		mine, theirs := ok(t, dir, "", "-L", "-f", cert), reference(t, "", "-L", "-f", cert)
		reference(t, "", a...)
		back := ok(t, dir, "", "-L", "-f", cert)
		// The reference prints the times in the zone of the host.
		zone := func(s string) string {
			var out []string
			for l := range strings.Lines(s) {
				if !strings.Contains(l, "Valid: ") {
					out = append(out, l)
				}
			}
			return strings.Join(out, "")
		}
		if zone(mine) != zone(theirs) || zone(mine) != zone(back) {
			t.Errorf("certificate of %q:\n%s\nreference:\n%s\nof the reference:\n%s", a, mine, theirs, back)
		}
	}
}

// TestSignature signs a file with one program and checks it with the
// other.
func TestSignature(t *testing.T) {
	dir := t.TempDir()
	for _, kind := range []string{"ed25519", "ecdsa", "rsa"} {
		p, msg := filepath.Join(dir, kind), filepath.Join(dir, kind+".msg")
		ok(t, dir, "", "-q", "-t", kind, "-N", "", "-C", "c", "-f", p)
		pub, _ := os.ReadFile(p + ".pub")
		signers := filepath.Join(dir, "signers")
		if err := os.WriteFile(signers, []byte("a@example "+string(pub)), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(msg, []byte("a message\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		verify := []string{"-Y", "verify", "-f", signers, "-I", "a@example", "-n", "file", "-s", msg + ".sig"}
		ok(t, dir, "", "-q", "-Y", "sign", "-n", "file", "-f", p, msg)
		if a, b := ok(t, dir, "a message\n", verify...), reference(t, "a message\n", verify...); a != b {
			t.Errorf("verify = %q, reference %q", a, b)
		}
		if err := os.Remove(msg + ".sig"); err != nil {
			t.Fatal(err)
		}
		reference(t, "", "-q", "-Y", "sign", "-n", "file", "-f", p, msg)
		ok(t, dir, "a message\n", verify...)
		if _, _, st := runApplet(t, dir, "another\n", verify...); st == 0 {
			t.Error("a changed message has a good signature")
		}
	}
}

// TestHashHosts hashes a known_hosts, and finds and removes the hosts with
// both programs.
func TestHashHosts(t *testing.T) {
	dir := t.TempDir()
	key := filepath.Join(dir, "key")
	ok(t, dir, "", "-q", "-N", "", "-C", "", "-f", key)
	pub, _ := os.ReadFile(key + ".pub")
	known := filepath.Join(dir, "known")
	text := "a.example,10.0.0.1 " + string(pub) + "[b.example]:2222 " + string(pub)
	if err := os.WriteFile(known, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	ok(t, dir, "", "-H", "-f", known)
	if b, _ := os.ReadFile(known); strings.Contains(string(b), "example") || strings.Count(string(b), "|1|") != 3 {
		t.Errorf("hashed = %s", b)
	}
	for _, h := range []string{"a.example", "10.0.0.1", "[b.example]:2222"} {
		if a, b := ok(t, dir, "", "-F", h, "-f", known), reference(t, "", "-F", h, "-f", known); a != b {
			t.Errorf("find %s = %q, reference %q", h, a, b)
		}
	}
	ok(t, dir, "", "-R", "a.example", "-f", known)
	if _, _, st := runApplet(t, dir, "", "-F", "a.example", "-f", known); st != 1 {
		t.Errorf("status = %d, want 1", st)
	}
	reference(t, "", "-F", "10.0.0.1", "-f", known)
}

// TestExport checks what holds the name of the user.
func TestExport(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "key")
	ok(t, dir, "", "-q", "-N", "", "-f", p)
	rfc := ok(t, dir, "", "-e", "-f", p+".pub")
	if !strings.Contains(rfc, "converted by tester@") {
		t.Errorf("export = %s", rfc)
	}
	if err := os.WriteFile(p+".rfc", []byte(rfc), 0o644); err != nil {
		t.Fatal(err)
	}
	if a, b := reference(t, "", "-i", "-f", p+".rfc"), ok(t, dir, "", "-y", "-f", p); !strings.HasPrefix(b, strings.TrimSpace(a)) {
		t.Errorf("import = %q, key %q", a, b)
	}
}

// TestSecrets checks that no message holds a passphrase, and that a flag
// that the applet does not have changes nothing.
func TestSecrets(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "key")
	ok(t, dir, "", "-q", "-N", "hunter22", "-f", p)
	for _, a := range [][]string{
		{"-y", "-P", "hunter23", "-f", p}, {"-p", "-P", "hunter23", "-N", "hunter24", "-f", p},
		{"-vvv", "-y", "-P", "hunter22", "-f", p}, {"-Y", "sign", "-n", "x", "-P", "hunter23", "-f", p},
	} {
		out, errOut, _ := runApplet(t, dir, "", a...)
		if strings.Contains(out+errOut, "hunter2") {
			t.Errorf("%q writes a passphrase: %s%s", a, out, errOut)
		}
	}
	q := filepath.Join(dir, "other")
	for _, a := range [][]string{
		{"-K", "-f", q}, {"-t", "ed25519-sk", "-N", "", "-f", q}, {"-k", "-f", q}, {"-Q", "-f", q},
		{"-M", "generate", "-f", q}, {"-D", "lib.so", "-f", q},
	} {
		if _, errOut, st := runApplet(t, dir, "", a...); st == 0 || errOut == "" {
			t.Errorf("%q = %d, %q", a, st, errOut)
		}
	}
	if _, err := os.Lstat(q); err == nil {
		t.Error("a flag that is not supported made a file")
	}
}

// TestHelp checks --help and --version.
func TestHelp(t *testing.T) {
	if out := ok(t, "/", "", "--help"); !strings.HasPrefix(out, "Usage: ssh-keygen") {
		t.Errorf("--help = %q", out)
	}
	if out := ok(t, "/", "", "--version"); !strings.HasPrefix(out, "OpenSSH_10.6p2\n") {
		t.Errorf("--version = %q", out)
	}
}

// FuzzRun runs the modes that read files on random files and flags, on a
// file system in memory.
func FuzzRun(f *testing.F) {
	key := "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAc2ntbQuRh1ZA5sgXopvM89cxtDT4WDnXHXtUyKhRMz c\n"
	for _, args := range []string{
		"-l -f k", "-lv -E md5 -f k", "-y -P x -f k", "-F a.example -f k", "-R a -f k", "-H -f k", "-L -f k",
		"-i -f k", "-i -m PKCS8 -f k", "-e -m PEM -f k", "-Y find-principals -s k -f k", "-Y check-novalidate -n x -s k",
		"-Y verify -n x -I a -s k -f k", "-r h -f k", "-B -f k",
	} {
		f.Add(args, key, "in")
	}
	f.Add("-F a.example -f k", "a.example "+key+"@revoked * "+key, "")
	f.Fuzz(func(t *testing.T, args, file, stdin string) {
		argv := strings.Fields(args)
		for i, a := range argv {
			// A new key and many rounds of the passphrase take long.
			if strings.HasPrefix(a, "-") && strings.ContainsAny(a, "aAtbZzs") || i > 12 {
				return
			}
		}
		c := &applettest.Case{
			Name: "fuzz", Args: append([]string{"ssh-keygen"}, argv...), Stdin: stdin, Env: []string{"HOME=/w"},
			Files: []applettest.File{{Path: "k", Data: file, Mode: "600"}},
		}
		if _, err := applettest.Run(SshKeygen, c); err != nil {
			t.Error(err)
		}
	})
}
