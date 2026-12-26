//go:build !tinygo && !js && !wasip1

package dig

import (
	"encoding/hex"
	"fmt"
	"math"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/dnsclient"
)

// parse reads the arguments args and returns the lookups that they ask for.
func (d *dig) parse(args []string, inBatch bool) ([]*lookup, error) {
	var list []*lookup
	// cur is the lookup that an option changes. Before the first name it is
	// the lookup that every name starts from.
	cur := &d.def
	if inBatch {
		c := d.def.clone()
		cur = &c
	}
	base := cur
	// bare reports whether a word can be a type or a class. -t and -c end
	// that.
	bare := true
	add := func(name string) *lookup {
		c := base.clone()
		cur = &c
		cur.name = name
		list = append(list, cur)
		return cur
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case strings.HasPrefix(a, "%"):
			i = len(args)
		case strings.HasPrefix(a, "@"):
			if err := d.server(cur, a[1:]); err != nil {
				return nil, err
			}
		case strings.HasPrefix(a, "+"):
			if err := d.plus(cur, a[1:]); err != nil {
				return nil, err
			}
		case strings.HasPrefix(a, "-"):
			next, used := "", false
			if i+1 < len(args) {
				next = args[i+1]
			}
			var err error
			used, err = d.dash(a[1:], next, i+1 < len(args), cur, &bare, add, inBatch)
			if err != nil {
				return nil, err
			}
			if used {
				i++
			}
		default:
			if bare {
				if t, serial, ok := parseType(a); ok {
					if cur.typeSet {
						d.note(";; Warning, extra type option")
					}
					d.setType(cur, t, serial)
					continue
				}
				if c, ok := dnsclient.ParseClass(a); ok {
					if cur.classSet {
						d.note(";; Warning, extra class option")
					}
					cur.class, cur.classSet = c, true
					continue
				}
			}
			add(a)
		}
	}
	if len(list) == 0 && (inBatch || d.batch == "") {
		add(".")
		cur.typ, cur.typeSet = dnsclient.TypeNS, true
	}
	if len(list) > 0 {
		list[0].greeting = d.greeting(args, list[0])
	}
	return list, nil
}

// note writes a warning about the command line to the standard error.
func (d *dig) note(s string) {
	_, _ = fmt.Fprintln(d.inv.Stderr, s)
}

// greeting returns the line about the command line, which comes before the
// first answer.
func (d *dig) greeting(args []string, l *lookup) string {
	var s strings.Builder
	first := !d.greeted
	d.greeted = true
	if first {
		s.WriteByte('\n')
	}
	fmt.Fprintf(&s, "; <<>> %s <<>> %s\n", applet.Known("dig").Line, strings.Join(args, " "))
	if !first {
		return s.String()
	}
	if n := l.resolved; n > 0 {
		plural := "s"
		if n == 1 {
			plural = ""
		}
		fmt.Fprintf(&s, "; (%d server%s found)\n", n, plural)
	}
	s.WriteString(";; global options:")
	if d.short {
		s.WriteString(" +short")
	}
	if d.cmd {
		s.WriteString(" +cmd")
	}
	s.WriteByte('\n')
	return s.String()
}

// parseType returns the type of the word s, which can be "ixfr=SERIAL".
func parseType(s string) (typ uint16, serial uint32, ok bool) {
	if len(s) > 5 && strings.EqualFold(s[:5], "ixfr=") {
		v, err := strconv.ParseUint(s[5:], 10, 32)
		return dnsclient.TypeIXFR, uint32(v), err == nil
	}
	t, ok := dnsclient.BIND.ParseType(s)
	return t, 0, ok && t != dnsclient.TypeIXFR
}

// setType makes l ask for the type t. A transfer shows no question and no
// comments, unless the command line asked for them before.
func (d *dig) setType(l *lookup, t uint16, serial uint32) {
	l.typ, l.typeSet, l.serial = t, true, serial
	if t == dnsclient.TypeIXFR || t == dnsclient.TypeAXFR {
		l.question, l.comments = d.question, d.comments
	}
	if t == dnsclient.TypeIXFR && !l.tcpSet {
		l.tcp = true
	}
}

