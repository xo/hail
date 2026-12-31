package sshd

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	sshapplet "github.com/xo/hail/applets/ssh"
	"github.com/xo/hail/internal/sshtest"
	"github.com/xo/hail/proc"
	"github.com/xo/hail/vfs"
	"golang.org/x/crypto/ssh"
)

// homeVar names the home directory of the user of sshd as a process.
const homeVar = "HAIL_TEST_SSHD_HOME"

// TestMain lets the binary of the tests be the starter of the children, and
// the program sshd.
func TestMain(m *testing.M) {
	if home := os.Getenv(homeVar); home != "" && os.Args[0] == "sshd" {
		applet.Main(inHome(home))
	}
	proc.RunStarter(os.Args)
	os.Exit(m.Run())
}

// gitTools is the folder of sh and the other programs of Unix in Git for
// Windows. The tests use them there.
const gitTools = `C:\Program Files\Git\usr\bin`

// testShell returns the shell of the user of the tests.
func testShell() string {
	if runtime.GOOS == "windows" {
		return vfs.HostMSYS().Shell(gitTools) + "/sh.exe"
	}
	return "/bin/sh"
}

// testPath returns the PATH of the tests, which finds the programs of Unix.
func testPath() string {
	if runtime.GOOS == "windows" {
		return gitTools + ";" + os.Getenv("PATH")
	}
	return os.Getenv("PATH")
}

// homeUsers is the database of users of the system, in which every user is
// "me" with the shell testShell and a home directory of the test, so that no
// test touches the real ~/.ssh.
type homeUsers struct {
	applet.Users
	home string
	uid  int
}

func (u homeUsers) IDs() (applet.IDs, error) {
	return applet.IDs{UID: u.uid, EUID: u.uid, GID: u.uid, EGID: u.uid}, nil
}

func (u homeUsers) LookupUser(string, int, bool) (applet.User, error) {
	return applet.User{Name: "me", UID: u.uid, GID: u.uid, Home: u.home, Shell: testShell()}, nil
}

func (u homeUsers) LookupGroup(string, int, bool) (applet.Group, error) {
	return applet.Group{Name: "staff", GID: u.uid}, nil
}

// inHome returns the applet sshd for a user with the home directory home.
func inHome(home string) *applet.Command {
	return &applet.Command{Name: "sshd", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
		inv.Host.Users = homeUsers{home: home, uid: os.Getuid()}
		return SSHD.Run(ctx, inv)
	}}
}

// lockedBuffer is a buffer that two tasks write at once.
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

// env is the place of one test: a home directory with .ssh in it, and one
// server.
type env struct {
	t    *testing.T
	home string
	port int
	uid  int
	hail string
	log  *lockedBuffer
	stop func() applet.Result
}

