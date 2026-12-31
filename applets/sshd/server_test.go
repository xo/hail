package sshd

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/xo/hail/applet"
)

const target = "me@127.0.0.1"

// TestSession runs commands, a shell and subsystems.
func TestSession(t *testing.T) {
	clients(t, func(t *testing.T, e *env, run client) {
		e.start("AcceptEnv LC_*", "SetEnv FROM=config", "Subsystem echo cat", "Subsystem sftp internal-sftp", "Match user me", " Banner none")
		run(e, "", target, "echo out; echo err >&2; exit 7").want(t, 7, "out\n", "err\n")
		run(e, "some input", target, "cat").want(t, 0, "some input", "")
		run(e, "echo from a shell\nexit 3\n", "-T", target).want(t, 3, "from a shell\n", "")
		run(e, "through", "-s", target, "echo").want(t, 0, "through", "")
		run(e, "", "-s", target, "nosub").want(t, 255, "", "subsystem request failed on channel 0")
		// internal-sftp needs hail, and the test runs a standalone sshd.
		run(e, "", "-s", target, "sftp").want(t, 255, "", "subsystem request failed on channel 0")
		run(e, "", target, "kill -9 $$").want(t, 255, "", "")
		// The input goes on after the end of the output, and so does the
		// command.
		run(e, "late", target, "exec >&- 2>&-; sleep 0.1; cat > late; exit 5").want(t, 5, "", "")
		if data, err := os.ReadFile(filepath.Join(e.home, "late")); err != nil || string(data) != "late" {
			t.Errorf("late holds %q, %v", data, err)
		}
		run(e, "", "-o", "SendEnv=LC_TEST", target, "echo $LC_TEST $FROM $USER $LOGNAME [$SECRET]").want(t, 0, "sent config me me []\n", "")
		if runtime.GOOS != "windows" {
			// The shell of Git shows each path in another form, and PATH is that
			// of the server there.
			run(e, "", target, "echo $HOME $PATH $SHELL $PWD").want(t, 0, e.home+" "+defaultPath+" /bin/sh "+e.home+"\n", "")
		}
		run(e, "", target, "echo ${SSH_CLIENT% * *} $SSH_CONNECTION | cut -d' ' -f1,2,4,5").want(t, 0, fmt.Sprintf("127.0.0.1 127.0.0.1 127.0.0.1 %d\n", e.port), "")
		big := strings.Repeat("0123456789abcdef", 1<<17)
		if r := run(e, big, target, "cat"); r.status != 0 || r.stdout != big {
			t.Errorf("status %d, %d bytes of %d, %q", r.status, len(r.stdout), len(big), r.stderr)
		}
		run(e, "", "-tt", target, "echo no terminal").want(t, 255, "", "PTY allocation request failed on channel 0")
		// Two sessions with much work at once on one server.
		done := make(chan result, 4)
		for range 4 {
			go func() { done <- run(e, "", target, "sleep 0.2; echo x") }()
		}
		for range 4 {
			(<-done).want(t, 0, "x\n", "")
		}
	})
}

// TestHail runs the sessions in the shell whose path Hail holds.
func TestHail(t *testing.T) {
	e := newEnv(t)
	// The program of the test shows its name and its arguments.
	e.hail = e.write("hail", "#!/bin/sh\necho \"$@\"; echo $SHELL\n", 0o700)
	e.start("Subsystem sftp internal-sftp -l INFO")
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{target, "echo a  b"}, "-c echo a  b"},
		{[]string{"-T", target}, ""},
		{[]string{"-s", target, "sftp"}, "--applet=sftp-server -l INFO"},
	} {
		got := hailSSH(e, "", c.args...)
		first, shell, _ := strings.Cut(got.stdout, "\n")
		// The shell of Git shows the path in another form.
		if got.status != 0 || first != c.want || shell != e.hail+"\n" && (runtime.GOOS != "windows" || !strings.HasSuffix(shell, "/.ssh/hail\n")) {
			t.Errorf("%q: %+v, want %q", c.args, got, c.want)
		}
	}
	if runtime.GOOS == "windows" {
		// PATH can find scp.exe, which fails as the other side of scp -O.
		if got := hailSSH(e, "", target, "scp -t x"); !strings.HasPrefix(got.stdout, "-O hailapplets -c scp -t x\n") {
			t.Errorf("scp: %+v", got)
		}
	}
	s := &server{inv: &applet.Invocation{Self: []string{"/x/hail", "--applet=sshd"}}}
	if argv, arg0, ok := s.argv("", false); !ok || len(argv) != 1 || arg0 != "-hail" {
		t.Errorf("login shell %q, %q, %t", argv, arg0, ok)
	}
}

