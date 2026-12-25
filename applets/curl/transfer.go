package curl

import (
	"bufio"
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// state holds what the transfers of one run share.
type state struct {
	inv    *applet.Invocation
	c      *config
	stdout io.Writer
	stderr io.Writer
	// jar is the engine of cookies, or nil when it is off.
	jar *jar
	// cookieText holds the cookies that -b gave as text.
	cookieText []string
	// headerOut is the file of -D, or nil.
	headerOut io.Writer
	// roots holds the authorities of --cacert or of the environment in
	// PEM, or nil for those of the system.
	roots []byte
	// rootsErr names a file of authorities that cannot be read.
	rootsErr string
	// stdinUsed is true after a read of the standard input.
	stdinUsed bool
}

// failure is a transfer that ends with the exit status code.
type failure struct {
	code int
	msg  string
}

func (f *failure) Error() string { return f.msg }

// fail returns a failure with the status code.
func fail(code int, format string, args ...any) *failure {
	return &failure{code: code, msg: fmt.Sprintf(format, args...)}
}

// sink is where the body goes, with the headers of -i: the standard
// output, or a file that it opens at the first write.
type sink struct {
	inv        *applet.Invocation
	w          io.Writer
	name       string
	appendMode bool
	createDirs bool
	f          vfs.File
	// truncate makes the next open truncate the file, after a retry.
	truncate bool
}

// open opens the file of the sink when it is not open yet.
func (k *sink) open() error {
	if k.w != nil {
		return nil
	}
	if k.createDirs {
		if dir := dirOf(k.name); dir != "" {
			mkdirAll(k.inv, dir)
		}
	}
	flag := vfs.O_WRONLY | vfs.O_CREATE
	if k.appendMode && !k.truncate {
		flag |= vfs.O_APPEND
	} else {
		flag |= vfs.O_TRUNC
	}
	f, err := k.inv.OpenFile(k.name, flag, 0o666)
	if err != nil {
		return err
	}
	k.f, k.w = f, f
	return nil
}

func (k *sink) Write(p []byte) (int, error) {
	if err := k.open(); err != nil {
		return 0, err
	}
	return k.w.Write(p)
}

// close closes the file of the sink.
func (k *sink) close() error {
	if k.f == nil {
		return nil
	}
	err := k.f.Close()
	k.f, k.w = nil, nil
	return err
}

// reset closes the file, so that a retry writes it again from its start.
func (k *sink) reset() {
	if k.name == "" {
		return
	}
	_ = k.close()
	k.truncate = true
}

// dirOf returns the directory of the path p, or "".
func dirOf(p string) string {
	i := strings.LastIndexByte(p, '/')
	if i <= 0 {
		return ""
	}
	return p[:i]
}

// mkdirAll makes the directory dir and its parents, as --create-dirs does.
func mkdirAll(inv *applet.Invocation, dir string) {
	if fi, err := inv.Stat(dir); err == nil && fi.IsDir() {
		return
	}
	if parent := dirOf(dir); parent != "" {
		mkdirAll(inv, parent)
	}
	fsys, name, err := inv.Resolve(dir)
	if err != nil {
		return
	}
	_ = vfs.Mkdir(fsys, name, 0o750&^inv.Umask)
}

// tap records the bytes that a reader reads, so that -i and -D write the
// headers as the server sent them.
type tap struct {
	r   io.Reader
	buf []byte
	on  bool
}

// maxHeaders is the most bytes that the headers of a response have, as in
// curl.
const maxHeaders = 300 << 10

// errLongHeaders is the error of headers that are longer than maxHeaders.
var errLongHeaders = fmt.Errorf("Too large response headers: more than %d", maxHeaders)

func (t *tap) Read(p []byte) (int, error) {
	if t.on && len(t.buf) > maxHeaders {
		return 0, errLongHeaders
	}
	n, err := t.r.Read(p)
	if t.on && n > 0 {
		t.buf = append(t.buf, p[:n]...)
	}
	return n, err
}

// counter counts the bytes of the body as they come, and keeps the error
// of the connection.
type counter struct {
	r   io.Reader
	n   *int64
	err error
}

func (c *counter) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	*c.n += int64(n)
	if err != nil && err != io.EOF {
		c.err = err
	}
	return n, err
}

// request is what a transfer sends, before a redirect changes it.
type request struct {
	method string
	// custom is true when -X gave the method.
	custom bool
	body   []byte
	// file is the file of -T, or - for the standard input.
	file        string
	hasBody     bool
	contentType string
	accept      string
	user, pass  string
	hasAuth     bool
	// trusted is true while the secrets of the command line can go to the
	// server.
	trusted bool
}

