package sshagent

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/internal/sshkey"
	"github.com/xo/hail/applets/sshadd"
	"github.com/xo/hail/proc"
	"github.com/xo/hail/vfs"
)

// TestMain lets the binary of the tests be the starter of the runs of the
// reference, and the program ssh-agent, which starts itself again.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "--applet=ssh-agent" {
		applet.MainArgs(SshAgent, append([]string{"ssh-agent"}, os.Args[2:]...), false)
	}
	proc.RunStarter(os.Args)
	os.Exit(m.Run())
}

// TestGolden runs the cases of ssh-agent and compares the answers with
// OpenSSH.
func TestGolden(t *testing.T) {
	applettest.Golden(t, SshAgent)
}

// clock is a clock that stands still until a test moves it. A sleep ends at
// once and moves it.
type clock struct {
	mu    sync.Mutex
	now   time.Time
	slept time.Duration
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) Sleep(ctx context.Context, d time.Duration) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now, c.slept = c.now.Add(d), c.slept+d
	return ctx.Err()
}

// asker is a runner that answers the questions of the agent.
type asker struct {
	status int
	argv   []string
	env    applet.Environ
}

func (a *asker) Run(_ context.Context, inv *applet.Invocation, argv []string) (applet.Result, error) {
	a.argv, a.env = argv, inv.Env
	return applet.Exit(a.status), nil
}

// newServer returns a server with a clock and an asker of the test.
func newServer() (*server, *clock, *asker) {
	c, a := &clock{now: time.Unix(1e9, 0)}, &asker{}
	inv := &applet.Invocation{
		Args: []string{"ssh-agent"}, Stderr: &bytes.Buffer{}, FS: vfs.OS(), Dir: "/",
		Env: applet.Environ{"SSH_ASKPASS=/askpass", "DISPLAY=none"}, Host: applet.Host{Clock: c}, Runner: a,
	}
	return &server{inv: inv, log: &sshkey.Log{W: inv.Stderr}, hash: sshkey.SHA256}, c, a
}

// connect returns a client of x/crypto of the server s.
func connect(t *testing.T, s *server) agent.ExtendedAgent {
	t.Helper()
	a, b := net.Pipe()
	done := make(chan error, 1)
	go func() { done <- s.talk(context.Background(), b) }()
	t.Cleanup(func() {
		_ = a.Close()
		<-done
	})
	return agent.NewClient(a)
}

// testKeys returns a private key of each type.
func testKeys(t *testing.T) []any {
	t.Helper()
	_, ed, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ec, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	r, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return []any{&ed, ec, r}
}

// count returns the number of keys that the client c sees.
func count(t *testing.T, c agent.Agent) int {
	t.Helper()
	keys, err := c.List()
	if err != nil {
		t.Fatal(err)
	}
	return len(keys)
}

