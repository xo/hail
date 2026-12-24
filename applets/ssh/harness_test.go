package ssh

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
	"github.com/xo/hail/internal/sshtest"
	"github.com/xo/hail/proc"
	"github.com/xo/hail/vfs"
	"golang.org/x/crypto/ssh"
)

// TestMain lets the binary of the tests be the starter of the children.
func TestMain(m *testing.M) {
	proc.RunStarter(os.Args)
	os.Exit(m.Run())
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

// homeUsers is the database of users of the system, with a home directory
// of the test, so that no test touches the real ~/.ssh.
type homeUsers struct {
	applet.Users
	home string
}

func (u homeUsers) LookupUser(name string, id int, byID bool) (applet.User, error) {
	usr, err := u.Users.LookupUser(name, id, byID)
	usr.Home, usr.Shell = u.home, "/bin/sh"
	return usr, err
}

// env is the place of one test: a home directory with .ssh in it.
type env struct {
	t    *testing.T
	home string
	vars []string
	// options holds the flags of every run of ssh.
	options []string
}

// newEnv returns a place with no key and no known host.
func newEnv(t *testing.T) *env {
	t.Helper()
	if !slices.Contains([]string{"linux", "darwin", "dragonfly", "freebsd", "netbsd", "openbsd"}, runtime.GOOS) {
		t.Skip("the test needs the users and the modes of Unix")
	}
	home := t.TempDir()
	if err := os.Mkdir(filepath.Join(home, ".ssh"), 0o700); err != nil {
		t.Fatal(err)
	}
	return &env{t: t, home: home, vars: []string{
		"LC_ALL=C", "HOME=" + home, "PATH=" + os.Getenv("PATH"), "SSH_ASKPASS_REQUIRE=force", "SSH_ASKPASS=/bin/false",
	}}
}

// path returns the path of the file name in ~/.ssh.
func (e *env) path(name string) string {
	return filepath.Join(e.home, ".ssh", name)
}

// write writes the file name in ~/.ssh.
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

// key makes a key in the file name of ~/.ssh and returns its signer.
func (e *env) key(name string) ssh.Signer {
	e.t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		e.t.Fatal(err)
	}
	return e.keyFile(name, priv, sshtest.MarshalKey(priv, "test"))
}

// keyFile writes data, the file of priv, and its public key.
func (e *env) keyFile(name string, priv ed25519.PrivateKey, data []byte) ssh.Signer {
	e.t.Helper()
	e.write(name, string(data), 0o600)
	s, err := ssh.NewSignerFromSigner(priv)
	if err != nil {
		e.t.Fatal(err)
	}
	e.write(name+".pub", string(ssh.MarshalAuthorizedKey(s.PublicKey())), 0o644)
	return s
}

// askpass makes the program that answers each question with answer, and
// that keeps the questions in ~/.ssh/asked.
func (e *env) askpass(answer string) {
	e.t.Helper()
	p := e.write("askpass", fmt.Sprintf("#!/bin/sh\necho \"$1\" >> '%s'\necho '%s'\n", e.path("asked"), answer), 0o700)
	e.vars = append(e.vars, "SSH_ASKPASS="+p)
}

// result is the end of a run.
type result struct {
	status         int
	stdout, stderr string
}

// invocation returns the invocation of args in e.
func (e *env) invocation(stdin io.Reader, stdout, stderr io.Writer, args ...string) *applet.Invocation {
	e.t.Helper()
	self, err := os.Executable()
	if err != nil {
		e.t.Fatal(err)
	}
	host := applet.SystemHost()
	host.Users = homeUsers{host.Users, e.home}
	return &applet.Invocation{
		Args: args, Stdin: stdin, Stdout: stdout, Stderr: stderr, FS: vfs.OS(), Dir: e.home,
		Env: applet.Environ(e.vars), Umask: 0o22, Host: host,
		Runner: &applet.ProcessRunner{Umask: 0o22, Starter: self}, Applet: "ssh",
	}
}

// ssh runs the applet with the flags of e and args.
func (e *env) ssh(stdin string, args ...string) result {
	e.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	stdout, stderr := &lockedBuffer{}, &lockedBuffer{}
	argv := append(append([]string{"ssh"}, e.options...), args...)
	res := Ssh.Run(ctx, e.invocation(strings.NewReader(stdin), stdout, stderr, argv...))
	if ctx.Err() != nil {
		e.t.Fatalf("ssh %q did not end: %s", args, stderr)
	}
	return result{res.Status, stdout.String(), stderr.String()}
}