// buildRequest returns the request of the config for the URL t, and the
// URL changed by -G, --url-query and -T.
func (s *state) buildRequest(t *target, upload string) (*request, *target, *failure) {
	c := s.c
	req := &request{method: "GET", accept: "*/*"}
	u := *t
	switch {
	case c.head:
		req.method = "HEAD"
	case upload != "":
		req.method = "PUT"
		req.file, req.hasBody = upload, true
		if strings.HasSuffix(u.path, "/") && upload != "-" && upload != "." {
			u.path += upload[strings.LastIndexByte(upload, '/')+1:]
		}
	case len(c.form) > 0:
		req.method = "POST"
		b := boundary()
		body, err := multipartBody(c.form, b, func(name string) ([]byte, error) {
			return s.readFile(name)
		})
		if err != nil {
			return nil, nil, fail(26, "Failed to open/read local data from file/application")
		}
		req.body, req.hasBody = body, true
		req.contentType = "multipart/form-data; boundary=" + b
	case c.dataSet && !c.get:
		req.method = "POST"
		req.body, req.hasBody = c.data, true
		req.contentType = "application/x-www-form-urlencoded"
		if c.jsonSet {
			req.contentType, req.accept = "application/json", "application/json"
		}
	}
	var queries []string
	if c.dataSet && c.get {
		queries = append(queries, string(c.data))
	}
	queries = append(queries, c.urlQueries...)
	for _, q := range queries {
		if strings.ContainsAny(q, " \t\r\n") {
			return nil, nil, fail(3, "URL rejected: Malformed input to a URL function")
		}
		if u.hasQuery && u.query != "" {
			u.query += "&" + q
		} else {
			u.query = q
		}
		u.hasQuery = true
	}
	if c.method != "" {
		req.method, req.custom = c.method, true
	}
	if f := s.setAuth(req, t, true); f != nil {
		return nil, nil, f
	}
	return req, &u, nil
}

// readFile reads the file name, or the standard input for -.
func (s *state) readFile(name string) ([]byte, error) {
	if name == "-" {
		if s.stdinUsed {
			return nil, nil
		}
		s.stdinUsed = true
		return io.ReadAll(s.inv.Stdin)
	}
	f, err := s.inv.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}

// customHeader is one header of -H.
type customHeader struct {
	name string
	line string
	// remove is true for "Name:", which removes the header of curl.
	remove bool
}

// customHeaders returns the headers of -H.
func (s *state) customHeaders() []customHeader {
	var hs []customHeader
	for _, h := range s.c.headers {
		if name, ok := strings.CutSuffix(h, ";"); ok && !strings.Contains(name, ":") {
			hs = append(hs, customHeader{name: strings.TrimSpace(name), line: strings.TrimSpace(name) + ":"})
			continue
		}
		name, val, ok := strings.Cut(h, ":")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		if strings.TrimSpace(val) == "" {
			hs = append(hs, customHeader{name: name, remove: true})
			continue
		}
		hs = append(hs, customHeader{name: name, line: name + ":" + val})
	}
	return hs
}

// conn is an open connection to a server, perhaps through a proxy.
type conn struct {
	net.Conn
	br  *bufio.Reader
	tap *tap
	// proxied is true for a request of HTTP to a proxy, which names the
	// whole URL.
	proxied bool
}

