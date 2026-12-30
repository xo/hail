package wget

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/netip"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// outcome is how one try of a URL ended.
type outcome int

const (
	// outDone ends the URL with a status.
	outDone outcome = iota
	// outRetry tries the URL again, unless the tries are spent.
	outRetry
	// outRedirect follows the Location of the response.
	outRedirect
	// outAuth sends the request again with the user and the password.
	outAuth
)

// job is the fetch of one URL, across its tries and its redirects.
type job struct {
	w *wget
	// orig is the URL as given, which names the local file.
	orig *target
	cur  *target
	// method and body are those of the next request. A redirect of a POST
	// with 301, 302 or 303 makes a GET.
	method string
	body   []byte
	// sendAuth sends the user and the password with the next request.
	sendAuth  bool
	authTried bool
	// next is the URL of a redirect.
	next *target
	// status is the exit status of the try.
	status int
	// local is the name of the local file without the folder of -P.
	local string
}

// fetchURL fetches the URL raw. list names the file of -i that holds it,
// or is "".
func (w *wget) fetchURL(raw, list string) {
	t := w.parseURL(raw, list)
	if t == nil {
		return
	}
	w.fetch(t)
}

// parseURL reads the URL raw, and writes the error when it is not valid.
// list names the file of -i that holds it, or is "".
func (w *wget) parseURL(raw, list string) *target {
	t, prepended, err := parseURL(raw)
	shown := raw
	if prepended {
		shown = "http://" + raw
		w.log.nvf("Prepended http:// to %s\n", w.log.quote(raw))
	}
	if err != nil {
		if list != "" {
			w.log.errorf("%s: Invalid URL %s: %s\n", list, shown, strings.TrimSuffix(err.Error(), "."))
		} else {
			w.log.errorf("%s: %s\n", shown, err)
		}
		w.fail(exitGeneric)
		return nil
	}
	return t
}

// fetch fetches the URL t.
func (w *wget) fetch(t *target) {
	o := &w.o
	j := &job{w: w, orig: t, cur: t, method: o.method}
	if o.spider && o.method == "GET" {
		j.method = "HEAD"
	}
	if o.bodySet {
		j.body = []byte(o.body)
	} else if o.bodyFile != "" {
		b, err := w.readFile(o.bodyFile)
		if err != nil {
			w.log.errorf("%s: %s\n", o.bodyFile, applet.ErrorText(err))
			w.fail(exitIO)
			return
		}
		j.body = b
	}
	if !o.outputSet {
		j.local = t.fileName(o.defaultPage)
		if o.noClobber {
			if _, err := w.inv.Stat(w.withPrefix(j.local)); err == nil {
				w.log.verbosef("File %s already there; not retrieving.\n\n", w.log.quote(w.withPrefix(j.local)))
				return
			}
		}
	}
	if o.spider && !w.spiderNoted {
		w.spiderNoted = true
		w.log.verbosef("Spider mode enabled. Check if remote file exists.\n")
	}
	redirects := 0
	try := 1
	head := true
	for {
		if w.ctx.Err() != nil {
			return
		}
		if head {
			if try == 1 {
				w.log.verbosef("--%s--  %s\n", w.stamp(), j.cur)
			} else {
				w.log.verbosef("--%s--  (try:%2d)  %s\n", w.stamp(), try, j.cur)
			}
		}
		head = true
		switch j.attempt() {
		case outDone:
			w.fail(j.status)
			return
		case outRetry:
			if o.tries > 0 && try >= o.tries {
				w.log.verbosef("Giving up.\n\n")
				w.fail(j.status)
				return
			}
			w.log.verbosef("Retrying.\n\n")
			wait := time.Duration(try) * time.Second
			if wait > o.waitRetry {
				wait = o.waitRetry
			}
			if wait > 0 && w.inv.Sleep(w.ctx, wait) != nil {
				return
			}
			try++
		case outRedirect:
			redirects++
			if redirects > o.maxRedirect {
				w.log.errorf("%d redirections exceeded.\n", o.maxRedirect)
				w.fail(exitServer)
				return
			}
			j.cur, try = j.next, 1
		case outAuth:
			head = false
		}
	}
}

