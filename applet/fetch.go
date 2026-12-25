package applet

import (
	"context"
	"io"
	"net/url"
	"strconv"
	"strings"
)

// Fetcher sends requests of HTTP as a browser lets a program send them, for
// curl and wget (D80). Only the browser build has this part, in place of
// Sockets and TLS. The browser opens the connections, checks the
// certificates, follows the redirects and decompresses the bodies.
type Fetcher interface {
	// Fetch sends the request req, and returns the head of the answer. The
	// body comes in parts, as the server sends it. When ctx ends, the
	// request and the reads of the body end. A request that the browser
	// refuses, or that gets no answer, fails with a [FetchError].
	Fetch(ctx context.Context, req *FetchRequest) (*FetchResponse, error)
}

// FetchField is one header of a request or of an answer.
type FetchField struct {
	Name, Value string
}

// FetchRequest is a request for a [Fetcher].
type FetchRequest struct {
	Method string
	// URL is the address, without a user and a password.
	URL string
	// Header holds the headers. The browser drops one that
	// [FetchKeepsHeader] names, so the caller refuses it.
	Header []FetchField
	// Body is the body when HasBody is true. A browser sends none with the
	// methods GET and HEAD.
	Body    []byte
	HasBody bool
	// Follow makes the browser follow redirects. It follows 20 at most.
	Follow bool
}

// FetchResponse is the answer to a [FetchRequest].
type FetchResponse struct {
	// Hidden is true for a redirect that the browser did not follow. The
	// browser hides everything else about it.
	Hidden bool
	Status int
	// Reason is the text after the status. It is empty over HTTP/2.
	Reason string
	// URL is the address that answered, after the redirects.
	URL string
	// Redirected is true when the browser followed a redirect.
	Redirected bool
	// CrossOrigin is true for an answer of another site than that of the
	// page. The browser then shows only a few headers, and those that the
	// site names in Access-Control-Expose-Headers.
	CrossOrigin bool
	// Header holds the headers that the browser shows.
	Header []FetchField
	Body   io.ReadCloser
}

// Get returns the value of the first header name, or "".
func (r *FetchResponse) Get(name string) string {
	for _, f := range r.Header {
		if strings.EqualFold(f.Name, name) {
			return f.Value
		}
	}
	return ""
}

// Length returns the length of the body, or -1 when the browser does not
// tell it. Content-Length counts the bytes before the browser decompresses
// them, and the browser hides Content-Encoding of another site.
func (r *FetchResponse) Length() int64 {
	if r.CrossOrigin || r.Get("Content-Encoding") != "" {
		return -1
	}
	n, err := strconv.ParseInt(strings.TrimSpace(r.Get("Content-Length")), 10, 64)
	if err != nil || n < 0 {
		return -1
	}
	return n
}

// FetchError is a request that the browser refused, or that got no answer.
// The browser does not say which of the two, so the text names the likely
// cause.
type FetchError struct {
	// Page is the origin of the page, or "" for a program with no page.
	Page string
	// Request is the request that failed.
	Request *FetchRequest
	// Text is the text of the browser, such as "Failed to fetch".
	Text string
}

// Error returns the likely cause of the failure.
func (e *FetchError) Error() string {
	site, text := fetchOrigin(e.Request.URL), strings.TrimSuffix(e.Text, ".")
	switch {
	case e.Page == "" || e.Page == site:
		return "No answer from " + site + ": " + text
	case strings.HasPrefix(e.Page, "https:") && strings.HasPrefix(site, "http:") && !loopback(site):
		return "No answer from " + site + ": " + text + ". A browser refuses HTTP to a page that came over HTTPS"
	}
	s := "No answer from " + site + ": " + text + ". The likely cause is that the site does not allow requests from other sites (CORS). Otherwise the host is out of reach"
	if ask := e.Request.asks(); len(ask) > 0 {
		s += ". The site must also allow " + strings.Join(ask, ", ")
	}
	return s
}

// asks returns what the browser asks the other site to allow before it sends
// the request: a method and headers that a form cannot send.
func (r *FetchRequest) asks() []string {
	var out []string
	switch r.Method {
	case "GET", "HEAD", "POST":
	default:
		out = append(out, "the method "+r.Method)
	}
	for _, f := range r.Header {
		switch strings.ToLower(f.Name) {
		case "accept", "accept-language", "content-language", "range":
			continue
		case "content-type":
			kind, _, _ := strings.Cut(strings.ToLower(f.Value), ";")
			switch strings.TrimSpace(kind) {
			case "application/x-www-form-urlencoded", "multipart/form-data", "text/plain":
				continue
			}
		}
		out = append(out, "the header "+f.Name)
	}
	return out
}

// fetchOrigin returns the scheme, the host and the port of the URL raw, with
// the port only when it is not that of the scheme, as a browser writes it.
func fetchOrigin(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	host := strings.ToLower(u.Host)
	switch u.Scheme {
	case "http":
		host = strings.TrimSuffix(host, ":80")
	case "https":
		host = strings.TrimSuffix(host, ":443")
	}
	return u.Scheme + "://" + host
}

// loopback reports whether origin is on this machine. A page over HTTPS can
// fetch from it over HTTP.
func loopback(origin string) bool {
	_, host, _ := strings.Cut(origin, "://")
	for _, h := range []string{"localhost", "127.0.0.1", "[::1]"} {
		if host == h || strings.HasPrefix(host, h+":") {
			return true
		}
	}
	return false
}

// FetchKeepsHeader reports whether the browser keeps the header name of a
// request for itself. It drops the value of a program without an error.
// Fetch lets a program set User-Agent, but Chromium drops that one too.
func FetchKeepsHeader(name string) bool {
	name = strings.ToLower(name)
	switch name {
	case "accept-charset", "accept-encoding", "access-control-request-headers",
		"access-control-request-method", "access-control-request-private-network",
		"connection", "content-length", "cookie", "cookie2", "date", "dnt", "expect",
		"host", "keep-alive", "origin", "referer", "set-cookie", "te", "trailer",
		"transfer-encoding", "upgrade", "user-agent", "via":
		return true
	}
	return strings.HasPrefix(name, "proxy-") || strings.HasPrefix(name, "sec-")
}