// perform runs one try of the transfer of the URL t. It returns the
// failure of the try, or nil, and whether a retry can help after the
// status of HTTP, with the time that Retry-After asks for.
func (s *state) perform(ctx context.Context, r *result, t *target, out *sink, upload string) (f *failure, httpRetry bool, after time.Duration) {
	c := s.c
	start := s.inv.Now()
	since := func() time.Duration { return s.inv.Now().Sub(start) }
	defer func() { r.tTotal = since() }()
	req, cur, f := s.buildRequest(t, upload)
	if f != nil {
		return f, false, 0
	}
	r.method = req.method
	if s.rootsErr != "" && cur.scheme == "https" {
		return fail(77, "error setting certificate file: %s", s.rootsErr), false, 0
	}
	if c.maxTime > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.maxTime)
		defer cancel()
	}
	var resume int64
	if c.resumeSet {
		resume = c.resume
		if c.resumeAuto {
			resume = 0
			if out.name != "" {
				if fi, err := s.inv.Stat(out.name); err == nil {
					resume = fi.Size()
				}
			}
		}
		if out.name != "" {
			out.appendMode = true
		}
	}
	referer := c.referer
	first, custom := cur, s.customHeaders()
	for {
		// the secrets of the command line, and a header Host, are for the
		// first server only
		req.trusted = c.locationTrusted || first.sameOrigin(cur)
		headers := keepHeaders(custom, req.trusted, first.sameOrigin(cur))
		r.effective = cur
		if referer != "" {
			ref := referer
			r.referer = &ref
		}
		cn, f := s.connect(ctx, r, cur, start)
		if f != nil {
			return f, false, 0
		}
		f = s.send(ctx, r, cn, cur, req, headers, referer, resume, start)
		if f != nil {
			cn.Close()
			return f, false, 0
		}
		resp, f := s.receive(ctx, r, cn, req, out, start)
		if f != nil {
			cn.Close()
			return f, false, 0
		}
		r.tStarttransfer = since()
		if s.jar != nil {
			secure := secureContext(cur, cookieHost(cur, headers), r.proxyUsed)
			u := *cur
			u.host = cookieHost(cur, headers)
			n := 0
			for _, v := range resp.Header.Values("Set-Cookie") {
				if ck := parseSetCookie(v, &u, s.inv.Now(), secure); ck != nil && n < maxSetCookies {
					s.jar.add(ck, s.inv.Now(), secure)
					n++
				}
			}
		}
		loc := resp.Header.Get("Location")
		code := resp.StatusCode
		redirect := loc != "" && (code == 301 || code == 302 || code == 303 || code == 307 || code == 308)
		var next *target
		if redirect {
			var ue *urlError
			if next, ue = cur.resolve(loc, c.pathAsIs); ue == nil {
				s := next.public()
				r.redirectURL = &s
			}
		}
		if redirect && c.location && next != nil {
			if c.maxRedirs >= 0 && r.numRedirects >= c.maxRedirs {
				drain(resp.Body)
				cn.Close()
				return fail(47, "Maximum (%d) redirects followed", c.maxRedirs), false, 0
			}
			drain(resp.Body)
			cn.Close()
			if next.scheme != "http" && next.scheme != "https" {
				return fail(1, `Protocol "%s" not supported`, next.scheme), false, 0
			}
			switch {
			case code == 303 && req.method != "HEAD",
				code == 301 && req.method == "POST" && !c.post301,
				code == 302 && req.method == "POST" && !c.post302:
				if !req.custom {
					req.method = "GET"
				}
				req.body, req.hasBody, req.file, req.contentType = nil, false, "", ""
				r.method = req.method
			}
			if f := s.setAuth(req, next, c.locationTrusted || first.sameOrigin(next)); f != nil {
				return f, false, 0
			}
			if c.autoRef {
				u := *cur
				u.hasFrag = false
				referer = u.public()
			}
			r.numRedirects++
			r.redirectURL = nil
			cur = next
			continue
		}
		f, httpRetry = s.body(ctx, r, resp, out, req, resume)
		cn.Close()
		if ra := resp.Header.Get("Retry-After"); ra != "" {
			if n, err := strconv.Atoi(strings.TrimSpace(ra)); err == nil && n > 0 {
				after = time.Duration(n) * time.Second
			} else if tm, err := http.ParseTime(ra); err == nil {
				after = tm.Sub(s.inv.Now())
			}
		}
		return f, httpRetry, after
	}
}

// setAuth sets the credentials that the request sends to the server of the
// URL t: those of -u when the server is trusted, those of the URL, or those
// of the file .netrc.
func (s *state) setAuth(req *request, t *target, trusted bool) *failure {
	c := s.c
	req.user, req.pass, req.hasAuth = "", "", false
	if trusted && c.user != nil {
		req.user, req.pass, _ = strings.Cut(*c.user, ":")
		req.hasAuth = true
		return nil
	}
	if t.hasUser {
		req.user, req.pass, req.hasAuth = t.user, t.password, true
	}
	switch {
	case !c.netrc && !c.netrcOptional && c.netrcFile == "",
		c.netrcOptional && req.user != "" && req.pass != "":
		return nil
	}
	name := c.netrcFile
	if name == "" {
		name = s.inv.Env.Get("NETRC")
	}
	if name == "" {
		name = strings.TrimSuffix(s.inv.Env.Get("HOME"), "/") + "/.netrc"
	}
	b, err := s.readFile(name)
	if err != nil {
		if c.netrcOptional {
			return nil
		}
		return fail(26, ".netrc error: no such file")
	}
	user, pass, ok, err := netrcLogin(string(b), t.host, req.user)
	switch {
	case err != nil && c.netrcOptional, err == nil && !ok:
		return nil
	case err != nil:
		return fail(26, ".netrc error: %s", err)
	}
	req.user, req.pass, req.hasAuth = user, pass, user != "" || pass != ""
	return nil
}

// keepHeaders returns the headers hs of -H that curl sends to a server
// after a redirect: Authorization and Cookie when the server is trusted, and
// Host when it is the first server.
func keepHeaders(hs []customHeader, trusted, first bool) []customHeader {
	var out []customHeader
	for _, h := range hs {
		switch strings.ToLower(h.name) {
		case "authorization", "cookie":
			if !trusted {
				continue
			}
		case "host":
			if !first {
				continue
			}
		}
		out = append(out, h)
	}
	return out
}

