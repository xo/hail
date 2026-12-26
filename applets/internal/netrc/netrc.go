// Package netrc reads what the applets that speak HTTP share with curl: the
// logins of a .netrc file, and the list of hosts that use no proxy.
package netrc

import (
	"errors"
	"net/netip"
	"strings"
)

// netrcEntry is one entry of a .netrc file.
type netrcEntry struct {
	match, hasLogin, hasPassword bool
	login, password              string
}

// Login returns the login and the password that the text of a .netrc
// file gives for the host host: those of the first entry of its machine, or
// of the entry default. When user is not "", it takes only an entry of that
// user, or one that has a password and no login.
func Login(text, host, user string) (login, password string, ok bool, err error) {
	z := &netrcLexer{text: withoutComments(text)}
	var e netrcEntry
	found := func() bool {
		switch {
		case !e.match, !e.hasLogin && !e.hasPassword:
			return false
		case user != "" && e.hasLogin:
			return e.login == user && e.hasPassword
		}
		return true
	}
	for {
		tok, quoted, more, err := z.next()
		if err != nil {
			return "", "", false, err
		}
		if quoted {
			continue
		}
		key := strings.ToLower(tok)
		switch key {
		case "":
		case "machine", "default", "macdef":
		case "login", "password", "account":
			v, _, _, err := z.next()
			if err != nil {
				return "", "", false, err
			}
			switch key {
			case "login":
				e.login, e.hasLogin = v, true
			case "password":
				e.password, e.hasPassword = v, true
			}
			continue
		default:
			continue
		}
		// each other word ends the entry before it, and so does the end
		if found() {
			if user != "" {
				e.login = user
			}
			return e.login, e.password, true, nil
		}
		if !more {
			return "", "", false, nil
		}
		e = netrcEntry{match: key == "default"}
		switch key {
		case "machine":
			name, _, _, err := z.next()
			if err != nil {
				return "", "", false, err
			}
			e.match = strings.EqualFold(name, host)
		case "macdef":
			z.skipMacro()
		}
	}
}

// withoutComments returns text without the lines that start with a #.
func withoutComments(text string) string {
	var b strings.Builder
	for line := range strings.Lines(text) {
		if !strings.HasPrefix(strings.TrimLeft(line, " \t"), "#") {
			b.WriteString(line)
		}
	}
	return b.String()
}

// errNetrcSyntax is a quote of a .netrc file that has no end.
var errNetrcSyntax = errors.New("syntax error")

// netrcLexer splits a .netrc file into words.
type netrcLexer struct {
	text string
}

// next returns the next word, and whether it had quotes. more is false at
// the end of the file.
func (z *netrcLexer) next() (word string, quoted, more bool, err error) {
	z.text = strings.TrimLeft(z.text, " \t\r\n")
	if z.text == "" {
		return "", false, false, nil
	}
	if z.text[0] != '"' {
		n := strings.IndexAny(z.text, " \t\r\n")
		if n < 0 {
			n = len(z.text)
		}
		word, z.text = z.text[:n], z.text[n:]
		return word, false, true, nil
	}
	var b strings.Builder
	for i := 1; i < len(z.text); i++ {
		switch c := z.text[i]; {
		case c == '"':
			z.text = z.text[i+1:]
			return b.String(), true, true, nil
		case c == '\\' && i+1 < len(z.text):
			i++
			switch c = z.text[i]; c {
			case 'n':
				c = '\n'
			case 'r':
				c = '\r'
			case 't':
				c = '\t'
			}
			b.WriteByte(c)
		default:
			b.WriteByte(c)
		}
	}
	return "", true, false, errNetrcSyntax
}

// skipMacro skips a macro, which runs to the next empty line.
func (z *netrcLexer) skipMacro() {
	text := strings.ReplaceAll(z.text, "\r", "")
	_, z.text, _ = strings.Cut(text, "\n\n")
}

// NoProxy reports whether the list list of --noproxy or NO_PROXY names the
// host host: * names every host, a name names itself and the hosts under
// it, and an address with a length of prefix names a network.
func NoProxy(list, host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	addr, addrErr := netip.ParseAddr(host)
	for _, e := range strings.Split(list, ",") {
		e = strings.ToLower(strings.TrimSpace(e))
		if e == "" {
			continue
		}
		if e == "*" {
			return true
		}
		if addrErr == nil {
			if p, err := netip.ParsePrefix(e); err == nil {
				if p.Contains(addr) {
					return true
				}
				continue
			}
			if a, err := netip.ParseAddr(strings.Trim(e, "[]")); err == nil && a == addr {
				return true
			}
			continue
		}
		e = strings.TrimSuffix(strings.TrimPrefix(e, "."), ".")
		if host == e || strings.HasSuffix(host, "."+e) {
			return true
		}
	}
	return false
}