// trusted reports whether the secrets of the command line can go to the
// server of t: the server of the URL that the user gave. A redirect to
// another scheme, host or port does not get them (D81). The applet curl has
// the same rule.
func (j *job) trusted(t *target) bool {
	return j.orig.sameOrigin(t)
}

// creds returns the user and the password for the URL t: those of the URL,
// or those of the options when the server is trusted. The user of a URL does
// not go with a redirect to another URL.
func (j *job) creds(t *target) (user, pass string, ok bool) {
	o := &j.w.o
	if j.trusted(t) {
		user, pass, ok = o.user, o.pass, o.userSet || o.passSet
	}
	if t.hasUser {
		user, ok = t.user, true
		if t.pass != "" {
			pass = t.pass
		}
	}
	return user, pass, ok
}

// withPrefix returns the local name name under the folder of -P.
func (w *wget) withPrefix(name string) string {
	if w.o.prefix == "" {
		return name
	}
	return path.Join(w.o.prefix, name)
}

// readFile reads the whole file name, or the standard input for "-".
func (w *wget) readFile(name string) ([]byte, error) {
	if name == "-" {
		return io.ReadAll(w.inv.Stdin)
	}
	f, err := w.inv.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}

// proxyFor returns the proxy of t from the environment, as wget finds it:
// http_proxy or https_proxy, unless no_proxy names the host.
func (w *wget) proxyFor(t *target) *target {
	if w.o.noProxy {
		return nil
	}
	v, _ := w.inv.Env.Lookup(t.scheme + "_proxy")
	if v == "" {
		return nil
	}
	if np, _ := w.inv.Env.Lookup("no_proxy"); np != "" {
		for _, d := range strings.Split(np, ",") {
			d = strings.TrimPrefix(strings.TrimSpace(d), ".")
			if d == "*" || d != "" && (t.host == d || strings.HasSuffix(t.host, "."+d)) {
				return nil
			}
		}
	}
	p, _, err := parseURL(v)
	if err != nil || p.scheme != "http" {
		return nil
	}
	return p
}

// connect opens a connection to the host of t, through the proxy p when it
// is not nil. It returns the outcome and the status when it fails.
func (j *job) connect(t, p *target) (net.Conn, outcome, bool) {
	w := j.w
	o := &w.o
	dst := t
	if p != nil {
		dst = p
	}
	addrs := []string{dst.host}
	numeric := true
	if _, err := netip.ParseAddr(dst.host); err != nil {
		numeric = false
		w.log.verbosef("Resolving %s (%s)... ", dst.host, dst.host)
		ctx, cancel := w.ctx, context.CancelFunc(func() {})
		if o.dnsTimeout > 0 {
			ctx, cancel = context.WithTimeout(w.ctx, o.dnsTimeout)
		}
		as, err := w.inv.ResolverOf().Lookup(ctx, "ip"+o.family, dst.host)
		cancel()
		if err != nil || len(as) == 0 {
			w.log.verbosef("failed: %s.\n", lookupText(err))
			w.log.errorf("%s: unable to resolve host address %s\n", w.inv.ShortName(), w.log.quote(dst.host))
			j.status = exitNetwork
			return nil, outDone, false
		}
		addrs = as
		w.log.verbosef("%s\n", strings.Join(as, ", "))
	}
	var fit []string
	for _, a := range addrs {
		ip, _ := netip.ParseAddr(a)
		if (o.family == "4" && ip.Is6()) || (o.family == "6" && ip.Is4()) {
			continue
		}
		fit = append(fit, a)
	}
	if len(fit) == 0 {
		w.log.errorf("%s: unable to resolve host address %s\n", w.inv.ShortName(), w.log.quote(dst.host))
		j.status = exitNetwork
		return nil, outDone, false
	}
	addrs = fit
	local := ""
	if o.bind != "" {
		local = net.JoinHostPort(o.bind, "0")
	}
	retry := false
	for _, a := range addrs {
		hp := net.JoinHostPort(a, strconv.Itoa(dst.port))
		proxy := ""
		if p != nil {
			proxy = "proxy "
		}
		if numeric {
			w.log.verbosef("Connecting to %s%s... ", proxy, hp)
		} else {
			w.log.verbosef("Connecting to %s%s (%s)|%s|:%d... ", proxy, dst.host, dst.host, a, dst.port)
		}
		c, err := w.inv.SocketsOf().Dial(w.ctx, "tcp"+o.family, local, hp, o.connTimeout)
		if err == nil {
			w.log.verbosef("connected.\n")
			return c, outDone, true
		}
		if w.ctx.Err() != nil {
			return nil, outDone, false
		}
		text := netText(err)
		w.log.verbosef("failed: %s.\n", text)
		if w.log.level == levelNV {
			w.log.errorf("failed: %s.\n", text)
		}
		if text != "Connection refused" || o.retryRefuse {
			retry = true
		}
	}
	j.status = exitNetwork
	if retry {
		return nil, outRetry, false
	}
	return nil, outDone, false
}

