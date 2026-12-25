//go:build !tinygo

// The servers of httptest and the listeners of the package net need the
// package net of Go, which TinyGo does not give on a host. TestServer in
// wget_test.go runs under TinyGo too, on the sockets of the host.

package wget

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// server returns a server of HTTP on 127.0.0.1 with the paths of the tests.
func server(t *testing.T) *httptest.Server {
	t.Helper()
	mod := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	big := strings.Repeat("0123456789abcdef", 8000)
	mux := http.NewServeMux()
	mux.HandleFunc("/hello", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = io.WriteString(w, "hello\n")
	})
	mux.HandleFunc("/dir/", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "index\n")
	})
	mux.HandleFunc("/redir", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/hello", http.StatusFound)
	})
	mux.HandleFunc("/redir2", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/redir", http.StatusMovedPermanently)
	})
	mux.HandleFunc("/loop", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/loop", http.StatusFound)
	})
	// the response is the value of the query r, as it is
	mux.HandleFunc("/raw/", func(w http.ResponseWriter, r *http.Request) {
		c, buf, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		defer c.Close()
		_, _ = buf.WriteString(strings.ReplaceAll(r.URL.Query().Get("r"), "\n", "\r\n"))
		_ = buf.Flush()
	})
	mux.HandleFunc("/go", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", r.URL.Query().Get("u"))
		w.WriteHeader(http.StatusFound)
	})
	// a server that asks for a user, and then shows the request
	mux.HandleFunc("/ask", func(w http.ResponseWriter, r *http.Request) {
		if u, p, ok := r.BasicAuth(); ok {
			_, _ = fmt.Fprintf(w, "host %s user %s password %s\n", strings.Split(r.Host, ":")[0], u, p)
			return
		}
		w.Header().Set("WWW-Authenticate", `Basic realm="x"`)
		http.Error(w, "no", http.StatusUnauthorized)
	})
	mux.HandleFunc("/longhead", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Long", strings.Repeat("x", 100000))
	})
	mux.HandleFunc("/404", http.NotFound)
	mux.HandleFunc("/500", func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	})
	mux.HandleFunc("/auth", func(w http.ResponseWriter, r *http.Request) {
		u, p, ok := r.BasicAuth()
		if !ok || u != "u" || p != "p" {
			w.Header().Set("WWW-Authenticate", `Basic realm="x"`)
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		_, _ = io.WriteString(w, "secret\n")
	})
	mux.HandleFunc("/cd", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Disposition", `attachment; filename="named.txt"`)
		_, _ = io.WriteString(w, "named\n")
	})
	mux.HandleFunc("/echo", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		_, _ = fmt.Fprintf(w, "%s %s\n", r.Method, r.URL.RequestURI())
		keys := make([]string, 0, len(r.Header))
		for k := range r.Header {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			_, _ = fmt.Fprintf(w, "%s: %s\n", k, strings.Join(r.Header[k], ","))
		}
		_, _ = fmt.Fprintf(w, "body=%q\n", b)
	})
	mux.HandleFunc("/lm", func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "lm", mod, strings.NewReader("0123456789\n"))
	})
	mux.HandleFunc("/big", func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "big", mod, strings.NewReader(big))
	})
	mux.HandleFunc("/chunked", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "part1\n")
		w.(http.Flusher).Flush()
		_, _ = io.WriteString(w, "part2\n")
	})
	mux.HandleFunc("/html", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, "<p>x</p>\n")
	})
	s := httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return s
}

// summary matches the times and the speed of the summary of a run.
var summary = regexp.MustCompile(`(Total wall clock time:|in) [0-9.hms ]+s( \([0-9.]+ [KMG]?B/s\))?`)

