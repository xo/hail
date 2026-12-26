//go:build !tinygo

// The servers of httptest need the package net of Go, which TinyGo does
// not give on a host. TestServer in curl_test.go runs under TinyGo too.

package curl

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"context"
	"encoding/pem"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// handler is the server of the tests. It answers each path in a fixed
// way, so that curl and the applet get the same answers.
func handler(t *testing.T, tlsURL func() string) http.Handler {
	var mu sync.Mutex
	tries := make(map[string]int)
	m := http.NewServeMux()
	m.HandleFunc("/echo", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		w.Header()["x-lower-case"] = []string{"yes"}
		fmt.Fprintf(w, "%s %s %s\nHost: %s\n", r.Method, r.RequestURI, r.Proto, r.Host)
		var keys []string
		for k := range r.Header {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Fprintf(w, "%s: %q\n", k, r.Header[k])
		}
		if len(r.TransferEncoding) > 0 {
			fmt.Fprintf(w, "Transfer-Encoding: %q\n", r.TransferEncoding)
		}
		b, _ := io.ReadAll(r.Body)
		fmt.Fprintf(w, "body %q\n", b)
	})
	m.HandleFunc("/status/", func(w http.ResponseWriter, r *http.Request) {
		n, _ := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/status/"))
		w.WriteHeader(n)
		fmt.Fprintf(w, "status %d\n", n)
	})
	m.HandleFunc("/redir/", func(w http.ResponseWriter, r *http.Request) {
		n, _ := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/redir/"))
		if n <= 0 {
			http.Redirect(w, r, "/echo", http.StatusFound)
			return
		}
		http.Redirect(w, r, fmt.Sprintf("/redir/%d", n-1), http.StatusFound)
	})
	m.HandleFunc("/code/", func(w http.ResponseWriter, r *http.Request) {
		n, _ := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/code/"))
		w.Header().Set("Location", "../echo?from="+strconv.Itoa(n))
		w.WriteHeader(n)
	})
	m.HandleFunc("/cookie", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "a", Value: "1"})
		http.SetCookie(w, &http.Cookie{Name: "b", Value: "2", Path: "/", HttpOnly: true, Expires: time.Date(2040, 1, 1, 0, 0, 0, 0, time.UTC)})
		http.SetCookie(w, &http.Cookie{Name: "c", Value: "3", Domain: "localhost", Path: "/x"})
		http.SetCookie(w, &http.Cookie{Name: "dd", Value: "4", Path: "/echo"})
		fmt.Fprintln(w, "ok")
	})
	m.HandleFunc("/gzip", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Encoding", "gzip")
		z := gzip.NewWriter(w)
		fmt.Fprintln(z, "hello gzip")
		z.Close()
	})
	m.HandleFunc("/deflate", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Encoding", "deflate")
		z := zlib.NewWriter(w)
		fmt.Fprintln(z, "hello deflate")
		z.Close()
	})
	m.HandleFunc("/chunked", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "part1\n")
		w.(http.Flusher).Flush()
		fmt.Fprint(w, "part2\n")
	})
	m.HandleFunc("/slow", func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(3 * time.Second):
		case <-r.Context().Done():
		}
		fmt.Fprint(w, "late\n")
	})
	m.HandleFunc("/range", func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "f.txt", time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC), strings.NewReader("0123456789abcdefghij"))
	})
	m.HandleFunc("/retry", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		tries[r.URL.RawQuery]++
		n := tries[r.URL.RawQuery]
		mu.Unlock()
		if n == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			fmt.Fprintln(w, "busy")
			return
		}
		fmt.Fprintf(w, "try %d\n", n)
	})
	m.HandleFunc("/short", func(w http.ResponseWriter, r *http.Request) {
		c, buf, _ := w.(http.Hijacker).Hijack()
		buf.WriteString("HTTP/1.1 200 OK\r\nContent-Length: 10\r\n\r\nhalf\n")
		buf.Flush()
		c.Close()
	})
	m.HandleFunc("/empty", func(w http.ResponseWriter, r *http.Request) {
		c, _, _ := w.(http.Hijacker).Hijack()
		c.Close()
	})
	m.HandleFunc("/raw", func(w http.ResponseWriter, r *http.Request) {
		c, buf, _ := w.(http.Hijacker).Hijack()
		buf.WriteString("HTTP/1.1 200 OK\r\nX-First: 1\r\nset-cookie: s=1\r\nX-Multi: a\r\nX-Multi: b\r\nContent-Type: application/json\r\nContent-Length: 3\r\n\r\n{}\n")
		buf.Flush()
		c.Close()
	})
	// the headers Set-Cookie are the lines of the query c, as they are
	m.HandleFunc("/set", func(w http.ResponseWriter, r *http.Request) {
		c, buf, _ := w.(http.Hijacker).Hijack()
		buf.WriteString("HTTP/1.1 200 OK\r\n")
		for _, v := range strings.Split(r.URL.Query().Get("c"), "\n") {
			buf.WriteString("Set-Cookie: " + v + "\r\n")
		}
		buf.WriteString("Content-Length: 0\r\n\r\n")
		buf.Flush()
		c.Close()
	})
	// many cookies, and one that is too long
	m.HandleFunc("/many", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Add("Set-Cookie", "long="+strings.Repeat("x", 4100))
		for i := range 60 {
			w.Header().Add("Set-Cookie", fmt.Sprintf("n%d=%s", i, strings.Repeat("y", 300)))
		}
	})
	m.HandleFunc("/longhead", func(w http.ResponseWriter, r *http.Request) {
		for range 400 {
			w.Header().Add("X-Long", strings.Repeat("x", 1000))
		}
	})
	m.HandleFunc("/go", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", r.URL.Query().Get("u"))
		w.WriteHeader(http.StatusFound)
	})
	m.HandleFunc("/to-tls", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, tlsURL()+"/echo", http.StatusMovedPermanently)
	})
	m.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.RequestURI, "http://") {
			fmt.Fprintf(w, "proxied %s %s\nProxy-Authorization: %q\nProxy-Connection: %q\n", r.Method, r.RequestURI, r.Header.Get("Proxy-Authorization"), r.Header.Get("Proxy-Connection"))
			return
		}
		http.NotFound(w, r)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodConnect {
			tunnel(t, w, r)
			return
		}
		m.ServeHTTP(w, r)
	})
}