// lookupText returns the text of a failed lookup, as getaddrinfo gives it.
func lookupText(err error) string {
	var de *net.DNSError
	if errors.As(err, &de) && de.IsTimeout {
		return "Connection timed out"
	}
	return "Name or service not known"
}

// netText returns the text of the error of a connection.
func netText(err error) string {
	var ne net.Error
	if errors.Is(err, context.DeadlineExceeded) || errors.As(err, &ne) && ne.Timeout() {
		return "Connection timed out"
	}
	if errors.Is(err, errors.ErrUnsupported) {
		return "Operation not supported"
	}
	return applet.ErrorText(err)
}

// tls starts TLS on c for the host of t, and writes each fault of the
// certificate. It returns false when the try must end.
func (j *job) tls(c net.Conn, t *target) (net.Conn, bool) {
	w := j.w
	o := &w.o
	opts := applet.TLSOptions{ServerName: t.host}
	if o.caFile != "" {
		b, err := w.readFile(o.caFile)
		if err != nil {
			w.log.errorf("ERROR: Failed to open cert %s: (-64).\n", o.caFile)
		} else {
			opts.Roots = b
		}
	}
	tc, problems, err := w.inv.TLSClient(w.ctx, c, opts)
	if err != nil {
		if errors.Is(err, errors.ErrUnsupported) {
			w.log.errorf("%s: this build has no TLS, which HTTPS needs\n", w.inv.ShortName())
		}
		w.log.errorf("Unable to establish SSL connection.\n")
		j.status = exitNetwork
		return nil, false
	}
	sev := "ERROR"
	if o.noCheck {
		sev = "WARNING"
	}
	host := w.log.quote(t.host)
	trusted := true
	for _, p := range problems {
		if p != applet.CertHostname {
			trusted = false
		}
	}
	if !trusted {
		w.log.errorf("%s: The certificate of %s is not trusted.\n", sev, host)
	}
	for _, p := range problems {
		switch p {
		case applet.CertUnknownIssuer:
			w.log.errorf("%s: The certificate of %s doesn't have a known issuer.\n", sev, host)
		case applet.CertExpired:
			w.log.errorf("%s: The certificate of %s has expired.\n", sev, host)
		case applet.CertNotYetValid:
			w.log.errorf("%s: The certificate of %s is not yet activated.\n", sev, host)
		case applet.CertHostname:
			w.log.errorf("%s: The certificate's owner does not match hostname %s\n", sev, host)
		}
	}
	if len(problems) > 0 && !o.noCheck {
		_ = tc.Close()
		j.status = exitSSL
		return nil, false
	}
	return tc, true
}

