package curl

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

// maxCookieAge is the longest time that curl keeps a cookie, in seconds.
const maxCookieAge = 400 * 24 * 3600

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
// cookie whose time passed removes that cookie.
func (j *jar) add(c *cookie, now time.Time) {
	j.next++
	c.created = j.next
	j.cookies = slices.DeleteFunc(j.cookies, func(o *cookie) bool {
		return o.name == c.name && o.domain == c.domain && o.path == c.path
	})
	if c.expires != 0 && c.expires <= now.Unix() {
		return
	}
	j.cookies = append(j.cookies, c)
}

// load reads a file of cookies: lines in the format of Netscape, or
// Set-Cookie headers.
func (j *jar) load(text string, now time.Time) {
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimRight(line, "\r")
		if rest, ok := cutPrefixFold(line, "Set-Cookie:"); ok {
			// a header names no host. curl takes it for every host.
			if c := parseSetCookie(strings.TrimSpace(rest), nil, now); c != nil {
				j.add(c, now)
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
			path: f[2], secure: strings.EqualFold(f[3], "TRUE"),
			expires: exp, name: f[5], value: f[6], httpOnly: httpOnly,
		}
		j.add(c, now)
	}
}

// cutPrefixFold cuts the prefix prefix from s, in upper or lower case.
func cutPrefixFold(s, prefix string) (string, bool) {
	if len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix) {
		return s[len(prefix):], true
	}
	return s, false
}

// parseSetCookie reads the value of a header Set-Cookie of a response for
// the URL t, or of a file of cookies when t is nil. It returns nil for a
// cookie that the URL cannot set.
func parseSetCookie(v string, t *target, now time.Time) *cookie {
	parts := strings.Split(v, ";")
	name, value, ok := strings.Cut(parts[0], "=")
	name, value = strings.TrimSpace(name), strings.TrimSpace(value)
	if !ok || name == "" {
		return nil
	}
	c := &cookie{name: name, value: value}
	maxAge, hasMaxAge := int64(0), false
	for _, a := range parts[1:] {
		k, val, _ := strings.Cut(a, "=")
		k, val = strings.ToLower(strings.TrimSpace(k)), strings.TrimSpace(val)
		switch k {
		case "domain":
			val = strings.ToLower(strings.TrimPrefix(val, "."))
			if val != "" {
				c.domain, c.tail = val, true
			}
		case "path":
			if strings.HasPrefix(val, "/") {
				c.path = val
			}
		case "secure":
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
			n, err := strconv.ParseInt(val, 10, 64)
			if err == nil {
				maxAge, hasMaxAge = n, true
			}
		}
	}
	if hasMaxAge {
		if maxAge <= 0 {
			c.expires = 1
		} else {
			c.expires = now.Unix() + maxAge
		}
	}
	// curl keeps a cookie for 400 days at most, and rounds the end of a
	// cookie that it shortens to a minute.
	if limit := now.Unix() + maxCookieAge; c.expires > limit {
		c.expires = (limit + 30) / 60 * 60
	}
	if t == nil {
		if c.path == "" {
			c.path = "/"
		}
		return c
	}
	if c.tail {
		if net.ParseIP(t.host) != nil || net.ParseIP(c.domain) != nil {
			if c.domain != t.host {
				return nil
			}
			c.tail = false
		} else if c.domain != t.host && !strings.HasSuffix(t.host, "."+c.domain) || !strings.Contains(c.domain, ".") {
			return nil
		}
	} else {
		c.domain = t.host
	}
	if c.path == "" {
		c.path = "/"
		if i := strings.LastIndexByte(t.path, '/'); i > 0 {
			c.path = t.path[:i]
		}
	}
	if c.secure && t.scheme != "https" {
		return nil
	}
	return c
}

// header returns the value of the header Cookie for the URL t: the
// cookies that match, the longest path first.
func (j *jar) header(t *target, now time.Time) string {
	var match []*cookie
	for _, c := range j.cookies {
		if c.expires != 0 && c.expires <= now.Unix() {
			continue
		}
		if c.secure && t.scheme != "https" {
			continue
		}
		if c.tail {
			if t.host != c.domain && !strings.HasSuffix(t.host, "."+c.domain) {
				continue
			}
		} else if t.host != c.domain {
			continue
		}
		if !pathMatch(t.path, c.path) {
			continue
		}
		match = append(match, c)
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
	var parts []string
	for _, c := range match {
		parts = append(parts, c.name+"="+c.value)
	}
	return strings.Join(parts, "; ")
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
		if c.expires != 0 && c.expires <= now.Unix() {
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
