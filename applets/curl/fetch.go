package curl

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/applet"
)

// This file sends the requests of curl through the function fetch of a
// browser, in the browser build (D80). A browser does much of the work of
// curl itself and hides it from a program. So an option that fetch cannot
// serve ends curl with a message, and changes nothing without one.

// The reasons that an option does not work in a browser.
const (
	whyTLS      = "it checks the certificate of a server itself"
	whyConnect  = "it opens the connections itself"
	whyRedirect = "it follows the redirects itself"
	whyCookie   = "it hides the cookies and sends none"
	whyHeader   = "it sets this header itself"
	whyPath     = "it removes the dots of a path itself"
)

// notInBrowser holds the options that fetch cannot serve, by the long name,
// and the reason.
var notInBrowser = map[string]string{
	"insecure":          whyTLS,
	"cacert":            whyTLS,
	"proxy":             whyConnect,
	"proxy-user":        whyConnect,
	"resolve":           whyConnect,
	"unix-socket":       whyConnect,
	"ipv4":              whyConnect,
	"ipv6":              whyConnect,
	"connect-timeout":   whyConnect + ", and -m limits the whole transfer",
	"retry-connrefused": whyConnect,
	"http1.0":           whyConnect,
	"http1.1":           whyConnect,
	"max-redirs":        whyRedirect,
	"location-trusted":  whyRedirect,
	"post301":           whyRedirect,
	"post302":           whyRedirect,
	"post303":           whyRedirect,
	"cookie":            whyCookie,
	"cookie-jar":        whyCookie,
	"user-agent":        whyHeader,
	"referer":           whyHeader,
	"path-as-is":        whyPath,
}

// hiddenVariables holds the variables of -w whose value a browser does not
// tell.
var hiddenVariables = map[string]bool{
	"certs": true, "conn_id": true, "http_connect": true, "http_version": true,
	"local_ip": true, "local_port": true, "num_certs": true,
	"num_connects": true, "num_headers": true, "num_redirects": true,
	"proxy_ssl_verify_result": true, "proxy_used": true,
	"redirect_url": true, "remote_ip": true, "remote_port": true,
	"size_header": true, "size_request": true, "ssl_verify_result": true,
	"time_appconnect": true, "time_connect": true, "time_namelookup": true,
	"time_posttransfer": true, "time_pretransfer": true,
	"time_redirect": true, "tls_earlydata": true,
}

// browserFault returns the fault of the option opt with the value v in a
// browser, or nil when fetch can serve it.
func browserFault(opt *option, v string) *argError {
	why, ok := notInBrowser[opt.long]
	switch {
	case !ok, opt.long == "proxy" && v == "", opt.long == "max-redirs" && strings.TrimSpace(v) == "0":
		// an empty proxy means none, and fetch can refuse each redirect
		return nil
	}
	return &argError{status: statusUsage, text: "does not work in a browser: " + why}
}

// browserFaults returns the fault of the headers of -H and of the format of
// -w in a browser, or nil.
func (s *state) browserFaults() error {
	for _, h := range s.customHeaders() {
		name := strings.ToLower(h.name)
		switch {
		case h.remove:
			switch name {
			case "accept", "accept-encoding", "connection", "host", "origin", "user-agent":
			default:
				// the browser does not send the header by itself
				continue
			}
		case !applet.FetchKeepsHeader(name):
			continue
		}
		why := whyHeader
		if name == "cookie" {
			why = whyCookie
		}
		return &optionError{opt: "-H '" + h.name + "'", err: &argError{status: statusUsage, text: "does not work in a browser: " + why}}
	}
	for rest := s.c.writeOut; ; {
		_, after, ok := strings.Cut(rest, "%")
		if !ok {
			return nil
		}
		if rest = after; strings.HasPrefix(rest, "%") {
			rest = rest[1:]
			continue
		}
		name, _, ok := strings.Cut(strings.TrimPrefix(rest, "{"), "}")
		if ok && strings.HasPrefix(rest, "{") && hiddenVariables[name] {
			return &optionError{opt: "--write-out", err: &argError{status: statusUsage, text: "does not work in a browser: it does not tell " + name}}
		}
	}
}

// fetch runs one try of the transfer of the URL t through the browser. It
// returns what perform returns.
func (s *state) fetch(ctx context.Context, r *result, t *target, req *request, out *sink, resume int64, start time.Time) (*failure, bool, time.Duration) {
	c := s.c
	r.browser, r.effective = true, t
	switch proxy, f := s.proxyFor(t); {
	case f != nil:
		return f, false, 0
	case proxy != nil:
		return fail(4, "A browser cannot use the proxy %s of the environment", proxy.hostText()), false, 0
	case t.scheme == "https" && (s.roots != nil || s.rootsErr != "" || s.inv.Env.Get("SSL_CERT_DIR") != ""):
		return fail(4, "A browser cannot use the authorities of CURL_CA_BUNDLE, SSL_CERT_FILE or SSL_CERT_DIR"), false, 0
	}
	fr, f := s.fetchRequest(t, req, resume)
	if f != nil {
		return f, false, 0
	}
	if c.verbose {
		var b strings.Builder
		fmt.Fprintf(&b, "%s %s\n", fr.Method, fr.URL)
		for _, h := range fr.Header {
			fmt.Fprintf(&b, "%s: %s\n", h.Name, h.Value)
		}
		s.verboseOut(b.String())
	}
	resp, err := s.inv.Host.Fetch.Fetch(ctx, fr)
	switch {
	case err != nil && ctx.Err() != nil:
		return s.recvError(ctx, err, 56, 0), false, 0
	case err != nil:
		return fail(7, "%s", err), false, 0
	}
	defer resp.Body.Close()
	r.sizeUpload = int64(len(fr.Body))
	r.tStarttransfer = s.inv.Now().Sub(start)
	switch {
	case resp.Hidden && c.location:
		return fail(47, "Maximum (0) redirects followed"), false, 0
	case resp.Hidden:
		return fail(4, "The server answered with a redirect. A browser hides its status and its target, so only -L works"), false, 0
	}
	if resp.Redirected {
		if u, ue := parseTarget(resp.URL, true); ue == nil {
			r.effective = u
		}
		if req.custom && req.method != "GET" && req.method != "HEAD" && !c.silent {
			fmt.Fprintf(s.stderr, "Warning: The browser followed a redirect, and can have changed the method %s to GET\n", req.method)
		}
	}
	return s.fetched(ctx, r, resp, req, out, resume)
}