// request builds the request of the job for t, through a proxy when proxy
// is true.
func (j *job) request(t *target, proxy bool, rangeFrom int64, since time.Time) *request {
	o := &j.w.o
	r := &request{method: j.method, target: t.path}
	if proxy {
		r.target = t.String()
	}
	r.head = headers{{"Host", t.hostPort()}}
	agent := "Wget/" + version
	if o.agentSet {
		agent = o.agent
	}
	if agent != "" {
		r.head = append(r.head, header{"User-Agent", agent})
	}
	r.head = append(r.head, header{"Accept", "*/*"}, header{"Accept-Encoding", "identity"})
	if user, pass, ok := j.creds(t); ok && (j.sendAuth || o.noChallenge || j.w.basic[t.host]) {
		r.head = append(r.head, header{"Authorization", basicAuth(user, pass)})
	}
	if rangeFrom > 0 {
		r.head = append(r.head, header{"Range", fmt.Sprintf("bytes=%d-", rangeFrom)})
	}
	if !since.IsZero() {
		r.head = append(r.head, header{"If-Modified-Since", since.UTC().Format("Mon, 02 Jan 2006 15:04:05 GMT")})
	}
	if o.referer != "" {
		r.head = append(r.head, header{"Referer", o.referer})
	}
	if o.noCache {
		r.head = append(r.head, header{"Cache-Control", "no-cache"}, header{"Pragma", "no-cache"})
	}
	r.head = append(r.head, header{"Connection", "Keep-Alive"})
	switch {
	case j.body != nil:
		r.head = append(r.head, header{"Content-Type", "application/x-www-form-urlencoded"},
			header{"Content-Length", strconv.Itoa(len(j.body))})
		r.body = j.body
	case j.method == "POST", j.method == "PUT", j.method == "PATCH":
		r.head = append(r.head, header{"Content-Length", "0"})
	}
	for _, h := range o.headers {
		name, value, ok := strings.Cut(h, ":")
		if !ok {
			continue
		}
		name, value = strings.TrimSpace(name), strings.TrimSpace(value)
		if !j.trusted(t) && (strings.EqualFold(name, "Authorization") || strings.EqualFold(name, "Cookie")) {
			continue
		}
		if value == "" {
			r.head.del(name)
			continue
		}
		r.head.set(name, value)
	}
	return r
}

// localFile is where the body of a response goes.
type localFile struct {
	w     io.Writer
	close func() error
	// name is the name in the log, and display is the name of -nv.
	name, display string
	// path is the path of a file that gets the time of the server, or "".
	path string
	// start is the size of the part that -c keeps.
	start int64
}