// denied is the message of every failure, whatever its cause.
const denied = "me@127.0.0.1: Permission denied (publickey)."

// TestAuthorizedKeys checks who can log in. Every failure looks the same to
// the client.
func TestAuthorizedKeys(t *testing.T) {
	clients(t, func(t *testing.T, e *env, run client) {
		e.start("PermitUserEnvironment A*")
		key := e.read("id.pub")
		check := func(name, opts string, status int, command, stdout, errs string) {
			t.Helper()
			e.authorize(opts, key)
			r := run(e, "", target, command)
			if r.status != status || r.stdout != stdout || !strings.Contains(r.stderr, errs) {
				t.Errorf("%s: status %d, stdout %q, stderr %q", name, r.status, r.stdout, r.stderr)
			}
		}
		check("no option", "", 0, "echo in", "in\n", "")
		check("command", `command="echo \"forced  $SSH_ORIGINAL_COMMAND\""`, 0, "ls  -l", "forced  ls  -l\n", "")
		check("environment", `environment="A=1",environment="B=2"`, 0, "echo $A$B", "1\n", "")
		check("from", `from="10.0.0.0/8,!127.0.0.1"`, 255, "echo in", "", denied)
		check("from here", `from="127.0.0.0/8"`, 0, "echo in", "in\n", "")
		check("expired", `expiry-time="20200101"`, 255, "echo in", "", denied)
		check("not expired", `expiry-time="20990101Z"`, 0, "echo in", "in\n", "")
		check("unknown option", `no-such-option`, 255, "echo in", "", denied)
		check("verify-required", `verify-required`, 255, "echo in", "", denied)
		check("cert-authority", `cert-authority`, 255, "echo in", "", denied)
		check("restrict", `restrict,command="echo r"`, 0, "x", "r\n", "")
		e.authorize("", e.key("stranger"))
		run(e, "", target, "echo in").want(t, 255, "", denied)
		e.authorize("", key)
		r := run(e, "", "other@127.0.0.1", "echo in")
		r.want(t, 255, "", "other@127.0.0.1: Permission denied (publickey).")
		run(e, "", "root@127.0.0.1", "echo in").want(t, 255, "", "root@127.0.0.1: Permission denied (publickey).")
		if !strings.Contains(e.log.String(), "Invalid user other from 127.0.0.1") {
			t.Errorf("log %q", e.log)
		}
		if runtime.GOOS == "windows" {
			return
		}
		// The modes of the files.
		for _, c := range []struct {
			path string
			mode os.FileMode
		}{{e.path("authorized_keys"), 0o666}, {e.path(""), 0o777}, {e.home, 0o775}} {
			fi, err := os.Stat(c.path)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(c.path, c.mode); err != nil {
				t.Fatal(err)
			}
			run(e, "", target, "echo in").want(t, 255, "", denied)
			if err := os.Chmod(c.path, fi.Mode().Perm()); err != nil {
				t.Fatal(err)
			}
		}
		if !strings.Contains(e.log.String(), "Authentication refused: bad ownership or modes for file") ||
			!strings.Contains(e.log.String(), "bad ownership or modes for directory") {
			t.Errorf("log %q", e.log)
		}
		run(e, "", target, "echo in").want(t, 0, "in\n", "")
	})
}

