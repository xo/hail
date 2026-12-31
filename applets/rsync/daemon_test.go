//go:build !tinygo && !js && !wasip1

package rsync

import (
	"bufio"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// fakeDaemon is a daemon with the module mod, which is the directory src of
// the place, and the module up, which is dst and needs a password.
type fakeDaemon struct {
	l *lab
	// greeting is the first line.
	greeting string
	// digest is the way to hash the password.
	digest int
	// proxy is true when the client has to ask for a connection first.
	proxy bool
	// line goes out in place of everything after the greeting, count times.
	line  string
	count int
}

const greeting = "@RSYNCD: 32.0 sha512 sha256 sha1 md5 md4"

// listen starts the daemon, and returns its port.
func (d *fakeDaemon) listen(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_ = c.SetDeadline(time.Now().Add(time.Minute))
			if err := d.serve(t.Context(), c); err != nil {
				t.Logf("the daemon: %v", err)
			}
			_ = c.Close()
		}
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		<-ended
	})
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	return port
}

func (d *fakeDaemon) serve(ctx context.Context, c net.Conn) error {
	r := bufio.NewReader(c)
	line := func() (string, error) {
		s, err := r.ReadString('\n')
		return strings.TrimRight(s, "\r\n"), err
	}
	if d.proxy {
		s, err := line()
		if err != nil || !strings.HasPrefix(s, "CONNECT far.example:") {
			_, _ = io.WriteString(c, "HTTP/1.0 403 no\r\n\r\n")
			return fmt.Errorf("the proxy got %q, %v", s, err)
		}
		for s != "" && err == nil {
			s, err = line()
		}
		_, _ = io.WriteString(c, "HTTP/1.0 200 yes\r\nServer: x\r\n\r\n")
	}
	_, _ = io.WriteString(c, d.greeting+"\n")
	hello, err := line()
	if err != nil || !strings.HasPrefix(hello, "@RSYNCD: ") {
		return fmt.Errorf("the greeting of the client is %q, %v", hello, err)
	}
	module, err := line()
	if err != nil {
		return err
	}
	if d.line != "" {
		for range d.count {
			if _, err := io.WriteString(c, d.line); err != nil {
				return err
			}
		}
		return nil
	}
	_, _ = io.WriteString(c, "Hello\x1b[31m\n")
	switch module {
	case "":
		_, _ = io.WriteString(c, "mod            \tthe files\nup             \t\n@RSYNCD: EXIT\n")
		return nil
	case "mod":
	case "up":
		_, _ = io.WriteString(c, "@RSYNCD: AUTHREQD chAllenge+/\n")
		got, err := line()
		if err != nil {
			return err
		}
		h := digests[d.digest].make()
		_, _ = io.WriteString(h, "s3cretchAllenge+/")
		if got != "ada "+strings.TrimRight(base64.StdEncoding.EncodeToString(h.Sum(nil)), "=") {
			_, _ = io.WriteString(c, "@ERROR: auth failed on module up\n")
			return nil
		}
	default:
		_, _ = io.WriteString(c, "@ERROR: Unknown module\n")
		return nil
	}
	_, _ = io.WriteString(c, "@RSYNCD: OK\n")
	words := func() (args []string, err error) {
		for {
			s, err := r.ReadString(0)
			if err != nil || s == "\x00" {
				return args, err
			}
			args = append(args, strings.TrimSuffix(s, "\x00"))
		}
	}
	args, err := words()
	if err != nil {
		return err
	}
	inv := &applet.Invocation{
		Args: append([]string{"rsync"}, args...), Applet: "rsync", Stdin: r, Stdout: c, Stderr: io.Discard,
		FS: vfs.OS(), Dir: d.l.dir, Env: applet.Environ{"LC_ALL=C"}, Umask: 0o22, Host: applet.SystemHost(),
	}
	a := &app{ctx: ctx, inv: inv, o: newOptions(inv.Numbers), begun: inv.Now()}
	a.rep = &reporter{out: io.Discard, err: io.Discard, o: a.o, now: inv.Now, zone: inv.Zone()}
	p := &parser{o: a.o, now: a.begun}
	if err := p.parse(args); err != nil {
		return err
	}
	if a.o.protect == 1 {
		// The arguments come in a list of their own, after the name.
		more, err := words()
		if err != nil {
			return err
		}
		if err := p.parse(more[1:]); err != nil {
			return err
		}
	}
	if err := a.o.settle(); err != nil {
		return err
	}
	paths := p.args[1:]
	for i, arg := range paths {
		name, rest, _ := strings.Cut(arg, "/")
		paths[i] = map[string]string{"mod": "src", "up": "dst"}[name] + "/" + rest
	}
	s := a.session(a.o, r, c, a.o.sender)
	s.known, s.version = true, 32
	if err := s.serve(paths); err != nil {
		return err
	}
	return guard(s.conn.flush)
}