// attempt makes one try of the job.
func (j *job) attempt() outcome {
	w := j.w
	if w.inv.Host.Fetch != nil {
		return j.browserAttempt()
	}
	o := &w.o
	t := j.cur
	p := w.proxyFor(t)
	key := t.scheme + "://" + t.addr()
	if p != nil {
		key += " " + p.addr()
	}
	var c net.Conn
	var br *bufio.Reader
	reused := false
	if k := w.keep; k != nil && k.key == key {
		w.log.verbosef("Reusing existing connection to %s:%d.\n", t.host, t.port)
		c, br, reused = k.c, k.br, true
	} else {
		w.dropKept()
		var out outcome
		var ok bool
		c, out, ok = j.connect(t, p)
		if !ok {
			return out
		}
		if p != nil && t.scheme == "https" {
			if !j.tunnel(c, t) {
				_ = c.Close()
				return outRetry
			}
		}
		if t.scheme == "https" {
			tc, ok := j.tls(c, t)
			if !ok {
				_ = c.Close()
				return outDone
			}
			c = tc
		}
		br = bufio.NewReaderSize(&deadlineReader{c: c, d: o.readTimeout, inv: w.inv}, 32*1024)
	}
	w.keep = nil
	// keep is set when the connection can serve the next request.
	keep := false
	defer func() {
		if keep {
			w.keep = &kept{key: key, c: c, br: br}
		} else {
			_ = c.Close()
		}
	}()
	target, rangeFrom, since := j.localState()
	req := j.request(t, p != nil && t.scheme == "http", rangeFrom, since)
	bw := bufio.NewWriter(c)
	err := req.write(bw)
	if err == nil {
		err = bw.Flush()
	}
	if err != nil && reused {
		// The server closed the connection that waited. wget connects
		// again at once.
		return j.attempt()
	}
	if err != nil {
		if w.ctx.Err() != nil {
			return outDone
		}
		w.log.errorf("Failed writing HTTP request: %s.\n", netText(err))
		j.status = exitNetwork
		return outRetry
	}
	if p != nil && t.scheme == "http" {
		w.log.verbosef("Proxy request sent, awaiting response... ")
	} else {
		w.log.verbosef("HTTP request sent, awaiting response... ")
	}
	resp, err := readResponse(br, j.method == "HEAD")
	if err != nil && reused && errors.Is(err, errNoData) {
		return j.attempt()
	}
	if err != nil {
		if w.ctx.Err() != nil {
			return outDone
		}
		switch {
		case errors.Is(err, errNoData):
			w.log.errorf("No data received.\n")
		case errors.Is(err, errMalformed):
			w.log.errorf("Malformed status line.\n")
		default:
			w.log.errorf("Read error (%s) in headers.\n", netText(err))
		}
		j.status = exitNetwork
		return outRetry
	}
	// the text of the server goes to the terminal
	resp.reason = w.inv.QuoteEscape(resp.reason)
	if o.response {
		w.log.verbosef("\n")
		for _, l := range resp.lines {
			w.log.nvf("  %s\n", w.inv.QuoteEscape(l))
		}
	} else {
		w.log.verbosef("%d %s\n", resp.code, resp.reason)
	}
	body := &eofReader{r: resp.body}
	resp.body = body
	out := j.respond(resp, t, target, rangeFrom)
	keep = keepAlive(resp) && body.drain()
	return out
}

// localState returns the name of the local file under -P, or "" with -O,
// and what -c and -N ask of the server for it: the first byte that is
// missing, and the time of the file.
func (j *job) localState() (target string, rangeFrom int64, since time.Time) {
	w := j.w
	o := &w.o
	if o.outputSet {
		return "", 0, time.Time{}
	}
	target = w.withPrefix(j.local)
	if info, err := w.inv.Stat(target); err == nil && info.Mode().IsRegular() {
		if o.cont && info.Size() > 0 {
			rangeFrom = info.Size()
		}
		if o.timestamp {
			since = info.ModTime()
		}
	}
	return target, rangeFrom, since
}