// cookieHost returns the host whose cookies go with a request for the URL
// t: the host of a header Host in custom, or the host of t.
func cookieHost(t *target, custom []customHeader) string {
	for _, h := range custom {
		if !strings.EqualFold(h.name, "Host") || h.remove {
			continue
		}
		v := strings.ToLower(strings.TrimSpace(h.line[len(h.name)+1:]))
		if rest, ok := strings.CutPrefix(v, "["); ok {
			v, _, _ = strings.Cut(rest, "]")
		} else {
			v, _, _ = strings.Cut(v, ":")
		}
		if v != "" {
			return v
		}
	}
	return t.host
}

// secureContext reports whether a request for the URL t with the cookies of
// host goes over a connection that nobody else can read: TLS, or this
// machine.
func secureContext(t *target, host string, proxied bool) bool {
	return t.scheme == "https" || !proxied && (host == "localhost" || host == "127.0.0.1" || host == "::1")
}

// drain reads a little of a body that no one writes, and closes it.
func drain(body io.ReadCloser) {
	_, _ = io.Copy(io.Discard, io.LimitReader(body, 64<<10))
	_ = body.Close()
}

// proxyFor returns the proxy for the URL t, or nil, and its user and
// password.
func (s *state) proxyFor(t *target) (*target, *failure) {
	c := s.c
	if c.unixSocket != "" {
		return nil, nil
	}
	env := s.inv.Env
	list := ""
	if c.noproxy != nil {
		list = *c.noproxy
	} else if v, ok := env.Lookup("NO_PROXY"); ok {
		list = v
	} else {
		list = env.Get("no_proxy")
	}
	if noProxy(list, t.host) {
		return nil, nil
	}
	var p string
	if c.proxy != nil {
		p = *c.proxy
	} else {
		names := []string{"http_proxy"}
		if t.scheme == "https" {
			names = []string{"https_proxy", "HTTPS_PROXY"}
		}
		names = append(names, "all_proxy", "ALL_PROXY")
		for _, n := range names {
			if v := env.Get(n); v != "" {
				p = v
				break
			}
		}
	}
	if p == "" {
		return nil, nil
	}
	if !strings.Contains(p, "://") {
		p = "http://" + p
	}
	scheme, _, _ := strings.Cut(p, "://")
	if !strings.EqualFold(scheme, "http") {
		return nil, fail(1, "Unsupported proxy scheme for '%s'", p)
	}
	pt, ue := parseTarget(p, true)
	if ue != nil {
		return nil, fail(5, "Could not resolve proxy: %s", p)
	}
	if pt.port == "" {
		pt.port = "1080"
	}
	if c.proxyUser != nil {
		pt.user, pt.password, pt.hasPass = strings.Cut(*c.proxyUser, ":")
		pt.hasUser = true
	}
	return pt, nil
}

// connect opens a connection for the URL t: to the server, or to its
// proxy, with a tunnel and TLS for HTTPS.
func (s *state) connect(ctx context.Context, r *result, t *target, start time.Time) (*conn, *failure) {
	c := s.c
	proxy, f := s.proxyFor(t)
	if f != nil {
		return nil, f
	}
	ms := func() int64 { return s.inv.Now().Sub(start).Milliseconds() }
	network := "tcp"
	switch {
	case c.ipv4:
		network = "tcp4"
	case c.ipv6:
		network = "tcp6"
	}
	host := t
	if proxy != nil {
		host = proxy
		r.proxyUsed = true
	}
	addr := s.resolveAddr(host)
	if c.unixSocket != "" {
		network, addr = "unix", c.unixSocket
	}
	if s.c.verbose {
		s.info("Trying %s...", addr)
	}
	r.tNamelookup = s.inv.Now().Sub(start)
	nc, err := s.inv.SocketsOf().Dial(ctx, network, "", addr, c.connectTimeout)
	if err != nil {
		var dns *net.DNSError
		switch {
		case ctx.Err() != nil:
			return nil, fail(28, "Operation timed out after %d milliseconds with 0 bytes received", ms())
		case errors.As(err, &dns) && proxy != nil:
			return nil, fail(5, "Could not resolve proxy: %s", proxy.host)
		case errors.As(err, &dns):
			return nil, fail(6, "Could not resolve host: %s", t.host)
		case isTimeout(err):
			return nil, fail(28, "Connection timed out after %d milliseconds", ms())
		case proxy != nil:
			return nil, fail(7, "Failed to connect to %s:%s over proxy %s after %d ms: Could not connect to server", proxy.hostText(), proxy.port, proxy.host, ms())
		}
		return nil, fail(7, "Failed to connect to %s:%s after %d ms: Could not connect to server", t.hostText(), t.portNum(), ms())
	}
	r.numConnects++
	r.tConnect = s.inv.Now().Sub(start)
	r.remoteIP, r.remotePort = splitAddr(nc.RemoteAddr())
	r.localIP, r.localPort = splitAddr(nc.LocalAddr())
	if c.unixSocket != "" {
		r.remoteIP, r.remotePort, r.localIP, r.localPort = "", 0, "", 0
	}
	if s.c.verbose {
		s.info("Connected to %s (%s) port %d", host.host, r.remoteIP, r.remotePort)
	}
	tp := &tap{r: nc}
	cn := &conn{Conn: nc, tap: tp, br: bufio.NewReader(tp)}
	if t.scheme == "https" {
		if proxy != nil {
			if f := s.tunnel(ctx, r, cn, t, proxy); f != nil {
				nc.Close()
				return nil, f
			}
		}
		tc, f := s.startTLS(ctx, r, nc, t)
		if f != nil {
			nc.Close()
			return nil, f
		}
		tp = &tap{r: tc}
		cn = &conn{Conn: tc, tap: tp, br: bufio.NewReader(tp)}
	} else if proxy != nil {
		cn.proxied = true
	}
	r.tAppconnect = s.inv.Now().Sub(start)
	if t.scheme != "https" {
		r.tAppconnect = 0
	}
	if proxy != nil && proxy.hasUser {
		r.proxyUsed = true
	}
	return cn, nil
}