// want fails the test unless r has the status and the output, and its
// errors contain the text errs.
func (r result) want(t *testing.T, status int, stdout, errs string) {
	t.Helper()
	if r.status != status || r.stdout != stdout || !strings.Contains(r.stderr, errs) {
		t.Fatalf("status %d, stdout %q, stderr %q\nwant %d, %q, %q", r.status, r.stdout, r.stderr, status, stdout, errs)
	}
}

// freePort returns a port of 127.0.0.1 that was free a moment ago.
func freePort(t *testing.T) int {
	t.Helper()
	l, err := applet.SystemHost().Sockets.Listen(t.Context(), "tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	_, p, err := net.SplitHostPort(l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	n, err := strconv.Atoi(p)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// waitPort waits until a server listens on port.
func waitPort(t *testing.T, port int) {
	t.Helper()
	for range 200 {
		c, err := applet.SystemHost().Sockets.Dial(t.Context(), "tcp4", "", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), time.Second)
		if err == nil {
			_ = c.Close()
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("no server on port %d", port)
}

// openSSH starts sshd of OpenSSH as the user of the test, with every file
// in e, and returns its port. The test skips without the program.
func (e *env) openSSH(extra ...string) int {
	t := e.t
	t.Helper()
	bin := "/usr/bin/sshd"
	if _, err := os.Stat(bin); err != nil {
		if bin, err = exec.LookPath("sshd"); err != nil || !filepath.IsAbs(bin) {
			t.Skip("no sshd of OpenSSH")
		}
	}
	host := e.key("host")
	user := e.key("id_ed25519")
	port := freePort(t)
	e.write("authorized", string(ssh.MarshalAuthorizedKey(user.PublicKey())), 0o600)
	lines := append([]string{
		"HostKey " + e.path("host"), "AuthorizedKeysFile " + e.path("authorized"), "StrictModes no", "PidFile none",
		"PermitUserRC no", "PasswordAuthentication no", "KbdInteractiveAuthentication no",
		"Subsystem echo /bin/cat",
	}, extra...)
	if runtime.GOOS != "openbsd" {
		// The sshd of OpenBSD has no PAM, and refuses the keyword.
		lines = append(lines, "UsePAM no")
	}
	cfg := e.write("sshd_config", strings.Join(lines, "\n")+"\n", 0o600)
	log := &lockedBuffer{}
	cmd := exec.Command(bin, "-D", "-e", "-f", cfg, "-o", "ListenAddress=127.0.0.1", "-p", strconv.Itoa(port))
	cmd.Stderr = log
	if err := cmd.Start(); err != nil {
		t.Skipf("sshd: %v", err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		if t.Failed() {
			t.Logf("log of sshd:\n%s", log)
		}
	})
	waitPort(t, port)
	e.known("host", port, host.PublicKey())
	e.options = []string{"-p", strconv.Itoa(port)}
	return port
}

// known writes a line of known_hosts for the port.
func (e *env) known(_ string, port int, key ssh.PublicKey) {
	e.t.Helper()
	e.write("known_hosts", fmt.Sprintf("[127.0.0.1]:%d %s", port, ssh.MarshalAuthorizedKey(key)), 0o600)
}

// echoServer accepts connections on 127.0.0.1 and sends each byte back. It
// returns its port.
func echoServer(t *testing.T) int {
	t.Helper()
	l, err := applet.SystemHost().Sockets.Listen(t.Context(), "tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				_, _ = io.Copy(c, c)
			}()
		}
	}()
	_, p, _ := net.SplitHostPort(l.Addr().String())
	n, _ := strconv.Atoi(p)
	return n
}

// roundTrip sends text to the port and returns the answer.
func roundTrip(t *testing.T, port int, text string) (string, error) {
	t.Helper()
	c, err := applet.SystemHost().Sockets.Dial(t.Context(), "tcp4", "", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), time.Second)
	if err != nil {
		return "", err
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	if _, err := io.WriteString(c, text); err != nil {
		return "", err
	}
	buf := make([]byte, len(text))
	n, err := io.ReadFull(c, buf)
	return string(buf[:n]), err
}

// roundTripWant sends first, reads the skip bytes of its answer, sends
// second, and returns everything that came, up to the length of want.
func roundTripWant(t *testing.T, port int, first, want, second string, skip int) (string, error) {
	t.Helper()
	c, err := applet.SystemHost().Sockets.Dial(t.Context(), "tcp4", "", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), time.Second)
	if err != nil {
		return "", err
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	if _, err := io.WriteString(c, first); err != nil {
		return "", err
	}
	buf := make([]byte, len(want))
	if n, err := io.ReadFull(c, buf[:skip]); err != nil {
		return string(buf[:n]), err
	}
	if _, err := io.WriteString(c, second); err != nil {
		return "", err
	}
	n, err := io.ReadFull(c, buf[skip:])
	return string(buf[:skip+n]), err
}