// TestKeys adds, lists, uses and removes keys with the client of x/crypto,
// which hail did not write.
func TestKeys(t *testing.T) {
	s, _, _ := newServer()
	c := connect(t, s)
	for i, k := range testKeys(t) {
		if err := c.Add(agent.AddedKey{PrivateKey: k, Comment: fmt.Sprintf("key %d", i)}); err != nil {
			t.Fatalf("add %T: %v", k, err)
		}
		if err := c.Add(agent.AddedKey{PrivateKey: k, Comment: fmt.Sprintf("again %d", i)}); err != nil {
			t.Fatalf("add %T again: %v", k, err)
		}
	}
	keys, err := c.List()
	if err != nil || len(keys) != 3 {
		t.Fatalf("list = %v, %v", keys, err)
	}
	data := []byte("some data")
	for i, k := range keys {
		if k.Comment != fmt.Sprintf("again %d", i) {
			t.Errorf("comment = %q", k.Comment)
		}
		pub, err := ssh.ParsePublicKey(k.Blob)
		if err != nil {
			t.Fatal(err)
		}
		for flags, format := range map[agent.SignatureFlags]string{
			0: ssh.KeyAlgoRSA, agent.SignatureFlagRsaSha256: ssh.KeyAlgoRSASHA256, agent.SignatureFlagRsaSha512: ssh.KeyAlgoRSASHA512,
		} {
			sig, err := c.SignWithFlags(k, data, flags)
			if err != nil {
				t.Fatalf("sign with %s: %v", k.Format, err)
			}
			if k.Format == ssh.KeyAlgoRSA && sig.Format != format {
				t.Errorf("flags %d give %s", flags, sig.Format)
			}
			if err := pub.Verify(data, sig); err != nil {
				t.Errorf("verify %s: %v", k.Format, err)
			}
		}
	}
	if err := c.Remove(keys[1]); err != nil {
		t.Error(err)
	}
	if err := c.Remove(keys[1]); err == nil {
		t.Error("the agent removes a key twice")
	}
	if _, err := c.Sign(keys[1], data); err == nil {
		t.Error("the agent signs with a key that is gone")
	}
	if n := count(t, c); n != 2 {
		t.Errorf("%d keys, want 2", n)
	}
	if err := c.RemoveAll(); err != nil || count(t, c) != 0 {
		t.Errorf("remove all: %v", err)
	}
}

// TestCertificate adds a key with its certificate, which is a key of its
// own.
func TestCertificate(t *testing.T) {
	s, _, _ := newServer()
	c := connect(t, s)
	for _, k := range testKeys(t) {
		signer, err := ssh.NewSignerFromKey(k)
		if err != nil {
			t.Fatal(err)
		}
		cert := &ssh.Certificate{Key: signer.PublicKey(), CertType: ssh.UserCert, ValidPrincipals: []string{"me"}, ValidBefore: ssh.CertTimeInfinity}
		if err := cert.SignCert(rand.Reader, signer); err != nil {
			t.Fatal(err)
		}
		if err := c.Add(agent.AddedKey{PrivateKey: k, Certificate: cert}); err != nil {
			t.Fatalf("add a certificate of %T: %v", k, err)
		}
		sig, err := c.SignWithFlags(cert, []byte("x"), agent.SignatureFlagRsaSha512)
		if err != nil {
			t.Fatal(err)
		}
		if err := signer.PublicKey().Verify([]byte("x"), sig); err != nil {
			t.Error(err)
		}
		if _, err := c.Sign(signer.PublicKey(), nil); err == nil {
			t.Error("the agent signs with the key of a certificate that came alone")
		}
	}
}

// TestLifetime drops a key at the end of its lifetime, and not before.
func TestLifetime(t *testing.T) {
	s, now, _ := newServer()
	c := connect(t, s)
	keys := testKeys(t)
	if err := c.Add(agent.AddedKey{PrivateKey: keys[0], LifetimeSecs: 60}); err != nil {
		t.Fatal(err)
	}
	s.lifetime = time.Hour
	if err := c.Add(agent.AddedKey{PrivateKey: keys[1]}); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		wait time.Duration
		want int
	}{{59 * time.Second, 2}, {time.Second, 1}, {59 * time.Minute, 0}} {
		_ = now.Sleep(t.Context(), tt.wait)
		if n := count(t, c); n != tt.want {
			t.Errorf("after %v more: %d keys, want %d", tt.wait, n, tt.want)
		}
	}
}

