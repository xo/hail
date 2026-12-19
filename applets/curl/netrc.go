package curl

import (
	"net/netip"
	"strings"
)

// netrcLogin returns the login and the password that the text of a
// .netrc file gives for the host host: the entry of its machine, or the
// entry default.
func netrcLogin(text, host string) (login, password string, ok bool) {
	fields := strings.Fields(text)
	var cur string
	inMachine, isDefault := false, false
	var dl, dp string
	var hasDefault bool
	for i := 0; i < len(fields); i++ {
		next := func() string {
			if i+1 < len(fields) {
				i++
				return fields[i]
			}
			return ""
		}
		switch fields[i] {
		case "machine":
			if inMachine && cur == host && login != "" {
				return login, password, true
			}
			cur, inMachine, isDefault = next(), true, false
			login, password = "", ""
		case "default":
			if inMachine && cur == host && login != "" {
				return login, password, true
			}
			inMachine, isDefault, cur = false, true, ""
		case "login":
			v := next()
			switch {
			case isDefault:
				dl = v
				hasDefault = true
			case inMachine:
				login = v
			}
		case "password":
			v := next()
			switch {
			case isDefault:
				dp = v
				hasDefault = true
			case inMachine:
				password = v
			}
		case "macdef":
			// a macro runs to the next empty line, which Fields
			// cannot see, so the rest is left out.
			i = len(fields)
		}
	}
	if inMachine && cur == host && login != "" {
		return login, password, true
	}
	if hasDefault {
		return dl, dp, true
	}
	return "", "", false
}

// noProxy reports whether the list list of --noproxy or NO_PROXY names the
// host host: * names every host, a name names itself and the hosts under
// it, and an address with a length of prefix names a network.
func noProxy(list, host string) bool {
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