func TestFetch(t *testing.T) {
	if runtime.GOOS == "js" || runtime.GOOS == "wasip1" {
		t.Skip("the build has no sockets")
	}
	s := server(t)
	tests := []struct {
		args   []string
		files  []applettest.File
		status int
		stderr string
		file   string
		data   string
	}{
		{args: []string{"-nv", "@U/hello"}, stderr: "TIME URL:@U/hello [6/6] -> \"hello\" [1]\n", file: "hello", data: "hello\n"},
		{args: []string{"-q", "@U/hello"}, file: "hello", data: "hello\n"},
		{args: []string{"-q", "@U/dir/"}, file: "index.html", data: "index\n"},
		{args: []string{"-q", "@U/chunked"}, file: "chunked", data: "part1\npart2\n"},
		{args: []string{"-q", "-O", "out", "@U/hello", "@U/dir/"}, file: "out", data: "hello\nindex\n"},
		{args: []string{"-q", "-P", "a/b", "@U/hello"}, file: "a/b/hello", data: "hello\n"},
		{args: []string{"-nv", "@U/redir2"}, stderr: "TIME URL:@U/hello [6/6] -> \"redir2\" [1]\n", file: "redir2", data: "hello\n"},
		{args: []string{"-nv", "--max-redirect=1", "@U/redir2"}, status: 8, stderr: "1 redirections exceeded.\n"},
		{args: []string{"-nv", "@U/404"}, status: 8, stderr: "@U/404:\nTIME ERROR 404: Not Found.\n"},
		{args: []string{"-nv", "@U/500"}, status: 8, stderr: "@U/500:\nTIME ERROR 500: Internal Server Error.\n"},
		{args: []string{"-nv", "@U/auth"}, status: 6, stderr: "Username/Password Authentication Failed.\n"},
		{args: []string{"-q", "--user=u", "--password=p", "@U/auth"}, file: "auth", data: "secret\n"},
		{args: []string{"-nv", "--user=u", "--password=x", "@U/auth"}, status: 6, stderr: "Authentication selected: Basic realm=\"x\"\nUsername/Password Authentication Failed.\n"},
		{args: []string{"-q", "--content-disposition", "@U/cd"}, file: "named.txt", data: "named\n"},
		{args: []string{"-nv", "--spider", "@U/hello"}, stderr: "TIME URL: @U/hello 200 OK\n"},
		{args: []string{"-nv", "--spider", "@U/404"}, status: 8, stderr: "@U/404:\nRemote file does not exist -- broken link!!!\n"},
		{
			args: []string{"-q", "@U/hello"}, files: []applettest.File{{Path: "hello", Data: "old"}},
			file: "hello.1", data: "hello\n",
		},
		{
			args: []string{"-nv", "-nc", "@U/hello"}, files: []applettest.File{{Path: "hello", Data: "old"}},
			file: "hello", data: "old",
		},
		{
			args: []string{"-q", "-c", "@U/big"}, files: []applettest.File{{Path: "big", Data: "0123"}},
			file: "big", data: strings.Repeat("0123456789abcdef", 8000),
		},
		{
			args: []string{"-q", "-c", "@U/hello"}, files: []applettest.File{{Path: "hello", Data: "0123456789abcdef"}},
			file: "hello", data: "0123456789abcdef",
		},
		{
			args: []string{"-q", "-O", "-", "--header=X-A: 1", "--user-agent=ua", "--method=put", "--body-data=xy", "@U/echo"},
		},
		{args: []string{"-nv", "http://127.0.0.1:1/"}, status: 4, stderr: "failed: Connection refused.\n"},
		{args: []string{"-nv", "http://"}, status: 1, stderr: "http://: Invalid host name.\n"},
	}
	for _, tt := range tests {
		a := runCase(t, s.URL, tt.files, tt.args...)
		if a.Status != tt.status {
			t.Errorf("%q: status %d, want %d\n%s", tt.args, a.Status, tt.status, a.Stderr)
		}
		if tt.args[0] == "-nv" && runtime.GOOS != "windows" && a.Stderr != tt.stderr {
			t.Errorf("%q: stderr\n%q\nwant\n%q", tt.args, a.Stderr, tt.stderr)
		}
		if tt.file != "" {
			if got := fileData(a, tt.file); got != tt.data {
				t.Errorf("%q: file %s = %q, want %q", tt.args, tt.file, got, tt.data)
			}
		}
	}
	a := runCase(t, s.URL, nil, "-q", "-O", "-", "--header=X-A: 1", "--user-agent=ua", "--method=put", "--body-data=xy", "@U/echo")
	want := "PUT /echo\nAccept: */*\nAccept-Encoding: identity\nConnection: Keep-Alive\nContent-Length: 2\n" +
		"Content-Type: application/x-www-form-urlencoded\nUser-Agent: ua\nX-A: 1\nbody=\"xy\"\n"
	if a.Stdout != want {
		t.Errorf("the request\n%s\nwant\n%s", a.Stdout, want)
	}
}