// newEnv returns a place with a key of the host and a key of the user that
// authorized_keys holds.
func newEnv(t *testing.T) *env {
	t.Helper()
	if runtime.GOOS == "windows" {
		if _, err := os.Stat(gitTools); err != nil {
			t.Skip("the test needs the shell of Git for Windows")
		}
	} else if !slices.Contains([]string{"linux", "darwin", "dragonfly", "freebsd", "netbsd", "openbsd"}, runtime.GOOS) {
		t.Skip("the test needs the users and the modes of Unix")
	}
	e := &env{t: t, home: t.TempDir(), uid: os.Getuid(), log: &lockedBuffer{}}
	if err := os.Mkdir(filepath.Join(e.home, ".ssh"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(e.home, 0o755); err != nil {
		t.Fatal(err)
	}
	e.key("host")
	e.authorize("", e.key("id"))
	return e
}

func (e *env) path(name string) string {
	return filepath.Join(e.home, ".ssh", name)
}

func (e *env) write(name, data string, mode os.FileMode) string {
	e.t.Helper()
	p := e.path(name)
	if err := os.WriteFile(p, []byte(data), mode); err != nil {
		e.t.Fatal(err)
	}
	if err := os.Chmod(p, mode); err != nil {
		e.t.Fatal(err)
	}
	return p
}

func (e *env) read(name string) string {
	e.t.Helper()
	data, err := os.ReadFile(e.path(name))
	if err != nil {
		e.t.Fatal(err)
	}
	return string(data)
}

// key makes a key in the file name, and returns the line of its public key.
func (e *env) key(name string) string {
	e.t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		e.t.Fatal(err)
	}
	e.write(name, string(sshtest.MarshalKey(priv, "test")), 0o600)
	pub, err := ssh.NewPublicKey(priv.Public())
	if err != nil {
		e.t.Fatal(err)
	}
	line := string(ssh.MarshalAuthorizedKey(pub))
	e.write(name+".pub", line, 0o644)
	return line
}

// authorize writes authorized_keys with one key, whose options are opts.
func (e *env) authorize(opts, key string) {
	e.t.Helper()
	if opts != "" {
		opts += " "
	}
	e.write("authorized_keys", opts+key, 0o600)
}

// freePort returns a port of 127.0.0.1 that was free a moment ago.
func freePort(t *testing.T) int {
	t.Helper()
	l, err := applet.SystemHost().Sockets.Listen(t.Context(), "tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return portOf(l.Addr())
}

func portOf(a net.Addr) int {
	_, p, _ := net.SplitHostPort(a.String())
	n, _ := strconv.Atoi(p)
	return n
}

// selfOf returns the command that starts the applet name in the hail of e, or
// nil when e has none.
func (e *env) selfOf(name string) []string {
	if e.hail == "" {
		return nil
	}
	return []string{e.hail, "--applet=" + name}
}

// invocation returns an invocation of the applet args[0] in e.
func (e *env) invocation(stdin io.Reader, stdout, stderr io.Writer, vars []string, args ...string) *applet.Invocation {
	e.t.Helper()
	self, err := os.Executable()
	if err != nil {
		e.t.Fatal(err)
	}
	host := applet.SystemHost()
	host.Users = homeUsers{home: e.home, uid: e.uid}
	return &applet.Invocation{
		Args: args, Stdin: stdin, Stdout: stdout, Stderr: stderr, FS: vfs.OS(), Dir: e.home,
		Env:   append(applet.Environ{"LC_ALL=C", "SECRET=server", "PATH=" + testPath(), "TMPDIR=" + e.home}, append(systemVars(), vars...)...),
		Umask: 0o22, Host: host, Runner: &applet.ProcessRunner{Umask: 0o22, Starter: self}, Applet: args[0],
		Self: e.selfOf(args[0]),
	}
}

// start starts the server with the lines of config, and waits until it
// listens. The server ends with the test.
func (e *env) start(config ...string) {
	t := e.t
	t.Helper()
	if e.stop != nil {
		e.stop()
	}
	e.port = freePort(t)
	lines := append([]string{"LogLevel VERBOSE", "PidFile none"}, config...)
	cfg := e.write("sshd_config", strings.Join(lines, "\n")+"\n", 0o600)
	e.log = &lockedBuffer{}
	ctx, cancel := context.WithCancel(context.Background())
	inv := e.invocation(strings.NewReader(""), io.Discard, e.log, nil,
		"sshd", "-D", "-e", "-f", cfg, "-h", e.path("host"), "-o", "ListenAddress=127.0.0.1", "-p", strconv.Itoa(e.port))
	ended := make(chan applet.Result, 1)
	go func() { ended <- SSHD.Run(ctx, inv) }()
	log := e.log
	e.stop = func() applet.Result {
		cancel()
		select {
		case res := <-ended:
			ended <- res
			return res
		case <-time.After(15 * time.Second):
			t.Errorf("sshd did not end")
			return applet.Result{}
		}
	}
	t.Cleanup(func() {
		e.stop()
		if t.Failed() {
			t.Logf("log of sshd:\n%s", log)
		}
	})
	for range 200 {
		if strings.Contains(e.log.String(), "Server listening") {
			e.write("known_hosts", fmt.Sprintf("[127.0.0.1]:%d %s", e.port, e.read("host.pub")), 0o600)
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("sshd does not listen: %s", e.log)
}

// result is the end of a run of a client.
type result struct {
	status         int
	stdout, stderr string
}

// systemVars returns the variables without which a program of Windows does not
// start.
func systemVars() []string {
	var out []string
	for _, name := range []string{"SYSTEMROOT", "COMSPEC", "PATHEXT", "USERPROFILE", "TEMP", "TMP"} {
		if v := os.Getenv(name); v != "" && runtime.GOOS == "windows" {
			out = append(out, name+"="+v)
		}
	}
	return out
}

// client runs a client of SSH with the flags of e and args.
type client func(e *env, stdin string, args ...string) result

// flags returns the flags that keep a client in e.
func (e *env) flags() []string {
	return []string{
		"-F", "none", "-p", strconv.Itoa(e.port), "-i", e.path("id"), "-o", "IdentitiesOnly=yes", "-o", "IdentityAgent=none",
		"-o", "UserKnownHostsFile=" + e.path("known_hosts"), "-o", "GlobalKnownHostsFile=none", "-o", "BatchMode=yes",
		"-o", "UpdateHostKeys=no",
	}
}

// hailSSH runs the applet ssh.
func hailSSH(e *env, stdin string, args ...string) result {
	e.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	stdout, stderr := &lockedBuffer{}, &lockedBuffer{}
	argv := append(append([]string{"ssh"}, e.flags()...), args...)
	res := sshapplet.SSH.Run(ctx, e.invocation(strings.NewReader(stdin), stdout, stderr, []string{"LC_TEST=sent"}, argv...))
	if ctx.Err() != nil {
		e.t.Fatalf("ssh %q did not end: %s", args, stderr)
	}
	return result{res.Status, stdout.String(), stderr.String()}
}

// openSSH runs ssh of OpenSSH. The test skips without it.
func openSSH(e *env, stdin string, args ...string) result {
	e.t.Helper()
	if runtime.GOOS == "windows" {
		e.t.Skip("ssh.exe never ends with the pipes of os/exec (W340)")
	}
	bin, err := exec.LookPath("ssh")
	if err != nil {
		e.t.Skip("no ssh of OpenSSH")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, append(e.flags(), args...)...)
	// The input is a file. os/exec copies any other reader into a pipe, and
	// a write of TinyGo to a pipe can take part of the bytes and return no
	// error, which ends that copy.
	in, err := os.Open(e.write("stdin", stdin, 0o600))
	if err != nil {
		e.t.Fatal(err)
	}
	defer in.Close()
	stdout, stderr := &lockedBuffer{}, &lockedBuffer{}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = in, stdout, stderr
	cmd.Env = append(systemVars(), "LC_ALL=C", "LC_TEST=sent", "HOME="+e.home, "PATH="+os.Getenv("PATH"))
	cmd.WaitDelay = time.Second
	_ = cmd.Run()
	if ctx.Err() != nil {
		e.t.Fatalf("ssh %q did not end: %s", args, stderr)
	}
	status := cmd.ProcessState.ExitCode()
	if status > 0 {
		// OpenBSD gives a parent more than the 8 bits of the status.
		status &= 0xff
	}
	return result{status, stdout.String(), stderr.String()}
}

// clients runs f with each client, on a server of its own.
func clients(t *testing.T, f func(t *testing.T, e *env, run client)) {
	t.Helper()
	for name, run := range map[string]client{"hail": hailSSH, "OpenSSH": openSSH} {
		t.Run(name, func(t *testing.T) { f(t, newEnv(t), run) })
	}
}

// want fails the test unless r has the status and the output, and its
// errors contain the text errs.
func (r result) want(t *testing.T, status int, stdout, errs string) {
	t.Helper()
	if r.status != status || r.stdout != stdout || !strings.Contains(r.stderr, errs) {
		t.Errorf("status %d, stdout %q, stderr %q\nwant %d, %q, %q", r.status, r.stdout, r.stderr, status, stdout, errs)
	}
}