// resolveAddr returns the address to connect to for the URL t, after the
// entries of --resolve.
func (s *state) resolveAddr(t *target) string {
	for _, e := range s.c.resolve {
		e = strings.TrimPrefix(e, "+")
		host, rest, ok := strings.Cut(e, ":")
		if strings.HasPrefix(e, "[") {
			end := strings.Index(e, "]:")
			if end < 0 {
				continue
			}
			host, rest, ok = e[1:end], e[end+2:], true
		}
		port, addrs, ok2 := strings.Cut(rest, ":")
		if !ok || !ok2 || (host != "*" && !strings.EqualFold(host, t.host)) || port != t.portNum() {
			continue
		}
		a, _, _ := strings.Cut(addrs, ",")
		a = strings.TrimSuffix(strings.TrimPrefix(a, "["), "]")
		if a != "" {
			return net.JoinHostPort(a, port)
		}
	}
	return t.address()
}

// isTimeout reports whether err is a time out.
func isTimeout(err error) bool {
	var te interface{ Timeout() bool }
	return errors.As(err, &te) && te.Timeout()
}

// splitAddr returns the address and the port of a, or "" and 0.
func splitAddr(a net.Addr) (string, int) {
	if a == nil {
		return "", 0
	}
	h, p, err := net.SplitHostPort(a.String())
	if err != nil {
		return "", 0
	}
	n, _ := strconv.Atoi(p)
	return h, n
}

