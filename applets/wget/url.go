package wget

import (
	"errors"
	"net"
	"net/url"
	"path"
	"strconv"
	"strings"
)

// target is a URL that wget fetches, after the checks of url_parse of
// wget.
type target struct {
	scheme string // "http" or "https"
	host   string // the host, without brackets
	port   int
	// path is the path and the query, escaped, as the request sends
	// them. It starts with "/".
	path string
	// user and pass come from the URL, when it holds them.
	user, pass string
	hasUser    bool
}

// defaultPort returns the port of scheme.
func defaultPort(scheme string) int {
	if scheme == "https" {
		return 443
	}
	return 80
}

// hostPort returns the host and the port, with the port only when it is
// not the port of the scheme, as the header Host holds them.
func (t *target) hostPort() string {
	h := t.host
	if strings.Contains(h, ":") {
		h = "[" + h + "]"
	}
	if t.port != defaultPort(t.scheme) {
		h += ":" + strconv.Itoa(t.port)
	}
	return h
}

// addr returns the host and the port for a connection.
func (t *target) addr() string {
	return net.JoinHostPort(t.host, strconv.Itoa(t.port))
}

// String returns the URL as wget prints it in the log, with the password
// hidden.
func (t *target) String() string {
	return t.text(true)
}

// text returns the URL, with the password hidden when hide is true.
func (t *target) text(hide bool) string {
	auth := ""
	if t.hasUser {
		auth = url.PathEscape(t.user)
		if t.pass != "" {
			if hide {
				auth += ":*password*"
			} else {
				auth += ":" + url.PathEscape(t.pass)
			}
		}
		auth += "@"
	}
	return t.scheme + "://" + auth + t.hostPort() + t.path
}

// errScheme is the error of a URL whose scheme wget does not know, or
// that the applet leaves out, such as ftp.
var errScheme = errors.New("Unsupported scheme.")

// The errors of a URL, in the words of wget.
var (
	errHost     = errors.New("Invalid host name.")
	errPort     = errors.New("Bad port number.")
	errIPv6     = errors.New("Unterminated IPv6 numeric address.")
	errIPv6Addr = errors.New("Invalid IPv6 numeric address.")
)

// hasScheme reports whether s starts with a scheme and "://".
func hasScheme(s string) bool {
	i := strings.Index(s, ":")
	if i <= 0 {
		return false
	}
	for j, c := range s[:i] {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z':
		case j > 0 && (c >= '0' && c <= '9' || c == '+' || c == '-' || c == '.'):
		default:
			return false
		}
	}
	return strings.HasPrefix(s[i:], "://")
}

// errNoScheme is the error of a URL without a scheme that wget does not
// complete with http://.
var errNoScheme = errors.New("Scheme missing.")

// shorthand returns nil when wget completes the URL s, which has no "://",
// with http://, as rewrite_shorthand_url of wget does. That is when s has
// no ":" before its first "/", or has a port after it, as in "host:8080".
// Otherwise the text before ":" is a scheme that wget does not know, or s
// has no scheme.
func shorthand(s string) error {
	i := strings.IndexAny(s, ":/")
	switch {
	case i == 0:
		return errNoScheme
	case i < 0, s[i] == '/':
		return nil
	}
	port := s[i+1:]
	if end := strings.IndexByte(port, '/'); end >= 0 {
		port = port[:end]
	}
	if port != "" && strings.Trim(port, "0123456789") == "" {
		return nil
	}
	for _, c := range s[:i] {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '+', c == '-':
		default:
			return errNoScheme
		}
	}
	return errScheme
}

