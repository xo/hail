package curl

import (
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

// maxCookieAge is the longest time that curl keeps a cookie, in seconds.
const maxCookieAge = 400 * 24 * 3600

// The bounds of curl on cookies, so that a server cannot fill the memory or
// make a request that another server refuses.
const (
	// maxCookieLine is the longest header Set-Cookie, in bytes.
	maxCookieLine = 5000
	// maxCookieSize is the most bytes of a name and its value.
	maxCookieSize = 4096
	// maxSetCookies is the most cookies that one response sets.
	maxSetCookies = 50
	// maxSentCookies is the most cookies that one request sends.
	maxSentCookies = 150
	// maxCookieHeader is the longest header Cookie, in bytes.
	maxCookieHeader = 8190
)

// cookie is one cookie of the engine of cookies.
type cookie struct {
	name, value string
	// domain is the host or the domain of the cookie, without a dot.
	domain string
	// tail is true for a cookie that a Domain attribute gave, which
	// matches the hosts under domain too.
	tail     bool
	path     string
	secure   bool
	httpOnly bool
	// expires is the time of the end of the cookie in seconds since 1970,
	// or 0 for a cookie of the session.
	expires int64
	// created orders the cookies by the time that they came.
	created int
}

// jar is the engine of cookies of curl: the cookies of -b FILE and of the
// responses, which -c writes at the end.
type jar struct {
	cookies []*cookie
	next    int
}

// add adds c, in place of a cookie of the same name, domain and path. A
// cookie whose time passed removes that cookie. secure reports whether c
// came over a connection that nobody can change. Another connection cannot
// hide a cookie that is only for secure connections.
func (j *jar) add(c *cookie, now time.Time, secure bool) {
	if !secure && !c.secure && slices.ContainsFunc(j.cookies, func(o *cookie) bool { return o.secure && o.name == c.name && overlays(o, c) }) {
		return
	}
	j.next++
	c.created = j.next
	j.cookies = slices.DeleteFunc(j.cookies, func(o *cookie) bool {
		return o.name == c.name && o.domain == c.domain && o.path == c.path && o.tail == c.tail
	})
	if c.expires != 0 && c.expires <= now.Unix() {
		return
	}
	j.cookies = append(j.cookies, c)
}

// overlays reports whether the cookie c goes to a host and a path that the
// cookie o goes to.
func overlays(o, c *cookie) bool {
	if !tailMatch(o.domain, c.domain) && !tailMatch(c.domain, o.domain) {
		return false
	}
	path := o.path
	if len(path) > 1 {
		if i := strings.IndexByte(path[1:], '/'); i >= 0 {
			path = path[:i+1]
		}
	}
	return strings.HasPrefix(c.path, path)
}

// tailMatch reports whether host is domain or a host under it.
func tailMatch(domain, host string) bool {
	return host == domain || strings.HasSuffix(host, "."+domain)
}

// onPublicSuffix reports whether domain, which is host or a domain over it,
// is a public suffix, such as co.uk or github.io, or lies over one. The
// hosts under a public suffix belong to different owners, so a host must not
// set a cookie for all of them. A cookie of a file for a public suffix goes to
// that host only. curl asks libpsl the same question.
func onPublicSuffix(domain, host string) bool {
	if net.ParseIP(domain) != nil {
		return false
	}
	return len(strings.TrimSuffix(domain, ".")) <= len(publicSuffix(strings.TrimSuffix(host, ".")))
}

// load reads a file of cookies: lines in the format of Netscape, or
// Set-Cookie headers.
func (j *jar) load(text string, now time.Time) {
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimRight(line, "\r")
		if rest, ok := cutPrefixFold(line, "Set-Cookie:"); ok {
			if c := parseSetCookie(strings.TrimSpace(rest), nil, now, true); c != nil {
				j.add(c, now, true)
			}
			continue
		}
		httpOnly := false
		if rest, ok := strings.CutPrefix(line, "#HttpOnly_"); ok {
			line, httpOnly = rest, true
		} else if strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Split(line, "\t")
		if len(f) < 6 {
			continue
		}
		if len(f) == 6 {
			f = append(f, "")
		}
		exp, err := strconv.ParseInt(f[4], 10, 64)
		if err != nil {
			continue
		}
		dom := strings.ToLower(strings.TrimPrefix(f[0], "."))
		c := &cookie{
			domain: dom, tail: strings.EqualFold(f[1], "TRUE"),
			path: cookiePath(f[2]), secure: strings.EqualFold(f[3], "TRUE"),
			expires: exp, name: f[5], value: f[6], httpOnly: httpOnly,
		}
		c.tail = c.tail && !onPublicSuffix(c.domain, c.domain)
		if c.name == "" || hasControl(c.name) || hasControl(c.value) || !c.prefixOK() {
			continue
		}
		j.add(c, now, true)
	}
}