// fetchRequest returns the request req for the URL t as fetch takes it.
func (s *state) fetchRequest(t *target, req *request, resume int64) (*applet.FetchRequest, *failure) {
	c := s.c
	u := *t
	u.hasUser, u.hasFrag = false, false
	fr := &applet.FetchRequest{Method: req.method, URL: u.String(), Follow: c.location && c.maxRedirs != 0, HasBody: req.hasBody}
	switch strings.ToUpper(req.method) {
	case "CONNECT", "TRACE", "TRACK":
		return nil, fail(4, "A browser refuses the method %s", req.method)
	case "GET", "HEAD":
		if req.hasBody {
			return nil, fail(4, "A browser sends no body with the method %s", req.method)
		}
	}
	custom := s.customHeaders()
	has := func(name string) bool {
		for _, h := range custom {
			if strings.EqualFold(h.name, name) {
				return true
			}
		}
		return false
	}
	add := func(name, value string) {
		if value != "" && !has(name) {
			fr.Header = append(fr.Header, applet.FetchField{Name: name, Value: value})
		}
	}
	if req.hasAuth {
		add("Authorization", "Basic "+basic(req.user, req.pass))
	}
	switch {
	case req.hasBody:
	case resume > 0:
		add("Range", fmt.Sprintf("bytes=%d-", resume))
	case c.rangeSpec != "":
		add("Range", "bytes="+c.rangeSpec)
	}
	add("Accept", req.accept)
	multipart := strings.HasPrefix(req.contentType, "multipart/")
	for _, h := range custom {
		if h.remove {
			continue
		}
		v := strings.TrimSpace(h.line[len(h.name)+1:])
		if multipart && strings.EqualFold(h.name, "Content-Type") && !strings.Contains(v, "boundary=") {
			_, bnd, _ := strings.Cut(req.contentType, "; ")
			v += "; " + bnd
		}
		fr.Header = append(fr.Header, applet.FetchField{Name: h.name, Value: v})
	}
	if !req.hasBody {
		return fr, nil
	}
	add("Content-Type", req.contentType)
	fr.Body = req.body
	if req.file != "" {
		// fetch takes the whole body at once
		b, err := s.readFile(req.file)
		if err != nil {
			return nil, fail(26, "Failed to open/read local data from file/application")
		}
		fr.Body = b
	}
	return fr, nil
}

// fetched writes the answer resp of the browser as perform writes the final
// answer of a server.
func (s *state) fetched(ctx context.Context, r *result, resp *applet.FetchResponse, req *request, out *sink, resume int64) (*failure, bool, time.Duration) {
	// The browser does not tell the version of HTTP. The line has the form
	// that scripts read.
	var raw bytes.Buffer
	fmt.Fprintf(&raw, "HTTP/1.1 %d %s\r\n", resp.Status, resp.Reason)
	head := http.Header{}
	r.headers = nil
	for _, h := range resp.Header {
		fmt.Fprintf(&raw, "%s: %s\r\n", h.Name, h.Value)
		r.headers = append(r.headers, headerField{name: h.Name, value: h.Value})
		if !strings.EqualFold(h.Name, "Content-Encoding") {
			// the browser decompressed the body
			head.Add(h.Name, h.Value)
		}
	}
	raw.WriteString("\r\n")
	r.httpCode = resp.Status
	r.contentType = nil
	if len(head.Values("Content-Type")) > 0 {
		v := head.Get("Content-Type")
		r.contentType = &v
	}
	if f := s.emitHeaders(raw.Bytes(), out); f != nil {
		return f, false, 0
	}
	f, retry := s.body(ctx, r, &http.Response{
		StatusCode: resp.Status, Header: head, Body: resp.Body, ContentLength: resp.Length(),
	}, out, req, resume)
	return f, retry, s.retryAfter(head)
}

// retryAfter returns the time that the header Retry-After of head asks for.
func (s *state) retryAfter(head http.Header) time.Duration {
	v := head.Get("Retry-After")
	if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n > 0 {
		return time.Duration(n) * time.Second
	}
	if tm, err := http.ParseTime(v); err == nil {
		return tm.Sub(s.inv.Now())
	}
	return 0
}
