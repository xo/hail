package wget

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/proc"
)

// TestMain lets the binary of the tests be the starter of the runs of the
// reference.
func TestMain(m *testing.M) {
	proc.RunStarter(os.Args)
	os.Exit(m.Run())
}

// TestGolden runs the cases of wget and compares the answers with GNU
// Wget.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Wget)
}

func TestParseURL(t *testing.T) {
	tests := []struct {
		in, out, err string
		prepended    bool
	}{
		{in: "http://h/a", out: "http://h/a"},
		{in: "http://h", out: "http://h/"},
		{in: "HTTP://H:80/a?b", out: "http://h/a?b"},
		{in: "https://h:8443/", out: "https://h:8443/"},
		{in: "h/x", out: "http://h/x", prepended: true},
		{in: "http://u:p@h/", out: "http://u:*password*@h/"},
		{in: "http://u@h/", out: "http://u@h/"},
		{in: "http://[::1]:8080/", out: "http://[::1]:8080/"},
		{in: "http://h/a b", out: "http://h/a%20b"},
		{in: "http://", err: "Invalid host name."},
		{in: "http://h:x/", err: "Bad port number."},
		{in: "http://[::1/", err: "Unterminated IPv6 numeric address."},
		{in: "gopher://h/", err: "Unsupported scheme."},
		{in: "h:80/x", out: "http://h/x", prepended: true},
		{in: "foo:bar", err: "Unsupported scheme."},
		{in: "foo:", err: "Unsupported scheme."},
		{in: "a.b:c", err: "Scheme missing."},
		{in: ":80", err: "Scheme missing."},
	}
	for _, tt := range tests {
		u, prepended, err := parseURL(tt.in)
		switch {
		case tt.err != "":
			if err == nil || err.Error() != tt.err {
				t.Errorf("parseURL(%q) error = %v, want %q", tt.in, err, tt.err)
			}
		case err != nil:
			t.Errorf("parseURL(%q): %v", tt.in, err)
		case u.String() != tt.out || prepended != tt.prepended:
			t.Errorf("parseURL(%q) = %q %v, want %q %v", tt.in, u, prepended, tt.out, tt.prepended)
		}
	}
}

// TestSameOrigin checks which URLs get the secrets of the first one. A change
// from HTTP to HTTPS on one host is another origin, as in curl.
func TestSameOrigin(t *testing.T) {
	for _, tt := range []struct {
		a, b string
		want bool
	}{
		{"http://h/", "http://h/x", true},
		{"http://h/", "http://H:80/", true},
		{"http://h/", "https://h/", false},
		{"https://h/", "http://h/", false},
		{"http://h:443/", "https://h/", false},
		{"http://h/", "http://h:81/", false},
		{"http://h/", "http://www.h/", false},
	} {
		a, _, err := parseURL(tt.a)
		if err != nil {
			t.Fatal(err)
		}
		b, _, err := parseURL(tt.b)
		if err != nil {
			t.Fatal(err)
		}
		if got := a.sameOrigin(b); got != tt.want {
			t.Errorf("%s to %s: %v, want %v", tt.a, tt.b, got, tt.want)
		}
	}
}

func TestFileName(t *testing.T) {
	tests := []struct{ in, out string }{
		{"http://h/", "index.html"},
		{"http://h", "index.html"},
		{"http://h/a/b.txt", "b.txt"},
		{"http://h/a/", "index.html"},
		{"http://h/a?x=1", "a?x=1"},
		{"http://h/a%20b", "a b"},
		{"http://h/c%2Fd", "c%2Fd"},
	}
	for _, tt := range tests {
		u, _, err := parseURL(tt.in)
		if err != nil {
			t.Fatal(err)
		}
		if got := u.fileName("index.html"); got != tt.out {
			t.Errorf("fileName(%q) = %q, want %q", tt.in, got, tt.out)
		}
	}
}

func TestDispositionName(t *testing.T) {
	tests := []struct{ in, out string }{
		{`attachment; filename="a.txt"`, "a.txt"},
		{`attachment; filename=b.txt`, "b.txt"},
		{`attachment; filename="../../c.txt"`, "c.txt"},
		{`attachment; filename="x"; filename*=UTF-8''%C3%A9.txt`, "é.txt"},
		{`inline`, ""},
		{``, ""},
	}
	for _, tt := range tests {
		if got := dispositionName(tt.in); got != tt.out {
			t.Errorf("dispositionName(%q) = %q, want %q", tt.in, got, tt.out)
		}
	}
}

