package curl

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"net"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of curl and compares the answers with curl
// 8.24.0.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Curl)
}

// runApplet runs the applet with the arguments args in a file system in
// memory, and returns the status, the output and the error output.
func runApplet(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	inv := &applet.Invocation{
		Args: append([]string{"curl"}, args...), Stdin: strings.NewReader(""),
		Stdout: &stdout, Stderr: &stderr, FS: applettest.System(vfs.NewMem()), Dir: "/",
		Env: applet.Environ{"LC_ALL=C"}, Host: applet.SystemHost(),
		Applet: "curl", Direct: true,
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	res := Curl.Run(ctx, inv)
	return res.Status, stdout.String(), stderr.String()
}

// TestUnsupported checks that an option of curl that the applet lacks ends
// the applet with the status of an unknown option, and names the option
// (D64).
func TestUnsupported(t *testing.T) {
	for _, args := range [][]string{
		{"--cert", "c.pem", "https://127.0.0.1:1/"},
		{"-E", "c.pem", "https://127.0.0.1:1/"},
		{"-sZ", "http://127.0.0.1:1/"},
		{"--http2-prior-knowledge", "http://127.0.0.1:1/"},
		{"--limit-rate=1k", "http://127.0.0.1:1/"},
		{"--next", "http://127.0.0.1:1/"},
	} {
		st, out, errOut := runApplet(t, args...)
		if st != 2 || out != "" || !strings.Contains(errOut, "is not supported by the applet curl of hail") || !strings.Contains(errOut, strings.Split(args[0], "=")[0]) {
			t.Errorf("%q: %d %q %q", args, st, out, errOut)
		}
	}
}

// TestVersion checks the first line of --version, which scripts read, and
// the help.
func TestVersion(t *testing.T) {
	st, out, _ := runApplet(t, "--version")
	if st != 0 || !strings.HasPrefix(out, "curl 8.24.0\n") || !strings.Contains(out, "\nProtocols: http") {
		t.Errorf("--version: %d %q", st, out)
	}
	st, out, _ = runApplet(t, "-h")
	if st != 0 || !strings.Contains(out, "--write-out") {
		t.Errorf("-h: %d %q", st, out)
	}
}

// TestServer runs the applet against a server on 127.0.0.1 that the part
// Sockets of the host opens, so that it runs under Go and under TinyGo.
func TestServer(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	l, err := applet.SystemHost().Sockets.Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("no listener: %v", err)
	}
	task := applet.Go(func() {
		// three requests at most, so that the loop ends when the applet
		// is wrong
		for range 3 {
			c, err := l.Accept()
			if err != nil {
				return
			}
			serve(c)
		}
	})
	defer func() {
		cancel()
		l.Close()
		_ = task.Wait()
	}()
	addr := l.Addr().String()
	st, out, errOut := runApplet(t, "-si", "-H", "X-A: 1", "http://"+addr+"/p?q")
	want := "HTTP/1.1 200 OK\r\nContent-Type: text/plain\r\nx-mixed: Yes\r\nContent-Length: 18\r\n\r\nGET /p?q HTTP/1.1\n"
	if st != 0 || out != want {
		t.Errorf("-si: %d %q %q, want %q", st, out, errOut, want)
	}
	st, out, _ = runApplet(t, "-s", "-w", "%{http_code} %{content_type} %{size_download} %header{x-mixed}", "http://"+addr+"/w")
	if want := "GET /w HTTP/1.1\n200 text/plain 16 Yes"; st != 0 || out != want {
		t.Errorf("-w: %d %q, want %q", st, out, want)
	}
	if runtime.Compiler == "tinygo" {
		st, out, _ = runApplet(t, "-s", "-w", "%{exitcode}", "https://"+addr+"/")
		if st != 1 || out != "1" {
			t.Errorf("https under TinyGo: %d %q, want 1", st, out)
		}
	}
}

// serve answers one request on c with a fixed response that names the
// request line.
func serve(c net.Conn) {
	defer c.Close()
	br := bufio.NewReader(c)
	line, err := br.ReadString('\n')
	if err != nil {
		return
	}
	for range 100 {
		l, err := br.ReadString('\n')
		if err != nil || l == "\r\n" {
			break
		}
	}
	body := strings.TrimSuffix(line, "\r\n") + "\n"
	_, _ = io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Type: text/plain\r\nx-mixed: Yes\r\nContent-Length: "+strconv.Itoa(len(body))+"\r\n\r\n"+body)
}