// lockedBuffer is a buffer that two tasks of a runner write at once.
type lockedBuffer struct {
	mu  sync.Mutex
	buf strings.Builder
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

// realRun runs args in the folder dir, with the applet when cmd is not nil
// and with the program on PATH when it is nil. It returns the status, the
// standard output and the standard error.
func realRun(t *testing.T, cmd *applet.Command, dir string, args ...string) (int, string, string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	stdout, stderr := &lockedBuffer{}, &lockedBuffer{}
	inv := &applet.Invocation{
		Args: args, Stdin: strings.NewReader(""), Stdout: stdout, Stderr: stderr,
		FS: vfs.OS(), Dir: dir,
		Env:   applet.Environ{"LC_ALL=C", "HOME=" + dir, "WGETRC=" + filepath.Join(dir, "wgetrc"), "PATH=" + os.Getenv("PATH")},
		Umask: 0o22, Host: applet.SystemHost(), Runner: &applet.ProcessRunner{Umask: 0o22, Starter: self},
		Applet: "wget",
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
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
	if res.Signal != 0 {
		return 128 + int(res.Signal), stdout.String(), stderr.String()
	}
	return res.Status, stdout.String(), stderr.String()
}

// reference returns true when GNU Wget 1.25 is on PATH.
func reference(t *testing.T) bool {
	t.Helper()
	found := false
	for _, d := range filepath.SplitList(os.Getenv("PATH")) {
		if _, err := os.Stat(filepath.Join(d, "wget")); err == nil {
			found = true
			break
		}
	}
	if !found {
		return false
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "wgetrc"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	_, out, _ := realRun(t, nil, dir, "wget", "--version")
	return strings.HasPrefix(out, "GNU Wget 1.25")
}

// tree returns the files under dir, with their data.
func tree(t *testing.T, dir string) string {
	t.Helper()
	var b strings.Builder
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() == "wgetrc" {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		fmt.Fprintf(&b, "%s: %q\n", filepath.ToSlash(rel), data)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// raw returns the URL whose response is text.
func raw(text string) string { return "@U/raw/?r=" + url.QueryEscape(text) }

// rawName returns the name of the file of the response text, as the path f
// names it.
func rawName(text string) string {
	return "f?r=" + strings.NewReplacer("/", "%2F", "\n", "%0A", " ", "+").Replace(text)
}

// secrets is the reason of the cases where the applet differs from GNU Wget
// about the secrets of the command line.
const secrets = "GNU Wget sends the user, the password and the headers Authorization and Cookie to another origin after a redirect (CVE-2021-31879), and the applet does not (D81)"

// TestRedirectSecrets checks where the secrets of the command line go after a
// redirect (D81): to the scheme, the host and the port of the first URL, and
// to no other.
func TestRedirectSecrets(t *testing.T) {
	if runtime.GOOS == "js" || runtime.GOOS == "wasip1" {
		t.Skip("the build has no sockets")
	}
	s := server(t)
	other := server(t)
	local := strings.Replace(s.URL, "127.0.0.1", "localhost", 1)
	to := func(us ...string) string {
		u := us[len(us)-1]
		for i := len(us) - 2; i >= 0; i-- {
			u = us[i] + "/go?u=" + url.QueryEscape(u)
		}
		return u
	}
	options := []string{"--auth-no-challenge", "--user=u", "--password=p", "--header=Cookie: k=v"}
	headers := []string{"--header=authorization: x", "--header=COOKIE: k=v"}
	const auth, basic, cookie = "Authorization: x\n", "Authorization: Basic dTpw\n", "Cookie: k=v\n"
	for _, tt := range []struct {
		name       string
		args       []string
		url        string
		want, none []string
	}{
		{"no redirect", options, s.URL + "/echo", []string{basic, cookie}, nil},
		{"the same origin", options, to(s.URL, "/echo"), []string{basic, cookie}, nil},
		{"the same origin, headers", headers, to(s.URL, s.URL+"/echo"), []string{auth, cookie}, nil},
		{"another host", options, to(s.URL, local+"/echo"), nil, []string{"Authorization", "Cookie"}},
		{"another host, headers", headers, to(s.URL, local+"/echo"), nil, []string{"Authorization", "Cookie"}},
		{"another port", options, to(s.URL, other.URL+"/echo"), nil, []string{"Authorization", "Cookie"}},
		{"back at the first host", options, to(s.URL, local, s.URL+"/echo"), []string{basic, cookie}, nil},
		{"the user of the new URL", options, to(s.URL, strings.Replace(local, "//", "//a:b@", 1)+"/echo"), []string{"Authorization: Basic YTpi\n"}, []string{"Cookie"}},
		// the password of the options does not join the user of the new URL
		{"the user of the new URL without a password", options, to(s.URL, strings.Replace(local, "//", "//a@", 1)+"/echo"), []string{"Authorization: Basic YTo=\n"}, nil},
	} {
		a := runCase(t, s.URL, nil, append(append([]string{"-q", "-O", "-"}, tt.args...), tt.url)...)
		if a.Status != 0 || !strings.HasPrefix(a.Stdout, "GET /echo\n") {
			t.Errorf("%s: status %d, %q", tt.name, a.Status, a.Stdout)
		}
		for _, v := range tt.want {
			if !strings.Contains(a.Stdout, v) {
				t.Errorf("%s: the request lacks %q:\n%s", tt.name, v, a.Stdout)
			}
		}
		for _, v := range tt.none {
			if strings.Contains(a.Stdout, v) {
				t.Errorf("%s: the request holds %q:\n%s", tt.name, v, a.Stdout)
			}
		}
	}
	// a server that asks for the user after the redirect does not get it
	a := runCase(t, s.URL, nil, "-nv", "-O", "-", "--user=u", "--password=p", to(s.URL, local+"/ask"))
	want := "The user and the password go only to @U.\nUsername/Password Authentication Failed.\n"
	// localhost can also have an address of IPv6, where no server listens
	if a.Status != exitAuth || a.Stdout != "" || !strings.HasSuffix(a.Stderr, want) {
		t.Errorf("a server that asks: status %d, %q, %q, want %d, no output, %q", a.Status, a.Stdout, a.Stderr, exitAuth, want)
	}
}

// TestReference runs GNU Wget and the applet against the same server, and
// compares the statuses, the files, the lines of -nv and those of -S.
func TestReference(t *testing.T) {
	if testing.Short() {
		t.Skip("the comparison with GNU Wget is long")
	}
	if runtime.GOOS != "linux" {
		t.Skip("the comparison runs where GNU Wget 1.25 is on PATH, on Linux")
	}
	if !reference(t) {
		t.Skip("GNU Wget 1.25 is not on PATH")
	}
	s := server(t)
	port := s.Listener.Addr().(*net.TCPAddr).Port
	tests := []struct {
		args  []string
		setup map[string]string
		// differs gives the reason that the applet differs from GNU Wget
		// on purpose. The two answers must then differ, and
		// TestRedirectSecrets holds that of the applet.
		differs string
	}{
		{args: []string{"-nv", "@U/hello"}},
		{args: []string{"-nv", "-S", "@U/hello"}},
		{args: []string{"-nv", "-S", "@U/redir2"}},
		{args: []string{"-nv", "@U/hello", "@U/dir/", "@U/404"}},
		{args: []string{"-nv", "@U/chunked"}},
		{args: []string{"-nv", "@U/404"}},
		{args: []string{"-nv", "@U/500"}},
		{args: []string{"-nv", "@U/loop"}},
		{args: []string{"-nv", "--max-redirect=0", "@U/redir"}},
		{args: []string{"-nv", "@U/auth"}},
		{args: []string{"-nv", "--user=u", "--password=p", "@U/auth"}},
		{args: []string{"-nv", "--user=u", "--password=x", "@U/auth"}},
		{args: []string{"-nv", "--content-disposition", "@U/cd"}},
		{args: []string{"-nv", "--spider", "@U/hello"}},
		{args: []string{"-nv", "--spider", "@U/404"}},
		{args: []string{"-nv", "-O", "out", "@U/hello", "@U/hello"}},
		{args: []string{"-nv", "-O", "out", "@U/404"}},
		{args: []string{"-nv", "-O", "-", "@U/hello"}},
		{args: []string{"-nv", "-P", "sub", "@U/hello"}},
		{args: []string{"-nv", "-O", "-", "--post-data=a=b", "@U/echo"}},
		{args: []string{"-nv", "-O", "-", "--method=PATCH", "@U/echo"}},
		{args: []string{"-nv", "-O", "-", "--method=put", "--body-data=xy", "--header=X-A: 1", "-U", "ua", "@U/echo"}},
		{args: []string{"-nv", "@U/hello"}, setup: map[string]string{"hello": "old"}},
		{args: []string{"-nv", "-nc", "@U/hello"}, setup: map[string]string{"hello": "old"}},
		{args: []string{"-nv", "-c", "@U/big"}, setup: map[string]string{"big": "0123"}},
		{args: []string{"-nv", "-c", "@U/hello"}, setup: map[string]string{"hello": "0123456789abcdef"}},
		{args: []string{"-nv", "-N", "@U/lm"}},
		{args: []string{"-nv", "-i", "list"}, setup: map[string]string{"list": "@U/hello\n\nhttp://# c\n@U/404\n"}},
		{args: []string{"-nv", "-i", "nofile"}},
		{args: []string{"-nv", "http://127.0.0.1:1/"}},
		{args: []string{"-nv", "-4", "http://[::1]:1/"}},
		{args: []string{"-nv", "foo:bar"}},
		{args: []string{"-nv", "a.b:c"}},
		// the user and the headers after a redirect to another host
		{args: []string{"-nv", "-O", "-", "--user=u", "--password=p", "@U/go?u=" + url.QueryEscape("@L/ask")}, differs: secrets},
		{args: []string{"-nv", "-O", "-", "--auth-no-challenge", "--user=u", "--password=p", "@U/go?u=" + url.QueryEscape("@L/ask")}, differs: secrets},
		{args: []string{"-nv", "-O", "-", "--auth-no-challenge", "--user=u", "--password=p", "@U/go?u=" + url.QueryEscape("@L/echo")}, differs: secrets},
		{args: []string{"-nv", "-O", "-", "http://u:p@@H/go?u=" + url.QueryEscape("@L/ask")}},
		{args: []string{"-nv", "-O", "-", "http://u:p@@H/go?u=" + url.QueryEscape("@U/ask")}},
		{args: []string{"-nv", "-O", "-", "http://u:p@@H/go?u=/ask"}},
		{args: []string{"-nv", "-O", "-", "--auth-no-challenge", "http://u:p@@H/go?u=" + url.QueryEscape("@L/ask")}},
		{args: []string{"-nv", "-O", "-", "--auth-no-challenge", "http://u:p@@H/go?u=" + url.QueryEscape("@L/echo")}},
		{args: []string{"-nv", "-O", "-", "@U/go?u=" + url.QueryEscape("http://a:b@localhost:PORT/ask")}},
		{args: []string{"-nv", "-O", "-", "--user=u", "--password=p", "@U/go?u=" + url.QueryEscape("http://a:b@localhost:PORT/ask")}},
		{args: []string{"-nv", "-O", "-", "--user=u", "--password=p", "http://a:b@@H/ask"}},
		{args: []string{"-nv", "-O", "-", "--header=Authorization: x", "--header=Cookie: k=v", "--header=X-A: 1", "@U/go?u=" + url.QueryEscape("@L/echo")}, differs: secrets},
		{args: []string{"-nv", "-O", "-", "--header=Host: h.test", "@U/go?u=" + url.QueryEscape("@L/echo")}},
		{args: []string{"-nv", "--user=u", "--password=p", "@U/ask", "@U/echo", "@L/echo"}},
		// the text of a server on the terminal, and the names that it gives
		{args: []string{"-nv", "-S", "-O", "-", raw("HTTP/1.1 200 O\x1b[31mK\nX-A: \x1b]0;t\x07\x9b\xff\nContent-Length: 1\n\nx")}},
		{args: []string{"-nv", raw("HTTP/1.1 404 N\x1b[31mo\nContent-Length: 0\n\n")}},
		{args: []string{"-nv", raw("HTTP/1.1 302 F\nConnection: close\nLocation: /hello?\x1b[31m\nContent-Length: 0\n\n")}},
		{args: []string{"-nv", raw("HTTP/1.1 302 F\nConnection: close\nLocation: file:///etc/passwd\nContent-Length: 0\n\n")}},
		{args: []string{"-nv", "--content-disposition", raw("HTTP/1.1 200 OK\nContent-Disposition: attachment; filename=\"../../e\x1bs\"\nContent-Length: 1\n\nx")}},
		{args: []string{"-nv", "--content-disposition", raw("HTTP/1.1 200 OK\nContent-Disposition: attachment; filename=\".wgetrc\"\nContent-Length: 1\n\nx")}},
		{args: []string{"-nv", "--content-disposition", raw("HTTP/1.1 200 OK\nContent-Disposition: attachment; filename=\"/abs/f\"\nContent-Length: 1\n\nx")}},
		{args: []string{"-nv", "@U/raw/a%1b%5b31m%2e%2e%2fb%7f%80%9f%c3%a9%3f%25%?r=" + url.QueryEscape("HTTP/1.1 200 OK\nContent-Length: 1\n\nx")}},
		{args: []string{"-nv", "@U/dir/a/../%2e%2E/./dir/b;c/d e|\\^`{}<>/..?x/../y"}},
		{args: []string{"-nv", "@U/dir/a/.."}},
		{args: []string{"-nv", "@U/dir/a/%2e%2E"}},
		{args: []string{"-nv", "-P", "p", "@U/dir/x/..?q=%2e%2e%2f"}},
		{args: []string{"-nv", "-t1", "-O", "-", "@U/longhead"}},
		{args: []string{"-nv", "-O", "-", "http://localhost:1/"}},
		// a range that is not the one of -c
		{args: []string{"-nv", "-c", "-O-", "@U/hello"}},
		{args: []string{"-nv", "-t1", "-c", "@U/raw/f?r=" + url.QueryEscape("HTTP/1.1 206 P\nContent-Range: bytes 0-3/8\nContent-Length: 4\n\nabcd")}, setup: map[string]string{rawName("HTTP/1.1 206 P\nContent-Range: bytes 0-3/8\nContent-Length: 4\n\nabcd"): "0123"}},
		{args: []string{"-nv", "-t1", "-c", "@U/raw/f?r=" + url.QueryEscape("HTTP/1.1 206 P\nContent-Range: bytes 4-7/8\nContent-Length: 4\n\nabcd")}, setup: map[string]string{rawName("HTTP/1.1 206 P\nContent-Range: bytes 4-7/8\nContent-Length: 4\n\nabcd"): "0123"}},
		{args: []string{"-nv", "-t1", "-c", "@U/raw/f?r=" + url.QueryEscape("HTTP/1.1 206 P\nContent-Length: 4\n\nabcd")}, setup: map[string]string{rawName("HTTP/1.1 206 P\nContent-Length: 4\n\nabcd"): "0123"}},
		{args: []string{"-nv", "-t1", "-O", "-", raw("HTTP/1.1 206 P\nContent-Range: bytes 4-7/8\nContent-Length: 4\n\nabcd")}},
		{args: []string{"-nv", "-t1", "-O", "-", raw("HTTP/1.1 200 OK\nTransfer-Encoding: chunked\n\n-1\nabcd\n0\n\n")}},
		{args: []string{"-q", "-o", "log", "@U/404"}},
		{args: []string{"-nv", "-a", "log", "@U/hello"}, setup: map[string]string{"log": "old\n"}},
		{args: []string{"--body-data=x", "@U/echo"}},
		{args: []string{"-nc", "-N", "@U/hello"}},
		{args: []string{"--bogus"}},
		{args: []string{}},
	}
	local := fmt.Sprintf("http://localhost:%d", port)
	fill := strings.NewReplacer("@U", s.URL, "@L", local, "@H", s.Listener.Addr().String(), url.QueryEscape("@U"), url.QueryEscape(s.URL), url.QueryEscape("@L"), url.QueryEscape(local), "PORT", fmt.Sprint(port))
	clean := func(s, u string) string {
		s = stamp.ReplaceAllString(s, "TIME")
		s = strings.ReplaceAll(s, u, "@U")
		s = strings.ReplaceAll(s, fmt.Sprint(port), "PORT")
		s = summary.ReplaceAllString(s, "$1 TIME")
		lines := strings.Split(s, "\n")
		out := lines[:0]
		for _, l := range lines {
			if strings.HasPrefix(l, "  Date: ") {
				continue
			}
			out = append(out, l)
		}
		return strings.Join(out, "\n")
	}
	for _, tt := range tests {
		var got [2]string
		for i, cmd := range []*applet.Command{nil, Wget} {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "wgetrc"), nil, 0o644); err != nil {
				t.Fatal(err)
			}
			for name, data := range tt.setup {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(fill.Replace(data)), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			args := []string{"wget"}
			for _, a := range tt.args {
				args = append(args, fill.Replace(a))
			}
			st, stdout, stderr := realRun(t, cmd, dir, args...)
			stderr = strings.ReplaceAll(stderr, "/usr/bin/wget:", "wget:")
			if slices.ContainsFunc(tt.args, func(a string) bool {
				return strings.Contains(a, "localhost") || strings.Contains(a, "@L") || strings.Contains(a, url.QueryEscape("@L"))
			}) {
				// GNU Wget goes on with the connection to 127.0.0.1 for
				// localhost, and the applet connects again
				stderr = strings.ReplaceAll(stderr, "failed: Connection refused.\n", "")
			}
			got[i] = fmt.Sprintf("status %d\nstdout:\n%s\nstderr:\n%s\nfiles:\n%s", st, clean(stdout, s.URL), clean(stderr, s.URL), clean(tree(t, dir), s.URL))
		}
		if tt.differs != "" {
			if got[0] == got[1] {
				t.Errorf("%q: the applet does not differ from GNU Wget: %s", tt.args, tt.differs)
			}
			continue
		}
		if got[0] != got[1] {
			t.Errorf("%q:\nGNU Wget:\n%s\nthe applet:\n%s", tt.args, got[0], got[1])
		}
	}
}