// TestConfirm asks the user before each use of a key.
func TestConfirm(t *testing.T) {
	s, _, ask := newServer()
	c := connect(t, s)
	if err := c.Add(agent.AddedKey{PrivateKey: testKeys(t)[0], Comment: "mine", ConfirmBeforeUse: true}); err != nil {
		t.Fatal(err)
	}
	keys, err := c.List()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Sign(keys[0], []byte("x")); err != nil {
		t.Errorf("the user said yes: %v", err)
	}
	if len(ask.argv) != 2 || ask.argv[0] != "/askpass" || !strings.HasPrefix(ask.argv[1], "Allow use of key mine?\nKey fingerprint SHA256:") ||
		ask.env.Get("SSH_ASKPASS_PROMPT") != "confirm" {
		t.Errorf("question = %q", ask.argv)
	}
	ask.status = 1
	if _, err := c.Sign(keys[0], []byte("x")); err == nil {
		t.Error("the user said no, and the agent signs")
	}
	s.inv.Runner = nil
	if _, err := c.Sign(keys[0], []byte("x")); err == nil {
		t.Error("nobody answered, and the agent signs")
	}
}

// TestLock hides the keys while the agent is locked, and makes each wrong
// password slower.
func TestLock(t *testing.T) {
	s, now, _ := newServer()
	c := connect(t, s)
	key := testKeys(t)[0]
	if err := c.Add(agent.AddedKey{PrivateKey: key}); err != nil {
		t.Fatal(err)
	}
	keys, _ := c.List()
	if err := c.Lock(nil); err == nil {
		t.Error("an empty password locks the agent")
	}
	if err := c.Unlock([]byte("pw")); err == nil {
		t.Error("an agent that is not locked unlocks")
	}
	if err := c.Lock([]byte("pw")); err != nil {
		t.Fatal(err)
	}
	if n := count(t, c); n != 0 {
		t.Errorf("a locked agent shows %d keys", n)
	}
	if _, err := c.Sign(keys[0], nil); err == nil {
		t.Error("a locked agent signs")
	}
	for _, f := range []func() error{
		func() error { return c.Lock([]byte("other")) },
		func() error { return c.Add(agent.AddedKey{PrivateKey: key}) },
		func() error { return c.Remove(keys[0]) },
		c.RemoveAll,
		func() error { _, err := c.Extension("query", nil); return err },
	} {
		if f() == nil {
			t.Error("a locked agent does what a client asks")
		}
	}
	for i := range 3 {
		if err := c.Unlock(fmt.Appendf(nil, "wrong %d", i)); err == nil {
			t.Error("a wrong password unlocks the agent")
		}
	}
	if now.slept != 600*time.Millisecond {
		t.Errorf("three wrong passwords took %v, want 0.6 s", now.slept)
	}
	if err := c.Unlock([]byte("pw")); err != nil || count(t, c) != 1 {
		t.Errorf("unlock: %v", err)
	}
	if text := s.inv.Stderr.(*bytes.Buffer).String(); strings.Contains(text, "pw") || strings.Contains(text, "wrong") {
		t.Errorf("a message has a password: %s", text)
	}
}

// TestDamagedLock ends the agent, because the user wanted it locked.
func TestDamagedLock(t *testing.T) {
	s, _, _ := newServer()
	if _, err := s.answer(t.Context(), &client{}, []byte{sshkey.AgentLock, 0, 0, 0, 9, 'x'}); !errors.Is(err, errProtocol) {
		t.Errorf("error = %v", err)
	}
}

// TestConstraints refuses a constraint that the agent does not know, and
// one that comes twice.
func TestConstraints(t *testing.T) {
	s, _, _ := newServer()
	c := connect(t, s)
	key := testKeys(t)[0]
	if err := c.Add(agent.AddedKey{PrivateKey: key, ConstraintExtensions: []agent.ConstraintExtension{
		{ExtensionName: "restrict-destination-v00@openssh.com", ExtensionDetails: []byte{0, 0, 0, 0}},
	}}); err == nil {
		t.Error("the agent takes a key with a constraint that it does not have")
	}
	k, err := sshkey.Generate(sshkey.KindED25519, 0)
	if err != nil {
		t.Fatal(err)
	}
	a, b := net.Pipe()
	go func() { _ = s.talk(context.Background(), b) }()
	defer func() { _ = a.Close() }()
	mine := &sshkey.Agent{Conn: a}
	if err := mine.Add(k, nil, sshkey.Constraints{Lifetime: 5, Confirm: true}); err != nil {
		t.Fatal(err)
	}
	if n := count(t, c); n != 1 {
		t.Errorf("%d keys, want 1", n)
	}
	for _, tail := range []string{"\x02\x02", "\x01\x00\x00\x00\x05\x01\x00\x00\x00\x05", "\x01\x00", "\x07", "\xff\x00\x00\x00\x01x"} {
		r := sshkey.NewReader([]byte(tail))
		if s.constrain(r, &identity{}) {
			t.Errorf("the constraints %q are good", tail)
		}
	}
}