// tunnel asks the proxy for a tunnel to the server of t with CONNECT.
func (s *state) tunnel(ctx context.Context, r *result, cn *conn, t, proxy *target) *failure {
	hp := t.hostText() + ":" + t.portNum()
	var b strings.Builder
	fmt.Fprintf(&b, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n", hp, hp)
	if proxy.hasUser {
		fmt.Fprintf(&b, "Proxy-Authorization: Basic %s\r\n", basic(proxy.user, proxy.password))
	}
	fmt.Fprintf(&b, "User-Agent: %s\r\nProxy-Connection: Keep-Alive\r\n\r\n", s.userAgent())
	s.verboseOut(b.String())
	if _, err := io.WriteString(cn, b.String()); err != nil {
		return s.recvError(ctx, err, 55, 0)
	}
	resp, raw, err := readResponse(cn, &http.Request{Method: "CONNECT"})
	if err != nil {
		return s.recvError(ctx, err, 56, 0)
	}
	r.httpConnect = resp.StatusCode
	r.sizeHeader += int64(len(raw))
	if f := s.emitHeaders(raw, nil); f != nil {
		return f
	}
	if resp.StatusCode/100 != 2 {
		return fail(56, "CONNECT tunnel failed, response %d", resp.StatusCode)
	}
	return nil
}

// readResponse reads a response from cn, and returns it with the bytes of
// its headers as they came. It reads past the responses 1xx, except 101.
func readResponse(cn *conn, req *http.Request) (*http.Response, []byte, error) {
	cn.tap.on = true
	defer func() {
		cn.tap.on = false
		cn.tap.buf = nil
	}()
	var all []byte
	for range 100 {
		start := len(cn.tap.buf) - cn.br.Buffered()
		resp, err := http.ReadResponse(cn.br, req)
		if err != nil {
			return nil, append(all, cn.tap.buf[start:]...), err
		}
		end := len(cn.tap.buf) - cn.br.Buffered()
		all = append(all, cn.tap.buf[start:end]...)
		if resp.StatusCode >= 200 || resp.StatusCode == 101 || resp.StatusCode < 100 {
			return resp, all, nil
		}
	}
	return nil, all, errors.New("too many informational responses")
}

// basic returns the credentials of basic authentication.
func basic(user, pass string) string {
	return base64.StdEncoding.EncodeToString([]byte(user + ":" + pass))
}

// userAgent returns the value of the header User-Agent.
func (s *state) userAgent() string {
	if s.c.userAgent != nil {
		return *s.c.userAgent
	}
	return "curl/" + version
}

// send writes the request req for the URL t.
func (s *state) send(ctx context.Context, r *result, cn *conn, t *target, req *request, custom []customHeader, referer string, resume int64, start time.Time) *failure {
	c := s.c
	has := func(name string) bool {
		for _, h := range custom {
			if strings.EqualFold(h.name, name) {
				return true
			}
		}
		return false
	}
	var b strings.Builder
	target := t.requestTarget()
	if cn.proxied {
		u := *t
		u.hasUser, u.hasFrag = false, false
		target = u.String()
	}
	proto := "HTTP/1.1"
	if c.http10 {
		proto = "HTTP/1.0"
	}
	fmt.Fprintf(&b, "%s %s %s\r\n", req.method, target, proto)
	if !has("Host") {
		fmt.Fprintf(&b, "Host: %s\r\n", t.hostHeader())
	}
	if req.hasAuth && !has("Authorization") {
		fmt.Fprintf(&b, "Authorization: Basic %s\r\n", basic(req.user, req.pass))
	}
	if cn.proxied {
		if p, _ := s.proxyFor(t); p != nil && p.hasUser {
			fmt.Fprintf(&b, "Proxy-Authorization: Basic %s\r\n", basic(p.user, p.password))
		}
	}
	switch {
	case has("Range"):
	case resume > 0 && !req.hasBody:
		fmt.Fprintf(&b, "Range: bytes=%d-\r\n", resume)
	case c.rangeSpec != "" && !req.hasBody:
		fmt.Fprintf(&b, "Range: bytes=%s\r\n", c.rangeSpec)
	}
	if !has("User-Agent") {
		fmt.Fprintf(&b, "User-Agent: %s\r\n", s.userAgent())
	}
	if !has("Accept") {
		fmt.Fprintf(&b, "Accept: %s\r\n", req.accept)
	}
	if referer != "" && !has("Referer") {
		fmt.Fprintf(&b, "Referer: %s\r\n", referer)
	}
	if c.compressed && !has("Accept-Encoding") {
		b.WriteString("Accept-Encoding: deflate, gzip\r\n")
	}
	if !has("Cookie") {
		var parts []string
		full := false
		if s.jar != nil {
			var v string
			host := cookieHost(t, custom)
			if v, full = s.jar.header(t, host, s.inv.Now(), secureContext(t, host, r.proxyUsed)); v != "" {
				parts = append(parts, v)
			}
		}
		if req.trusted && !full {
			parts = append(parts, s.cookieText...)
		}
		if len(parts) > 0 {
			fmt.Fprintf(&b, "Cookie: %s\r\n", strings.Join(parts, "; "))
		}
	}
	if cn.proxied && !has("Proxy-Connection") {
		b.WriteString("Proxy-Connection: Keep-Alive\r\n")
	}
	contentType := req.contentType
	for _, h := range custom {
		if strings.EqualFold(h.name, "Content-Type") && !h.remove {
			v := strings.TrimSpace(h.line[len(h.name)+1:])
			if strings.HasPrefix(req.contentType, "multipart/") && !strings.Contains(v, "boundary=") {
				_, bnd, _ := strings.Cut(req.contentType, "; ")
				h.line = h.name + ": " + v + "; " + bnd
			}
			contentType = ""
		}
		if h.remove {
			if strings.EqualFold(h.name, "Content-Type") {
				contentType = ""
			}
			continue
		}
		b.WriteString(h.line)
		b.WriteString("\r\n")
	}
	var body io.Reader
	var size int64 = -1
	if req.hasBody {
		switch {
		case req.file == "-":
			s.stdinUsed = true
			body = s.inv.Stdin
		case req.file != "":
			f, err := s.inv.Open(req.file)
			if err != nil {
				return fail(26, "Failed to open/read local data from file/application")
			}
			defer f.Close()
			fi, err := f.Stat()
			if err != nil || fi.IsDir() {
				return fail(26, "Failed to open/read local data from file/application")
			}
			body, size = f, fi.Size()
		default:
			body, size = bytes.NewReader(req.body), int64(len(req.body))
		}
		if !has("Content-Length") && !has("Transfer-Encoding") {
			if size >= 0 {
				fmt.Fprintf(&b, "Content-Length: %d\r\n", size)
			} else {
				b.WriteString("Transfer-Encoding: chunked\r\n")
			}
		}
		if contentType != "" {
			fmt.Fprintf(&b, "Content-Type: %s\r\n", contentType)
		}
	}
	b.WriteString("\r\n")
	s.verboseOut(b.String())
	r.sizeRequest += int64(b.Len())
	w := bufio.NewWriterSize(cn, 32<<10)
	if _, err := w.WriteString(b.String()); err != nil {
		return s.recvError(ctx, err, 55, 0)
	}
	if body != nil {
		var n int64
		var err error
		if size < 0 {
			n, err = copyChunked(w, body)
		} else {
			n, err = io.Copy(w, body)
		}
		r.sizeUpload += n
		if err != nil {
			return s.recvError(ctx, err, 55, 0)
		}
	}
	if err := w.Flush(); err != nil {
		return s.recvError(ctx, err, 55, 0)
	}
	r.tPretransfer = s.inv.Now().Sub(start)
	return nil
}

// copyChunked copies src to w in the chunked encoding of HTTP/1.1.
func copyChunked(w io.Writer, src io.Reader) (int64, error) {
	buf := make([]byte, 32<<10)
	var total int64
	for {
		n, err := src.Read(buf)
		if n > 0 {
			total += int64(n)
			if _, werr := fmt.Fprintf(w, "%x\r\n%s\r\n", n, buf[:n]); werr != nil {
				return total, werr
			}
		}
		if err == io.EOF {
			_, werr := io.WriteString(w, "0\r\n\r\n")
			return total, werr
		}
		if err != nil {
			return total, err
		}
	}
}

// receive reads the response, and writes its headers where -i, -I, -D and
// -v ask.
func (s *state) receive(ctx context.Context, r *result, cn *conn, req *request, out *sink, start time.Time) (*http.Response, *failure) {
	resp, raw, err := readResponse(cn, &http.Request{Method: req.method})
	if err != nil {
		if len(raw) == 0 && ctx.Err() == nil {
			return nil, fail(52, "Empty reply from server")
		}
		if ctx.Err() == nil && strings.Contains(err.Error(), "malformed HTTP") {
			return nil, fail(1, "Received HTTP/0.9 when not allowed")
		}
		return nil, s.recvError(ctx, err, 56, 0)
	}
	r.httpCode = resp.StatusCode
	r.httpVersion = fmt.Sprintf("%d.%d", resp.ProtoMajor, resp.ProtoMinor)
	r.sizeHeader += int64(len(raw))
	r.headers = parseHeaders(raw)
	r.contentType = nil
	if v := resp.Header.Get("Content-Type"); v != "" || len(resp.Header.Values("Content-Type")) > 0 {
		r.contentType = &v
	}
	if f := s.emitHeaders(raw, out); f != nil {
		resp.Body.Close()
		return nil, f
	}
	return resp, nil
}

// parseHeaders returns the fields of the last block of headers in raw.
func parseHeaders(raw []byte) []headerField {
	text := strings.ReplaceAll(string(raw), "\r\n", "\n")
	blocks := strings.Split(strings.TrimRight(text, "\n"), "\n\n")
	last := blocks[len(blocks)-1]
	var fields []headerField
	for i, line := range strings.Split(last, "\n") {
		if i == 0 {
			continue
		}
		if (strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t")) && len(fields) > 0 {
			fields[len(fields)-1].value += " " + strings.TrimSpace(line)
			continue
		}
		name, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		fields = append(fields, headerField{name: name, value: strings.TrimSpace(val)})
	}
	return fields
}

// emitHeaders writes the headers raw where -i, -I, -D and -v ask. out is
// nil for the headers of a proxy, which -i writes to the standard output.
func (s *state) emitHeaders(raw []byte, out io.Writer) *failure {
	if s.c.verbose {
		for _, line := range strings.SplitAfter(string(raw), "\n") {
			if line != "" {
				_, _ = io.WriteString(s.stderr, "< "+line)
			}
		}
	}
	if s.headerOut != nil {
		if _, err := s.headerOut.Write(raw); err != nil {
			return fail(23, "Failed writing header")
		}
	}
	if s.c.include || s.c.head {
		w := out
		if w == nil {
			w = s.stdout
		}
		if _, err := w.Write(raw); err != nil {
			return fail(23, "Failure writing output to destination")
		}
	}
	return nil
}

// verboseOut writes the request text with "> " before each line, for -v.
func (s *state) verboseOut(text string) {
	if !s.c.verbose {
		return
	}
	for _, line := range strings.SplitAfter(text, "\n") {
		if line != "" {
			_, _ = io.WriteString(s.stderr, "> "+line)
		}
	}
}

// info writes a line of -v.
func (s *state) info(format string, args ...any) {
	fmt.Fprintf(s.stderr, "* "+format+"\n", args...)
}

// recvError returns the failure of an error err of the connection: a time
// out, or the status code.
func (s *state) recvError(ctx context.Context, err error, code int, got int64) *failure {
	if errors.Is(err, errLongHeaders) {
		return fail(56, "%s", err)
	}
	if ctx.Err() != nil {
		ms := s.c.maxTime.Milliseconds()
		return fail(28, "Operation timed out after %d milliseconds with %d bytes received", ms, got)
	}
	if code == 55 {
		return fail(55, "Send failure: %s", applet.ErrorText(err))
	}
	return fail(code, "Recv failure: %s", applet.ErrorText(err))
}

// transientStatus reports whether the status of HTTP code is one after
// which --retry tries again.
func transientStatus(code int) bool {
	switch code {
	case 408, 429, 500, 502, 503, 504, 522, 524:
		return true
	}
	return false
}

// body writes the body of the final response resp to out.
func (s *state) body(ctx context.Context, r *result, resp *http.Response, out *sink, req *request, resume int64) (*failure, bool) {
	c := s.c
	defer resp.Body.Close()
	code := resp.StatusCode
	httpRetry := transientStatus(code)
	if c.fail && !c.failWithBody && code >= 400 {
		return fail(22, "The requested URL returned error: %d", code), httpRetry
	}
	if resume > 0 && code == 200 && !req.hasBody {
		return fail(33, "HTTP server doesn't seem to support byte ranges. Cannot resume."), false
	}
	if c.maxFilesize > 0 && resp.ContentLength > c.maxFilesize {
		return fail(63, "Maximum file size exceeded"), false
	}
	cnt := &counter{r: resp.Body, n: &r.sizeDownload}
	var src io.Reader = cnt
	if c.compressed && req.method != "HEAD" {
		switch enc := strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Encoding"))); enc {
		case "", "identity":
		case "gzip", "x-gzip", "deflate":
			src = &decoder{r: cnt, enc: enc}
		default:
			return fail(61, "Unrecognized content encoding type: %s", enc), false
		}
	}
	if !c.head {
		buf := make([]byte, 32<<10)
		for {
			n, err := src.Read(buf)
			if n > 0 {
				if c.maxFilesize > 0 && r.sizeDownload > c.maxFilesize {
					return fail(63, "Maximum file size exceeded"), false
				}
				if _, werr := out.Write(buf[:n]); werr != nil {
					return fail(23, "client returned ERROR on write of %d bytes", n), false
				}
				r.sizeDelivered += int64(n)
			}
			if err == io.EOF {
				break
			}
			if err != nil {
				if cnt.err == nil {
					return fail(61, "Error while processing content unencoding: %s", err), false
				}
				if errors.Is(cnt.err, io.ErrUnexpectedEOF) && ctx.Err() == nil {
					if resp.ContentLength > 0 {
						return fail(18, "end of response with %d bytes missing", resp.ContentLength-r.sizeDownload), false
					}
					return fail(18, "transfer closed with outstanding read data remaining"), false
				}
				return s.recvError(ctx, cnt.err, 56, r.sizeDownload), false
			}
		}
	}
	if err := out.open(); err != nil {
		return fail(23, "Failure writing output to destination"), false
	}
	if c.failWithBody && code >= 400 {
		return fail(22, "The requested URL returned error: %d", code), httpRetry
	}
	return nil, httpRetry
}

