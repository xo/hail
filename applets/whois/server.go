package whois

import (
	"bufio"
	"context"
	"net/netip"
	"strconv"
	"strings"

	"github.com/xo/hail/regex"
)

// The servers that the applet knows by name. Each one has its own reason
// to be here. None of them comes from the table of the reference (D87).
const (
	// hostIANA says which server knows an object.
	hostIANA = "whois.iana.org"
	// hostRIPE, hostAPNIC and hostAFRINIC run the database of RIPE, and
	// take its flags.
	hostRIPE    = "whois.ripe.net"
	hostAPNIC   = "whois.apnic.net"
	hostAFRINIC = "whois.afrinic.net"
	// hostARIN is the default for the name of a network or of a contact,
	// and names a referral in a line ReferralServer.
	hostARIN   = "whois.arin.net"
	hostLACNIC = "whois.lacnic.net"
	// hostVerisign, hostDENIC, hostPunktum and its old name hostDKHM,
	// hostJPNIC and hostJPRS have a syntax of their own for a query, as the
	// manual page of the reference says.
	hostVerisign = "whois.verisign-grs.com"
	hostDENIC    = "whois.denic.de"
	hostPunktum  = "whois.punktum.dk"
	hostDKHM     = "whois.dk-hostmaster.dk"
	hostJPNIC    = "whois.nic.ad.jp"
	hostJPRS     = "whois.jprs.jp"
	// hostNSI takes a handle that starts with "!", as the manual page of
	// the reference says.
	hostNSI = "whois.networksolutions.com"
)

// defaultPort is the port of RFC 3912.
const defaultPort = "43"

// configFile holds expressions and the server for each one.
const configFile = "/etc/whois.conf"

// maxLine is the longest line of whois.conf, and maxLookup the longest
// answer of whois.iana.org that the applet keeps, in bytes.
const (
	maxLine   = 4096
	maxLookup = 64 * 1024
)

// server is a server to ask.
type server struct {
	host string
	port string
	// given is the port as a referral gives it, for the message.
	given string
	// referral is true when an answer from the network names the server.
	referral bool
	// announce is true when a line names the server before its answer.
	announce bool
	// explicit is true when the server gets the object as the user wrote
	// it, without the word "domain".
	explicit bool
	// registry is true for the registry of a domain, whose answer can name
	// the server of a registrar.
	registry bool
	// first is true for whois.iana.org with -I.
	first bool
}

// key names the server for the check for a loop.
func (s server) key() string {
	return s.host + " " + s.port
}

// label returns the name of the server for a message, with the port that a
// referral gives.
func (s server) label() string {
	host := s.host
	if strings.Contains(host, ":") && s.given != "" {
		host = "[" + host + "]"
	}
	if s.given != "" {
		return host + ":" + s.given
	}
	return host
}

// choose returns the server for object. A server with no host means that
// the run ends with the status, after a message.
func (c *client) choose(ctx context.Context, object string) (server, int, error) {
	o := &c.o
	switch {
	case o.host != "":
		// The port of -p belongs to the server of -h only, as in the
		// reference.
		port := o.port
		if port == "" {
			port = defaultPort
		}
		return server{host: serverName(o.host), port: port, explicit: true}, 0, nil
	case o.iana:
		return server{host: hostIANA, port: defaultPort, explicit: true, first: true}, 0, nil
	case len(o.flags) > 0:
		return server{host: hostRIPE, port: defaultPort}, 0, nil
	}
	s, err := c.configured(object)
	if err != nil || s.host != "" {
		return s, 0, err
	}
	kind, term := classify(object)
	switch kind {
	case kindTop:
		// whois.iana.org is itself the registry of the names of the top.
		return server{host: hostIANA, port: defaultPort}, 0, nil
	case kindHandle:
		host := handleServer(object)
		if host == "" {
			host = serverName(c.inv.Env.Get("WHOIS_SERVER"))
		}
		if host == "" {
			host = hostARIN
		}
		return server{host: host, port: defaultPort}, 0, nil
	case kindDomain, kindNumber:
		return c.lookup(ctx, kind, term)
	}
	c.printf(unknownObject)
	return server{}, exitNone, nil
}

