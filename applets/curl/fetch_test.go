package curl

import (
	"bytes"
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

// fakeBrowser is a part Fetcher that acts as a browser. It answers with the
// request, and hides a redirect that it does not follow.
type fakeBrowser struct {
	last *applet.FetchRequest
}

func (b *fakeBrowser) Fetch(ctx context.Context, req *applet.FetchRequest) (*applet.FetchResponse, error) {
	b.last = req
	path := strings.TrimPrefix(req.URL, "http://site.test")
	switch {
	case path == "/refused":
		return nil, &applet.FetchError{Page: "https://page.test", Request: req, Text: "Failed to fetch"}
	case path == "/slow":
		<-ctx.Done()
		return nil, ctx.Err()
	case path == "/redirect" && !req.Follow:
		return &applet.FetchResponse{Hidden: true, Body: io.NopCloser(strings.NewReader(""))}, nil
	}
	var s strings.Builder
	fmt.Fprintf(&s, "%s %s\n", req.Method, req.URL)
	for _, h := range req.Header {
		fmt.Fprintf(&s, "%s: %s\n", h.Name, h.Value)
	}
	if req.HasBody {
		fmt.Fprintf(&s, "body %q\n", req.Body)
	}
	r := &applet.FetchResponse{
		Status: 200, Reason: "OK", URL: req.URL,
		Header: []applet.FetchField{{Name: "content-encoding", Value: "gzip"}, {Name: "content-length", Value: "9"}, {Name: "content-type", Value: "text/plain"}},
		Body:   io.NopCloser(strings.NewReader(s.String())),
	}
	if path == "/redirect" {
		r.Redirected, r.URL = true, "http://other.test/end"
	}
	if path == "/busy" {
		r.Status = 503
	}
	return r, nil
}

// browserRun runs the applet with a fakeBrowser.
func browserRun(t *testing.T, env []string, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	mem := vfs.NewMem()
	host := applet.SystemHost()
	host.Fetch, host.Sockets = &fakeBrowser{}, nil
	inv := &applet.Invocation{
		Args: append([]string{"curl"}, args...), Stdin: strings.NewReader("input"),
		Stdout: &stdout, Stderr: &stderr, FS: applettest.System(mem), Dir: "/",
		Env: append(applet.Environ{"LC_ALL=C"}, env...), Host: host, Applet: "curl", Direct: true,
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	res := Curl.Run(ctx, inv)
	return res.Status, stdout.String(), stderr.String()
}

// TestBrowserOptions checks that each option that fetch cannot serve ends
// curl with a message that names it, and sends nothing (D80).
func TestBrowserOptions(t *testing.T) {
	const u = "http://site.test/x"
	for _, args := range [][]string{
		{"-k"},
		{"--insecure"},
		{"--cacert", "/etc/passwd"},
		{"-x", "http://p:1"},
		{"-U", "a:b"},
		{"--resolve", "site.test:80:127.0.0.1"},
		{"--unix-socket", "/s"},
		{"-4"},
		{"-6"},
		{"--connect-timeout", "3"},
		{"--retry-connrefused"},
		{"-0"},
		{"--http1.1"},
		{"--max-redirs", "3"},
		{"--location-trusted"},
		{"--post301"},
		{"--post302"},
		{"--post303"},
		{"-b", "a=1"},
		{"-c", "jar"},
		{"-A", "agent"},
		{"-e", "http://r/"},
		{"--path-as-is"},
	} {
		st, out, errOut := browserRun(t, nil, append(args, u)...)
		if want := "curl: option " + args[0] + ": does not work in a browser: "; st != 2 || out != "" || !strings.HasPrefix(errOut, want) {
			t.Errorf("%q: %d %q %q, want 2 and %q", args, st, out, errOut, want)
		}
	}
	for _, h := range []string{"Cookie: a=1", "User-Agent: x", "Referer: x", "Host: h", "Accept-Encoding: br", "Origin: x", "User-Agent:", "Accept:", "Sec-Fetch-Mode: x", "Proxy-Authorization: x"} {
		name, _, _ := strings.Cut(h, ":")
		st, out, errOut := browserRun(t, nil, "-H", h, u)
		if want := "curl: option -H '" + name + "': does not work in a browser: "; st != 2 || out != "" || !strings.HasPrefix(errOut, want) {
			t.Errorf("-H %q: %d %q %q, want 2 and %q", h, st, out, errOut, want)
		}
	}
	for name := range hiddenVariables {
		st, out, errOut := browserRun(t, nil, "-w", "%% %{http_code} %{"+name+"}", u)
		if want := "curl: option --write-out: does not work in a browser: it does not tell " + name + "\n"; st != 2 || out != "" || !strings.HasPrefix(errOut, want) {
			t.Errorf("-w %s: %d %q %q, want 2 and %q", name, st, out, errOut, want)
		}
	}
	// an option that is turned off, or that the browser does by itself
	for _, args := range [][]string{
		{"--no-insecure"}, {"-x", ""}, {"--noproxy", "*"}, {"-g"}, {"-N"}, {"--http2"}, {"--compressed"},
		{"-H", "Expect:"}, {"-H", "Referer:"}, {"-w", "%%{time_connect}"}, {"--max-redirs", "0"},
	} {
		if st, out, errOut := browserRun(t, nil, append(args, u)...); st != 0 || !strings.HasPrefix(out, "GET "+u+"\nAccept: */*\n") || errOut != "" {
			t.Errorf("%q: %d %q %q, want 0", args, st, out, errOut)
		}
	}
}

// TestBrowserFetch checks what the applet asks of a browser, and what it
// writes for the answers.
func TestBrowserFetch(t *testing.T) {
	const u = "http://site.test"
	for _, tt := range []struct {
		name   string
		env    []string
		args   []string
		status int
		out    string
		errOut string
	}{
		{name: "a user, without the URL naming it", args: []string{"http://u:p@site.test/a#f"}, out: "GET http://site.test/a\nAuthorization: Basic dTpw\nAccept: */*\n"},
		{name: "data", args: []string{"-d", "a=1", "-H", "X-A: 1", u + "/a"}, out: "POST http://site.test/a\nAccept: */*\nX-A: 1\nContent-Type: application/x-www-form-urlencoded\nbody \"a=1\"\n"},
		{name: "JSON", args: []string{"--json", "{}", u + "/a"}, out: "POST http://site.test/a\nAccept: application/json\nContent-Type: application/json\nbody \"{}\"\n"},
		{name: "an upload", args: []string{"-T", "-", u + "/a"}, out: "PUT http://site.test/a\nAccept: */*\nbody \"input\"\n"},
		{name: "a range", args: []string{"-r", "0-3", u + "/a"}, out: "GET http://site.test/a\nRange: bytes=0-3\nAccept: */*\n"},
		{name: "the headers", args: []string{"-I", u + "/a"}, out: "HTTP/1.1 200 OK\r\ncontent-encoding: gzip\r\ncontent-length: 9\r\ncontent-type: text/plain\r\n\r\n"},
		{name: "a redirect without -L", args: []string{"-w", "%{http_code}", u + "/redirect"}, status: 4, out: "000", errOut: "curl: (4) The server answered with a redirect. A browser hides its status and its target, so only -L works\n"},
		{name: "a redirect with a limit of 0", args: []string{"-L", "--max-redirs", "0", u + "/redirect"}, status: 47, errOut: "curl: (47) Maximum (0) redirects followed\n"},
		{name: "a redirect with -L", args: []string{"-L", "-o", "out", "-w", "%{url_effective} %{http_code}", u + "/redirect"}, out: "http://other.test/end 200"},
		{name: "a redirect with a method", args: []string{"-L", "-o", "out", "-X", "POST", u + "/redirect"}, errOut: "Warning: The browser followed a redirect, and can have changed the method POST to GET\n"},
		{name: "a refused request", args: []string{"-X", "PUT", "-H", "X-A: 1", u + "/refused"}, status: 7, errOut: "curl: (7) No answer from http://site.test: Failed to fetch. A browser refuses HTTP to a page that came over HTTPS\n"},
		{name: "a time", args: []string{"-m", "0.05", u + "/slow"}, status: 28, errOut: "curl: (28) Operation timed out after 50 milliseconds with 0 bytes received\n"},
		{name: "a failure of the server", args: []string{"-f", u + "/busy"}, status: 22, errOut: "curl: (22) The requested URL returned error: 503\n"},
		{name: "GET with a body", args: []string{"-X", "GET", "-d", "x", u + "/a"}, status: 4, errOut: "curl: (4) A browser sends no body with the method GET\n"},
		{name: "a method that no page can use", args: []string{"-X", "TRACE", u + "/a"}, status: 4, errOut: "curl: (4) A browser refuses the method TRACE\n"},
		{name: "a proxy of the environment", env: []string{"http_proxy=http://p:1"}, args: []string{u + "/a"}, status: 4, errOut: "curl: (4) A browser cannot use the proxy p of the environment\n"},
		{name: "the authorities of the environment", env: []string{"SSL_CERT_FILE=/nofile"}, args: []string{"https://site.test/a"}, status: 4, errOut: "curl: (4) A browser cannot use the authorities of CURL_CA_BUNDLE, SSL_CERT_FILE or SSL_CERT_DIR\n"},
		{name: "a folder of authorities of the environment", env: []string{"SSL_CERT_DIR=/certs"}, args: []string{"https://site.test/a"}, status: 4, errOut: "curl: (4) A browser cannot use the authorities of CURL_CA_BUNDLE, SSL_CERT_FILE or SSL_CERT_DIR\n"},
	} {
		st, out, errOut := browserRun(t, tt.env, tt.args...)
		if st != tt.status || out != tt.out || errOut != tt.errOut {
			t.Errorf("%s: %d %q %q, want %d %q %q", tt.name, st, out, errOut, tt.status, tt.out, tt.errOut)
		}
	}
	// %{json} has null for what the browser does not tell
	_, out, _ := browserRun(t, nil, "-o", "out", "-w", "%{json}", u+"/a")
	for _, want := range []string{`"http_code":200`, `"time_connect":null`, `"remote_ip":null`, `"http_version":null`} {
		if !strings.Contains(out, want) {
			t.Errorf("%%{json} lacks %s: %s", want, out)
		}
	}
}
