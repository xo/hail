package ssh

import (
	"context"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The tests here run the applet against sshd of OpenSSH.

const target = "127.0.0.1"

// TestOpenSSHCommand runs commands, a shell and a subsystem.
func TestOpenSSHCommand(t *testing.T) {
	e := newEnv(t)
	e.openSSH("AcceptEnv TEST_*")
	e.ssh("", target, "echo", "out;", "echo err >&2; exit 7").want(t, 7, "out\n", "err\n")
	e.ssh("some input", target, "cat").want(t, 0, "some input", "")
	// A login shell reads the profile of the user first, which prints a text
	// on FreeBSD.
	if r := e.ssh("echo from a shell\nexit 3\n", "-T", target); r.status != 3 || !strings.HasSuffix(r.stdout, "from a shell\n") {
		t.Errorf("a shell: status %d, stdout %q, stderr %q", r.status, r.stdout, r.stderr)
	}
	e.ssh("through", "-s", target, "echo").want(t, 0, "through", "")
	e.ssh("", "-s", target, "nosub").want(t, 255, "", "subsystem request failed on channel 0")
	e.ssh("lost", "-n", target, "cat").want(t, 0, "", "")
	e.ssh("", target, "kill -9 $$").want(t, 255, "", "")
	e.vars = append(e.vars, "TEST_A=one", "OTHER=x")
	e.ssh("", "-o", "SendEnv=TEST_* OTHER", "-o", "SetEnv=TEST_B=two", target, "echo $TEST_A-$TEST_B-$OTHER").want(t, 0, "one-two-\n", "")
	e.ssh("", "-o", "RemoteCommand=echo %n", target).want(t, 0, "127.0.0.1\n", "")
	big := strings.Repeat("0123456789abcdef", 1<<17)
	if r := e.ssh(big, target, "cat"); r.status != 0 || r.stdout != big {
		t.Errorf("status %d, %d bytes of %d, %q", r.status, len(r.stdout), len(big), r.stderr)
	}
}

// TestOpenSSHKeys checks which keys log in, and the modes of their files.
func TestOpenSSHKeys(t *testing.T) {
	e := newEnv(t)
	e.openSSH()
	if err := os.Chmod(e.path("id_ed25519"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := e.ssh("", target, "true")
	r.want(t, 255, "", "bad permissions")
	if !strings.Contains(r.stderr, "UNPROTECTED PRIVATE KEY FILE") || !strings.Contains(r.stderr, "Permission denied (publickey") {
		t.Errorf("stderr %q", r.stderr)
	}
	e.key("id_ed25519")
	e.ssh("", target, "true").want(t, 255, "", "Permission denied (publickey")
}

// TestOpenSSHHostKeys checks the key of the server against known_hosts.
func TestOpenSSHHostKeys(t *testing.T) {
	e := newEnv(t)
	port := e.openSSH()
	remove := func() {
		if err := os.Remove(e.path("known_hosts")); err != nil {
			t.Fatal(err)
		}
	}
	remove()
	e.ssh("", target, "true").want(t, 255, "", "Host key verification failed.")
	e.ssh("", "-o", "StrictHostKeyChecking=yes", target, "true").want(t, 255, "", "you have requested strict checking.")
	e.ssh("", "-o", "StrictHostKeyChecking=accept-new", target, "true").want(t, 0, "", "Warning: Permanently added '[127.0.0.1]:"+strconv.Itoa(port)+"' (ED25519)")
	e.ssh("", "-o", "StrictHostKeyChecking=yes", target, "echo ok").want(t, 0, "ok\n", "")
	// A revoked key is refused although known_hosts holds it.
	e.ssh("", "-o", "RevokedHostKeys="+e.path("host.pub"), target, "true").want(t, 255, "", "revoked")
	e.ssh("", "-o", "RevokedHostKeys="+e.path("nofile"), target, "true").want(t, 255, "", "Host key verification failed.")
	e.ssh("", "-o", "RevokedHostKeys="+e.path("id_ed25519.pub"), target, "echo ok").want(t, 0, "ok\n", "")
	known := read(t, e.path("known_hosts"))
	e.write("known_hosts", known+"@revoked * "+read(t, e.path("host.pub")), 0o600)
	e.ssh("", target, "true").want(t, 255, "", "REVOKED HOST KEY DETECTED")
	remove()
	e.askpass("")
	e.ssh("", target, "true").want(t, 255, "", "Host key verification failed.")
	e.askpass("yes")
	e.ssh("", "-o", "HashKnownHosts=yes", target, "true").want(t, 0, "", "Permanently added")
	if data, err := os.ReadFile(e.path("known_hosts")); err != nil || !strings.HasPrefix(string(data), "|1|") {
		t.Errorf("known_hosts %q, %v", data, err)
	}
	e.ssh("", "-o", "StrictHostKeyChecking=yes", target, "echo ok").want(t, 0, "ok\n", "")
	// A changed key is refused with every value.
	e.known("", port, e.key("other").PublicKey())
	for _, v := range []string{"yes", "ask", "accept-new", "no", "off"} {
		r := e.ssh("", "-o", "StrictHostKeyChecking="+v, target, "echo in")
		r.want(t, 255, "", "REMOTE HOST IDENTIFICATION HAS CHANGED!")
	}
}

// TestOpenSSHForward forwards connections both ways.
func TestOpenSSHForward(t *testing.T) {
	e := newEnv(t)
	e.openSSH()
	echo := echoServer(t)
	local, socks, remote := freePort(t), freePort(t), freePort(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stderr := &lockedBuffer{}
	args := append(append([]string{"ssh", "-N"}, e.options...),
		"-L", fmt.Sprintf("%d:127.0.0.1:%d", local, echo), "-D", strconv.Itoa(socks),
		"-R", fmt.Sprintf("%d:127.0.0.1:%d", remote, echo), "-L", fmt.Sprintf("%s:127.0.0.1:%d", e.path("sock"), echo), target)
	ended := make(chan int, 1)
	go func() { ended <- Ssh.Run(ctx, e.invocation(strings.NewReader(""), io.Discard, stderr, args...)).Status }()
	waitPort(t, local)
	waitPort(t, remote)
	for name, port := range map[string]int{"-L": local, "-R": remote} {
		if got, err := roundTrip(t, port, "hello "+name); err != nil || got != "hello "+name {
			t.Errorf("%s: %q, %v, stderr %s", name, got, err, stderr)
		}
	}
	// SOCKS 5 with a name, and SOCKS 4.
	host := "localhost"
	five := "\x05\x01\x00" + "\x05\x01\x00\x03" + string(rune(len(host))) + host + string([]byte{byte(echo >> 8), byte(echo)})
	want := "\x05\x00" + "\x05\x00\x00\x01\x00\x00\x00\x00\x00\x00"
	if got, err := roundTripWant(t, socks, five, want+"data", "data", len(want)); err != nil || got != want+"data" {
		t.Errorf("SOCKS 5: %q, %v", got, err)
	}
	four := "\x04\x01" + string([]byte{byte(echo >> 8), byte(echo)}) + "\x7f\x00\x00\x01user\x00"
	want = "\x00\x5a\x00\x00\x00\x00\x00\x00"
	if got, err := roundTripWant(t, socks, four, want+"data", "data", len(want)); err != nil || got != want+"data" {
		t.Errorf("SOCKS 4: %q, %v", got, err)
	}
	cancel()
	select {
	case <-ended:
	case <-time.After(10 * time.Second):
		t.Fatal("ssh -N did not end")
	}
	e.ssh("ping", "-W", fmt.Sprintf("127.0.0.1:%d", echo), target).want(t, 0, "ping", "")
	e.ssh("", "-W", "127.0.0.1:1", target).want(t, 255, "", "stdio forwarding failed")
	busy := echoServer(t)
	e.ssh("", "-o", "ExitOnForwardFailure=yes", "-L", fmt.Sprintf("127.0.0.1:%d:x:1", busy), target, "true").want(t, 255, "", "Could not request local forwarding.")
	e.ssh("", "-L", fmt.Sprintf("127.0.0.1:%d:x:1", busy), target, "echo on").want(t, 0, "on\n", "cannot listen to port")
	e.ssh("", "-R", "0:x:1", target, "true").want(t, 0, "", "for remote forward to x:1")
}

// TestOpenSSHJump goes through a first server, in process and with
// ProxyCommand.
func TestOpenSSHJump(t *testing.T) {
	e := newEnv(t)
	port := e.openSSH()
	e.ssh("", "-J", fmt.Sprintf("127.0.0.1:%d,localhost:%d", port, port), "-o", "StrictHostKeyChecking=accept-new", target, "true").
		want(t, 255, "", "Host key verification failed.")
	e.write("known_hosts", strings.ReplaceAll(read(t, e.path("known_hosts")), "[127", "[localhost]:"+strconv.Itoa(port)+",[127"), 0o600)
	e.ssh("", "-J", fmt.Sprintf("127.0.0.1:%d,localhost:%d", port, port), target, "echo", "far").want(t, 0, "far\n", "")
	e.ssh("", "-J", "127.0.0.1:1", target, "true").want(t, 255, "", "Connection refused")
	e.write("config", fmt.Sprintf("Host far\n HostName 127.0.0.1\n Port %d\n ProxyJump near\nHost near\n HostName localhost\n Port %d\n", port, port), 0o600)
	e.options = nil
	e.ssh("", "far", "echo", "in").want(t, 0, "in\n", "")
	e.ssh("", "-o", "ProxyCommand=false", "far", "true").want(t, 255, "", "Connection closed by UNKNOWN port 65535")
}

func read(t *testing.T, p string) string {
	t.Helper()
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