// lookup asks whois.iana.org which server knows term. It writes the answer
// when the answer has a record that names no server, such as the record of a
// private network or of a top-level domain with no whois server.
func (c *client) lookup(ctx context.Context, kind int, term string) (server, int, error) {
	iana := server{host: hostIANA, port: defaultPort}
	var text []string
	size := 0
	ans, err := c.ask(ctx, iana, term, func(line string, _ bool) {
		if size += len(line) + 1; size <= maxLookup {
			text = append(text, line)
		}
	})
	if err != nil {
		return server{}, 0, err
	}
	for _, host := range []string{ans.refer, ans.whois} {
		if s, ok := bareServer(host); ok {
			s.registry = kind == kindDomain
			return s, 0, nil
		}
	}
	if !ans.record {
		c.printf(unknownObject)
		return server{}, exitNone, nil
	}
	for _, line := range text {
		c.writeLine(line, true)
	}
	return server{}, exitNone, nil
}

// configured returns the server that whois.conf gives for object, or a
// server with no host. Each line holds an expression of POSIX and a server.
func (c *client) configured(object string) (server, error) {
	f, err := c.inv.Open(configFile)
	if err != nil {
		// A system does not need the file, so a file that the user cannot
		// read is as good as none.
		return server{}, nil
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, maxLine), maxLine)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) == 0 || strings.HasPrefix(fields[0], "#") {
			continue
		}
		if len(fields) != 2 {
			return server{}, &errStatus{exitNetwork, "Cannot parse this line: " + strings.TrimSpace(sc.Text())}
		}
		re, err := regex.Compile(fields[0], regex.Extended|regex.ICase)
		if err != nil {
			return server{}, &errStatus{exitNetwork, "Invalid regular expression '" + fields[0] + "': " + err.Error()}
		}
		match, err := re.Match(object)
		if err != nil {
			return server{}, &errStatus{exitNetwork, "Invalid regular expression '" + fields[0] + "': " + err.Error()}
		}
		if match {
			kind, _ := classify(object)
			return server{host: serverName(fields[1]), port: defaultPort, registry: kind == kindDomain}, nil
		}
	}
	if err := sc.Err(); err != nil {
		return server{}, &errStatus{exitNetwork, configFile + ": " + err.Error()}
	}
	return server{}, nil
}

// serverName returns the name of a server that the user gave in the form
// that the applet compares.
func serverName(s string) string {
	return strings.ToLower(strings.TrimSuffix(s, "."))
}

// The kinds of objects.
const (
	kindUnknown = iota
	// kindTop is a word such as "com", which can be a top-level domain.
	kindTop
	// kindDomain is a domain name with a dot.
	kindDomain
	// kindNumber is an address, a prefix or an AS number.
	kindNumber
	// kindHandle is the name of a network, a contact or another object of
	// a registry of addresses.
	kindHandle
)

// classify returns the kind of object, and what to ask whois.iana.org about
// it. That server gives a domain to the registry of its last label, IPv4 in
// blocks of /8, and IPv6 in blocks that are larger than /32. So it gets only
// this part, and does not learn the whole object.
func classify(object string) (kind int, term string) {
	if n, ok := asNumber(object); ok {
		return kindNumber, "AS" + n
	}
	if a, _, ok := address(object); ok {
		a = a.Unmap()
		bits := 32
		if a.Is4() {
			bits = 8
		}
		p, err := a.Prefix(bits)
		if err != nil {
			return kindUnknown, ""
		}
		return kindNumber, p.Addr().String()
	}
	// A query such as "domain example.com" has a word of the server before
	// the name.
	word, spaced := object, false
	if i := strings.LastIndexByte(object, ' '); i >= 0 {
		word, spaced = object[i+1:], true
		if strings.ContainsRune(object[:i], '.') {
			return kindUnknown, ""
		}
	}
	if i := strings.LastIndexByte(word, '.'); i > 0 {
		if last := word[i+1:]; topLabel(last) && validName(word) {
			return kindDomain, last
		}
		return kindUnknown, ""
	}
	switch {
	case spaced || word == "" || strings.ContainsAny(word, ".@/:") || digits(word):
		return kindUnknown, ""
	case topLabel(word):
		return kindTop, word
	}
	if _, ok := strings.CutPrefix(word, "as"); ok && digits(word[2:]) {
		// The number is too large for an AS.
		return kindUnknown, ""
	}
	return kindHandle, ""
}

