package nc

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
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

// TestGolden runs the cases of nc and compares the answers with OpenBSD
// netcat.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Nc)
}

// TestGoldenNetcat runs the cases of netcat, the same program.
func TestGoldenNetcat(t *testing.T) {
	applettest.GoldenFile(t, Netcat, "netcat")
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

// result is the end of a run of nc.
type result struct {
	status         int
	stdout, stderr string
}

// runNC runs args with the applet when cmd is not nil, and with the program
// on PATH when it is nil, with stdin as the standard input.
func runNC(t *testing.T, cmd *applet.Command, stdin io.Reader, args ...string) result {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	stdout, stderr := &lockedBuffer{}, &lockedBuffer{}
	inv := &applet.Invocation{
		Args: args, Stdin: stdin, Stdout: stdout, Stderr: stderr,
		FS: vfs.OS(), Dir: dir, Env: applet.Environ{"LC_ALL=C", "PATH=" + os.Getenv("PATH")},
		Umask: 0o22, Host: applet.SystemHost(), Runner: &applet.ProcessRunner{Umask: 0o22, Starter: self},
		Applet: "nc",
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var res applet.Result
	if cmd != nil {
		res = cmd.Run(ctx, inv)
	} else {
		r, err := inv.Runner.Run(ctx, inv, args)
		if err != nil {
			t.Skipf("%q: %v", args, err)
		}
		res = r
	}
	st := res.Status
	if res.Signal != 0 {
		st = 128 + int(res.Signal)
	}
	return result{st, stdout.String(), stderr.String()}
}

// sockets reports whether the build can open sockets.
func sockets(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "js" || runtime.GOOS == "wasip1" || runtime.GOOS == "wasip2" {
		t.Skip("the build has no sockets")
	}
}

// testSockets returns the sockets of the system, which the servers and the
// clients of the tests use, so that a build by TinyGo tests them too.
func testSockets(t *testing.T) applet.Sockets {
	t.Helper()
	return applet.SystemHost().Sockets
}

// testContext returns a context that ends with the test, which closes the
// sockets of the test.
func testContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	return ctx
}

// portOf returns the port of the address a.
func portOf(t *testing.T, a net.Addr) int {
	t.Helper()
	_, p, err := net.SplitHostPort(a.String())
	if err != nil {
		t.Fatal(err)
	}
	n, err := strconv.Atoi(p)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// echoServer accepts one connection on 127.0.0.1, reads what the client
// sends until it shuts its side, and answers reply. It returns the port and
// a channel with what it read.
func echoServer(t *testing.T, reply string) (int, <-chan string) {
	t.Helper()
	l, err := testSockets(t).Listen(testContext(t), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	got := make(chan string, 1)
	go func() {
		c, err := l.Accept()
		if err != nil {
			got <- ""
			return
		}
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(10 * time.Second))
		b, _ := io.ReadAll(c)
		_, _ = io.WriteString(c, reply)
		got <- string(b)
	}()
	return portOf(t, l.Addr()), got
}

// freePort returns a port of TCP on 127.0.0.1 that no one listens on.
func freePort(t *testing.T, network string) int {
	t.Helper()
	if network == "udp" {
		p, err := testSockets(t).ListenPacket(testContext(t), "udp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		return portOf(t, p.LocalAddr())
	}
	l, err := testSockets(t).Listen(testContext(t), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return portOf(t, l.Addr())
}

// dialRetry connects to address, and tries again while nc starts to
// listen.
func dialRetry(t *testing.T, network, address string) net.Conn {
	t.Helper()
	for range 200 {
		c, err := testSockets(t).Dial(testContext(t), network, "", address, 0)
		if err == nil {
			return c
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("nothing listens on %s", address)
	return nil
}

func TestConnect(t *testing.T) {
	sockets(t)
	port, got := echoServer(t, "world\n")
	r := runNC(t, Nc, strings.NewReader("hello\n"), "nc", "-N", "127.0.0.1", strconv.Itoa(port))
	if r.status != 0 || r.stdout != "world\n" || r.stderr != "" {
		t.Errorf("nc = %+v", r)
	}
	if s := <-got; s != "hello\n" {
		t.Errorf("the server read %q", s)
	}
}

func TestConnectCRLF(t *testing.T) {
	sockets(t)
	port, got := echoServer(t, "")
	r := runNC(t, Nc, strings.NewReader("a\nb\n"), "nc", "-N", "-C", "127.0.0.1", strconv.Itoa(port))
	if r.status != 0 {
		t.Errorf("nc = %+v", r)
	}
	if s := <-got; s != "a\r\nb\r\n" {
		t.Errorf("the server read %q", s)
	}
}

func TestListen(t *testing.T) {
	sockets(t)
	port := freePort(t, "tcp")
	done := make(chan result, 1)
	go func() {
		done <- runNC(t, Nc, strings.NewReader("from nc\n"), "nc", "-l", "-p", strconv.Itoa(port))
	}()
	c := dialRetry(t, "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	if _, err := io.WriteString(c, "from client\n"); err != nil {
		t.Fatal(err)
	}
	_ = c.(interface{ CloseWrite() error }).CloseWrite()
	b, _ := io.ReadAll(c)
	_ = c.Close()
	r := <-done
	if r.status != 0 || r.stdout != "from client\n" {
		t.Errorf("nc = %+v", r)
	}
	if string(b) != "from nc\n" {
		t.Errorf("the client read %q", b)
	}
}

func TestScan(t *testing.T) {
	sockets(t)
	open, _ := echoServer(t, "")
	closed := freePort(t, "tcp")
	r := runNC(t, Nc, strings.NewReader(""), "nc", "-zv", "127.0.0.1", strconv.Itoa(open))
	want := fmt.Sprintf("Connection to 127.0.0.1 %d port [tcp/*] succeeded!\n", open)
	if r.status != 0 || r.stderr != want {
		t.Errorf("an open port: %+v, want %q", r, want)
	}
	r = runNC(t, Nc, strings.NewReader(""), "nc", "-zv", "127.0.0.1", strconv.Itoa(closed))
	want = fmt.Sprintf("nc: connect to 127.0.0.1 port %d (tcp) failed: Connection refused\n", closed)
	if r.status != 1 || (runtime.GOOS != "windows" && r.stderr != want) {
		t.Errorf("a closed port: %+v, want %q", r, want)
	}
}

func TestUDP(t *testing.T) {
	sockets(t)
	p, err := testSockets(t).ListenPacket(testContext(t), "udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	got := make(chan string, 1)
	go func() {
		_ = p.SetDeadline(time.Now().Add(10 * time.Second))
		buf := make([]byte, 100)
		n, from, err := p.ReadFrom(buf)
		if err != nil {
			got <- ""
			return
		}
		_, _ = p.WriteTo([]byte("pong\n"), from)
		got <- string(buf[:n])
	}()
	port := portOf(t, p.LocalAddr())
	pr, pw := io.Pipe()
	done := make(chan result, 1)
	go func() {
		done <- runNC(t, Nc, pr, "nc", "-u", "-q", "1", "127.0.0.1", strconv.Itoa(port))
	}()
	_, _ = io.WriteString(pw, "ping\n")
	if s := <-got; s != "ping\n" {
		t.Errorf("the server read %q", s)
	}
	// The reply comes back before the input ends and -q counts.
	time.Sleep(200 * time.Millisecond)
	_ = pw.Close()
	r := <-done
	if r.status != 0 || r.stdout != "pong\n" {
		t.Errorf("nc = %+v", r)
	}
}

func TestListenUDP(t *testing.T) {
	sockets(t)
	port := freePort(t, "udp")
	pr, pw := io.Pipe()
	defer pw.Close()
	done := make(chan result, 1)
	go func() {
		// -w 3 and not 1: on a loaded host the loop below can stall for
		// longer than a second, and nc ends when it hears nothing for -w.
		done <- runNC(t, Nc, pr, "nc", "-u", "-l", "-w", "3", "-p", strconv.Itoa(port))
	}()
	c, err := testSockets(t).Dial(testContext(t), "udp", "", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	// nc reads its input once the first datagram names the peer. A
	// datagram before nc listens is lost, so send until nc answers.
	go func() { _, _ = io.WriteString(pw, "back\n") }()
	buf := make([]byte, 100)
	answered := false
	for range 100 {
		if _, err := io.WriteString(c, "hi\n"); err != nil {
			time.Sleep(25 * time.Millisecond)
			continue
		}
		_ = c.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
		n, err := c.Read(buf)
		if err == nil && string(buf[:n]) == "back\n" {
			answered = true
			break
		}
		// Before nc listens, a read fails at once with ECONNREFUSED,
		// so wait, or the tries end before nc starts.
		time.Sleep(25 * time.Millisecond)
	}
	if !answered {
		t.Fatal("nc did not answer")
	}
	_ = pw.Close()
	r := <-done
	if r.status != 0 || !strings.HasPrefix(r.stdout, "hi\n") || strings.Trim(r.stdout, "hi\n") != "" {
		t.Errorf("nc = %+v", r)
	}
}

func TestUnix(t *testing.T) {
	sockets(t)
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no sockets of Unix for nc")
	}
	sock := filepath.Join(t.TempDir(), "s")
	l, err := testSockets(t).Listen(testContext(t), "unix", sock)
	if err != nil {
		t.Skip(err)
	}
	defer l.Close()
	got := make(chan string, 1)
	go func() {
		c, err := l.Accept()
		if err != nil {
			got <- ""
			return
		}
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(10 * time.Second))
		b, _ := io.ReadAll(c)
		_, _ = io.WriteString(c, "unix\n")
		got <- string(b)
	}()
	r := runNC(t, Nc, strings.NewReader("over unix\n"), "nc", "-N", "-U", sock)
	if r.status != 0 || r.stdout != "unix\n" {
		t.Errorf("nc = %+v", r)
	}
	if s := <-got; s != "over unix\n" {
		t.Errorf("the server read %q", s)
	}
}

func TestKeep(t *testing.T) {
	sockets(t)
	port := freePort(t, "tcp")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stdout := &lockedBuffer{}
	inv := &applet.Invocation{
		Args: []string{"nc", "-k", "-l", "-p", strconv.Itoa(port)}, Stdin: strings.NewReader(""),
		Stdout: stdout, Stderr: io.Discard, FS: vfs.OS(), Dir: t.TempDir(),
		Env: applet.Environ{"LC_ALL=C"}, Host: applet.SystemHost(), Applet: "nc",
	}
	done := make(chan applet.Result, 1)
	go func() { done <- Nc.Run(ctx, inv) }()
	for i := range 2 {
		c := dialRetry(t, "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
		_, _ = fmt.Fprintf(c, "client %d\n", i)
		_ = c.Close()
	}
	want := "client 0\nclient 1\n"
	for range 200 {
		if stdout.String() == want {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("nc -k did not end with its context")
	}
	if got := stdout.String(); got != want {
		t.Errorf("nc -k wrote %q, want %q", got, want)
	}
}

// reference reports whether OpenBSD netcat is on PATH as nc.
func reference(t *testing.T) bool {
	t.Helper()
	found := false
	for _, d := range filepath.SplitList(os.Getenv("PATH")) {
		if _, err := os.Stat(filepath.Join(d, "nc")); err == nil {
			found = true
			break
		}
	}
	if !found {
		return false
	}
	r := runNC(t, nil, strings.NewReader(""), "nc", "-h")
	return strings.Contains(r.stderr, "OpenBSD netcat")
}

// TestReference runs OpenBSD netcat and the applet against the same
// listeners, and compares the answers.
func TestReference(t *testing.T) {
	sockets(t)
	if runtime.GOOS != "linux" {
		t.Skip("the comparison runs where OpenBSD netcat is on PATH, on Linux")
	}
	if !reference(t) {
		t.Skip("OpenBSD netcat is not on PATH as nc")
	}
	for _, cmd := range []*applet.Command{nil, Nc} {
		port, got := echoServer(t, "world\n")
		r := runNC(t, cmd, strings.NewReader("hello\n"), "nc", "-N", "127.0.0.1", strconv.Itoa(port))
		if r != (result{0, "world\n", ""}) {
			t.Errorf("%v: connect: %+v", cmd != nil, r)
		}
		if s := <-got; s != "hello\n" {
			t.Errorf("%v: the server read %q", cmd != nil, s)
		}
	}
	open, _ := echoServer(t, "")
	closed := freePort(t, "tcp")
	var want [2]result
	for i, cmd := range []*applet.Command{nil, Nc} {
		want[i] = runNC(t, cmd, strings.NewReader(""), "nc", "-zv", "127.0.0.1", fmt.Sprintf("%d", open), fmt.Sprintf("%d", closed))
		want[i].stderr = strings.ReplaceAll(want[i].stderr, fmt.Sprint(closed), "CLOSED")
	}
	if want[0] != want[1] {
		t.Errorf("a scan:\nnetcat: %+v\nthe applet: %+v", want[0], want[1])
	}
}