// respond acts on the response resp to the request for t.
func (j *job) respond(resp *response, t *target, target string, rangeFrom int64) outcome {
	w := j.w
	o := &w.o
	switch {
	case resp.code == 401:
		challenge := resp.head.get("WWW-Authenticate")
		if challenge == "" && w.inv.Host.Fetch != nil {
			// A browser hides the header of another site.
			challenge = "Basic"
		}
		if _, _, ok := j.creds(t); ok && !j.authTried && strings.HasPrefix(strings.ToLower(challenge), "basic") {
			w.log.nvf("Authentication selected: %s\n", w.inv.QuoteEscape(challenge))
			j.authTried, j.sendAuth = true, true
			if w.basic == nil {
				w.basic = make(map[string]bool)
			}
			w.basic[t.host] = true
			return outAuth
		}
		w.log.verbosef("\n")
		if (o.userSet || o.passSet) && !j.trusted(t) {
			w.log.errorf("The user and the password go only to %s.\n", j.orig.origin())
		}
		w.log.errorf("Username/Password Authentication Failed.\n")
		j.status = exitAuth
		return outDone
	case resp.code >= 300 && resp.code < 400 && resp.code != 304:
		loc := resp.head.get("Location")
		if loc == "" {
			w.log.verbosef("Location: unspecified\n")
			w.log.errorf("%s ERROR %d: %s.\n\n", w.stamp(), resp.code, resp.reason)
			j.status = exitServer
			return outDone
		}
		next, err := t.resolve(loc)
		loc = w.inv.QuoteEscape(loc)
		if err != nil {
			w.log.verbosef("Location: %s [following]\n", loc)
			w.log.errorf("%s: %s\n", loc, err)
			j.status = exitGeneric
			return outDone
		}
		w.log.verbosef("Location: %s [following]\n", loc)
		if resp.code == 301 || resp.code == 302 || resp.code == 303 {
			if j.method == "POST" {
				j.method, j.body = "GET", nil
			}
		}
		j.next, j.authTried, j.sendAuth = next, false, false
		return outRedirect
	case resp.code == 304 && o.timestamp:
		w.log.verbosef("File %s not modified on server. Omitting download.\n\n", w.log.quote(target))
		j.status = exitOK
		return outDone
	case resp.code == 200 && rangeFrom > 0 && resp.length >= 0 && rangeFrom >= resp.length:
		w.log.verbosef("\n    The file is already fully retrieved; nothing to do.\n\n")
		j.status = exitOK
		return outDone
	case resp.code == 416 && rangeFrom > 0:
		w.log.verbosef("\n    The file is already fully retrieved; nothing to do.\n\n")
		j.status = exitOK
		return outDone
	case resp.code >= 400:
		if o.spider {
			w.log.onlyNVf("%s:\n", t)
			w.log.errorf("Remote file does not exist -- broken link!!!\n")
			w.log.verbosef("\n")
		} else {
			w.log.onlyNVf("%s:\n", t)
			w.log.errorf("%s ERROR %d: %s.\n", w.stamp(), resp.code, resp.reason)
			w.log.verbosef("\n")
		}
		j.status = exitServer
		return outDone
	case resp.code < 200 || resp.code >= 300:
		w.log.errorf("%s ERROR %d: %s.\n", w.stamp(), resp.code, resp.reason)
		j.status = exitServer
		return outDone
	}
	return j.save(resp, t, target, rangeFrom)
}

// tunnel asks the proxy on c for a tunnel to the host of t, for HTTPS.
func (j *job) tunnel(c net.Conn, t *target) bool {
	w := j.w
	req := &request{method: "CONNECT", target: t.addr(), head: headers{{"Host", t.addr()}}}
	if err := req.write(c); err != nil {
		w.log.verbosef("Failed writing to proxy: %s.\n", netText(err))
		j.status = exitNetwork
		return false
	}
	br := bufio.NewReader(&deadlineReader{c: c, d: w.o.readTimeout, inv: w.inv})
	resp, err := readHead(br)
	if err != nil {
		w.log.verbosef("Failed reading proxy response: %s\n", netText(err))
		j.status = exitNetwork
		return false
	}
	if resp.code != 200 {
		w.log.errorf("Proxy tunneling failed: %s", resp.reason)
		j.status = exitNetwork
		return false
	}
	return true
}