// TestConfig checks the keywords that let a user in or not.
func TestConfig(t *testing.T) {
	e := newEnv(t)
	revoked := e.write("revoked", e.read("id.pub"), 0o600)
	krl := e.write("krl", "SSHKRL\n\x00", 0o600)
	for _, c := range []struct {
		lines  string
		status int
		stdout string
	}{
		{"DenyUsers m?", 255, ""},
		{"AllowUsers other", 255, ""},
		{"AllowUsers me@127.0.0.1", 0, "in\n"},
		{"AllowUsers me@10.0.0.0/8", 255, ""},
		{"DenyGroups staff", 255, ""},
		{"AllowGroups staff", 0, "in\n"},
		{"PubkeyAuthentication no", 255, ""},
		{"RefuseConnection yes", 255, ""},
		{"AuthorizedKeysFile none", 255, ""},
		{"AuthorizedKeysFile %h/.ssh/id.pub", 0, "in\n"},
		{"RevokedKeys " + revoked, 255, ""},
		{"RevokedKeys " + krl, 255, ""},
		{"RevokedKeys /nofile", 255, ""},
		{"PubkeyAcceptedAlgorithms rsa-sha2-512", 255, ""},
		{"ForceCommand echo forced", 0, "forced\n"},
		{"Match address 127.0.0.1\n ForceCommand echo here\nMatch all\n ForceCommand echo there", 0, "here\n"},
		{"Match address 10.0.0.0/8\n DenyUsers me", 0, "in\n"},
		{"MaxSessions 0", 255, ""},
		{"Match user me\n PubkeyAcceptedAlgorithms rsa-sha2-512", 255, ""},
	} {
		e.start(strings.Split(c.lines, "\n")...)
		if r := hailSSH(e, "", target, "echo in"); r.status != c.status || r.stdout != c.stdout {
			t.Errorf("%q: status %d, stdout %q, stderr %q", c.lines, r.status, r.stdout, r.stderr)
		}
	}
	// The server does not start with a rule that it cannot keep.
	for _, line := range []string{"ChrootDirectory /x", "AuthenticationMethods publickey,password", "PubkeyAuthOptions verify-required"} {
		cfg := e.write("strict", line+"\n", 0o600)
		stderr := &lockedBuffer{}
		res := SSHD.Run(t.Context(), e.invocation(strings.NewReader(""), io.Discard, stderr, nil, "sshd", "-t", "-f", cfg, "-h", e.path("host")))
		if res.Status != statusConfig || !strings.Contains(stderr.String(), "not supported") {
			t.Errorf("%q: status %d, stderr %q", line, res.Status, stderr)
		}
	}
}

// TestRoot checks PermitRootLogin, with a database that calls the user of
// the test root.
func TestRoot(t *testing.T) {
	for _, c := range []struct {
		value, opts string
		ok          bool
	}{
		{"", "", false}, {"no", "", false}, {"yes", "", true}, {"prohibit-password", "", true},
		{"forced-commands-only", "", false}, {"forced-commands-only", `command="x"`, true},
	} {
		f := &file{}
		if c.value != "" {
			if err := f.option("PermitRootLogin=" + c.value); err != nil {
				t.Fatal(err)
			}
		}
		var opts []string
		if c.opts != "" {
			opts = []string{c.opts}
		}
		g, err := parseOptions(opts, time.UTC)
		if err != nil {
			t.Fatal(err)
		}
		if got := rootAllowed(f.settings(nil), g); got != c.ok {
			t.Errorf("%q with %q = %t, want %t", c.value, c.opts, got, c.ok)
		}
	}
	e := newEnv(t)
	if os.Getuid() == 0 {
		return
	}
	e.uid = 0
	// The files belong to another user than root here, so the modes are off.
	e.start("StrictModes no")
	hailSSH(e, "", target, "echo in").want(t, 255, "", denied)
	if !strings.Contains(e.log.String(), "ROOT LOGIN REFUSED") {
		t.Errorf("log %q", e.log)
	}
}

// echoServer sends each byte back. It returns its port.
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
	return portOf(l.Addr())
}