// server gives the server s to l. The first server before every name holds for
// all the names, and dig does not ask another one then.
func (d *dig) server(l *lookup, s string) error {
	addrs, err := d.resolve(s)
	if err != nil {
		return fatalf(statusUsage, "couldn't get address for '%s': %s", s, err)
	}
	if len(l.servers) > 0 {
		return nil
	}
	l.resolved = len(addrs)
	for _, a := range addrs {
		l.servers = append(l.servers, server{a, s})
	}
	return nil
}

// invalid returns the error of an option that dig does not have.
func invalid(option string) error {
	return &fatal{status: statusUsage, text: "Invalid option: " + option, usage: true}
}

// dash acts on the option of the letters s. next is the argument after it.
// used reports whether dash took it.
func (d *dig) dash(s, next string, more bool, cur *lookup, bare *bool, add func(string) *lookup, inBatch bool) (used bool, err error) {
	if s == "" {
		return false, invalid("-")
	}
	for ; s != ""; s = s[1:] {
		switch s[0] {
		case '4', '6':
			n := int(s[0] - '0')
			if d.family != 0 && d.family != n {
				return false, fatalf(statusUsage, "only one of -4 and -6 allowed")
			}
			d.family = n
		case 'h':
			if len(s) > 1 {
				continue
			}
			writeHelp(d.out)
			return false, errDone
		case 'i':
			return false, fatalf(statusUsage, "-i removed")
		case 'm', 'r':
		case 'u':
			cur.usec = true
		case 'v':
			d.writeVersion(d.out)
			return false, errDone
		case 'b', 'c', 'f', 'k', 'p', 'q', 't', 'x', 'y':
			v := s[1:]
			if v == "" {
				if !more {
					return false, invalid("-" + s)
				}
				v, used = next, true
			}
			return used, d.dashValue(s[0], v, cur, bare, add, inBatch)
		default:
			return false, invalid("-" + s)
		}
	}
	return false, nil
}

// dashValue acts on the option of the letter c with the value v.
func (d *dig) dashValue(c byte, v string, cur *lookup, bare *bool, add func(string) *lookup, inBatch bool) error {
	switch c {
	case 'b':
		host, port, hasPort := strings.Cut(v, "#")
		a, err := netip.ParseAddr(host)
		if err != nil {
			return fatalf(statusUsage, "invalid address %s", host)
		}
		n := 0
		if hasPort {
			if n, err = parsePort(port); err != nil {
				return err
			}
		}
		d.source = netip.AddrPortFrom(a, uint16(n))
	case 'c':
		*bare = false
		k, ok := dnsclient.ParseClass(v)
		if !ok {
			d.note(";; Warning, ignoring invalid class " + v)
			return nil
		}
		cur.class, cur.classSet = k, true
	case 'f':
		if !inBatch {
			d.batch = v
		}
	case 'k', 'y':
		return fatalf(statusUsage, "the option -%c is not supported by this dig, which has no TSIG", c)
	case 'p':
		n, err := parsePort(v)
		if err != nil {
			return err
		}
		d.port = n
	case 'q':
		add(v)
	case 't':
		*bare = false
		t, serial, ok := parseType(v)
		if !ok {
			d.note(";; Warning, ignoring invalid type " + v)
			return nil
		}
		if cur.typeSet {
			d.note(";; Warning, extra type option")
		}
		d.setType(cur, t, serial)
	case 'x':
		name, err := reverse(v)
		if err != nil {
			return err
		}
		if l := add(name); !l.typeSet {
			l.typ = dnsclient.TypePTR
		}
	}
	return nil
}

// parsePort returns the port s.
func parsePort(s string) (int, error) {
	n, err := number(s, "port number", math.MaxUint16)
	if err != nil {
		err.(*fatal).status = statusUsage
		return 0, err
	}
	return n, nil
}