// hasControl reports whether s holds a control character, which some servers
// refuse in a request, and which breaks the lines of a file of cookies.
func hasControl(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < ' ' || s[i] == 0x7f {
			return true
		}
	}
	return false
}

// prefixOK reports whether c keeps the promise of its name. A name that
// starts with __Secure- is of a cookie for secure connections only. One
// that starts with __Host- is also for one host and all its paths.
func (c *cookie) prefixOK() bool {
	switch {
	case strings.HasPrefix(c.name, "__Secure-"):
		return c.secure
	case strings.HasPrefix(c.name, "__Host-"):
		return c.secure && c.path == "/" && !c.tail
	}
	return true
}

// cookiePath returns the path of a cookie from the text s, which can have
// quotes and a slash at the end.
func cookiePath(s string) string {
	if rest, ok := strings.CutPrefix(s, `"`); ok {
		s = strings.TrimSuffix(rest, `"`)
	}
	if !strings.HasPrefix(s, "/") {
		return "/"
	}
	if len(s) > 1 {
		s = strings.TrimSuffix(s, "/")
	}
	return s
}

// cutPrefixFold cuts the prefix prefix from s, in upper or lower case.
func cutPrefixFold(s, prefix string) (string, bool) {
	if len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix) {
		return s[len(prefix):], true
	}
	return s, false
}

// parseSetCookie reads the value of a header Set-Cookie of a response for
// the URL t, or of a file of cookies when t is nil. secure reports whether
// the response came over a connection that nobody can change. It returns nil
// for a cookie that the URL cannot set.
func parseSetCookie(v string, t *target, now time.Time, secure bool) *cookie {
	if len(v) > maxCookieLine {
		return nil
	}
	parts := strings.Split(v, ";")
	name, value, ok := strings.Cut(parts[0], "=")
	name, value = strings.Trim(name, " \t"), strings.Trim(value, " \t")
	if !ok || name == "" || len(name)+len(value) > maxCookieSize || hasControl(name) || hasControl(value) {
		return nil
	}
	c := &cookie{name: name, value: value}
	hasMaxAge := false
	limit := now.Unix() + maxCookieAge
	for _, a := range parts[1:] {
		k, val, hasVal := strings.Cut(a, "=")
		k, val = strings.Trim(k, " \t"), strings.Trim(val, " \t")
		if hasControl(k) || hasControl(val) {
			return nil
		}
		switch strings.ToLower(k) {
		case "domain":
			val = strings.ToLower(strings.TrimPrefix(val, "."))
			if val != "" {
				c.domain, c.tail = val, true
			}
		case "path":
			if strings.HasPrefix(strings.TrimPrefix(val, `"`), "/") {
				c.path = cookiePath(val)
			}
		case "secure":
			if !secure {
				return nil
			}
			c.secure = true
		case "httponly":
			c.httpOnly = true
		case "expires":
			if tm, err := http.ParseTime(val); err == nil && !hasMaxAge {
				c.expires = tm.Unix()
				if c.expires == 0 {
					c.expires = 1
				}
			}
		case "max-age":
			if n, ok := parseMaxAge(val); hasVal && ok {
				hasMaxAge = true
				c.expires = 1
				if n > 0 {
					c.expires = now.Unix() + min(n, maxCookieAge+1)
				}
			}
		}
	}
	// curl keeps a cookie for 400 days at most, and rounds the end of a
	// cookie that it shortens to a minute.
	if c.expires > limit {
		c.expires = (limit + 30) / 60 * 60
	}
	if t == nil {
		c.tail = c.tail && !onPublicSuffix(c.domain, c.domain)
		if c.path == "" {
			c.path = "/"
		}
		return c
	}
	switch {
	case !c.tail:
		c.domain = t.host
	case net.ParseIP(t.host) != nil, net.ParseIP(c.domain) != nil, onPublicSuffix(c.domain, t.host):
		// such a domain is good for its own host only
		if c.domain != t.host {
			return nil
		}
		c.tail = false
	case !tailMatch(c.domain, t.host):
		return nil
	}
	if c.path == "" {
		c.path = cookiePath(t.path[:strings.LastIndexByte(t.path, '/')+1])
	}
	if !c.prefixOK() {
		return nil
	}
	return c
}