// tunnel answers a request CONNECT as a proxy does.
func tunnel(t *testing.T, w http.ResponseWriter, r *http.Request) {
	dst, err := net.Dial("tcp", r.Host)
	if err != nil {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	c, buf, err := w.(http.Hijacker).Hijack()
	if err != nil {
		dst.Close()
		return
	}
	buf.WriteString("HTTP/1.1 200 Connection established\r\n\r\n")
	buf.Flush()
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, _ = io.Copy(dst, buf)
		dst.Close()
	}()
	go func() {
		defer wg.Done()
		_, _ = io.Copy(c, dst)
		c.Close()
	}()
	wg.Wait()
}

// compareCase is one run of curl and of the applet.
type compareCase struct {
	args  []string
	stdin string
	files map[string]string
	env   []string
	// stderr compares the standard error too.
	stderr bool
}

// normalizers make the parts of an answer that change from run to run
// the same: the date, the boundary of a form, the times and the ports.
var normalizers = []struct {
	re   *regexp.Regexp
	with string
}{
	{regexp.MustCompile(`(?i)Date: [^\r\n]*`), "Date: DATE"},
	{regexp.MustCompile(`"date":\["[^"]*"\]`), `"date":["DATE"]`},
	{regexp.MustCompile(`-{24}[A-Za-z0-9]{22}`), "BOUNDARY"},
	{regexp.MustCompile(`"(time_[a-z]+|local_port|speed_download|speed_upload|curl_version)":("[^"]*"|[0-9.]+)`), `"$1":X`},
	{regexp.MustCompile(`TIME=[0-9.]+`), "TIME=X"},
}

func normalize(s string) string {
	for _, n := range normalizers {
		s = n.re.ReplaceAllString(s, n.with)
	}
	return s
}

// answer is what one run gave.
type answer struct {
	stdout, stderr string
	status         int
	files          string
}