func (l *lab) small(t *testing.T) {
	t.Helper()
	for _, d := range []string{"src", "dst", "got"} {
		if err := os.RemoveAll(filepath.Join(l.dir, d)); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Unix(1_500_000_000, 0)
	for _, name := range []string{"src/a", "src/d/b c", "src/d/deep/x", "dst/old"} {
		p := filepath.Join(l.dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"src/d/deep", "src/d", "src"} {
		if err := os.Chtimes(filepath.Join(l.dir, name), old, old); err != nil {
			t.Fatal(err)
		}
	}
}

// runWith runs hail with more variables.
func (l *lab) runWith(env []string, args ...string) answer {
	l.t.Helper()
	ctx, cancel := context.WithTimeout(l.t.Context(), time.Minute)
	defer cancel()
	c := l.command(ctx, l.hail, args...)
	c.Env = append(c.Env, env...)
	var stdout, stderr strings.Builder
	c.Stdout, c.Stderr = &stdout, &stderr
	if err := c.Run(); c.ProcessState == nil {
		l.t.Fatal(err)
	}
	return answer{stdout.String(), stderr.String(), c.ProcessState.ExitCode()}
}

// TestDaemonLines speaks with a daemon of the test.
func TestDaemonLines(t *testing.T) {
	l := newLab(t)
	secret := []string{"RSYNC_PASSWORD=s3cret", "USER=ada"}
	for _, c := range []struct {
		name string
		d    fakeDaemon
		env  []string
		// args is the command line. PORT is the port of the daemon.
		args   string
		status int
		// text is in the output, and same names the directory that is then
		// the same as src.
		text, same string
	}{
		{"list of the modules", fakeDaemon{}, nil, "127.0.0.1::", 0, "mod            \tthe files\n", ""},
		{"message of the day", fakeDaemon{}, nil, "127.0.0.1::", 0, `Hello\#033[31m`, ""},
		{"a list without the message", fakeDaemon{}, nil, "--no-motd rsync://127.0.0.1/", 0, "", ""},
		{"list of a module", fakeDaemon{}, nil, "-r rsync://127.0.0.1/mod", 0, " d/deep/x\n", ""},
		{"pull", fakeDaemon{}, nil, "-a 127.0.0.1::mod/ got", 0, "", "got"},
		{"pull of the whole module", fakeDaemon{}, nil, "-a rsync://127.0.0.1:PORT/mod got", 0, "", "got"},
		{"pull with -s", fakeDaemon{}, nil, "-as 127.0.0.1::mod got", 0, "", "got"},
		{"push with a password", fakeDaemon{}, secret, "-a --delete src/ 127.0.0.1::up", 0, "", "dst"},
		{"push with SHA-256", fakeDaemon{greeting: "@RSYNCD: 31.0 sha256 md5", digest: 1}, secret, "-a --delete src/ 127.0.0.1::up/", 0, "", "dst"},
		{"push with SHA-1", fakeDaemon{greeting: "@RSYNCD: 31.0 sha1 md4", digest: 2}, secret, "-a --delete src/ 127.0.0.1::up/", 0, "", "dst"},
		{"push without names of digests", fakeDaemon{greeting: "@RSYNCD: 31.0", digest: 3}, secret, "-a --delete src/ 127.0.0.1::up/", 0, "", "dst"},
		{"push with MD4", fakeDaemon{greeting: "@RSYNCD: 31.0 md4", digest: 4}, secret, "-a --delete src/ ada@127.0.0.1::up/", 0, "", "dst"},
		{"a file with the password", fakeDaemon{}, nil, "-a --delete --password-file=pass src/ ada@127.0.0.1::up/", 0, "", "dst"},
		{"a wrong password", fakeDaemon{}, []string{"RSYNC_PASSWORD=x"}, "-a src/ ada@127.0.0.1::up/", exitStart, "@ERROR: auth failed on module up", ""},
		{"a wrong user", fakeDaemon{}, secret, "-a src/ bob@127.0.0.1::up/", exitStart, "@ERROR: auth failed on module up", ""},
		{"no such module", fakeDaemon{}, nil, "-a 127.0.0.1::x got", exitStart, "@ERROR: Unknown module", ""},
		{"through a proxy", fakeDaemon{proxy: true}, []string{"RSYNC_PROXY=127.0.0.1:PORT"}, "-a far.example::mod/ got", 0, "", "got"},
		{"a proxy that says no", fakeDaemon{proxy: true}, []string{"RSYNC_PROXY=127.0.0.1:PORT"}, "-a other.example::mod/ got", exitSocket, "403", ""},
		{"no greeting", fakeDaemon{greeting: "SSH-2.0-x"}, nil, "127.0.0.1::", exitStart, "greeting", ""},
		{"a protocol that is too old", fakeDaemon{greeting: "@RSYNCD: 26"}, nil, "-a 127.0.0.1::mod got", exitProtocol, "26", ""},
		{"no digest that hail knows", fakeDaemon{greeting: "@RSYNCD: 32.0 crc"}, secret, "-a 127.0.0.1::up got", exitStart, "digest", ""},
		{"a line without end", fakeDaemon{line: strings.Repeat("a", 4096), count: 100}, nil, "127.0.0.1::", exitStream, "too long", ""},
		{"the end in the middle", fakeDaemon{line: "x", count: 1}, nil, "127.0.0.1::", exitStart, "closed", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			l := *l
			l.t = t
			l.small(t)
			if err := os.WriteFile(filepath.Join(l.dir, "pass"), []byte("s3cret\nmore\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			c.d.l = &l
			if c.d.greeting == "" {
				c.d.greeting = greeting
			}
			port := c.d.listen(t)
			args := []string{"--port=" + port}
			for _, arg := range strings.Fields(c.args) {
				args = append(args, strings.Replace(arg, "PORT", port, 1))
			}
			var env []string
			for _, v := range c.env {
				env = append(env, strings.Replace(v, "PORT", port, 1))
			}
			a := l.runWith(env, args...)
			if a.status != c.status || !strings.Contains(a.out+a.err, c.text) || strings.Contains(a.out+a.err, "\x1b") {
				t.Errorf("the status is %d, and must be %d with %q in\n%s%s", a.status, c.status, c.text, a.out, a.err)
			}
			if strings.Contains(c.args, "--no-motd") && strings.Contains(a.out, "Hello") {
				t.Error("the message of the day is there")
			}
			if c.same != "" {
				same(t, l.snapshot("src"), l.snapshot(c.same), trim)
			}
		})
	}
}

// TestDaemonReference copies from and to a daemon of the reference.
func TestDaemonReference(t *testing.T) {
	l := newLab(t)
	if l.reference == "" {
		t.Skip("the host has no rsync 3")
	}
	l.small(t)
	// The port is free now, and can only be taken by chance.
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	_ = ln.Close()
	conf := fmt.Sprintf("use chroot = no\naddress = 127.0.0.1\nport = %s\nlog file = %s\n[mod]\npath = %s\n[up]\npath = %s\nread only = no\nauth users = ada\nsecrets file = %s\n",
		port, l.path("log"), l.path("src"), l.path("dst"), l.path("secrets"))
	if os.Getuid() == 0 {
		conf = "uid = 0\ngid = 0\n" + conf
	}
	for name, data := range map[string]string{"conf": conf, "secrets": "ada:s3cret\n"} {
		if err := os.WriteFile(filepath.Join(l.dir, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	d := exec.CommandContext(ctx, l.reference, "--daemon", "--no-detach", "--config="+l.path("conf"))
	if err := d.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cancel()
		_ = d.Wait()
	})
	if !l.wait(func() bool {
		c, err := net.Dial("tcp4", "127.0.0.1:"+port)
		if err == nil {
			_ = c.Close()
		}
		return err == nil
	}) {
		t.Fatal("the daemon does not answer")
	}
	env := []string{"RSYNC_PASSWORD=s3cret"}
	for _, c := range []struct{ args, same string }{
		{"-a 127.0.0.1::mod got", "got"},
		{"-a --protocol=30 127.0.0.1::mod/ got", "got"},
		{"-a --protocol=29 127.0.0.1::mod/ got", "got"},
		{"-az --delete --protocol=29 src/ ada@127.0.0.1::up/", "dst"},
		{"-az --protocol=28 127.0.0.1::mod/ got", "got"},
		{"-az --delete --protocol=28 src/ ada@127.0.0.1::up/", "dst"},
		{"-az --protocol=27 127.0.0.1::mod/ got", "got"},
		{"-az --delete --protocol=27 src/ ada@127.0.0.1::up/", "dst"},
		{"-az --protocol=31 127.0.0.1::mod/ got", "got"},
		{"-azs 127.0.0.1::mod/ got", "got"},
		{"-aR 127.0.0.1::mod/a 127.0.0.1::mod/d got", ""},
		{"-a --delete src/ ada@127.0.0.1::up", "dst"},
		{"-az --delete --protocol=30 src/ ada@127.0.0.1::up/", "dst"},
		{"-as --delete-after src/ ada@127.0.0.1::up/", "dst"},
	} {
		t.Run(strings.NewReplacer("/", "_", ":", "-").Replace(c.args), func(t *testing.T) {
			l := *l
			l.t = t
			l.small(t)
			a := l.runWith(env, append([]string{"--port=" + port}, strings.Fields(c.args)...)...)
			if a.status != 0 {
				t.Fatalf("the status is %d: %s%s", a.status, a.out, a.err)
			}
			if c.same != "" {
				same(t, l.snapshot("src"), l.snapshot(c.same), trim)
			} else if _, err := os.Stat(filepath.Join(l.dir, "got/d/deep/x")); err != nil {
				t.Error(err)
			}
		})
	}
}