// save writes the body of resp, a response of 200 or 206.
func (j *job) save(resp *response, t *target, target string, rangeFrom int64) outcome {
	w := j.w
	o := &w.o
	ctype, _, _ := strings.Cut(resp.head.get("Content-Type"), ";")
	ctype = w.inv.QuoteEscape(strings.TrimSpace(ctype))
	if resp.code == 206 && contentStart(resp.head.get("Content-Range")) != rangeFrom {
		// The server sent another part of the file than the one that the
		// request named.
		w.log.verbosef("\n")
		j.status = exitNetwork
		return outRetry
	}
	partial := resp.code == 206 && rangeFrom > 0
	var start int64
	if partial {
		start = rangeFrom
	}
	total := int64(-1)
	if resp.length >= 0 {
		total = resp.length + start
	}
	if l := w.log; l.level >= levelVerbose {
		var b strings.Builder
		b.WriteString("Length: ")
		if resp.length >= 0 {
			b.WriteString(strconv.FormatInt(total, 10))
			if total >= 1024 {
				fmt.Fprintf(&b, " (%s)", w.log.humanSize(total))
			}
			if start > 0 {
				if resp.length >= 1024 {
					fmt.Fprintf(&b, ", %d (%s) remaining", resp.length, w.log.humanSize(resp.length))
				} else {
					fmt.Fprintf(&b, ", %d remaining", resp.length)
				}
			}
		} else {
			b.WriteString("unspecified")
		}
		if ctype != "" {
			fmt.Fprintf(&b, " [%s]", ctype)
		}
		l.verbosef("%s\n", b.String())
	}
	if o.spider {
		if ctype == "text/html" {
			w.log.verbosef("Remote file exists and could contain further links,\nbut recursion is disabled -- not retrieving.\n\n")
		} else {
			w.log.verbosef("Remote file exists.\n\n")
		}
		w.log.onlyNVf("%s URL: %s %d %s\n", w.stamp(), t.text(false), resp.code, resp.reason)
		j.status = exitOK
		return outDone
	}
	f, ok := j.open(resp, target, partial)
	if !ok {
		return outDone
	}
	if o.outputSet && o.output == "-" {
		w.log.verbosef("Saving to: %s\n", w.log.quote("STDOUT"))
	} else {
		w.log.verbosef("Saving to: %s\n", w.log.quote(f.name))
	}
	if o.saveHeaders {
		var b strings.Builder
		for _, l := range resp.lines {
			b.WriteString(l + "\r\n")
		}
		b.WriteString("\r\n")
		_, _ = io.WriteString(f.w, b.String())
	}
	t0 := w.inv.Now()
	m := newMeter(w.log, start, total, t0)
	buf := make([]byte, 32*1024)
	var got int64
	var rerr, werr error
	for {
		n, err := resp.body.Read(buf)
		if n > 0 {
			if _, err := f.w.Write(buf[:n]); err != nil {
				werr = err
				break
			}
			got += int64(n)
			m.add(int64(n), w.inv.Now())
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				rerr = err
			}
			break
		}
	}
	m.finish(w.inv.Now())
	cerr := error(nil)
	if f.close != nil {
		cerr = f.close()
	}
	elapsed := w.inv.Now().Sub(t0)
	switch {
	case w.ctx.Err() != nil:
		return outDone
	case werr != nil || cerr != nil:
		if werr == nil {
			werr = cerr
		}
		if applet.IsPipe(werr) && !w.inv.PipeIgnored && f.name == "STDOUT" {
			w.pipe = true
			return outDone
		}
		w.log.errorf("%s: %s\n", w.inv.ShortName(), applet.ErrorText(werr))
		w.log.errorf("Cannot write to %s (%s).\n", w.log.quote(f.name), applet.ErrorText(werr))
		j.status = exitIO
		return outDone
	case rerr != nil:
		w.log.verbosef("\n%s (%s) - Read error at byte %d", w.stamp(), w.log.rate(got, elapsed, false), start+got)
		if total >= 0 {
			w.log.verbosef("/%d", total)
		}
		w.log.verbosef(" (%s). ", netText(rerr))
		j.status = exitNetwork
		return outRetry
	}
	sizes := strconv.FormatInt(start+got, 10)
	if total >= 0 {
		sizes += "/" + strconv.FormatInt(total, 10)
	}
	if o.outputSet && o.output == "-" {
		w.log.verbosef("\n%s (%s) - written to stdout [%s]\n\n", w.stamp(), w.log.rate(got, elapsed, false), sizes)
	} else {
		w.log.verbosef("\n%s (%s) - %s saved [%s]\n\n", w.stamp(), w.log.rate(got, elapsed, false), w.log.quote(f.name), sizes)
	}
	w.log.onlyNVf("%s URL:%s [%s] -> \"%s\" [1]\n", w.stamp(), t.text(false), sizes, f.display)
	if f.path != "" && !o.noServerTS {
		if lm, ok := lastModified(resp.head.get("Last-Modified")); ok {
			if fsys, name, err := w.inv.Resolve(f.path); err == nil {
				_ = vfs.Chtimes(fsys, name, w.inv.Now(), lm, true)
			}
		}
	}
	w.files++
	w.bytes += got
	w.spent += elapsed
	j.status = exitOK
	return outDone
}