// parseURL reads the URL s as wget reads it. A URL without a scheme gets
// http://, and prepended is then true.
func parseURL(s string) (t *target, prepended bool, err error) {
	if !hasScheme(s) {
		if err := shorthand(s); err != nil {
			return nil, false, err
		}
		s, prepended = "http://"+s, true
	}
	i := strings.Index(s, "://")
	scheme := strings.ToLower(s[:i])
	switch scheme {
	case "http", "https":
	default:
		return nil, prepended, errScheme
	}
	rest := s[i+3:]
	end := strings.IndexAny(rest, "/?#")
	if end < 0 {
		end = len(rest)
	}
	authority, tail := rest[:end], rest[end:]
	if frag := strings.IndexByte(tail, '#'); frag >= 0 {
		tail = tail[:frag]
	}
	t = &target{scheme: scheme, port: defaultPort(scheme)}
	if at := strings.LastIndexByte(authority, '@'); at >= 0 {
		info := authority[:at]
		authority = authority[at+1:]
		u, p, _ := strings.Cut(info, ":")
		t.user, _ = url.PathUnescape(u)
		t.pass, _ = url.PathUnescape(p)
		t.hasUser = true
	}
	host, port := authority, ""
	switch {
	case strings.HasPrefix(host, "["):
		close := strings.IndexByte(host, ']')
		if close < 0 {
			return nil, prepended, errIPv6
		}
		h := host[1:close]
		if ip := net.ParseIP(h); ip == nil || ip.To4() != nil {
			return nil, prepended, errIPv6Addr
		}
		after := host[close+1:]
		host = h
		if after != "" {
			if after[0] != ':' {
				return nil, prepended, errHost
			}
			port = after[1:]
		}
	default:
		if c := strings.LastIndexByte(host, ':'); c >= 0 {
			host, port = host[:c], host[c+1:]
		}
	}
	if host == "" {
		return nil, prepended, errHost
	}
	if port != "" {
		p, err := strconv.Atoi(port)
		if err != nil || p < 1 || p > 65535 {
			return nil, prepended, errPort
		}
		t.port = p
	}
	t.host = strings.ToLower(host)
	p := tail
	if p == "" || p[0] == '?' {
		p = "/" + p
	}
	t.path = escapePath(p)
	return t, prepended, nil
}

// escapePath escapes the bytes of p that a request must not hold as they
// are, such as a space, and keeps every escape that p holds.
func escapePath(p string) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(p); i++ {
		c := p[i]
		if c <= ' ' || c >= 0x7f || c == '"' || c == '<' || c == '>' || c == '\\' || c == '^' || c == '`' || c == '{' || c == '|' || c == '}' {
			b.WriteByte('%')
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&15])
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

// resolve returns the URL of the Location loc of a redirect from t.
func (t *target) resolve(loc string) (*target, error) {
	base, err := url.Parse(t.String())
	if err != nil {
		return nil, err
	}
	ref, err := url.Parse(strings.TrimSpace(escapePath(loc)))
	if err != nil {
		return nil, err
	}
	next, _, err := parseURL(base.ResolveReference(ref).String())
	return next, err
}

// fileName returns the name of the local file for t, as wget names it
// without -O: the last part of the path, with the query, unescaped, or
// def when the path ends with "/".
func (t *target) fileName(def string) string {
	p, q, hasQuery := strings.Cut(t.path, "?")
	name := p[strings.LastIndexByte(p, '/')+1:]
	if u, err := url.PathUnescape(name); err == nil {
		name = u
	}
	if name == "" {
		name = def
	}
	if hasQuery {
		if u, err := url.QueryUnescape(q); err == nil {
			q = u
		}
		name += "?" + q
	}
	// The name holds no "/", as --restrict-file-names=unix gives it.
	return strings.ReplaceAll(name, "/", "%2F")
}

// dispositionName returns the name of the file in the header
// Content-Disposition, without its folders, or "".
func dispositionName(v string) string {
	_, params, err := parseDisposition(v)
	if err != nil {
		return ""
	}
	name := params["filename"]
	name = path.Base(strings.ReplaceAll(name, "\\", "/"))
	if name == "." || name == "/" || name == ".." {
		return ""
	}
	return name
}
