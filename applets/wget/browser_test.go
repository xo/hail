package wget

import (
	"context"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// fakeBrowser is a part Fetcher that acts as a browser. It counts the
// requests, so that a test sees a try that comes again.
type fakeBrowser struct {
	requests int
}

// silentBody is a body that never comes.
type silentBody struct {
	ctx context.Context
}

func (b silentBody) Read([]byte) (int, error) {
	<-b.ctx.Done()
	return 0, b.ctx.Err()
}

func (silentBody) Close() error { return nil }

func (b *fakeBrowser) Fetch(ctx context.Context, req *applet.FetchRequest) (*applet.FetchResponse, error) {
	b.requests++
	path := strings.TrimPrefix(req.URL, "http://site.test")
	var s strings.Builder
	fmt.Fprintf(&s, "%s %s\n", req.Method, req.URL)
	auth := ""
	for _, h := range req.Header {
		fmt.Fprintf(&s, "%s: %s\n", h.Name, h.Value)
		if h.Name == "Authorization" {
			auth = h.Value
		}
	}
	if req.HasBody {
		fmt.Fprintf(&s, "body %q\n", req.Body)
	}
	r := &applet.FetchResponse{Status: 200, Reason: "OK", URL: req.URL, CrossOrigin: true, Body: io.NopCloser(strings.NewReader(s.String()))}
	switch {
	case path == "/refused":
		return nil, &applet.FetchError{Page: "http://page.test", Request: req, Text: "Failed to fetch"}
	case path == "/redirect" && !req.Follow:
		return &applet.FetchResponse{Hidden: true, Body: r.Body}, nil
	case path == "/redirect":
		r.Redirected, r.URL = true, "http://other.test/end"
	case path == "/ask" && auth == "":
		r.Status, r.Reason = 401, ""
	case path == "/part":
		r.Status = 206
	case path == "/404":
		r.Status, r.Reason = 404, ""
	case path == "/silent":
		r.Body = silentBody{ctx}
	}
	return r, nil
}

// browserRun runs the applet with a fakeBrowser and the file "part".
func browserRun(t *testing.T, env []string, args ...string) (st int, stdout, stderr string, requests int) {
	t.Helper()
	var out, errOut strings.Builder
	b := &fakeBrowser{}
	host := applet.SystemHost()
	host.Fetch, host.Sockets, host.Resolver = b, nil, nil
	mem := applettest.System(vfs.NewMem())
	inv := &applet.Invocation{
		Args: append([]string{"wget"}, args...), Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errOut,
		FS: mem, Dir: "/", Env: append(applet.Environ{"LC_ALL=C"}, env...), Umask: 0o22, Host: host, Applet: "wget",
	}
	f, err := inv.OpenFile("/part", vfs.O_WRONLY|vfs.O_CREATE, 0o666)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.WriteString(f, "0123")
	_ = f.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	res := Wget.Run(ctx, inv)
	return res.Status, out.String(), stamp.ReplaceAllString(errOut.String(), "TIME"), b.requests
}

// TestBrowserFlags checks that each flag that fetch cannot serve ends wget
// with a message that names it, and sends nothing (D80).
func TestBrowserFlags(t *testing.T) {
	for _, tt := range []struct{ flag, name string }{
		{"--no-check-certificate", ""},
		{"--ca-certificate=f", "--ca-certificate"},
		{"-4", "--inet4-only"},
		{"-6", "--inet6-only"},
		{"--bind-address=a", "--bind-address"},
		{"--dns-timeout=1", "--dns-timeout"},
		{"--connect-timeout=1", "--connect-timeout"},
		{"--retry-connrefused", ""},
		{"--max-redirect=3", "--max-redirect"},
		{"--referer=r", "--referer"},
		{"--user-agent=a", "--user-agent"},
		{"--header=Cookie: a=1", "--header=Cookie"},
		{"--header=Host: h", "--header=Host"},
		{"--header=User-Agent:", "--header=User-Agent"},
	} {
		name := tt.name
		if name == "" {
			name = tt.flag
		}
		st, out, errOut, n := browserRun(t, nil, tt.flag, "http://site.test/x")
		if want := "wget: " + name + " does not work in a browser: "; st != exitParse || out != "" || !strings.HasPrefix(errOut, want) || n != 0 {
			t.Errorf("%s: %d %q %q and %d requests, want %d and %q", tt.flag, st, out, errOut, n, exitParse, want)
		}
	}
}

// TestBrowserFetch checks what the applet asks of a browser, and what it
// writes for the answers.
func TestBrowserFetch(t *testing.T) {
	const u = "http://site.test"
	for _, tt := range []struct {
		name     string
		env      []string
		args     []string
		status   int
		out      string
		errOut   string
		requests int
	}{
		{name: "a file", args: []string{"-q", "-O", "-", u + "/a"}, out: "GET http://site.test/a\nAccept: */*\n", requests: 1},
		{name: "data", args: []string{"-q", "-O", "-", "--post-data=a", "--header=X-A: 1", u + "/a"}, out: "POST http://site.test/a\nAccept: */*\nContent-Type: application/x-www-form-urlencoded\nX-A: 1\nbody \"a\"\n", requests: 1},
		{name: "a redirect", args: []string{"-nv", "-O", "-", "-T", "5", u + "/redirect"}, out: "GET http://site.test/redirect\nAccept: */*\n", errOut: "TIME URL:http://other.test/end [42] -> \"-\" [1]\n", requests: 1},
		{name: "no redirect", args: []string{"-nv", "--max-redirect=0", u + "/redirect"}, status: exitServer, errOut: "0 redirections exceeded.\n", requests: 1},
		{name: "a user, after a 401 with no challenge", args: []string{"-nv", "-O", "-", "--user=u", "--password=p", u + "/ask"}, out: "GET http://site.test/ask\nAccept: */*\nAuthorization: Basic dTpw\n", errOut: "Authentication selected: Basic\nTIME URL:http://site.test/ask [63] -> \"-\" [1]\n", requests: 2},
		{name: "a refused request, with one try", args: []string{"-nv", u + "/refused"}, status: exitNetwork, errOut: "wget: No answer from http://site.test: Failed to fetch. The likely cause is that the site does not allow requests from other sites (CORS). Otherwise the host is out of reach\n", requests: 1},
		{name: "a part of a file of another site", args: []string{"-nv", "-c", u + "/part"}, status: exitGeneric, errOut: "wget: the browser hides the header Content-Range of this site, so -c cannot go on with the file\n", requests: 1},
		{name: "a server that sends nothing", args: []string{"-q", "-t", "2", "--waitretry=0", "-T", "0.05", "-O", "-", u + "/silent"}, status: exitNetwork, requests: 2},
		{name: "a file that is not there", args: []string{"-nv", u + "/404"}, status: exitServer, errOut: "http://site.test/404:\nTIME ERROR 404: (no description).\n", requests: 1},
		{name: "a proxy of the environment", env: []string{"http_proxy=http://p:1"}, args: []string{"-nv", u + "/a"}, status: exitGeneric, errOut: "wget: a browser cannot use the proxy p:1 of the environment\n"},
		{name: "a file of authorities of the environment", env: []string{"SSL_CERT_FILE=/certs"}, args: []string{"-nv", "https://site.test/a"}, status: exitGeneric, errOut: "wget: a browser cannot use the authorities of SSL_CERT_FILE or SSL_CERT_DIR\n"},
		{name: "a folder of authorities of the environment", env: []string{"SSL_CERT_DIR=/certs"}, args: []string{"-nv", "https://site.test/a"}, status: exitGeneric, errOut: "wget: a browser cannot use the authorities of SSL_CERT_FILE or SSL_CERT_DIR\n"},
		{name: "GET with a body", args: []string{"-nv", "--method=GET", "--body-data=x", u + "/a"}, status: exitGeneric, errOut: "wget: a browser sends no body with the method GET\n"},
		{name: "the headers", args: []string{"-nv", "-S", "-O", "out", u + "/a"}, errOut: "  HTTP/1.1 200 OK\nTIME URL:http://site.test/a [35] -> \"out\" [1]\n", requests: 1},
	} {
		st, out, errOut, n := browserRun(t, tt.env, tt.args...)
		if st != tt.status || out != tt.out || errOut != tt.errOut || n != tt.requests {
			t.Errorf("%s: %d %q %q and %d requests, want %d %q %q and %d", tt.name, st, out, errOut, n, tt.status, tt.out, tt.errOut, tt.requests)
		}
	}
}