// number returns the number s, which is at most limit. what names it in the
// message.
func number(s, what string, limit uint64) (int, error) {
	v, err := strconv.ParseUint(s, 0, 32)
	reason := ""
	switch {
	case s == "" || s[0] < '0' || s[0] > '9' || err != nil && !strings.HasSuffix(err.Error(), "out of range"):
		reason = "not a valid number"
	case err != nil || v > limit:
		reason = "out of range"
	default:
		return int(v), nil
	}
	return 0, &fatal{status: statusFatal, plain: true,
		first: fmt.Sprintf("invalid %s '%s': %s", what, s, reason), text: "dig: Couldn't parse " + what}
}

// reverse returns the name that holds the PTR of the address s. dig turns
// around the parts of any other text.
func reverse(s string) (string, error) {
	if strings.Contains(s, ":") {
		a, err := netip.ParseAddr(s)
		if err != nil || a.Zone() != "" {
			return "", &fatal{status: statusUsage, plain: true, text: "Invalid IP address " + s}
		}
		b := a.As16()
		var n strings.Builder
		for i := range b {
			c := b[len(b)-1-i]
			fmt.Fprintf(&n, "%x.%x.", c&0xf, c>>4)
		}
		return n.String() + "ip6.arpa.", nil
	}
	parts := strings.Split(strings.TrimSuffix(s, "."), ".")
	var n strings.Builder
	for i := range parts {
		n.WriteString(parts[len(parts)-1-i] + ".")
	}
	return n.String() + "in-addr.arpa.", nil
}

// form says how an option that starts with "+" can look.
type form uint8

const (
	formBare form = 1 << iota // +option
	formValue
	formNo  // +nooption
	formAll = formBare | formValue | formNo
)

// plusOption is an option that starts with "+". set acts on it. v is its
// value, and has reports whether it has one.
type plusOption struct {
	name string
	form form
	set  func(d *dig, l *lookup, on bool, v string, has bool) error
}

// flag returns an option that sets the field of the lookup that at returns.
func flag(name string, at func(*lookup) *bool) plusOption {
	return plusOption{name, formAll, func(_ *dig, l *lookup, on bool, _ string, _ bool) error {
		*at(l) = on
		return nil
	}}
}

// edns returns an option that sets a field and turns EDNS on.
func edns(name string, at func(*lookup) *bool) plusOption {
	return plusOption{name, formAll, func(_ *dig, l *lookup, on bool, _ string, _ bool) error {
		*at(l) = on
		l.wantEDNS(on)
		return nil
	}}
}

// refuse returns an option that this dig does not have.
func refuse(name string, f form, why string) plusOption {
	return plusOption{name, f, func(_ *dig, _ *lookup, on bool, _ string, _ bool) error {
		if !on {
			return nil
		}
		return fatalf(statusUsage, "%s", why)
	}}
}

// removed returns an option that dig had.
func removed(name string) plusOption {
	return refuse(name, formAll, "+"+name+" option no longer supported")
}

// http returns an option for the transport t. get says which method the name
// asks for: 0 for none, 1 for GET and 2 for POST.
func http(name string, t dnsclient.Transport, get int) plusOption {
	return plusOption{name, formAll, func(d *dig, l *lookup, on bool, v string, has bool) error {
		l.http, l.httpVia = on, t
		l.get = get == 1
		l.path = "/dns-query"
		if has {
			if !strings.HasPrefix(v, "/") {
				d.note(fmt.Sprintf(";; The given HTTP path \"%s\" is not a valid absolute path", dnsclient.Printable(v)))
				return invalid("+" + name)
			}
			if strings.ContainsFunc(v, func(r rune) bool { return r <= ' ' || r > '~' }) {
				return fatalf(statusUsage, "the path '%s' is not right", dnsclient.Printable(v))
			}
			l.path = v
		}
		return nil
	}}
}

// plusShort holds the short names that BIND gives to an option although more
// than one option starts with them.
var plusShort = map[string]string{
	"aa": "aaflag", "ad": "adflag", "co": "coflag", "do": "dnssec",
	"i": "ignore", "ttl": "ttlid",
}

