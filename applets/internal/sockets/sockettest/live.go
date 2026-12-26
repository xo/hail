//go:build linux && !tinygo

// Package sockettest compares ss and netstat with their references on real
// sockets, in a network namespace of their own.
package sockettest

import (
	"bytes"
	"context"
	"fmt"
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

// childVar tells the test that it runs inside the namespace.
const childVar = "HAIL_SOCKETS_CHILD"

// Live starts the test that calls it again in a namespace, opens sockets
// there, and compares the applet cmd with the program of its name on PATH for
// each command line of runs. The caller checks first that the program is the
// reference. It skips the test when the system makes no namespace.
func Live(t *testing.T, cmd *applet.Command, runs []string) {
	t.Helper()
	if os.Getenv(childVar) == "" {
		if out, err := exec.Command("unshare", "-rn", "ip", "link", "set", "lo", "up").CombinedOutput(); err != nil {
			t.Skipf("no namespace: %v: %s", err, out)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
		defer cancel()
		c := exec.CommandContext(ctx, "unshare", "-rn", os.Args[0], "-test.run", "^"+t.Name()+"$", "-test.timeout", "50s")
		c.Env = append(os.Environ(), childVar+"=1", "LC_ALL=C.UTF-8")
		if out, err := c.CombinedOutput(); err != nil {
			t.Errorf("in the namespace: %v\n%s", err, out)
		}
		return
	}
	if out, err := exec.Command("ip", "link", "set", "lo", "up").CombinedOutput(); err != nil {
		t.Fatalf("ip: %v: %s", err, out)
	}
	open(t)
	for _, run := range runs {
		// A socket of another program can appear between the two runs, so a
		// difference must show more than once.
		var want, got string
		for range 3 {
			want, got = reference(t, run), hail(t, cmd, run)
			if want == got {
				break
			}
		}
		if want != got {
			t.Errorf("%s\ngot:\n%s\nwant:\n%s", run, got, want)
		}
	}
}

// open opens a set of sockets for the time of the test.
func open(t *testing.T) {
	t.Helper()
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	var held []any
	pair := func(network, addr string) {
		l, err := net.Listen(network, addr)
		must(err)
		c, err := net.Dial(network, l.Addr().String())
		must(err)
		s, err := l.Accept()
		must(err)
		_, err = s.Write([]byte("hello"))
		must(err)
		held = append(held, l, c, s)
		t.Cleanup(func() { _, _, _ = l.Close(), c.Close(), s.Close() })
	}
	pair("tcp4", "127.0.0.1:22")
	pair("tcp6", "[::1]:443")
	pair("tcp", ":8080")
	pair("unix", filepath.Join(t.TempDir(), "s"))
	pair("unix", "@hail-sockettest")
	for _, addr := range []string{"127.0.0.1:53", "[::1]:123"} {
		p, err := net.ListenPacket("udp", addr)
		must(err)
		c, err := net.Dial("udp", addr)
		must(err)
		held = append(held, p, c)
		t.Cleanup(func() { _, _ = p.Close(), c.Close() })
	}
	if r, err := net.ListenPacket("ip4:200", "127.0.0.1"); err == nil {
		held = append(held, r)
		t.Cleanup(func() { _ = r.Close() })
	}
	t.Logf("%d sockets", len(held))
}

// text returns what a run gave as one text.
func text(stdout, stderr string, status int) string {
	return fmt.Sprintf("%s%sstatus %d", stdout, stderr, status)
}

// reference runs the command line run with the program on PATH.
func reference(t *testing.T, run string) string {
	t.Helper()
	args := strings.Fields(run)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, args[0], args[1:]...)
	var stdout, stderr bytes.Buffer
	c.Stdout, c.Stderr = &stdout, &stderr
	if err := c.Run(); c.ProcessState == nil || ctx.Err() != nil {
		t.Fatalf("%s: %v", run, err)
	}
	return text(stdout.String(), stderr.String(), c.ProcessState.ExitCode())
}

// hail runs the command line run with the applet, on the real system.
func hail(t *testing.T, cmd *applet.Command, run string) string {
	t.Helper()
	var stdout, stderr bytes.Buffer
	res := cmd.Run(t.Context(), &applet.Invocation{
		Applet: cmd.Name, Args: strings.Fields(run), Env: applet.Environ(os.Environ()), Dir: "/", FS: vfs.OS(), Host: applet.SystemHost(),
		Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr,
	})
	return text(stdout.String(), stderr.String(), res.Status)
}