// TestBind records the session of a server and checks its signature.
func TestBind(t *testing.T) {
	s, _, _ := newServer()
	c := connect(t, s)
	host, err := ssh.NewSignerFromKey(testKeys(t)[0])
	if err != nil {
		t.Fatal(err)
	}
	bind := func(signed, id string, forwarded byte) error {
		sig, err := host.Sign(rand.Reader, []byte(signed))
		if err != nil {
			t.Fatal(err)
		}
		b := sshkey.AppendString(nil, host.PublicKey().Marshal())
		b = sshkey.AppendString(b, id)
		b = sshkey.AppendString(b, ssh.Marshal(sig))
		_, err = c.Extension(extBind, append(b, forwarded))
		return err
	}
	if err := bind("one", "two", 0); err == nil {
		t.Error("the signature is of another session")
	}
	long := strings.Repeat("x", maxSession+1)
	if err := bind(long, long, 0); err == nil {
		t.Error("the ID of the session is too long")
	}
	for i := range maxSessions - 1 {
		if err := bind(fmt.Sprint(i), fmt.Sprint(i), 1); err != nil {
			t.Fatal(err)
		}
	}
	if err := bind("0", "0", 1); err != nil {
		t.Errorf("the same session again: %v", err)
	}
	if err := bind("last", "last", 0); err != nil {
		t.Errorf("the last session: %v", err)
	}
	if err := bind("more", "more", 1); err == nil {
		t.Error("a session after one for authentication")
	}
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

// lockedBuffer is a buffer that two tasks use at once.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// host is a folder of the test that is the home directory, and the
// environment of the programs in it. The environment never holds the agent
// of the user.
type host struct {
	dir string
	env applet.Environ
}

// newHost returns a host with a short path, as a socket needs.
func newHost(t *testing.T) *host {
	t.Helper()
	dir, err := os.MkdirTemp("", "hail-agent")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return &host{dir: dir, env: applet.Environ{"LC_ALL=C", "HOME=" + dir, "PATH=" + os.Getenv("PATH"), "SSH_ASKPASS=/none", "SHELL=/bin/sh"}}
}

// invocation returns an invocation of args on the host.
func (h *host) invocation(t testing.TB, stdin string, args []string) (*applet.Invocation, *lockedBuffer, *lockedBuffer) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	out, errOut := &lockedBuffer{}, &lockedBuffer{}
	inv := &applet.Invocation{
		Args: args, Stdin: strings.NewReader(stdin), Stdout: out, Stderr: errOut, FS: vfs.OS(), Dir: h.dir, Env: h.env,
		Umask: 0o22, Host: applet.SystemHost(), Runner: &applet.ProcessRunner{Umask: 0o22, Starter: self},
		Applet: args[0], Direct: true,
	}
	inv.Host.Users = testUsers{Users: inv.Host.Users, home: h.dir}
	inv.Host.Terms = nil
	return inv, out, errOut
}

// run runs args with the applet cmd, or with the program on PATH when cmd
// is nil.
func (h *host) run(t testing.TB, cmd *applet.Command, stdin string, args ...string) (string, string, int) {
	t.Helper()
	inv, out, errOut := h.invocation(t, stdin, args)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if cmd != nil {
		res := cmd.Run(ctx, inv)
		return out.String(), errOut.String(), res.Status
	}
	res, err := inv.Runner.Run(ctx, inv, args)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, errors.ErrUnsupported) {
		t.Skipf("%s does not start: %v", args[0], err)
	}
	if err != nil {
		t.Fatal(err)
	}
	return out.String(), errOut.String(), res.Status
}

