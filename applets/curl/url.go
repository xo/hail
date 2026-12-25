package curl

import (
	"net"
	"strconv"
	"strings"
)

// target is a URL of HTTP or HTTPS, split as curl splits it. The path and
// the query keep the bytes that the user gave.
type target struct {
	scheme   string
	user     string
	password string
	hasUser  bool
	hasPass  bool
	host     string
	port     string
	path     string
	query    string
	hasQuery bool
	frag     string
	hasFrag  bool
}

// urlError is a URL that curl refuses, with its exit status.
type urlError struct {
	code int
	msg  string
}

// parseTarget splits the URL raw. A URL with no scheme is a URL of HTTP.
func parseTarget(raw string, pathAsIs bool) (*target, *urlError) {
	for i := 0; i < len(raw); i++ {
		if raw[i] <= ' ' || raw[i] == 0x7f {
			return nil, &urlError{3, "URL rejected: Malformed input to a URL function"}
		}
	}
	t := &target{}
	rest := raw
	if i := strings.Index(raw, "://"); i > 0 && validScheme(raw[:i]) {
		t.scheme = strings.ToLower(raw[:i])
		rest = raw[i+3:]
	} else {
		t.scheme = "http"
	}
	if t.scheme != "http" && t.scheme != "https" {
		return nil, &urlError{1, `Protocol "` + t.scheme + `" not supported`}
	}
	if i := strings.IndexByte(rest, '#'); i >= 0 {
		t.frag, t.hasFrag, rest = rest[i+1:], true, rest[:i]
	}
	authority := rest
	if i := strings.IndexAny(rest, "/?"); i >= 0 {
		authority, rest = rest[:i], rest[i:]
	} else {
		rest = ""
	}
	if i := strings.LastIndexByte(authority, '@'); i >= 0 {
		info := authority[:i]
		authority = authority[i+1:]
		t.hasUser = true
		t.user, t.password, t.hasPass = strings.Cut(info, ":")
		t.user, t.password = unescape(t.user), unescape(t.password)
	}
	if strings.HasPrefix(authority, "[") {
		end := strings.IndexByte(authority, ']')
		if end < 0 {
			return nil, &urlError{3, "URL rejected: Bad IPv6 address"}
		}
		t.host = authority[1:end]
		after := authority[end+1:]
		if after != "" {
			if after[0] != ':' {
				return nil, &urlError{3, "URL rejected: Bad IPv6 address"}
			}
			t.port = after[1:]
		}
		if net.ParseIP(strings.SplitN(t.host, "%", 2)[0]) == nil {
			return nil, &urlError{3, "URL rejected: Bad IPv6 address"}
		}
	} else {
		t.host = authority
		if i := strings.LastIndexByte(authority, ':'); i >= 0 {
			t.host, t.port = authority[:i], authority[i+1:]
		}
	}
	if t.host == "" {
		return nil, &urlError{3, "URL rejected: No host present"}
	}
	if strings.ContainsAny(t.host, "%<>\"\\^`{|}") && !strings.HasPrefix(authority, "[") {
		return nil, &urlError{3, "URL rejected: Bad hostname"}
	}
	t.host = strings.ToLower(t.host)
	if t.port != "" {
		n, err := strconv.Atoi(t.port)
		if err != nil || n < 0 || n > 65535 || strings.TrimLeft(t.port, "0123456789") != "" {
			return nil, &urlError{3, "URL rejected: Port number was not a decimal number between 0 and 65535"}
		}
	}
	if i := strings.IndexByte(rest, '?'); i >= 0 {
		t.query, t.hasQuery, rest = rest[i+1:], true, rest[:i]
	}
	t.path = rest
	if t.path == "" {
		t.path = "/"
	}
	if !pathAsIs {
		t.path = removeDots(t.path)
	}
	return t, nil
}

// validScheme reports whether s can be the scheme of a URL.
func validScheme(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z':
		case i > 0 && ('0' <= c && c <= '9' || c == '+' || c == '-' || c == '.'):
		default:
			return false
		}
	}
	return s != ""
}