func TestNumber(t *testing.T) {
	tests := []struct {
		in   string
		n    int
		okay bool
	}{
		{"3", 3, true}, {"x", 0, true}, {"1x", 1, true}, {"-1", 0, false}, {"+2", 2, true},
	}
	for _, tt := range tests {
		n, ok := number(tt.in)
		if n != tt.n || ok != tt.okay {
			t.Errorf("number(%q) = %d %v, want %d %v", tt.in, n, ok, tt.n, tt.okay)
		}
	}
}

func TestFail(t *testing.T) {
	tests := []struct {
		in  []int
		out int
	}{
		{[]int{exitServer, exitNetwork}, exitNetwork},
		{[]int{exitNetwork, exitServer}, exitNetwork},
		{[]int{exitGeneric, exitServer}, exitServer},
		{[]int{exitServer, exitGeneric}, exitServer},
		{[]int{exitOK, exitGeneric}, exitGeneric},
		{[]int{exitAuth, exitOK}, exitAuth},
	}
	for _, tt := range tests {
		w := &wget{}
		for _, st := range tt.in {
			w.fail(st)
		}
		if w.status != tt.out {
			t.Errorf("fail(%v) = %d, want %d", tt.in, w.status, tt.out)
		}
	}
}

func TestHumanSize(t *testing.T) {
	tests := []struct {
		in  int64
		out string
	}{
		{0, "0"}, {1023, "1023"}, {1024, "1.0K"}, {2048, "2.0K"}, {128000, "125K"}, {5 << 20, "5.0M"},
	}
	for _, tt := range tests {
		if got := new(logger).humanSize(tt.in); got != tt.out {
			t.Errorf("humanSize(%d) = %q, want %q", tt.in, got, tt.out)
		}
	}
}

func TestChunked(t *testing.T) {
	in := "5\r\nhello\r\n1;x=y\r\n!\r\n0\r\nTrailer: z\r\n\r\nnext"
	br := bufio.NewReader(strings.NewReader(in))
	b, err := io.ReadAll(&chunked{r: br})
	if err != nil || string(b) != "hello!" {
		t.Fatalf("chunked = %q, %v", b, err)
	}
	rest, _ := io.ReadAll(br)
	if string(rest) != "next" {
		t.Errorf("after the body: %q", rest)
	}
	if _, err := io.ReadAll(&chunked{r: bufio.NewReader(strings.NewReader("5\r\nhel"))}); err == nil {
		t.Error("a short chunk gave no error")
	}
}

// stamp matches the time in a line of the log.
var stamp = regexp.MustCompile(`\d{4}-\d\d-\d\d \d\d:\d\d:\d\d`)

// runCase runs wget with args in memory, where @U is the URL of the server
// and files are the files before the run.
func runCase(t *testing.T, u string, files []applettest.File, args ...string) *applettest.Answer {
	t.Helper()
	argv := []string{"wget"}
	for _, a := range args {
		argv = append(argv, strings.ReplaceAll(a, "@U", u))
	}
	c := &applettest.Case{Name: strings.Join(args, " "), Args: argv, Files: files, Env: []string{"LC_ALL=C"}}
	a, err := applettest.Run(Wget, c)
	if err != nil {
		t.Fatal(err)
	}
	a.Stderr = strings.ReplaceAll(stamp.ReplaceAllString(a.Stderr, "TIME"), u, "@U")
	return a
}

// fileData returns the data of the file name of the answer a, or "-" when
// there is no such file.
func fileData(a *applettest.Answer, name string) string {
	for _, f := range a.Files {
		if f.Path == name {
			return f.Data
		}
	}
	return "-"
}

// TestRequest checks the order of the fields of a request, which a server
// of the test records as it reads them.
func TestRequest(t *testing.T) {
	if runtime.GOOS == "js" || runtime.GOOS == "wasip1" {
		t.Skip("the build has no sockets")
	}
	head, addr := sockServer(t, 1, func(string) string { return okResponse("ok") })
	a := runCase(t, "http://"+addr, nil, "-q", "-O", "-", "--header=Accept: text/plain", "--header=X-B: 2",
		"--post-data=k=v", "http://"+addr+"/p?q")
	if a.Status != 0 {
		t.Fatalf("status %d: %s", a.Status, a.Stderr)
	}
	got := <-head
	want := "POST /p?q HTTP/1.1\r\nHost: " + addr + "\r\nUser-Agent: Wget/1.25.0\r\nAccept: text/plain\r\n" +
		"Accept-Encoding: identity\r\nConnection: Keep-Alive\r\nContent-Type: application/x-www-form-urlencoded\r\n" +
		"Content-Length: 3\r\nX-B: 2\r\n\r\n"
	if got != want {
		t.Errorf("the request\n%q\nwant\n%q", got, want)
	}
}