// start runs an agent in the foreground at a socket of the host, as run
// runs it, and returns the path of the socket.
func (h *host) start(t *testing.T, cmd *applet.Command, args ...string) string {
	t.Helper()
	d, err := os.MkdirTemp(h.dir, "s")
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(d, "sock")
	inv, out, errOut := h.invocation(t, "", append([]string{"ssh-agent", "-D", "-a", p}, args...))
	if _, err := inv.LookPath("ssh-agent"); cmd == nil && err != nil {
		t.Skip("ssh-agent is not on PATH")
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		if cmd != nil {
			cmd.Run(ctx, inv)
			return
		}
		_, _ = inv.Runner.Run(ctx, inv, inv.Args)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
		if _, err := os.Lstat(p); cmd != nil && err == nil {
			t.Error("the agent left its socket")
		}
	})
	for range 500 {
		if strings.Contains(out.String(), "echo Agent pid") {
			return p
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("the agent does not start: %s%s", out, errOut)
	return ""
}

// TestInterop runs ssh-add of hail and of OpenSSH against the agents of
// both, and compares all output with that of OpenSSH alone.
func TestInterop(t *testing.T) {
	if runtime.GOOS == "windows" || runtime.GOOS == "js" {
		t.Skip("OpenSSH of this system has no sockets of Unix")
	}
	if _, err := exec.LookPath("setsid"); err != nil {
		t.Skip("without setsid, the ssh-add of OpenSSH asks the terminal")
	}
	h := newHost(t)
	keygen := func(args ...string) {
		if out, errOut, st := h.run(t, nil, "", append([]string{"ssh-keygen", "-q"}, args...)...); st != 0 {
			t.Fatalf("ssh-keygen %q = %d: %s%s", args, st, out, errOut)
		}
	}
	for _, k := range []string{"ed25519", "ecdsa", "rsa"} {
		keygen("-t", k, "-N", "", "-C", k+" key", "-f", filepath.Join(h.dir, k))
	}
	keygen("-t", "ed25519", "-N", "secret", "-C", "locked", "-f", filepath.Join(h.dir, "enc"))
	keygen("-s", filepath.Join(h.dir, "ecdsa"), "-I", "an id", "-n", "me", filepath.Join(h.dir, "rsa.pub"))
	if err := os.WriteFile(filepath.Join(h.dir, "open"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	steps := []struct {
		stdin string
		args  []string
	}{
		{"", []string{"-l"}},
		{"", []string{"ed25519", "ecdsa", "rsa"}},
		{"", []string{"-l"}},
		{"", []string{"-L"}},
		{"", []string{"-lE", "md5"}},
		{"", []string{"-T", "ed25519.pub", "ecdsa.pub", "rsa.pub", "rsa-cert.pub"}},
		{"", []string{"-T", "enc.pub"}},
		{"", []string{"-q", "-t", "1h", "ed25519"}},
		{"", []string{"-t", "1h30m", "ed25519"}},
		{"", []string{"-c", "ecdsa"}},
		{"", []string{"-T", "ecdsa.pub"}},
		{"wrong\nsecret\n", []string{"enc"}},
		{"", []string{"-l"}},
		{"", []string{"-Q"}},
		{"", []string{"-d", "rsa"}},
		{"", []string{"-d", "rsa"}},
		{"", []string{"-k", "rsa"}},
		{"", []string{"-l"}},
		{"", []string{"-C", "rsa"}},
		{"", []string{"none"}},
		{"", []string{"-d", "none"}},
		{"", []string{"open"}},
		{"", []string{"-T", "none"}},
		{"one\ntwo\n", []string{"-x"}},
		{"one\none\n", []string{"-x"}},
		{"", []string{"-l"}},
		{"", []string{"ed25519"}},
		{"two\n", []string{"-X"}},
		{"one\n", []string{"-X"}},
		{"", []string{"-L"}},
		{"", []string{"-qD"}},
		{"", []string{"-D"}},
		{"", []string{"-L"}},
	}
	// The addresses of the programs: nil is OpenSSH.
	pairs := []struct {
		name       string
		agent, add *applet.Command
	}{
		{"OpenSSH alone", nil, nil},
		{"ssh-add of hail", nil, sshadd.SshAdd},
		{"ssh-agent of hail", SshAgent, nil},
		{"hail alone", SshAgent, sshadd.SshAdd},
	}
	var want []string
	for _, p := range pairs {
		t.Run(p.name, func(t *testing.T) {
			g := &host{dir: h.dir, env: sshkey.SetEnv(h.env, varSocket, "")}
			g.env = sshkey.SetEnv(h.env, varSocket, g.start(t, p.agent))
			var got []string
			for _, s := range steps {
				var out, errOut string
				var st int
				if p.add == nil {
					// OpenSSH asks the terminal first. setsid takes it away.
					out, errOut, st = g.run(t, nil, s.stdin, append([]string{"setsid", "-w", "ssh-add"}, s.args...)...)
				} else {
					out, errOut, st = g.run(t, p.add, s.stdin, append([]string{"ssh-add"}, s.args...)...)
				}
				got = append(got, fmt.Sprintf("%q = %d\n%s%s", s.args, st, out, errOut))
			}
			if want == nil {
				want = got
				return
			}
			if p.add != nil && slices.ContainsFunc(want, func(s string) bool { return strings.Contains(s, "unknown option -- Q") }) {
				// The ssh-add 9.6 of Ubuntu 24.04 has no -Q, and writes
				// other messages than the release that hail follows.
				t.Skip("the ssh-add of the system is older than the one that hail follows")
			}
			for i, g := range got {
				if g != want[i] {
					t.Errorf("%s\nOpenSSH alone:\n%s", g, want[i])
				}
			}
		})
	}
}

// TestProcess runs the agent as a process that goes on in the background.
func TestProcess(t *testing.T) {
	if runtime.GOOS == "windows" || runtime.GOOS == "js" {
		t.Skip("the test sends signals")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	h := newHost(t)
	program := []string{self, "--applet=ssh-agent"}
	out, errOut, st := h.run(t, nil, "", append(program, "-s", "-t", "1h")...)
	m := regexp.MustCompile(`^SSH_AUTH_SOCK=(.*); export SSH_AUTH_SOCK;\nSSH_AGENT_PID=(\d+); export SSH_AGENT_PID;\necho Agent pid (\d+);\n$`).FindStringSubmatch(out)
	if st != 0 || m == nil || m[2] != m[3] {
		t.Fatalf("ssh-agent = %d: %s%s", st, out, errOut)
	}
	g := &host{dir: h.dir, env: sshkey.SetEnv(sshkey.SetEnv(h.env, varSocket, m[1]), varPID, m[2])}
	defer func() {
		if _, err := os.Lstat(m[1]); err == nil {
			_, _, _ = g.run(t, nil, "", append(program, "-k")...)
		}
	}()
	if dir := filepath.Dir(m[1]); dir != filepath.Join(h.dir, ".ssh", "agent") {
		t.Errorf("socket = %s", m[1])
	} else if fi, err := os.Stat(dir); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("folder = %v, %v", fi, err)
	}
	if fi, err := os.Lstat(m[1]); err != nil || fi.Mode().Perm() != 0o600 || fi.Mode()&fs.ModeSocket == 0 {
		t.Errorf("socket = %v, %v", fi, err)
	}
	key := filepath.Join(h.dir, "key")
	k, err := sshkey.Generate(sshkey.KindED25519, 0)
	if err != nil {
		t.Fatal(err)
	}
	k.Comment = "c"
	inv, _, _ := g.invocation(t, "", []string{"x"})
	if err := sshkey.SavePrivate(inv, key, k, sshkey.MarshalOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, errOut, st := g.run(t, sshadd.SshAdd, "", "ssh-add", key); st != 0 {
		t.Fatalf("ssh-add = %d, %s", st, errOut)
	}
	// SIGUSR1 drops the keys.
	if out, errOut, st := g.run(t, nil, "", "sh", "-c", "kill -USR1 $SSH_AGENT_PID"); st != 0 {
		t.Fatalf("kill = %d, %s%s", st, out, errOut)
	}
	left := ""
	for range 200 {
		if left, _, _ = g.run(t, sshadd.SshAdd, "", "ssh-add", "-l"); strings.HasPrefix(left, "The agent has no") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.HasPrefix(left, "The agent has no") {
		t.Errorf("keys after SIGUSR1: %s", left)
	}
	out, errOut, st = g.run(t, nil, "", append(program, "-k")...)
	if want := "unset SSH_AUTH_SOCK;\nunset SSH_AGENT_PID;\necho Agent pid " + m[2] + " killed;\n"; st != 0 || out != want {
		t.Errorf("-k = %d, %q, %s", st, out, errOut)
	}
	gone := false
	for range 300 {
		if _, err := os.Lstat(m[1]); errors.Is(err, fs.ErrNotExist) {
			gone = true
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !gone {
		t.Error("the agent left its socket")
	}
}

// TestCommand runs a command that finds the agent, with the number of the
// process that ran ssh-agent, and gives its status.
func TestCommand(t *testing.T) {
	if runtime.GOOS == "windows" || runtime.GOOS == "js" {
		t.Skip("the test runs sh")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	h := newHost(t)
	script := `test -S "$SSH_AUTH_SOCK" && kill -0 $SSH_AGENT_PID && test $$ = "$0" && kill $SSH_AGENT_PID && exit 7`
	out, errOut, st := h.run(t, nil, "", "sh", "-c", `exec "$1" --applet=ssh-agent sh -c "$2" $$`, "sh", self, script)
	if st != 7 {
		t.Errorf("ssh-agent COMMAND = %d, want 7: %s%s", st, out, errOut)
	}
	_, errOut, st = h.run(t, nil, "", self, "--applet=ssh-agent", "-T", "no-such-command")
	if st != 1 || errOut != "no-such-command: No such file or directory\n" {
		t.Errorf("a command that is not there = %d, %q", st, errOut)
	}
	// A socket that the agent cannot make gives the message of the agent.
	_, errOut, st = h.run(t, nil, "", self, "--applet=ssh-agent", "-a", "no/sock")
	if st != 1 || errOut != "unix_listener: cannot bind to path no/sock: No such file or directory\r\n" {
		t.Errorf("a bad path = %d, %q", st, errOut)
	}
}

// TestStale removes the socket of an agent that ended without removing it.
func TestStale(t *testing.T) {
	if runtime.GOOS == "windows" || runtime.GOOS == "js" {
		t.Skip("the test makes sockets of Unix")
	}
	h := newHost(t)
	dir := filepath.Join(h.dir, ".ssh", "agent")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	inv, _, _ := h.invocation(t, "", []string{"ssh-agent"})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	old := time.Now().Add(-2 * time.Hour)
	make := func(name string, live bool, when time.Time) string {
		p := filepath.Join(dir, name)
		l, err := inv.SocketsOf().Listen(ctx, "unix", p)
		if err != nil {
			t.Fatal(err)
		}
		if !live {
			_ = l.Close()
		}
		if err := os.Chtimes(p, when, when); err != nil {
			t.Fatal(err)
		}
		return p
	}
	mine := "s." + hostHash(inv) + "."
	dead, live := make(mine+"dead", false, old), make(mine+"live", true, old)
	young, other := make(mine+"young", false, time.Now()), make("s.other.dead", false, old)
	exists := func(p string) bool { _, err := os.Lstat(p); return err == nil }
	if out, errOut, st := h.run(t, SshAgent, "", "ssh-agent", "-u"); st != 0 {
		t.Fatalf("-u = %d, %s%s", st, out, errOut)
	}
	if exists(dead) || !exists(live) || !exists(young) || !exists(other) {
		t.Errorf("after -u: dead %t, live %t, young %t, other %t", exists(dead), exists(live), exists(young), exists(other))
	}
	if _, _, st := h.run(t, SshAgent, "", "ssh-agent", "-uu"); st != 0 || exists(other) || !exists(live) {
		t.Errorf("after -uu: status %d, other %t, live %t", st, exists(other), exists(live))
	}
}

// TestHelp checks --help and --version.
func TestHelp(t *testing.T) {
	h := &host{dir: "/"}
	if out, _, st := h.run(t, SshAgent, "", "ssh-agent", "--help"); st != 0 || !strings.HasPrefix(out, "Usage: ssh-agent") {
		t.Errorf("--help = %d, %q", st, out)
	}
	if out, _, st := h.run(t, SshAgent, "", "ssh-agent", "--version"); st != 0 || !strings.HasPrefix(out, "OpenSSH_10.6p2\n") {
		t.Errorf("--version = %d, %q", st, out)
	}
}

// TestSetting quotes the path of the socket for the shell.
func TestSetting(t *testing.T) {
	sh, csh := &options{}, &options{csh: true}
	if s := sh.setting("A", `/a b"c`); s != "A=\"/a b\\\"c\"; export A;\n" {
		t.Errorf("sh = %q", s)
	}
	if s := csh.setting("A", "/a"); s != "setenv A /a;\n" {
		t.Errorf("csh = %q", s)
	}
}

// FuzzServer gives the agent random messages, two of them for one client,
// and checks that each gets an answer.
func FuzzServer(f *testing.F) {
	k, err := sshkey.Generate(sshkey.KindED25519, 0)
	if err != nil {
		f.Fatal(err)
	}
	pub := sshkey.AppendString(nil, k.Public().Marshal())
	seed := ed25519.NewKeyFromSeed(make([]byte, 32))
	add := sshkey.AppendString([]byte{sshkey.AgentAddConstrained}, ssh.KeyAlgoED25519)
	add = sshkey.AppendString(sshkey.AppendString(sshkey.AppendString(add, seed[32:]), seed), "comment")
	f.Add(add, []byte{sshkey.AgentList})
	f.Add(append(bytes.Clone(add), 1, 0, 0, 0, 5, 2), append(append([]byte{sshkey.AgentRemove}, pub...), 0))
	f.Add(append([]byte{sshkey.AgentSign}, append(pub, 0, 0, 0, 1, 'x', 0, 0, 0, 2)...), []byte{sshkey.AgentRemoveAll})
	f.Add([]byte("\x16\x00\x00\x00\x02pw"), []byte("\x17\x00\x00\x00\x02px"))
	f.Add(sshkey.AppendString([]byte{sshkey.AgentExtension}, extBind), sshkey.AppendString([]byte{sshkey.AgentExtension}, extQuery))
	f.Fuzz(func(t *testing.T, one, two []byte) {
		s, _, _ := newServer()
		c := &client{}
		for _, m := range [][]byte{one, two} {
			if len(m) == 0 {
				continue
			}
			a, err := s.answer(t.Context(), c, m)
			if err != nil {
				if errors.Is(err, errProtocol) && (m[0] == sshkey.AgentLock || m[0] == sshkey.AgentUnlock) {
					return
				}
				t.Fatal(err)
			}
			if len(a) == 0 {
				t.Fatalf("no answer to %q", m)
			}
		}
		s.reaper(canceled())
	})
}

// canceled returns a context that ended.
func canceled() context.Context {
	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(syscall.EINTR)
	return ctx
}