// unescape decodes the %XX of s, and keeps a % that starts no such code.
func unescape(s string) string {
	if !strings.Contains(s, "%") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) && isHex(s[i+1]) && isHex(s[i+2]) {
			n, _ := strconv.ParseUint(s[i+1:i+3], 16, 8)
			b.WriteByte(byte(n))
			i += 2
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// isHex reports whether c is a hexadecimal digit.
func isHex(c byte) bool {
	return '0' <= c && c <= '9' || 'a' <= c && c <= 'f' || 'A' <= c && c <= 'F'
}

// removeDots removes the segments . and .. of a path, as RFC 3986 says.
func removeDots(p string) string {
	if !strings.Contains(p, ".") {
		return p
	}
	in := strings.Split(p, "/")
	var out []string
	for i, seg := range in {
		last := i == len(in)-1
		switch seg {
		case ".":
			if last {
				out = append(out, "")
			}
		case "..":
			if len(out) > 1 {
				out = out[:len(out)-1]
			}
			if last {
				out = append(out, "")
			}
		default:
			out = append(out, seg)
		}
	}
	r := strings.Join(out, "/")
	if !strings.HasPrefix(r, "/") {
		r = "/" + r
	}
	return r
}

// defaultPort returns the port of the scheme.
func (t *target) defaultPort() string {
	if t.scheme == "https" {
		return "443"
	}
	return "80"
}

// portNum returns the port that the URL names, or the port of its scheme.
func (t *target) portNum() string {
	if t.port != "" {
		return t.port
	}
	return t.defaultPort()
}

// hostText returns the host, in brackets for an address of IPv6.
func (t *target) hostText() string {
	if strings.Contains(t.host, ":") {
		return "[" + t.host + "]"
	}
	return t.host
}

// hostHeader returns the value of the header Host: the host, and the port
// when it is not the port of the scheme.
func (t *target) hostHeader() string {
	if t.port != "" && t.port != t.defaultPort() {
		return t.hostText() + ":" + t.port
	}
	return t.hostText()
}

// address returns the host and the port to connect to.
func (t *target) address() string {
	return net.JoinHostPort(t.host, t.portNum())
}

// requestTarget returns the path and the query, as a request names them.
func (t *target) requestTarget() string {
	if t.hasQuery {
		return t.path + "?" + t.query
	}
	return t.path
}

// public returns the URL without its user and its password, as curl gives
// url_effective, so that they do not go to a log.
func (t *target) public() string {
	u := *t
	u.hasUser = false
	return u.String()
}

// String returns the URL.
func (t *target) String() string {
	s := t.scheme + "://"
	if t.hasUser {
		s += t.user
		if t.hasPass {
			s += ":" + t.password
		}
		s += "@"
	}
	s += t.hostText()
	if t.port != "" {
		s += ":" + t.port
	}
	s += t.requestTarget()
	if t.hasFrag {
		s += "#" + t.frag
	}
	return s
}

// sameOrigin reports whether u has the scheme, the host and the port of t,
// so that the credentials of t can go to u.
func (t *target) sameOrigin(u *target) bool {
	return t.scheme == u.scheme && t.host == u.host && t.portNum() == u.portNum()
}

// resolve returns the URL that the reference ref names, from t, as a
// Location header gives it.
func (t *target) resolve(ref string, pathAsIs bool) (*target, *urlError) {
	ref = strings.TrimSpace(ref)
	if i := strings.Index(ref, "://"); i > 0 && validScheme(ref[:i]) {
		return parseTarget(ref, pathAsIs)
	}
	if strings.HasPrefix(ref, "//") {
		return parseTarget(t.scheme+":"+ref, pathAsIs)
	}
	u := *t
	u.hasFrag, u.frag = false, ""
	if i := strings.IndexByte(ref, '#'); i >= 0 {
		u.frag, u.hasFrag, ref = ref[i+1:], true, ref[:i]
	}
	path, query, hasQuery := strings.Cut(ref, "?")
	switch {
	case path == "":
		if hasQuery {
			u.query, u.hasQuery = query, true
		}
		return &u, nil
	case strings.HasPrefix(path, "/"):
		u.path = path
	default:
		dir := t.path[:strings.LastIndexByte(t.path, '/')+1]
		u.path = dir + path
	}
	u.query, u.hasQuery = query, hasQuery
	if !pathAsIs {
		u.path = removeDots(u.path)
	}
	for i := 0; i < len(u.path); i++ {
		if u.path[i] <= ' ' {
			return nil, &urlError{3, "URL rejected: Malformed input to a URL function"}
		}
	}
	return &u, nil
}

// remoteName returns the name of -O: the last part of the path, or
// curl_response when it is empty.
func (t *target) remoteName() string {
	name := t.path[strings.LastIndexByte(t.path, '/')+1:]
	if name == "" {
		return "curl_response"
	}
	return name
}