// TestCookies checks the engine of cookies without a server.
func TestCookies(t *testing.T) {
	now := time.Unix(1797663600, 0)
	j := &jar{}
	u, _ := parseTarget("http://www.example.com/a/b", false)
	for _, v := range []string{
		"a=1",
		"b=2; Path=/; Domain=example.com; Expires=Wed, 01 Jan 2070 00:00:00 GMT",
		"c=3; Domain=other.com",
		"d=4; Secure",
		"e=5; Max-Age=60; HttpOnly",
	} {
		if c := parseSetCookie(v, u, now, false); c != nil {
			j.add(c, now, false)
		}
	}
	if got, _ := j.header(u, u.host, now, false); got != "e=5; a=1; b=2" {
		want := "e=5; a=1; b=2"
		t.Errorf("header %q, want %q", got, want)
	}
	var b strings.Builder
	if err := j.write(&b, now); err != nil {
		t.Fatal(err)
	}
	limit := (now.Unix() + maxCookieAge + 30) / 60 * 60
	want := "# Netscape HTTP Cookie File\n# https://curl.se/docs/http-cookies.html\n# This file was generated by libcurl! Edit at your own risk.\n\n" +
		"#HttpOnly_www.example.com\tFALSE\t/a\tFALSE\t1797663660\te\t5\n" +
		".example.com\tTRUE\t/\tFALSE\t" + strconv.FormatInt(limit, 10) + "\tb\t2\n" +
		"www.example.com\tFALSE\t/a\tFALSE\t0\ta\t1\n"
	if b.String() != want {
		t.Errorf("jar %q, want %q", b.String(), want)
	}
	j.add(parseSetCookie("a=gone; Max-Age=0", u, now, false), now, false)
	if got, _ := j.header(u, u.host, now, false); got != "e=5; b=2" {
		t.Errorf("after Max-Age=0: %q", got)
	}
}

// TestNetrc checks the entries of a .netrc file.
func TestNetrc(t *testing.T) {
	text := "machine a.example login la password pa\nmachine b.example\n  login lb\n  password pb\ndefault login ld password pd\n"
	for host, want := range map[string]string{"a.example": "la:pa", "b.example": "lb:pb", "c.example": "ld:pd"} {
		l, p, ok, err := netrcLogin(text, host, "")
		if err != nil || !ok || l+":"+p != want {
			t.Errorf("%s: %q %q %v, want %q", host, l, p, ok, want)
		}
	}
	if _, _, ok, _ := netrcLogin("machine a login b password c\n", "x", ""); ok {
		t.Errorf("x: found an entry")
	}
}

// TestNoProxy checks the list of --noproxy and NO_PROXY.
func TestNoProxy(t *testing.T) {
	for _, tt := range []struct {
		list, host string
		want       bool
	}{
		{"*", "a.b", true},
		{"example.com", "example.com", true},
		{"example.com", "www.example.com", true},
		{".example.com", "www.example.com", true},
		{"example.com", "badexample.com", false},
		{"10.0.0.0/8", "10.1.2.3", true},
		{"10.0.0.0/8", "11.1.2.3", false},
		{"a, ::1", "::1", true},
		{"", "a", false},
	} {
		if got := noProxy(tt.list, tt.host); got != tt.want {
			t.Errorf("noProxy(%q, %q) = %v", tt.list, tt.host, got)
		}
	}
}

// TestResolve checks the URLs of a header Location.
func TestResolve(t *testing.T) {
	base, ue := parseTarget("http://h:8/a/b/c?q#f", false)
	if ue != nil {
		t.Fatal(ue.msg)
	}
	for ref, want := range map[string]string{
		"d":             "http://h:8/a/b/d",
		"../d?x":        "http://h:8/a/d?x",
		"/e":            "http://h:8/e",
		"?z":            "http://h:8/a/b/c?z",
		"//o.example/p": "http://o.example/p",
		"https://s/t#u": "https://s/t#u",
		"./x/../y/./z":  "http://h:8/a/b/y/z",
	} {
		u, ue := base.resolve(ref, false)
		if ue != nil || u.String() != want {
			t.Errorf("%q: %v, want %q", ref, u, want)
		}
	}
}