// decoder decompresses a body of gzip or deflate, and makes its reader at
// the first read, so that an empty body is not an error.
type decoder struct {
	r   io.Reader
	enc string
	d   io.Reader
	err error
}

func (d *decoder) Read(p []byte) (int, error) {
	if d.d == nil && d.err == nil {
		br := bufio.NewReader(d.r)
		if _, err := br.Peek(1); err != nil {
			return 0, err
		}
		switch d.enc {
		case "deflate":
			head, _ := br.Peek(2)
			if len(head) == 2 && head[0]&0x0f == 8 && (uint16(head[0])<<8|uint16(head[1]))%31 == 0 {
				d.d, d.err = zlib.NewReader(br)
			} else {
				d.d = flate.NewReader(br)
			}
		default:
			d.d, d.err = gzip.NewReader(br)
		}
	}
	if d.err != nil {
		return 0, d.err
	}
	return d.d.Read(p)
}

// openOutput returns the sink of the body of the URL t for the output o,
// and the name of its file, or nil for the standard output.
func (s *state) openOutput(t *target, o output) (*sink, *string) {
	k := &sink{inv: s.inv, createDirs: s.c.createDirs}
	name := o.name
	if o.remote {
		name = t.remoteName()
	}
	if name == "" || name == "-" && !o.remote {
		k.w = s.stdout
		return k, nil
	}
	if s.c.outputDir != "" && !strings.HasPrefix(name, "/") {
		name = strings.TrimSuffix(s.c.outputDir, "/") + "/" + name
	}
	k.name = name
	return k, &name
}