// plusOptions returns the options that start with "+". It is a function, so
// that a shell that never runs dig builds no table.
func plusOptions() []plusOption {
	return []plusOption{
		flag("aaflag", func(l *lookup) *bool { return &l.aa }),
		flag("aaonly", func(l *lookup) *bool { return &l.aa }),
		flag("additional", func(l *lookup) *bool { return &l.additional }),
		flag("adflag", func(l *lookup) *bool { return &l.ad }),
		{"all", formAll, func(d *dig, l *lookup, on bool, _ string, _ bool) error {
			l.question, l.answer, l.authority, l.additional = on, on, on, on
			l.comments, l.stats, d.cmd = on, on, on
			return nil
		}},
		flag("answer", func(l *lookup) *bool { return &l.answer }),
		flag("authority", func(l *lookup) *bool { return &l.authority }),
		flag("badcookie", func(l *lookup) *bool { return &l.badCookie }),
		flag("besteffort", func(l *lookup) *bool { return &l.bestEffort }),
		{"bufsize", formBare | formValue, func(_ *dig, l *lookup, _ bool, v string, has bool) error {
			n := defaultSize
			if has {
				var err error
				if n, err = number(v, "buffer size", math.MaxUint16); err != nil {
					return err
				}
			}
			l.size = n
			l.wantEDNS(true)
			return nil
		}},
		flag("cdflag", func(l *lookup) *bool { return &l.cd }),
		{"class", formAll, func(_ *dig, l *lookup, on bool, _ string, _ bool) error {
			l.noClass = !on
			return nil
		}},
		{"cmd", formAll, func(d *dig, _ *lookup, on bool, _ string, _ bool) error {
			d.cmd = on
			return nil
		}},
		edns("coflag", func(l *lookup) *bool { return &l.compact }),
		{"comments", formAll, func(d *dig, l *lookup, on bool, _ string, _ bool) error {
			l.comments, d.comments = on, on
			return nil
		}},
		{"cookie", formAll, func(_ *dig, l *lookup, on bool, v string, has bool) error {
			l.cookie, l.cookieData = on, nil
			l.wantEDNS(on)
			if on && has {
				b, err := unhex(v)
				if err != nil {
					return err
				}
				l.cookieData = b
			}
			return nil
		}},
		{"crypto", formAll, func(_ *dig, l *lookup, on bool, _ string, _ bool) error {
			l.noCrypto = !on
			return nil
		}},
		{"defname", formAll, func(d *dig, l *lookup, on bool, _ string, _ bool) error {
			d.note(";; +[no]defname option is deprecated; use +[no]search")
			l.search = on
			return nil
		}},
		{"dns64prefix", formAll, func(d *dig, l *lookup, on bool, _ string, _ bool) error {
			l.dns64 = on
			return nil
		}},
		edns("dnssec", func(l *lookup) *bool { return &l.dnssec }),
		{"domain", formValue, func(d *dig, l *lookup, _ bool, v string, _ bool) error {
			d.domain = v
			return nil
		}},
		{"edns", formAll, func(_ *dig, l *lookup, on bool, v string, has bool) error {
			l.edns = -1
			if !on {
				return nil
			}
			l.edns = 0
			if has {
				n, err := number(v, "edns", 255)
				if err != nil {
					return err
				}
				l.edns = n
			}
			return nil
		}},
		{"ednsflags", formAll, func(_ *dig, l *lookup, on bool, v string, has bool) error {
			l.ednsFlags = 0
			if !on || !has {
				return nil
			}
			n, err := number(v, "ednsflags", math.MaxUint16)
			if err != nil {
				return err
			}
			l.ednsFlags = uint16(n)
			l.wantEDNS(true)
			return nil
		}},
		flag("ednsnegotiation", func(l *lookup) *bool { return &l.ednsNeg }),
		{"ednsopt", formAll, func(_ *dig, l *lookup, on bool, v string, has bool) error {
			if !on {
				l.options = nil
				return nil
			}
			if !has {
				return fatalf(statusUsage, "ednsopt no code point specified")
			}
			o, err := parseOption(v)
			if err != nil {
				return err
			}
			l.options = append(l.options, o)
			l.wantEDNS(true)
			return nil
		}},
		flag("expandaaaa", func(l *lookup) *bool { return &l.expandAAAA }),
		edns("expire", func(l *lookup) *bool { return &l.expire }),
		flag("fail", func(l *lookup) *bool { return &l.fail }),
		flag("header-only", func(l *lookup) *bool { return &l.headerOnly }),
		http("https", dnsclient.HTTPS, 0),
		http("https-get", dnsclient.HTTPS, 1),
		http("https-post", dnsclient.HTTPS, 2),
		http("http-plain", dnsclient.HTTP, 0),
		http("http-plain-get", dnsclient.HTTP, 1),
		http("http-plain-post", dnsclient.HTTP, 2),
		flag("identify", func(l *lookup) *bool { return &l.identify }),
		flag("idn", func(l *lookup) *bool { return &l.idn }),
		flag("idnin", func(l *lookup) *bool { return &l.idn }),
		{"idnout", formAll, func(*dig, *lookup, bool, string, bool) error { return nil }},
		flag("ignore", func(l *lookup) *bool { return &l.ignore }),
		edns("keepalive", func(l *lookup) *bool { return &l.keepAlive }),
		{"keepopen", formAll, func(d *dig, _ *lookup, on bool, _ string, _ bool) error {
			d.keepOpen = on
			return nil
		}},
		{"mapped", formAll, func(*dig, *lookup, bool, string, bool) error { return nil }},
		flag("multiline", func(l *lookup) *bool { return &l.multiline }),
		{"ndots", formValue, func(d *dig, _ *lookup, _ bool, v string, _ bool) (err error) {
			d.ndots, err = number(v, "ndots", math.MaxUint16)
			return err
		}},
		edns("nsid", func(l *lookup) *bool { return &l.nsid }),
		{"nssearch", formAll, func(d *dig, l *lookup, on bool, _ string, _ bool) error {
			l.nsSearch = on
			if on {
				d.short = true
				l.quiet()
				l.identify = true
			}
			return nil
		}},
		flag("onesoa", func(l *lookup) *bool { return &l.oneSOA }),
		{"opcode", formValue | formNo, func(_ *dig, l *lookup, on bool, v string, _ bool) error {
			l.opcode = 0
			if !on {
				return nil
			}
			if op, ok := dnsclient.ParseOpcode(v); ok {
				l.opcode = op
				return nil
			}
			n, err := number(v, "opcode", 15)
			l.opcode = n
			return err
		}},
		{"padding", formValue, func(_ *dig, l *lookup, _ bool, v string, _ bool) (err error) {
			l.padding, err = number(v, "padding", 512)
			l.wantEDNS(true)
			return err
		}},
		refuse("proxy", formAll, "the option +proxy is not supported by this dig"),
		refuse("proxy-plain", formAll, "the option +proxy-plain is not supported by this dig"),
		{"qid", formValue | formNo, func(_ *dig, l *lookup, on bool, v string, _ bool) error {
			l.idSet = on
			if !on {
				return nil
			}
			n, err := number(v, "qid", math.MaxUint16)
			l.id = uint16(n)
			return err
		}},
		flag("qr", func(l *lookup) *bool { return &l.qr }),
		{"question", formAll, func(d *dig, l *lookup, on bool, _ string, _ bool) error {
			l.question, d.question = on, on
			return nil
		}},
		flag("raflag", func(l *lookup) *bool { return &l.ra }),
		flag("rdflag", func(l *lookup) *bool { return &l.recurse }),
		flag("recurse", func(l *lookup) *bool { return &l.recurse }),
		{"retry", formValue, func(_ *dig, l *lookup, _ bool, v string, _ bool) error {
			n, err := number(v, "retries", math.MaxUint32-1)
			l.tries = n + 1
			return err
		}},
		{"rrcomments", formAll, func(_ *dig, l *lookup, on bool, _ string, _ bool) error {
			l.rrcomments = -1
			if on {
				l.rrcomments = 1
			}
			return nil
		}},
		flag("search", func(l *lookup) *bool { return &l.search }),
		{"short", formAll, func(d *dig, l *lookup, on bool, _ string, _ bool) error {
			d.short = on
			if on {
				d.cmd = false
				l.quiet()
			}
			return nil
		}},
		flag("showbadcookie", func(l *lookup) *bool { return &l.showBadCookie }),
		flag("showbadvers", func(l *lookup) *bool { return &l.showBadVers }),
		{"showsearch", formAll, func(_ *dig, l *lookup, on bool, _ string, _ bool) error {
			l.showSearch, l.search = on, on
			return nil
		}},
		removed("sigchase"),
		{"split", formAll, func(d *dig, _ *lookup, on bool, v string, has bool) error {
			d.split = 0
			if !on {
				return nil
			}
			if !has {
				d.split = -1
				return nil
			}
			n, err := number(v, "split", 1023)
			if err != nil {
				return err
			}
			if n%4 != 0 {
				n = (n + 3) / 4 * 4
				d.note(fmt.Sprintf(";; Warning, split must be a multiple of 4; adjusting to %d", n))
			}
			d.split = n
			return nil
		}},
		flag("stats", func(l *lookup) *bool { return &l.stats }),
		{"subnet", formValue | formNo, func(_ *dig, l *lookup, on bool, v string, _ bool) error {
			l.subnet = nil
			if !on {
				return nil
			}
			b, err := parseSubnet(v)
			l.subnet = b
			l.wantEDNS(true)
			return err
		}},
		flag("tcflag", func(l *lookup) *bool { return &l.tc }),
		{"tcp", formAll, setTCP},
		{"timeout", formValue, func(d *dig, _ *lookup, _ bool, v string, _ bool) error {
			n, err := number(v, "timeout", math.MaxUint16)
			d.timeout = time.Duration(max(n, 1)) * time.Second
			return err
		}},
		flag("tls", func(l *lookup) *bool { return &l.tls }),
		{"tls-ca", formAll, func(d *dig, l *lookup, on bool, v string, has bool) error {
			l.verify, l.roots = on, nil
			if on && has {
				b, err := d.readFile(v)
				if err != nil {
					return fatalf(statusUsage, "%s: %s", v, applet.ErrorText(err))
				}
				l.roots = b
			}
			return nil
		}},
		refuse("tls-certfile", formValue|formNo, "the option +tls-certfile is not supported by this dig"),
		{"tls-hostname", formValue | formNo, func(d *dig, l *lookup, on bool, v string, _ bool) error {
			l.hostname = ""
			if on && v == "" {
				d.note(";; TLS hostname is not specified")
				return invalid("+tls-hostname")
			}
			if on {
				l.verify, l.hostname = true, v
			}
			return nil
		}},
		refuse("tls-keyfile", formValue|formNo, "the option +tls-keyfile is not supported by this dig"),
		removed("topdown"),
		{"trace", formAll, func(d *dig, l *lookup, on bool, _ string, _ bool) error {
			l.trace = on
			if on {
				l.quiet()
				l.authority, l.identify, l.dnssec = true, true, true
				l.wantEDNS(true)
			}
			return nil
		}},
		{"tries", formValue, func(_ *dig, l *lookup, _ bool, v string, _ bool) error {
			n, err := number(v, "tries", math.MaxUint32)
			l.tries = max(n, 1)
			return err
		}},
		removed("trusted-key"),
		{"ttlid", formAll, func(_ *dig, l *lookup, on bool, _ string, _ bool) error {
			l.noTTL = !on
			return nil
		}},
		{"ttlunits", formAll, func(_ *dig, l *lookup, on bool, _ string, _ bool) error {
			l.ttlUnits, l.noTTL = on, false
			return nil
		}},
		flag("unknownformat", func(l *lookup) *bool { return &l.unknown }),
		{"vc", formAll, setTCP},
		{"yaml", formAll, func(d *dig, l *lookup, on bool, _ string, _ bool) error {
			d.yaml = on
			if on {
				d.cmd = false
				l.stats = false
				l.rrcomments = -1
			}
			return nil
		}},
		flag("zflag", func(l *lookup) *bool { return &l.z }),
	}
}