// sockServer serves at most n requests on 127.0.0.1, on the sockets of
// the host, so that a build by TinyGo runs it too. It sends the head of
// each request on the channel that it returns, and answers with the
// response that respond gives for the path of the request. Each response
// closes its connection.
func sockServer(t *testing.T, n int, respond func(path string) string) (<-chan string, string) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	l, err := applet.SystemHost().Sockets.Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		cancel()
		t.Skipf("no listener: %v", err)
	}
	heads := make(chan string, n)
	task := applet.Go(func() {
		// n connections at most, so that the loop ends when the applet
		// is wrong
		for range n {
			c, err := l.Accept()
			if err != nil {
				return
			}
			_ = c.SetDeadline(time.Now().Add(10 * time.Second))
			br := bufio.NewReader(c)
			var b strings.Builder
			for range 100 {
				line, err := br.ReadString('\n')
				b.WriteString(line)
				if err != nil || line == "\r\n" {
					break
				}
			}
			heads <- b.String()
			path := ""
			if f := strings.Fields(b.String()); len(f) > 1 {
				path = f[1]
			}
			_, _ = io.WriteString(c, respond(path))
			_ = c.Close()
		}
	})
	t.Cleanup(func() {
		cancel()
		_ = l.Close()
		_ = task.Wait()
	})
	return heads, l.Addr().String()
}

// okResponse returns a response of 200 with the body body.
func okResponse(body string) string {
	return fmt.Sprintf("HTTP/1.1 200 OK\r\nContent-Type: text/plain\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s", len(body), body)
}

// TestServer fetches from a server on the sockets of the host, in every
// build that has sockets.
func TestServer(t *testing.T) {
	if runtime.GOOS == "js" || runtime.GOOS == "wasip1" {
		t.Skip("the build has no sockets")
	}
	_, addr := sockServer(t, 10, func(path string) string {
		switch path {
		case "/hello":
			return okResponse("hello\n")
		case "/redir":
			return "HTTP/1.1 302 Found\r\nLocation: /hello\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"
		case "/chunked":
			return "HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\nConnection: close\r\n\r\n6\r\npart1\n\r\n6\r\npart2\n\r\n0\r\n\r\n"
		}
		return "HTTP/1.1 404 Not Found\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"
	})
	u := "http://" + addr
	tests := []struct {
		args       []string
		status     int
		stderr     string
		file, data string
	}{
		{args: []string{"-nv", "@U/hello"}, stderr: "TIME URL:@U/hello [6/6] -> \"hello\" [1]\n", file: "hello", data: "hello\n"},
		{args: []string{"-nv", "@U/redir"}, stderr: "TIME URL:@U/hello [6/6] -> \"redir\" [1]\n", file: "redir", data: "hello\n"},
		{args: []string{"-q", "@U/chunked"}, file: "chunked", data: "part1\npart2\n"},
		{args: []string{"-nv", "@U/404"}, status: 8, stderr: "@U/404:\nTIME ERROR 404: Not Found.\n"},
	}
	for _, tt := range tests {
		a := runCase(t, u, nil, tt.args...)
		if a.Status != tt.status || (tt.args[0] == "-nv" && a.Stderr != tt.stderr) {
			t.Errorf("%q: %d %q, want %d %q", tt.args, a.Status, a.Stderr, tt.status, tt.stderr)
		}
		if tt.file != "" {
			if got := fileData(a, tt.file); got != tt.data {
				t.Errorf("%q: file %s = %q, want %q", tt.args, tt.file, got, tt.data)
			}
		}
	}
	if runtime.Compiler == "tinygo" {
		// The crypto/tls of TinyGo sends data without TLS, so the build
		// has no HTTPS.
		a := runCase(t, u, nil, "-nv", "https://"+addr+"/hello")
		if a.Status != 4 || !strings.Contains(a.Stderr, "this build has no TLS") {
			t.Errorf("https under TinyGo: %d %q", a.Status, a.Stderr)
		}
	}
}