// open opens the file for the body of resp. target is the local name of
// the URL under -P, and partial is true when -c goes on with it.
func (j *job) open(resp *response, target string, partial bool) (*localFile, bool) {
	w := j.w
	o := &w.o
	if o.outputSet {
		name := o.output
		if name == "-" {
			name = "STDOUT"
		}
		return &localFile{w: w.out, name: name, display: o.output}, true
	}
	if o.disposition {
		if d := dispositionName(resp.head.get("Content-Disposition")); d != "" {
			target = w.withPrefix(d)
		}
	}
	flag := vfs.O_WRONLY | vfs.O_CREATE | vfs.O_TRUNC
	switch {
	case partial:
		flag = vfs.O_WRONLY | vfs.O_CREATE | vfs.O_APPEND
	case o.cont, o.timestamp:
		// -c without a range, and -N, write the same file again.
	default:
		target = w.unique(target)
	}
	if dir := path.Dir(target); dir != "." && dir != "/" {
		if err := w.mkdirAll(dir); err != nil {
			w.log.errorf("%s: %s\n", dir, applet.ErrorText(err))
			j.status = exitIO
			return nil, false
		}
	}
	f, err := w.inv.OpenFile(target, flag, 0o666)
	if err != nil {
		w.log.errorf("%s: %s\n", target, applet.ErrorText(err))
		j.status = exitIO
		return nil, false
	}
	return &localFile{w: f, close: f.Close, name: target, display: target, path: target}, true
}

// unique returns name, or name.1, name.2 and so on, the first that is not
// a file, as wget names a file that is there.
func (w *wget) unique(name string) string {
	if _, err := w.inv.Lstat(name); err != nil {
		return name
	}
	for i := 1; ; i++ {
		n := name + "." + strconv.Itoa(i)
		if _, err := w.inv.Lstat(n); err != nil {
			return n
		}
	}
}

// mkdirAll makes the folder dir and its parents.
func (w *wget) mkdirAll(dir string) error {
	info, err := w.inv.Stat(dir)
	if err == nil {
		if !info.IsDir() {
			return &fs.PathError{Op: "mkdir", Path: dir, Err: fs.ErrExist}
		}
		return nil
	}
	if parent := path.Dir(dir); parent != dir && parent != "." && parent != "/" {
		if err := w.mkdirAll(parent); err != nil {
			return err
		}
	}
	fsys, name, err := w.inv.Resolve(dir)
	if err != nil {
		return err
	}
	if err := vfs.Mkdir(fsys, name, 0o777); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	return nil
}

// deadlineReader reads from a connection with a deadline of d before
// each read, for --read-timeout.
type deadlineReader struct {
	c   net.Conn
	d   time.Duration
	inv *applet.Invocation
}

func (r *deadlineReader) Read(p []byte) (int, error) {
	if r.d > 0 {
		_ = r.c.SetReadDeadline(r.inv.Now().Add(r.d))
	}
	return r.c.Read(p)
}

// eofReader reads a body, and records when the body ends.
type eofReader struct {
	r   io.Reader
	eof bool
}

func (r *eofReader) Read(p []byte) (int, error) {
	n, err := r.r.Read(p)
	if errors.Is(err, io.EOF) {
		r.eof = true
	}
	return n, err
}

// drain reads what is left of a short body, so that the connection can
// serve the next request. It returns true when the body ended.
func (r *eofReader) drain() bool {
	if !r.eof {
		_, _ = io.CopyN(io.Discard, r, 64*1024)
		if !r.eof {
			buf := make([]byte, 1)
			_, _ = r.Read(buf)
		}
	}
	return r.eof
}

// keepAlive returns true when the server leaves the connection of resp
// open, and the body has an end that does not close it.
func keepAlive(resp *response) bool {
	conn := strings.ToLower(resp.head.get("Connection"))
	switch {
	case strings.Contains(conn, "close"):
		return false
	case resp.proto == "HTTP/1.0" && !strings.Contains(conn, "keep-alive"):
		return false
	}
	_, unbounded := resp.body.(*eofReader).r.(*bufio.Reader)
	return !unbounded
}