// parseMaxAge returns the number of seconds of the attribute Max-Age. A
// number that is too large gives the largest one.
func parseMaxAge(s string) (int64, bool) {
	if rest, ok := strings.CutPrefix(s, `"`); ok {
		s = strings.TrimSuffix(rest, `"`)
	}
	digits, negative := strings.CutPrefix(s, "-")
	if digits == "" || strings.Trim(digits, "0123456789") != "" {
		return 0, false
	}
	if negative {
		return 0, true
	}
	n, err := strconv.ParseInt(digits, 10, 64)
	if err != nil {
		n = math.MaxInt64
	}
	return n, true
}

// header returns the value of the header Cookie for the URL t: the
// cookies that match, the longest path first. host is the host that the
// cookies are for, and secure reports whether the request goes over a
// connection that nobody can read. full is true when a cookie did not fit.
func (j *jar) header(t *target, host string, now time.Time, secure bool) (v string, full bool) {
	var match []*cookie
	for _, c := range j.cookies {
		if c.expires != 0 && c.expires <= now.Unix() {
			continue
		}
		if c.secure && !secure {
			continue
		}
		ip := net.ParseIP(host) != nil
		switch {
		case host == c.domain, c.tail && !ip && tailMatch(c.domain, host):
		case c.domain == "" && ip:
			// a file of cookies can hold a header Set-Cookie with no
			// domain. curl sends its cookie to each address.
		default:
			continue
		}
		if !pathMatch(t.path, c.path) {
			continue
		}
		if match = append(match, c); len(match) >= maxSentCookies {
			break
		}
	}
	slices.SortStableFunc(match, func(a, b *cookie) int {
		if len(a.path) != len(b.path) {
			return len(b.path) - len(a.path)
		}
		if len(a.domain) != len(b.domain) {
			return len(b.domain) - len(a.domain)
		}
		if len(a.name) != len(b.name) {
			return len(b.name) - len(a.name)
		}
		return b.created - a.created
	})
	var b strings.Builder
	size := len("Cookie: ")
	for i, c := range match {
		if size+len(c.name)+len(c.value)+1 >= maxCookieHeader {
			return b.String(), true
		}
		if i > 0 {
			b.WriteString("; ")
			size += 2
		}
		b.WriteString(c.name + "=" + c.value)
		size += len(c.name) + len(c.value) + 1
	}
	return b.String(), false
}

// pathMatch reports whether the path of a request p matches the path of a
// cookie cp.
func pathMatch(p, cp string) bool {
	if cp == "/" || p == cp {
		return true
	}
	if !strings.HasPrefix(p, cp) {
		return false
	}
	return strings.HasSuffix(cp, "/") || p[len(cp)] == '/'
}

// write writes the jar in the format of Netscape, as curl writes it, the
// newest cookie first.
func (j *jar) write(w io.Writer, now time.Time) error {
	var b strings.Builder
	b.WriteString("# Netscape HTTP Cookie File\n# https://curl.se/docs/http-cookies.html\n# This file was generated by libcurl! Edit at your own risk.\n\n")
	list := slices.Clone(j.cookies)
	slices.SortStableFunc(list, func(a, b *cookie) int { return b.created - a.created })
	for _, c := range list {
		if c.domain == "" || c.expires != 0 && c.expires <= now.Unix() {
			continue
		}
		if c.httpOnly {
			b.WriteString("#HttpOnly_")
		}
		dom := c.domain
		if c.tail {
			dom = "." + dom
		}
		fmt.Fprintf(&b, "%s\t%s\t%s\t%s\t%d\t%s\t%s\n", dom, upperBool(c.tail), c.path, upperBool(c.secure), c.expires, c.name, c.value)
	}
	_, err := io.WriteString(w, b.String())
	return err
}

// upperBool returns TRUE or FALSE.
func upperBool(v bool) string {
	if v {
		return "TRUE"
	}
	return "FALSE"
}