// runCompare runs args in a new folder with the files files, with the
// applet when ref is false and with the curl of the host when it is true.
func runCompare(t *testing.T, ref bool, k compareCase, repl *strings.Replacer) answer {
	t.Helper()
	dir := t.TempDir()
	for name, data := range k.files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(repl.Replace(data)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run := "app"
	if ref {
		run = "ref"
	}
	args := []string{"curl"}
	for _, a := range k.args {
		args = append(args, strings.ReplaceAll(repl.Replace(a), "{N}", run))
	}
	var stdout, stderr bytes.Buffer
	env := applet.Environ{"LC_ALL=C", "HOME=" + dir, "PATH=" + os.Getenv("PATH")}
	for _, e := range k.env {
		env = append(env, repl.Replace(e))
	}
	inv := &applet.Invocation{
		Args: args, Stdin: strings.NewReader(k.stdin), Stdout: &stdout, Stderr: &stderr,
		FS: vfs.OS(), Dir: dir, Env: env, Umask: 0o22, Host: applet.SystemHost(),
		Runner: &applet.ProcessRunner{Umask: 0o22}, Applet: "curl", Direct: true,
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var res applet.Result
	if ref {
		var err error
		if res, err = inv.Runner.Run(ctx, inv, args); err != nil {
			t.Fatal(err)
		}
	} else {
		res = Curl.Run(ctx, inv)
	}
	return answer{
		stdout: normalize(stdout.String()),
		stderr: normalize(stderr.String()),
		status: res.Status,
		files:  normalize(treeOf(t, dir, k.files)),
	}
}

// treeOf returns the files under dir, other than those of the case, with
// their contents.
func treeOf(t *testing.T, dir string, before map[string]string) string {
	var b strings.Builder
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if old, ok := before[rel]; ok && old == string(data) {
			return nil
		}
		fmt.Fprintf(&b, "%s: %q\n", rel, data)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// refVersion returns the first line of curl --version, of the curl on PATH,
// and whether that curl has the public suffix list.
func refVersion(t *testing.T) (first string, psl bool) {
	t.Helper()
	var stdout bytes.Buffer
	inv := &applet.Invocation{
		Args: []string{"curl", "--version"}, Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: io.Discard,
		FS: vfs.OS(), Dir: t.TempDir(), Env: applet.Environ{"LC_ALL=C", "PATH=" + os.Getenv("PATH")}, Umask: 0o22,
		Host: applet.SystemHost(), Runner: &applet.ProcessRunner{Umask: 0o22}, Applet: "curl", Direct: true,
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := inv.Runner.Run(ctx, inv, inv.Args); err != nil {
		t.Fatal(err)
	}
	first, rest, _ := strings.Cut(stdout.String(), "\n")
	return first, slices.Contains(strings.Fields(rest), "PSL")
}

// TestCompare runs curl of the host and the applet against the same
// servers on 127.0.0.1, and compares the bodies, the headers of -i and
// -D, the output of -w, the files and the exit statuses.
func TestCompare(t *testing.T) {
	finder := &applet.Invocation{FS: vfs.OS(), Dir: "/", Env: applet.Environ{"PATH=" + os.Getenv("PATH")}}
	if _, err := finder.LookPath("curl"); err != nil {
		t.Skip("no curl on PATH")
	}
	v, psl := refVersion(t)
	if !strings.HasPrefix(v, "curl 8.24.") {
		// The answers name the release, as in User-Agent, so only the
		// release of the reference compares (D51).
		t.Skipf("curl on PATH is not curl 8.24, the reference: %q", v)
	}
	if !psl {
		// Such a curl, as that of OpenBSD, takes a cookie for a whole
		// suffix such as co.uk.
		t.Skip("curl on PATH has no public suffix list, as the reference has")
	}
	var tlsSrv *httptest.Server
	tlsURL := func() string { return tlsSrv.URL }
	srv := httptest.NewServer(handler(t, tlsURL))
	defer srv.Close()
	tlsSrv = httptest.NewUnstartedServer(handler(t, tlsURL))
	// curl ends the handshake with a server that it does not trust, and
	// the server logs that
	tlsSrv.Config.ErrorLog = log.New(io.Discard, "", 0)
	tlsSrv.StartTLS()
	defer tlsSrv.Close()
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: tlsSrv.Certificate().Raw}))
	sockDir, err := os.MkdirTemp("/tmp", "curlsock")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(sockDir)
	sock := filepath.Join(sockDir, "s")
	ul, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	usrv := &http.Server{Handler: handler(t, tlsURL)}
	go usrv.Serve(ul)
	defer usrv.Close()
	closed, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closedAddr := closed.Addr().String()
	closed.Close()
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(srv.URL, "http://"))
	repl := strings.NewReplacer("{U}", srv.URL, "{S}", tlsSrv.URL, "{P}", port, "{H}", strings.TrimPrefix(srv.URL, "http://"), "{SOCK}", sock, "{CLOSED}", closedAddr)
	cafile := map[string]string{"ca.pem": ca}
	// two servers of two names, and the cookies that c sets
	names := []string{"-s", "--resolve", "a.test:{P}:127.0.0.1", "--resolve", "b.test:{P}:127.0.0.1", "--resolve", "x.a.test:{P}:127.0.0.1"}
	named := func(args ...string) []string { return append(slices.Clone(names), args...) }
	set := func(lines ...string) string { return "/set?c=" + url.QueryEscape(strings.Join(lines, "\n")) }
	// a server of the name host that sets a cookie for each of the domains
	suffixed := func(host string, domains ...string) []string {
		lines := make([]string, len(domains))
		for i, d := range domains {
			lines[i] = fmt.Sprintf("c%d=1; domain=%s", i, d)
		}
		return []string{"-s", "-c", "-", "--resolve", "*:{P}:127.0.0.1", "http://" + host + ":{P}" + set(lines...)}
	}
	other := "{U}/go?u=" + url.QueryEscape("http://b.test:"+port+"/echo")
	back := "http://a.test:{P}/go?u=" + url.QueryEscape("http://b.test:"+port+"/go?u="+url.QueryEscape("http://a.test:"+port+"/echo"))
	cases := []compareCase{
		// the cookies that curl refuses
		{args: []string{"-s", "-c", "jar", "{U}" + set("a=1\tb", "b\tc=1", "d=1\t", "e=2; path=/x\ty", "=x", "f", "g=", "h=1; domain=", "i=\"q q\"")}},
		{args: []string{"-s", "-c", "jar", "{U}" + set("__Secure-a=1", "__Secure-b=2; secure", "__Host-c=3; secure", "__Host-d=4; secure; path=/", "__host-e=5")}},
		{args: named("-c", "jar", "http://a.test:{P}"+set("a=1; secure", "__Secure-b=2; secure", "b=2; domain=a.test", "c=3; domain=.a.test", "d=4; domain=b.test", "e=5; domain=x.a.test"))},
		{args: named("-c", "jar", "http://x.a.test:{P}"+set("a=1; domain=a.test; path=/", "a=2; path=/", "b=1; path=/p/", "c=1; path=\"/q/\"", "d=1; path=r"), "http://a.test:{P}/echo", "http://x.a.test:{P}/echo")},
		{args: named("-b", "jar", "-c", "out", "http://a.test:{P}"+set("s=new; path=/login/en", "s=new; path=/loginx", "s=new; path=/", "t=new; path=/")), files: map[string]string{"jar": "a.test\tFALSE\t/login\tTRUE\t0\ts\told\na.test\tFALSE\t/\tTRUE\t0\tt\told\n"}},
		{args: []string{"-s", "-b", "jar", "-c", "out", "{U}/echo"}, files: map[string]string{"jar": "127.0.0.1\tFALSE\t/\tFALSE\t0\t__Secure-a\t1\n127.0.0.1\tTRUE\t/\tTRUE\t0\t__Host-b\t1\n127.0.0.1\tFALSE\t/\tTRUE\t0\t__Host-c\t1\n127.0.0.1\tFALSE\t/\tFALSE\t0\td\t\x01\n127.0.0.1\tFALSE\t/echo/\tFALSE\t0\te\t1\n"}},
		{args: []string{"-s", "-c", "jar", "{U}/many", "{U}/echo"}},
		{args: []string{"-s", "-c", "jar", "{U}" + set("b=1; max-age=9223372036854775807", "d=1; max-age=\"-5\"", "f=1; max-age=")}},
		{args: named("-b", "jar", "-c", "out", "http://a.test:{P}/echo", "http://b.test:{P}/echo"), files: map[string]string{"jar": "Set-Cookie: all=1\nSet-Cookie: one=1; domain=a.test\n"}},
		{args: []string{"-s", "-b", "jar", "-c", "out", "{U}/echo"}, files: map[string]string{"jar": "Set-Cookie: all=1\n"}},
		{args: named("-b", "jar", "-H", "Host: b.test:99", "http://a.test:{P}/echo"), files: map[string]string{"jar": "a.test\tFALSE\t/\tFALSE\t0\ta\t1\nb.test\tFALSE\t/\tFALSE\t0\tb\t1\n"}},
		{args: []string{"-s", "{U}/longhead"}},
		// the domains of the list of public suffixes, and the hosts on it
		{args: suffixed("a.co.uk", "co.uk", ".co.uk", "uk", "a.co.uk", "CO.UK", "co.uk.")},
		{args: suffixed("x.a.co.uk", "a.co.uk", "co.uk")},
		{args: suffixed("co.uk", "co.uk", "uk", "")},
		{args: suffixed("A.CO.UK", "CO.UK", "a.co.uk")},
		{args: suffixed("a.github.io", "github.io", "io", "a.github.io")},
		{args: suffixed("github.io", "github.io")},
		{args: suffixed("a.com", "com", "a.com")},
		{args: suffixed("a.local", "local")},
		{args: suffixed("one", "one")},
		{args: suffixed("a.localhost", "localhost")},
		{args: suffixed("localhost", "localhost")},
		{args: suffixed("a.b.ck", "b.ck", "ck", "a.b.ck")},
		{args: suffixed("x.www.ck", "www.ck", "ck")},
		{args: suffixed("a.city.kawasaki.jp", "city.kawasaki.jp", "kawasaki.jp")},
		{args: suffixed("a.xn--p1ai", "xn--p1ai")},
		{args: suffixed("x.a.co.uk.", "a.co.uk.", "co.uk.", "a.co.uk")},
		{args: suffixed("127.0.0.1", "0.0.1", "127.0.0.1")},
		{args: named("-b", "jar", "-c", "out", "http://a.test:{P}/echo"), files: map[string]string{"jar": ".co.uk\tTRUE\t/\tFALSE\t0\ta\t1\nSet-Cookie: b=1; domain=com\n.a.co.uk\tTRUE\t/\tFALSE\t0\tc\t1\nlocalhost\tTRUE\t/\tTRUE\t0\t__Host-d\t1\nSet-Cookie: __Host-e=1; domain=com; secure; path=/\nSet-Cookie: f=1; domain=x.com\n127.0.0.1\tTRUE\t/\tFALSE\t0\tg\t1\nuk\tFALSE\t/\tFALSE\t0\th\t1\n"}},
		// the secrets after a redirect to another server
		{args: named("-L", "-b", "k=v", "-u", "me:pw", other)},
		{args: named("-L", "-b", "k=v", "-u", "me:pw", "--location-trusted", other)},
		{args: named("-L", "-H", "Host: h.test", "-H", "Cookie: k=v", "-H", "Authorization: x", "-H", "X-Other: 1", other)},
		{args: named("--location-trusted", "-H", "Host: h.test", "-H", "Cookie: k=v", "-H", "Authorization: x", other)},
		{args: named("-L", "-b", "k=v", "-u", "me:pw", "-H", "Host: h.test", "-H", "Authorization: x", back)},
		{args: named("-L", "-b", "k=v", "-u", "me:pw", back)},
		{args: named("-L", "http://me:pw@{H}/redir/1", "-w", "%{url_effective}\\n")},
		{args: named("-L", "-e", ";auto", "http://me:pw@{H}/redir/1#f")},
		{args: named("-L", "http://me:pw@{H}/go?u="+url.QueryEscape("http://b.test:"+port+"/echo"), "-w", "%{url_effective} %{redirect_url}\\n")},
		{args: named("-L", "{U}/go?u="+url.QueryEscape("http://u:p@b.test:"+port+"/echo"), "-w", "%{url_effective}\\n")},
		{args: named("{U}/go?u="+url.QueryEscape("http://u:p@b.test:"+port+"/echo"), "-w", "%{redirect_url}\\n")},
		{args: named("-L", "-u", "me:pw", "{U}/go?u="+url.QueryEscape("http://u:p@b.test:"+port+"/echo"))},
		{args: named("-L", "-u", "me:pw", "http://u:p@{H}/echo")},
		{args: named("-L", "-u", "me:pw", "{U}/go?u="+url.QueryEscape("http://u:p@127.0.0.1:"+port+"/echo"))},
		{args: named("-L", "-u", "me:pw", "{U}/go?u="+url.QueryEscape("http://u:p@b.test:"+port+"/redir/1"))},
		{args: named("--location-trusted", "-u", "me:pw", "{U}/go?u="+url.QueryEscape("http://u:p@b.test:"+port+"/redir/1"))},
		{args: named("--location-trusted", "http://me:pw@{H}/go?u="+url.QueryEscape("http://b.test:"+port+"/redir/1"))},
		{args: named("-L", "http://me:pw@{H}/go?u="+url.QueryEscape("http://b.test:"+port+"/go?u="+url.QueryEscape("http://127.0.0.1:"+port+"/echo")))},
		{args: named("-L", "http://me:pw@{H}/go?u="+url.QueryEscape("http://127.0.0.1:"+port+"/echo"))},
		{args: named("-L", "-u", "me:pw", "http://{H}/go?u="+url.QueryEscape("http://127.0.0.1:"+port+"/echo"))},
		{args: named("-L", "--netrc-file", "n", other), files: map[string]string{"n": "machine 127.0.0.1 login l1 password p1\nmachine b.test login l2 password p2\n"}},
		{args: named("-L", "--netrc-file", "n", other), files: map[string]string{"n": "default login l1 password p1\n"}},
		{args: named("-L", "-n", back), files: map[string]string{".netrc": "machine a.test login l1 password p1\n"}},
		{args: []string{"-s", "-n", "{U}/echo"}, env: []string{"NETRC=n"}, files: map[string]string{"n": "default login l1 password p1\n"}},
		{args: []string{"-sS", "-n", "{U}/echo"}, stderr: true},
		{args: []string{"-sS", "--netrc-optional", "{U}/echo"}, stderr: true},
	}
	// the entries of a .netrc file, for no user, for a user and for a user
	// with a password
	for _, n := range []string{
		"machine 127.0.0.1 login l1 password p1\nmachine 127.0.0.1 login u password p3\n",
		"machine 127.0.0.1 login l1 password p1\ndefault login d password p3\n",
		"machine 127.0.0.1 password p1\n",
		"machine 127.0.0.1 login u\n",
		"machine 127.0.0.1 login \"a b\" password \"p\\\"\\\\q\"\n",
		"machine 127.0.0.1 login u password \"p\n",
		"machine 127.0.0.1 login u password \"a\\nb\"\n",
		"# machine 127.0.0.1 login no password no\nMachine 127.0.0.1 LOGIN u account x Password p # c\n",
		"macdef m\nmachine 127.0.0.1 login no password no\n\nmachine 127.0.0.1 login u password p\n",
		"machine 127.0.0.1\nmachine other login u password p\n",
		"login x password y machine 127.0.0.1 junk login u junk password p",
		"machine 127.0.0.1 login",
		"default password p machine 127.0.0.1 login u password q",
		"",
	} {
		f := map[string]string{"n": n}
		for _, user := range []string{"", "u@", "u:own@"} {
			cases = append(cases,
				compareCase{args: []string{"-sS", "--netrc-file", "n", "http://" + user + "{H}/echo"}, files: f, stderr: true},
				compareCase{args: []string{"-sS", "--netrc-optional", "--netrc-file", "n", "http://" + user + "{H}/echo"}, files: f, stderr: true})
		}
	}
	cases = append(cases, []compareCase{
		{args: []string{"-s", "{U}/echo"}},
		{args: []string{"-si", "{U}/echo"}},
		{args: []string{"{U}/echo", "-s", "--include"}},
		{args: []string{"-sI", "{U}/status/404"}},
		{args: []string{"-sf", "{U}/status/404"}},
		{args: []string{"-sSf", "-i", "{U}/status/404"}, stderr: true},
		{args: []string{"-s", "--fail-with-body", "{U}/status/500"}},
		{args: []string{"-s", "{U}/status/500", "-w", "%{http_code}\\n"}},
		{args: []string{"-siL", "{U}/redir/2"}},
		{args: []string{"-s", "-L", "--max-redirs", "1", "{U}/redir/3", "-w", "%{num_redirects} %{redirect_url} %{url_effective} %{exitcode}\\n"}},
		{args: []string{"-s", "-o", "/dev/null", "-w", "%{redirect_url}|%{num_redirects}|%{content_type}|%{size_download}|%{size_header}|%{size_request}|%{http_version}|%{scheme}|%{method}|%{response_code}|%{num_headers}\\n", "{U}/redir/1"}},
		{args: []string{"-s", "-d", "a=1", "-d", "b=2", "-H", "X-A: b", "-H", "Accept:", "-H", "Empty;", "{U}/echo"}},
		{args: []string{"-s", "-H", "@h.txt", "{U}/echo"}, files: map[string]string{"h.txt": "X-One: 1\nX-Two: 2\n"}},
		{args: []string{"-s", "-c", "jar.txt", "{U}/cookie"}},
		{args: []string{"-s", "-c", "jar.txt", "{U}/status/200"}},
		{args: []string{"-s", "-b", "jar.txt", "{U}/echo"}, files: map[string]string{"jar.txt": "127.0.0.1\tFALSE\t/\tFALSE\t0\tz\t9\n#HttpOnly_127.0.0.1\tFALSE\t/echo\tFALSE\t0\tlong\t8\n127.0.0.1\tFALSE\t/x\tFALSE\t0\tnot\tsent\n"}},
		{args: []string{"-s", "-b", "jar.txt", "-c", "out.txt", "-L", "{U}/cookie", "{U}/echo"}, files: map[string]string{"jar.txt": "127.0.0.1\tFALSE\t/\tFALSE\t0\tz\t9\n"}},
		{args: []string{"-s", "-b", "x=1; y=2", "{U}/echo"}},
		{args: []string{"-s", "-b", "", "-c", "-", "{U}/cookie"}},
		{args: []string{"-s", "{U}/gzip", "-o", "g.gz"}},
		{args: []string{"-s", "--compressed", "{U}/gzip", "-w", "%{size_download}\\n"}},
		{args: []string{"-s", "--compressed", "{U}/deflate"}},
		{args: []string{"-s", "--compressed", "-i", "{U}/chunked"}},
		{args: []string{"-sG", "-d", "a=b", "-d", "c=d", "{U}/echo?x=1"}},
		{args: []string{"-sG", "-d", "c=d e", "{U}/echo"}},
		{args: []string{"-s", "--data-urlencode", "a=b c", "--data-urlencode", "=x&y", "--data-urlencode", "plain", "--data-urlencode", "f@d.txt", "{U}/echo"}, files: map[string]string{"d.txt": "1 2\n"}},
		{args: []string{"-s", "-d", "@d.txt", "--data-binary", "@d.txt", "--data-raw", "@d.txt", "{U}/echo"}, files: map[string]string{"d.txt": "a\r\nb\n"}},
		{args: []string{"-s", "-d", "@-", "{U}/echo"}, stdin: "from\nstdin\n"},
		{args: []string{"-s", "--json", `{"a":1}`, "--json", "[2]", "{U}/echo"}},
		{args: []string{"-s", "-u", "ken:pw", "-e", "http://ref/", "-A", "UA/1", "{U}/echo"}},
		{args: []string{"-s", "http://ken:pw@{H}/echo"}},
		{args: []string{"-s", "--url", "{U}/echo", "--url-query", "a=b c"}},
		{args: []string{"-s", "-D", "-", "-o", "out1", "{U}/range"}},
		{args: []string{"-s", "-D", "h.txt", "{U}/range"}},
		{args: []string{"-s", "-O", "{U}/range"}},
		{args: []string{"-s", "-O", "{U}/"}},
		{args: []string{"-s", "--create-dirs", "-o", "d1/d2/f", "{U}/range"}},
		{args: []string{"-s", "--output-dir", "od", "--create-dirs", "-O", "{U}/range"}},
		{args: []string{"-s", "-o", "nod/f", "{U}/range"}},
		{args: []string{"-s", "-o", "a", "-o", "b", "{U}/range", "{U}/status/201", "{U}/status/202"}},
		{args: []string{"-s", "-sf", "-o", "f", "{U}/status/404"}},
		{args: []string{"-s", "-C", "-", "-o", "part", "{U}/range"}, files: map[string]string{"part": "0123456789"}},
		{args: []string{"-s", "-r", "2-5", "{U}/range"}},
		{args: []string{"-s", "-T", "up.txt", "{U}/echo"}, files: map[string]string{"up.txt": "up"}},
		{args: []string{"-s", "-T", "up.txt", "{U}/"}, files: map[string]string{"up.txt": "up"}},
		{args: []string{"-s", "-T", "nofile", "{U}/echo"}},
		{args: []string{"-s", "-F", "a=1", "-F", "f=@up.txt", "-F", "g=<up.txt", "-F", "h=@up.txt;type=text/x;filename=z.txt", "-F", "b=@x.bin", "--form-string", "s=@lit", "{U}/echo"}, files: map[string]string{"up.txt": "up", "x.bin": "\x00\x01"}},
		{args: []string{"-s", "-o", "/dev/null", "-w", "%{json}\\n", "{U}/range"}},
		{args: []string{"-s", "-o", "/dev/null", "-w", "%{header_json}\\n", "{U}/raw"}},
		{args: []string{"-s", "-o", "/dev/null", "-w", "%header{x-multi}|%header{content-type}|%{header{x}}|%{content_type}\\n", "{U}/raw"}},
		{args: []string{"-s", "-o", "/dev/null", "-w", "%{stderr}err\\n%{stdout}out %% \\\\t%{onerror}bad\\n", "{U}/range"}, stderr: true},
		{args: []string{"-s", "-w", "%{onerror}bad %{exitcode} %{http_code} %{url.host} %{url.port} %{urle.path}\\n", "http://{CLOSED}/x"}},
		{args: []string{"-s", "-w", "%{bogus}|%{\\n", "{U}/status/200"}, stderr: true},
		{args: []string{"-s", "-m", "0.5", "{U}/slow"}},
		{args: []string{"-s", "--retry", "1", "--retry-delay", "1", "{U}/retry?a{N}", "-w", "%{num_retries} %{http_code}\\n"}},
		{args: []string{"-s", "--retry", "1", "--retry-delay", "1", "-o", "r.txt", "{U}/retry?b{N}"}},
		{args: []string{"-s", "--retry", "1", "--retry-delay", "1", "--retry-connrefused", "http://{CLOSED}/", "-w", "%{num_retries} %{exitcode}\\n"}},
		{args: []string{"-s", "-x", "{U}", "http://example.invalid/echo"}},
		{args: []string{"-s", "-x", "{U}", "-U", "u:p", "http://example.invalid/echo"}},
		{args: []string{"-s", "http://example.invalid/echo", "-w", "%{proxy_used}\\n"}, env: []string{"http_proxy={U}"}},
		{args: []string{"-s", "{U}/echo", "-o", "/dev/null", "-w", "%{http_code}\\n"}, env: []string{"http_proxy=http://{CLOSED}", "NO_PROXY=127.0.0.1"}},
		{args: []string{"-s", "--noproxy", "*", "{U}/echo", "-o", "/dev/null", "-w", "%{http_code}\\n"}, env: []string{"http_proxy=http://{CLOSED}"}},
		{args: []string{"-s", "-x", "", "{U}/echo", "-o", "/dev/null", "-w", "%{http_code}\\n"}, env: []string{"http_proxy=http://{CLOSED}"}},
		{args: []string{"-s", "--cacert", "ca.pem", "{S}/echo"}, files: cafile},
		{args: []string{"-s", "{S}/echo", "-w", "%{exitcode}\\n"}},
		{args: []string{"-sk", "{S}/echo", "-w", "%{exitcode} %{scheme}\\n"}},
		{args: []string{"-si", "--cacert", "ca.pem", "-x", "{U}", "{S}/echo", "-w", "%{http_connect}\\n"}, files: cafile},
		{args: []string{"-s", "--cacert", "ca.pem", "-L", "-u", "a:b", "{U}/to-tls"}, files: cafile},
		{args: []string{"-s", "--cacert", "ca.pem", "{S}/echo"}, env: []string{"CURL_CA_BUNDLE=ca.pem"}, files: cafile},
		{args: []string{"-s", "--resolve", "example.test:{P}:127.0.0.1", "http://example.test:{P}/echo"}},
		{args: []string{"-s", "--unix-socket", "{SOCK}", "http://localhost/echo"}},
		{args: []string{"-K", "cfg", "{U}/echo"}, files: map[string]string{"cfg": "# a comment\nheader = \"X-K: 1\"\n-A ua\nsilent\nurl = \"{U}/status/201\"\n--write-out=\"%{http_code}\\n\"\n"}},
		{args: []string{"-s", "-K", "-", "{U}/echo"}, stdin: "user-agent: \"from stdin\"\n"},
		{args: []string{"-s", "{U}/echo"}, files: map[string]string{".curlrc": "-A rc\n"}},
		{args: []string{"-q", "-s", "{U}/echo"}, files: map[string]string{".curlrc": "-A rc\n"}},
		{args: []string{"-s", "http://{CLOSED}/", "{U}/status/200"}},
		{args: []string{"-s", "{U}/status/200", "http://{CLOSED}/", "-w", "%{urlnum}\\n"}},
		{args: []string{"-s", "{U}/short", "-w", "%{size_download}\\n"}},
		{args: []string{"-s", "{U}/empty"}},
		{args: []string{"-s", "--netrc-file", "n", "{U}/echo"}, files: map[string]string{"n": "machine 127.0.0.1 login nu password np\n"}},
		{args: []string{"-s", "-n", "{U}/echo"}, files: map[string]string{".netrc": "default login du password dp\n"}},
		{args: []string{"-s", "-X", "PUT", "-d", "x", "{U}/echo"}},
		{args: []string{"-s", "-X", "DELETE", "{U}/echo"}},
		{args: []string{"-s", "-L", "-d", "x", "{U}/code/302"}},
		{args: []string{"-s", "-L", "-d", "x", "{U}/code/303"}},
		{args: []string{"-s", "-L", "-d", "x", "{U}/code/307"}},
		{args: []string{"-s", "-L", "-d", "x", "--post302", "{U}/code/302"}},
		{args: []string{"-s", "-L", "-X", "POST", "{U}/code/302"}},
		{args: []string{"-s", "-L", "-e", ";auto", "{U}/redir/1"}},
		{args: []string{"-s", "{U}/a/../echo/./x"}},
		{args: []string{"-s", "--path-as-is", "{U}/a/../echo"}},
		{args: []string{"-s", "-I", "{U}/range", "-o", "hdr"}},
		{args: []string{"-s", "--http1.0", "{U}/echo"}},
		{args: []string{"-s", "-0", "-i", "{U}/range"}},
		{args: []string{"-s", "--max-filesize", "5", "{U}/range"}},
		{args: []string{"-s", "{U}/echo#frag", "-w", "%{url_effective}\\n"}},
		{args: []string{"-s", "{U}/echo?q=1&r", "-w", "%{url.query} %{urle.query}\\n"}},
		{args: []string{"-s", "-o", "/dev/null", "-w", "%{remote_ip} %{remote_port} %{local_ip} %{num_connects}\\n", "{U}/range"}},
	}...)
	for i, k := range cases {
		t.Run(strconv.Itoa(i)+" "+strings.Join(k.args, " "), func(t *testing.T) {
			want := runCompare(t, true, k, repl)
			got := runCompare(t, false, k, repl)
			if got.stdout != want.stdout {
				t.Errorf("stdout:\n%s\nwant:\n%s\n%q\n%q", got.stdout, want.stdout, got.stdout, want.stdout)
			}
			if got.status != want.status {
				t.Errorf("status %d, want %d (stderr %q, curl %q)", got.status, want.status, got.stderr, want.stderr)
			}
			if got.files != want.files {
				t.Errorf("files:\n%s\nwant:\n%s", got.files, want.files)
			}
			if k.stderr && got.stderr != want.stderr {
				t.Errorf("stderr %q, want %q", got.stderr, want.stderr)
			}
		})
	}
}