// setTCP acts on +tcp and +vc.
func setTCP(_ *dig, l *lookup, on bool, _ string, _ bool) error {
	l.tcp, l.tcpSet = on, true
	return nil
}

// plus acts on the option s, which came after a "+".
func (d *dig) plus(l *lookup, s string) error {
	name, v, has := strings.Cut(s, "=")
	if name == "" {
		d.printf(";; Invalid option %s\n", s)
		return nil
	}
	name = strings.ToLower(name)
	name, no := strings.CutPrefix(name, "no")
	if name == "" {
		return invalid("+" + s)
	}
	if long, ok := plusShort[name]; ok {
		name = long
	}
	var found *plusOption
	n := 0
	table := plusOptions()
	for i := range table {
		o := &table[i]
		if o.name == name {
			found, n = o, 1
			break
		}
		if strings.HasPrefix(o.name, name) {
			found = o
			n++
		}
	}
	want := formBare
	switch {
	case no:
		want = formNo
	case has:
		want = formValue
	}
	if n != 1 || found.form&want == 0 {
		s, _, _ = strings.Cut(s, "=")
		return invalid("+" + s)
	}
	return found.set(d, l, !no, v, has)
}

// unhex returns the bytes of the hexadecimal text s.
func unhex(s string) ([]byte, error) {
	b, err := hex.DecodeString(s)
	if err != nil {
		return nil, fatalf(statusUsage, "isc_hex_decodestring: bad hex encoding")
	}
	return b, nil
}