func roundTrip(t *testing.T, port int, text string) error {
	t.Helper()
	var c net.Conn
	var err error
	for range 100 {
		if c, err = applet.SystemHost().Sockets.Dial(t.Context(), "tcp4", "", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), time.Second); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil {
		return err
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	if _, err := io.WriteString(c, text); err != nil {
		return err
	}
	buf := make([]byte, len(text))
	if n, err := io.ReadFull(c, buf); err != nil || string(buf) != text {
		return fmt.Errorf("got %q: %w", buf[:n], err)
	}
	return nil
}

// TestForward forwards connections, and refuses those that the
// configuration or the key does not allow.
func TestForward(t *testing.T) {
	clients(t, func(t *testing.T, e *env, run client) {
		echo := echoServer(t)
		key := e.read("id.pub")
		e.start()
		stdio := fmt.Sprintf("127.0.0.1:%d", echo)
		run(e, "ping", "-W", stdio, target).want(t, 0, "ping", "")
		run(e, "", "-W", "127.0.0.1:1", target).want(t, 255, "", "Connection refused")
		// The session of the client waits while the test uses the port.
		remote := freePort(t)
		done := make(chan result, 1)
		go func() {
			done <- run(e, "", "-R", fmt.Sprintf("%d:127.0.0.1:%d", remote, echo), target, "sleep 1; echo end")
		}()
		if err := roundTrip(t, remote, "back"); err != nil {
			t.Errorf("-R: %v", err)
		}
		(<-done).want(t, 0, "end\n", "")
		run(e, "", "-R", fmt.Sprintf("0:127.0.0.1:%d", echo), target, "echo on").want(t, 0, "on\n", "Allocated port ")
		for _, opts := range []string{"no-port-forwarding", "restrict", `permitopen="127.0.0.1:1"`} {
			e.authorize(opts, key)
			run(e, "ping", "-W", stdio, target).want(t, 255, "", "administratively prohibited")
		}
		e.authorize(fmt.Sprintf(`permitopen="%s"`, stdio), key)
		run(e, "ping", "-W", stdio, target).want(t, 0, "ping", "")
		e.authorize(`permitlisten="1"`, key)
		run(e, "", "-o", "ExitOnForwardFailure=yes", "-R", fmt.Sprintf("%d:x:1", remote), target, "true").want(t, 255, "", "remote port forwarding failed for listen port")
		e.authorize("", key)
		for _, line := range []string{"AllowTcpForwarding no", "AllowTcpForwarding remote", "DisableForwarding yes", "PermitOpen none", "PermitOpen 127.0.0.1:1"} {
			e.start(line)
			run(e, "ping", "-W", stdio, target).want(t, 255, "", "administratively prohibited")
		}
	})
}

// TestAgentForward checks the socket of the agent in a session.
func TestAgentForward(t *testing.T) {
	e := newEnv(t)
	e.start()
	list, want := `test -S "$SSH_AUTH_SOCK" && ls -ld "${SSH_AUTH_SOCK%/*}" | cut -c1-10`, "drwx------\n"
	if runtime.GOOS == "windows" {
		// The shell of Git does not know a socket of Windows, or its mode.
		list, want = `test -n "$SSH_AUTH_SOCK" && ls "${SSH_AUTH_SOCK%/*}" | wc -l`, "1\n"
	}
	hailSSH(e, "", "-A", target, list).want(t, 0, want, "")
	hailSSH(e, "", target, list).want(t, 1, "", "")
	// The client can end before the server removed the folder.
	var dirs []string
	for range 500 {
		if dirs, _ = filepath.Glob(filepath.Join(e.home, "ssh-*")); len(dirs) == 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if len(dirs) != 0 {
		t.Errorf("the folder of the socket stayed: %q", dirs)
	}
	e.start("AllowAgentForwarding no")
	hailSSH(e, "", "-A", target, list).want(t, 1, "", "")
}

// TestLimits checks the bounds of a client before its login.
func TestLimits(t *testing.T) {
	e := newEnv(t)
	e.start("LoginGraceTime 1", "MaxStartups 1", "MaxAuthTries 2")
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(e.port))
	dial := func() net.Conn {
		c, err := applet.SystemHost().Sockets.Dial(t.Context(), "tcp4", "", address, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		_ = c.SetDeadline(time.Now().Add(10 * time.Second))
		return c
	}
	first := dial()
	defer first.Close()
	time.Sleep(100 * time.Millisecond)
	second := dial()
	defer second.Close()
	if got, _ := io.ReadAll(second); string(got) != "Not allowed at this time\r\n" {
		t.Errorf("the second client got %q", got)
	}
	start := time.Now()
	if _, err := io.Copy(io.Discard, first); err != nil && !strings.Contains(err.Error(), "reset") {
		t.Errorf("the first client: %v", err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("the login could take %v", d)
	}
	time.Sleep(50 * time.Millisecond)
	// Two wrong keys end the connection before the right one.
	e.key("a")
	e.key("b")
	hailSSH(e, "", "-i", e.path("a"), target, "echo in").want(t, 0, "in\n", "")
	id := e.read("id")
	e.write("id", e.read("a"), 0o600)
	e.write("id.pub", e.read("a.pub"), 0o600)
	e.write("c", id, 0o600)
	if r := hailSSH(e, "", "-i", e.path("b"), "-i", e.path("c"), target, "echo in"); r.status != 255 {
		t.Errorf("the third key: status %d, stdout %q", r.status, r.stdout)
	}
}

// TestHostKey checks that sshd refuses a key of the host that others can
// read, and that the end of the server gives the status of a signal.
func TestHostKey(t *testing.T) {
	e := newEnv(t)
	if runtime.GOOS != "windows" {
		if err := os.Chmod(e.path("host"), 0o640); err != nil {
			t.Fatal(err)
		}
		stderr := &lockedBuffer{}
		res := SSHD.Run(t.Context(), e.invocation(strings.NewReader(""), io.Discard, stderr, nil, "sshd", "-D", "-f", "none", "-h", e.path("host")))
		if res.Status != 1 || !strings.Contains(stderr.String(), "UNPROTECTED") {
			t.Errorf("status %d, stderr %q", res.Status, stderr)
		}
	}
	stderr := &lockedBuffer{}
	res := SSHD.Run(t.Context(), e.invocation(strings.NewReader(""), io.Discard, stderr, nil, "sshd", "-Z"))
	if res.Status != 1 || !strings.HasPrefix(stderr.String(), "unknown option -- Z\r\n") || !strings.HasSuffix(stderr.String(), usageText) {
		t.Errorf("status %d, stderr %q", res.Status, stderr)
	}
}

// TestEnd checks that the end of the server gives SIGHUP to a program, and
// that -d serves one client.
func TestEnd(t *testing.T) {
	e := newEnv(t)
	e.start()
	done := make(chan result, 1)
	go func() {
		done <- hailSSH(e, "", target, "trap 'echo hup > hup; exit' HUP; sleep 20 & echo > ready; (trap '' HUP; exec sleep 8) & wait")
	}()
	for range 200 {
		if _, err := os.Stat(filepath.Join(e.home, "ready")); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	start := time.Now()
	e.stop()
	// A child that ignores the signal does not hold the server.
	if d := time.Since(start); d > 6*time.Second {
		t.Errorf("the end took %v", d)
	}
	if r := <-done; r.status != 255 {
		t.Errorf("status %d, stderr %q", r.status, r.stderr)
	}
	// Windows has no SIGHUP, and the program ends at once.
	if data, err := os.ReadFile(filepath.Join(e.home, "hup")); runtime.GOOS == "windows" {
		t.Logf("hup holds %q", data)
	} else if err != nil || string(data) != "hup\n" {
		t.Errorf("the program got no SIGHUP: %q, %v", data, err)
	}
	e.port = freePort(t)
	e.write("known_hosts", fmt.Sprintf("[127.0.0.1]:%d %s", e.port, e.read("host.pub")), 0o600)
	log := &lockedBuffer{}
	ended := make(chan int, 1)
	inv := e.invocation(strings.NewReader(""), io.Discard, log, nil, "sshd", "-d", "-f", "none", "-h", e.path("host"),
		"-o", "ListenAddress=127.0.0.1", "-o", "PidFile=none", "-p", strconv.Itoa(e.port))
	go func() { ended <- SSHD.Run(t.Context(), inv).Status }()
	for range 200 {
		if strings.Contains(log.String(), "listening") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	hailSSH(e, "", target, "echo once").want(t, 0, "once\n", "")
	select {
	case st := <-ended:
		if st != 0 {
			t.Errorf("-d ended with %d", st)
		}
	case <-time.After(10 * time.Second):
		t.Error("-d goes on after one client")
	}
}

// TestSignal sends signals to sshd as a process. sshd ends in order: it
// removes the file of its process ID, and the program of a session gets
// SIGHUP. The statuses are those of sshd of OpenSSH 10.6p2. That one starts
// again after SIGHUP, and leaves the file after SIGINT.
func TestSignal(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no signals for another process")
	}
	for _, tt := range []struct {
		name   string
		sig    syscall.Signal
		status int
	}{
		{"TERM", syscall.SIGTERM, 0},
		{"QUIT", syscall.SIGQUIT, 255},
		{"HUP", syscall.SIGHUP, -1},
		{"INT", syscall.SIGINT, -1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)
			self, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			e.port = freePort(t)
			e.write("known_hosts", fmt.Sprintf("[127.0.0.1]:%d %s", e.port, e.read("host.pub")), 0o600)
			pidFile := e.path("pid")
			cmd := exec.Command(self, "-D", "-e", "-f", "none", "-h", e.path("host"),
				"-o", "PidFile="+pidFile, "-o", "ListenAddress=127.0.0.1", "-p", strconv.Itoa(e.port))
			cmd.Args[0], cmd.Env = "sshd", append(os.Environ(), homeVar+"="+e.home)
			log := &lockedBuffer{}
			cmd.Stderr, cmd.WaitDelay = log, time.Second
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			ended := make(chan struct{})
			go func() {
				defer close(ended)
				_ = cmd.Wait()
			}()
			t.Cleanup(func() {
				_ = cmd.Process.Kill()
				<-ended
			})
			wait := func(what string, ok func() bool) {
				t.Helper()
				for range 500 {
					if ok() {
						return
					}
					time.Sleep(10 * time.Millisecond)
				}
				t.Fatalf("%s; the log of sshd:\n%s", what, log)
			}
			holds := func(name, want string) func() bool {
				return func() bool {
					data, err := os.ReadFile(name)
					return err == nil && string(data) == want
				}
			}
			wait("no process ID in the file", holds(pidFile, fmt.Sprintf("%d\n", cmd.Process.Pid)))
			done := make(chan result, 1)
			go func() {
				// sh of NetBSD writes "Hangup" before it runs the trap. The connection
				// is gone by then, and SIGPIPE would end the shell.
				done <- hailSSH(e, "", target, "exec 2>/dev/null; trap 'echo hup > hup; exit' HUP; echo ready > ready; i=0; while [ $i -lt 200 ]; do sleep 0.1; i=$((i+1)); done")
			}()
			wait("the program does not run", holds(filepath.Join(e.home, "ready"), "ready\n"))
			if err := cmd.Process.Signal(tt.sig); err != nil {
				t.Fatal(err)
			}
			select {
			case <-ended:
			case <-time.After(10 * time.Second):
				t.Fatalf("sshd goes on after the signal; its log:\n%s", log)
			}
			// ExitCode is -1 after the end by a signal.
			if got := cmd.ProcessState.ExitCode(); got != tt.status {
				t.Errorf("got the end %v, want the status %d", cmd.ProcessState, tt.status)
			}
			if want := fmt.Sprintf("Received signal %d; terminating.", int(tt.sig)); !strings.Contains(log.String(), want) {
				t.Errorf("the log has no line %q:\n%s", want, log)
			}
			if _, err := os.Stat(pidFile); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("the file of the process ID stays: %v", err)
			}
			wait("the program got no SIGHUP", holds(filepath.Join(e.home, "hup"), "hup\n"))
			if r := <-done; r.status != 255 {
				t.Errorf("the client got the status %d: %s", r.status, r.stderr)
			}
		})
	}
}