// handleServer returns the server of the registry that the form of the
// handle s names, or "". Each registry of addresses ends its handles with
// its own name. RFC 2622 gives the names of sets of the routing registry
// their prefixes, and that registry is a part of the database of RIPE.
func handleServer(s string) string {
	low := strings.ToLower(s)
	if strings.HasPrefix(low, "!") {
		return hostNSI
	}
	for _, r := range []struct{ suffix, host string }{
		{"-ripe", hostRIPE},
		{"-arin", hostARIN},
		{"-ap", hostAPNIC},
		{"-lacnic", hostLACNIC},
		{"-afrinic", hostAFRINIC},
	} {
		if strings.HasSuffix(low, r.suffix) {
			return r.host
		}
	}
	for _, p := range []string{"as-", "rs-", "rtrs-", "fltr-", "prng-", "ripe-"} {
		if strings.HasPrefix(low, p) {
			return hostRIPE
		}
	}
	return ""
}

// asNumber returns the number of the AS that s names, such as "as15169".
func asNumber(s string) (string, bool) {
	if len(s) < 3 || !strings.EqualFold(s[:2], "as") || !digits(s[2:]) {
		return "", false
	}
	n, err := strconv.ParseUint(s[2:], 10, 32)
	if err != nil {
		return "", false
	}
	return strconv.FormatUint(n, 10), true
}

// address returns the address of s, which can be a prefix. The length of a
// prefix is any number, because the server judges it.
func address(s string) (a netip.Addr, prefix, ok bool) {
	host, bits, prefix := strings.Cut(s, "/")
	if prefix && !digits(bits) {
		return a, false, false
	}
	a, err := netip.ParseAddr(host)
	if err != nil || a.Zone() != "" {
		return a, false, false
	}
	return a, prefix, true
}

// digits reports whether s holds only digits, and at least one.
func digits(s string) bool {
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return s != ""
}

// topLabel reports whether s can be a top-level domain: letters only, or a
// name in the form of IDNA.
func topLabel(s string) bool {
	if len(s) < 2 || len(s) > 63 {
		return false
	}
	if rest, ok := strings.CutPrefix(strings.ToLower(s), "xn--"); ok {
		return rest != "" && validName(s)
	}
	for i := range len(s) {
		if c := s[i] | 0x20; c < 'a' || c > 'z' {
			return false
		}
	}
	return true
}

// validName reports whether s has the form of a name of DNS: labels of
// letters, digits, "-" and "_", of which none starts or ends with "-". So a
// name from the network never looks like a flag and holds no control
// character.
func validName(s string) bool {
	if s == "" || len(s) > 253 {
		return false
	}
	for label := range strings.SplitSeq(s, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for i := range len(label) {
			c := label[i]
			switch {
			case c >= '0' && c <= '9', c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c == '-', c == '_':
			default:
				return false
			}
		}
	}
	return true
}

// referralHost returns the host of a referral in lower case. It must be an
// address or a name with a dot. A name of one label can name a host of the
// local network.
func referralHost(s string) (string, bool) {
	s = serverName(s)
	if a, err := netip.ParseAddr(s); err == nil {
		return a.String(), a.Zone() == ""
	}
	return s, validName(s) && strings.Contains(s, ".")
}

// bareServer returns the server of a referral that is only the name of a
// host. Its port is always 43.
func bareServer(s string) (server, bool) {
	host, ok := referralHost(s)
	if !ok {
		return server{}, false
	}
	return server{host: host, port: defaultPort, referral: true}, true
}

// referralServer returns the server of a line ReferralServer of ARIN, such
// as rwhois://rwhois.example.net:4321. Only this form can give a port. The
// port is 43 or is not one of the ports below 1024, which belong to other
// services.
func referralServer(s string) (server, bool) {
	scheme, rest, ok := strings.Cut(s, "://")
	if !ok {
		return bareServer(s)
	}
	if !strings.EqualFold(scheme, "whois") && !strings.EqualFold(scheme, "rwhois") {
		return server{}, false
	}
	rest = strings.TrimSuffix(rest, "/")
	host, port := rest, ""
	switch i := strings.LastIndexByte(rest, ':'); {
	case strings.HasPrefix(rest, "["):
		var after string
		host, after, ok = strings.Cut(rest[1:], "]")
		if !ok || after != "" && after[0] != ':' {
			return server{}, false
		}
		port = strings.TrimPrefix(after, ":")
	case i >= 0 && strings.IndexByte(rest, ':') == i:
		host, port = rest[:i], rest[i+1:]
	}
	r, ok := bareServer(host)
	if !ok || port == "" {
		return r, ok
	}
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil || !digits(port) || n != 43 && n < 1024 {
		return server{}, false
	}
	r.port = strconv.FormatUint(n, 10)
	r.given = r.port
	return r, true
}