// optionCodes holds the names that +ednsopt takes for a code.
var optionCodes = map[string]uint16{
	"llq": 1, "ul": 2, "update-lease": 2, "nsid": 3, "dau": 5, "dhu": 6,
	"n3u": 7, "ecs": 8, "expire": 9, "cookie": 10, "keepalive": 11,
	"padding": 12, "chain": 13, "key-tag": 14, "ede": 15, "client-tag": 16,
	"server-tag": 17, "report-channel": 18, "rc": 18, "zoneversion": 19,
}

// parseOption returns the option of EDNS of the text s, "CODE" or "CODE:HEX".
func parseOption(s string) (dnsclient.Option, error) {
	name, data, _ := strings.Cut(s, ":")
	code, ok := optionCodes[strings.ToLower(name)]
	if !ok {
		n, err := number(name, "ednsopt", math.MaxUint16)
		if err != nil {
			f := err.(*fatal)
			f.status = statusUsage
			f.text = "dig: bad edns code point: " + name
			return dnsclient.Option{}, f
		}
		code = uint16(n)
	}
	b, err := unhex(data)
	return dnsclient.Option{Code: code, Data: b}, err
}

// parseSubnet returns the option CLIENT-SUBNET of the text s, such as
// "192.0.2.0/24", from RFC 7871.
func parseSubnet(s string) ([]byte, error) {
	bad := fatalf(statusUsage, "invalid address '%s'", s)
	host, bits, hasBits := strings.Cut(s, "/")
	if host == "0" {
		host = "0.0.0.0"
	}
	for i := strings.Count(host, "."); !strings.Contains(host, ":") && i < 3; i++ {
		host += ".0"
	}
	a, err := netip.ParseAddr(host)
	if err != nil || a.Zone() != "" {
		return nil, bad
	}
	n := a.BitLen()
	if hasBits {
		v, err := number(bits, "prefix length", 128)
		if err != nil {
			return nil, err
		}
		n = min(n, v)
	}
	if s == "0" {
		n = 0
	}
	p, err := a.Prefix(n)
	if err != nil {
		return nil, bad
	}
	family := byte(1)
	if a.Is6() {
		family = 2
	}
	return append([]byte{0, family, byte(n), 0}, p.Addr().AsSlice()[:(n+7)/8]...), nil
}
