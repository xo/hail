package sshconf

import (
	"net"
	"strconv"
	"strings"
)

// Endpoint is one end of a forwarding: a host and a port, or the path of a
// socket of Unix.
type Endpoint struct {
	Host string
	Port int
	// Path is the path of a socket of Unix, or "".
	Path string
}

// Network returns the network of the endpoint, "tcp" or "unix".
func (e Endpoint) Network() string {
	if e.Path != "" {
		return "unix"
	}
	return "tcp"
}

// Address returns the address of the endpoint for its network.
func (e Endpoint) Address() string {
	if e.Path != "" {
		return e.Path
	}
	return net.JoinHostPort(e.Host, strconv.Itoa(e.Port))
}

// String returns the endpoint as a message of OpenSSH names it.
func (e Endpoint) String() string {
	if e.Path != "" {
		return e.Path
	}
	return e.Host + ":" + strconv.Itoa(e.Port)
}

// Forward is the specification of a forwarding, as -L, -R and -D take it.
type Forward struct {
	// Listen is the end that listens. Its Host is "" when the
	// specification names none, and "*" for every address.
	Listen Endpoint
	// HasBind is true when the specification names an address to listen
	// on, which can be empty, as in ":8080:host:80".
	HasBind bool
	// Connect is the end to connect to. It is empty when Dynamic is true.
	Connect Endpoint
	// Dynamic is true for a forwarding whose clients name the end to
	// connect to, through SOCKS.
	Dynamic bool
}

// ParsePort returns the port that s gives, from 1 to 65535.
func ParsePort(s string) (int, bool) {
	n, err := strconv.ParseUint(s, 10, 16)
	if err != nil || n == 0 {
		return 0, false
	}
	return int(n), true
}

// splitFields splits s at each ':' and '/' outside brackets, as hpdelim of
// OpenSSH does. A field in brackets loses them. A field that starts with
// '/' is a path up to the next ':'.
func splitFields(s string) ([]field, bool) {
	var fields []field
	for {
		var f field
		switch {
		case strings.HasPrefix(s, "["):
			i := strings.IndexByte(s, ']')
			if i < 0 {
				return nil, false
			}
			f.text, s = s[1:i], s[i+1:]
			if s != "" && s[0] != ':' && s[0] != '/' {
				return nil, false
			}
		case strings.HasPrefix(s, "/"):
			f.path = true
			i := strings.IndexByte(s, ':')
			if i < 0 {
				i = len(s)
			}
			f.text, s = strings.ReplaceAll(s[:i], `\`, ""), s[i:]
		default:
			i := strings.IndexAny(s, ":/")
			if i < 0 {
				i = len(s)
			}
			f.text, s = s[:i], s[i:]
		}
		fields = append(fields, f)
		if s == "" {
			return fields, true
		}
		s = s[1:]
		if len(fields) > 4 {
			return nil, false
		}
	}
}

// field is one part of the specification of a forwarding.
type field struct {
	text string
	path bool
}

// ParseForward reads the specification s: "[bind:]port:host:hostport", with
// a path of a socket of Unix in place of either end. With dynamic, s is
// "[bind:]port". With remote, the port to listen on can be 0, and s can
// also be "[bind:]port", for a dynamic forwarding.
func ParseForward(s string, dynamic, remote bool) (Forward, bool) {
	fields, ok := splitFields(strings.TrimSpace(s))
	if !ok {
		return Forward{}, false
	}
	var fw Forward
	paths := 0
	for _, f := range fields {
		if f.path {
			paths++
		}
	}
	setListen := func(fs []field) bool {
		switch {
		case len(fs) == 1 && fs[0].path:
			fw.Listen.Path = fs[0].text
			return true
		case len(fs) == 2 && !fs[0].path:
			fw.Listen.Host, fw.HasBind = fs[0].text, true
			fs = fs[1:]
		case len(fs) != 1:
			return false
		}
		if fs[0].path {
			return false
		}
		if remote && fs[0].text == "0" {
			return true
		}
		fw.Listen.Port, ok = ParsePort(fs[0].text)
		return ok
	}
	setConnect := func(fs []field) bool {
		if len(fs) == 1 && fs[0].path {
			fw.Connect.Path = fs[0].text
			return true
		}
		if len(fs) != 2 || fs[0].path || fs[1].path || fs[0].text == "" {
			return false
		}
		fw.Connect.Host = fs[0].text
		fw.Connect.Port, ok = ParsePort(fs[1].text)
		return ok
	}
	// The calls that fill fw come before the return statement. Go does not
	// say whether "return fw, f()" reads fw before the call, and TinyGo
	// does.
	n := len(fields)
	switch {
	case dynamic || remote && n <= 2 && paths == 0:
		fw.Dynamic = true
		ok = setListen(fields)
	case n >= 2 && fields[n-1].path:
		ok = setListen(fields[:n-1]) && setConnect(fields[n-1:])
	case n >= 3:
		ok = setListen(fields[:n-2]) && setConnect(fields[n-2:])
	default:
		ok = false
	}
	return fw, ok
}

// ParseHostPort reads "host:port", with an IPv6 address in brackets, as -W
// and PermitOpen take it. star allows '*' for the port, which gives 0.
func ParseHostPort(s string, star bool) (Endpoint, bool) {
	fields, ok := splitFields(s)
	if !ok || len(fields) != 2 || fields[0].path || fields[1].path || fields[0].text == "" {
		return Endpoint{}, false
	}
	e := Endpoint{Host: fields[0].text}
	if star && fields[1].text == "*" {
		return e, true
	}
	e.Port, ok = ParsePort(fields[1].text)
	return e, ok
}
