package ss

import (
	"fmt"
	"math"
	"net/netip"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/sockets"
)

// expression is a filter of sockets.
type expression interface {
	match(x *applet.Socket) bool
}

// The expressions that join others.
type (
	andExpr struct{ a, b expression }
	orExpr  struct{ a, b expression }
	notExpr struct{ a expression }
)

func (e andExpr) match(x *applet.Socket) bool { return e.a.match(x) && e.b.match(x) }
func (e orExpr) match(x *applet.Socket) bool  { return e.a.match(x) || e.b.match(x) }
func (e notExpr) match(x *applet.Socket) bool { return !e.a.match(x) }

// test is an expression that a function computes.
type test func(x *applet.Socket) bool

func (t test) match(x *applet.Socket) bool { return t(x) }

// maxFilterDepth bounds the parentheses and the words not of a filter.
const maxFilterDepth = 256

// operators are the words for a comparison, and the operation of each.
var operators = map[string]string{
	"=": "=", "==": "=", "eq": "=", "!=": "!=", "ne": "!=", "neq": "!=", ">": ">", "gt": ">", "<": "<", "lt": "<",
	">=": ">=", "ge": ">=", "geq": ">=", "<=": "<=", "le": "<=", "leq": "<=",
}

// filterParser reads an expression from the words of the command line.
type filterParser struct {
	s     *ss
	words []string
	depth int
}

// errSyntax is the error of an expression that does not parse.
func errSyntax() error {
	return usageError("bison bellows (while parsing filter): \"syntax error!\" Sorry.")
}

// parseFilter returns the expression of words, or nil for no words. The
// words and and or bind alike, from left to right, as in the reference. Two
// tests without a word between them must both match.
func (s *ss) parseFilter(list []string) (expression, error) {
	if len(list) == 0 {
		return nil, nil
	}
	p := &filterParser{s: s, words: list}
	e, err := p.sequence()
	if err != nil {
		return nil, err
	}
	if len(p.words) > 0 {
		return nil, errSyntax()
	}
	return e, nil
}

// next returns the next word, or "".
func (p *filterParser) next() string {
	if len(p.words) == 0 {
		return ""
	}
	return p.words[0]
}

// take removes the next word.
func (p *filterParser) take() string {
	w := p.next()
	if len(p.words) > 0 {
		p.words = p.words[1:]
	}
	return w
}

// sequence reads tests up to the end or a closing parenthesis.
func (p *filterParser) sequence() (expression, error) {
	left, err := p.unary()
	if err != nil {
		return nil, err
	}
	for len(p.words) > 0 && p.next() != ")" {
		or := false
		switch p.next() {
		case "or", "|", "||":
			or = true
			p.take()
		case "and", "&", "&&":
			p.take()
		}
		right, err := p.unary()
		if err != nil {
			return nil, err
		}
		if or {
			left = orExpr{left, right}
		} else {
			left = andExpr{left, right}
		}
	}
	return left, nil
}

// unary reads a test, a negation, or an expression in parentheses.
func (p *filterParser) unary() (expression, error) {
	if p.depth++; p.depth > maxFilterDepth {
		return nil, errSyntax()
	}
	defer func() { p.depth-- }()
	switch p.next() {
	case "not", "!":
		p.take()
		e, err := p.unary()
		if err != nil {
			return nil, err
		}
		return notExpr{e}, nil
	case "(":
		p.take()
		e, err := p.sequence()
		if err != nil {
			return nil, err
		}
		if p.take() != ")" {
			return nil, errSyntax()
		}
		return e, nil
	}
	return p.test()
}

// test reads one test.
func (p *filterParser) test() (expression, error) {
	name := p.take()
	op := "="
	if name != "autobound" {
		if o, ok := operators[p.next()]; ok {
			op = o
			p.take()
		}
	}
	value := ""
	switch name {
	case "src", "dst", "sport", "dport", "dev", "fwmark", "cgroup":
		if len(p.words) == 0 || reserved(p.next()) {
			return nil, errSyntax()
		}
		value = p.take()
	case "autobound":
		p.s.needAuto = true
		return test(p.s.autobound), nil
	case "", ")", "or", "|", "||", "and", "&", "&&":
		return nil, errSyntax()
	default:
		// The reference reads an unknown word as an address, and then finds
		// no test for it.
		if _, ok := operators[name]; !ok {
			if _, err := p.s.hostTest(name, false); err != nil {
				return nil, err
			}
		}
		return nil, errSyntax()
	}
	equal := op == "="
	switch name {
	case "src", "dst":
		if !equal {
			return nil, errSyntax()
		}
		return p.s.hostTest(value, name == "src")
	case "sport", "dport":
		return p.s.portTest(value, op, name == "sport")
	}
	if !equal && op != "!=" {
		return nil, errSyntax()
	}
	var e expression
	var err error
	switch name {
	case "dev":
		e, err = p.s.linkTest(value)
	case "fwmark":
		e, err = markTest(value)
	default:
		e, err = p.s.cgroupTest(value)
	}
	if err != nil {
		return nil, err
	}
	if !equal {
		return notExpr{e}, nil
	}
	return e, nil
}

// reserved reports whether the word w cannot be the value of a test.
func reserved(w string) bool {
	switch w {
	case "(", ")", "not", "!", "or", "|", "||", "and", "&", "&&", "src", "dst", "sport", "dport", "dev", "fwmark", "cgroup", "autobound":
		return true
	}
	_, ok := operators[w]
	return ok
}

// badValue returns the error for a value of a test. first is a line that says
// more, or "".
func badValue(first, what string) error {
	if first != "" {
		first += "\n"
	}
	return &fatal{status: 1, text: first + "Cannot parse " + what + ".\n"}
}

// badAddress returns the error for a text that is not an address.
func badAddress(s string) error {
	return badValue(fmt.Sprintf("Error: an inet prefix is expected rather than \"%s\".", cleanWord(s)), "dst/src address")
}

// badPort returns the error for a text that is not a port.
func badPort(s string) error {
	return badValue(fmt.Sprintf("Error: \"%s\" does not look like a port.", cleanWord(s)), "dst/src address")
}

// cleanWord returns the word s without a character that changes a terminal.
func cleanWord(s string) string { return sockets.Clean(s, true) }

// linkTest returns the test of the link that a socket is bound to.
func (s *ss) linkTest(value string) (expression, error) {
	index, ok := s.names.LinkIndex(value)
	if !ok {
		n, err := strconv.ParseUint(strings.TrimPrefix(value, "if"), 10, 31)
		if err != nil {
			return nil, badValue("", "device")
		}
		index = int(n)
	}
	return test(func(x *applet.Socket) bool { return x.Interface == index }), nil
}

// markTest returns the test of the mark of a socket.
func markTest(value string) (expression, error) {
	text, maskText, hasMask := strings.Cut(value, "/")
	mark, err := strconv.ParseUint(text, 0, 64)
	mask := uint64(math.MaxUint32)
	if hasMask && err == nil {
		mask, err = strconv.ParseUint(maskText, 0, 64)
	}
	if err != nil {
		return nil, badValue("", "mark "+cleanWord(value))
	}
	return test(func(x *applet.Socket) bool {
		var have uint32
		if x.Kind.Inet() {
			v, _ := x.Attr(inetMark)
			have = words(v).at(0)
		}
		return have&uint32(mask) == uint32(mark)&uint32(mask)
	}), nil
}

// cgroupTest returns the test of the control group of a socket.
func (s *ss) cgroupTest(value string) (expression, error) {
	id, err := s.cgroup.id(value)
	if err != nil {
		return nil, badValue(err.Error(), "cgroup "+cleanWord(value))
	}
	return test(func(x *applet.Socket) bool {
		if !x.Kind.Inet() {
			return false
		}
		v, ok := x.Attr(inetCgroupID)
		return ok && words(v).long(0) == id
	}), nil
}

// ports returns the numbers that sport and dport compare for the socket x:
// the ports, or what stands in their place for another kind.
func ports(x *applet.Socket) (local, peer int64) {
	switch x.Kind {
	case applet.SocketUnix:
		return int64(x.Inode), int64(x.PeerInode)
	case applet.SocketPacket:
		return int64(x.Interface), 0
	case applet.SocketNetlink:
		// A socket of netlink has no port at its other end.
		return int64(int32(x.LocalID)), -1
	case applet.SocketVsock:
		return int64(x.LocalPort), int64(x.PeerPort)
	case applet.SocketXDP:
		return int64(x.LocalPort), 0
	}
	return int64(x.Local.Port()), int64(x.Peer.Port())
}

// matches reports whether the filter matches x. As in the reference, the filter
// must match with the answer of the kernel to the test autobound, and also with
// the answer from the range of the ports that the system chooses from. The two
// differ for a socket that accept made, which has the port of its listener. The
// kernel counts that port as one that the system chose.
func (s *ss) matches(x *applet.Socket) bool {
	if s.filter == nil {
		return true
	}
	s.askKernel = false
	if !s.filter.match(x) {
		return false
	}
	s.askKernel = true
	return s.auto == nil || s.filter.match(x)
}

// autobound reports whether the system chose the address of x.
func (s *ss) autobound(x *applet.Socket) bool {
	local, _ := ports(x)
	switch x.Kind {
	case applet.SocketUnix:
		if x.Path == "" {
			return true
		}
		if len(x.Path) != 6 || x.Path[0] != 0 {
			return false
		}
		_, err := strconv.ParseUint(x.Path[1:], 16, 32)
		return err == nil && strings.ToLower(x.Path) == x.Path
	case applet.SocketNetlink:
		return local < 0
	case applet.SocketVsock:
		return local >= 1024
	case applet.SocketPacket:
		return x.Protocol == 0 && x.Interface == 0
	case applet.SocketXDP:
		return false
	}
	if auto, ok := s.auto[tableKey{x.Kind, x.Family}]; ok && s.askKernel {
		return auto[x.Cookie]
	}
	low, high := s.names.LocalPorts()
	return local >= int64(low) && local <= int64(high)
}

// kindOf is the kind of address that a value names before its colon.
type kindOf int

// The kinds of addresses. anyKind is an address without a name before it.
const (
	anyKind kindOf = iota
	inet4Kind
	inet6Kind
	unixKind
	linkKind
	netlinkKind
	vsockKind
)

// kindNames are the names of the kinds of addresses.
var kindNames = map[string]kindOf{
	"inet": inet4Kind, "inet6": inet6Kind, "unix": unixKind, "link": linkKind, "netlink": netlinkKind, "vsock": vsockKind,
}

// has reports whether x has an address of the kind k.
func (k kindOf) has(x *applet.Socket) bool {
	switch k {
	case inet4Kind:
		return x.Kind.Inet() && x.Family == 4
	case inet6Kind:
		return x.Kind.Inet() && x.Family == 6
	case unixKind:
		return x.Kind == applet.SocketUnix
	case linkKind:
		return x.Kind == applet.SocketPacket
	case netlinkKind:
		return x.Kind == applet.SocketNetlink
	case vsockKind:
		return x.Kind == applet.SocketVsock
	}
	return true
}

// splitKind takes the name of a kind from the start of value. Such a name also
// limits the list to the sockets of that kind. A value without one has the
// kind that the options chose.
func (s *ss) splitKind(value string) (kindOf, string) {
	if name, rest, ok := strings.Cut(value, ":"); ok {
		if k, ok := kindNames[name]; ok {
			s.kinds = append(s.kinds, k)
			return k, rest
		}
	}
	if s.o.kind != anyKind {
		s.kinds = append(s.kinds, s.o.kind)
	}
	return s.o.kind, value
}

// narrow limits the list to the kinds that the filter named. A family of IP in
// the filter wins over the options -4 and -6.
func (s *ss) narrow() {
	if len(s.kinds) == 0 {
		return
	}
	v4, v6 := slices.Contains(s.kinds, inet4Kind), slices.Contains(s.kinds, inet6Kind)
	switch {
	case v4 && v6:
		s.o.family = 0
	case v4:
		s.o.family = 4
	case v6:
		s.o.family = 6
	}
	inner := s.filter
	s.filter = test(func(x *applet.Socket) bool {
		return slices.ContainsFunc(s.kinds, func(k kindOf) bool { return k.has(x) }) && inner.match(x)
	})
}

// portTest returns the test of a port with the operation op.
func (s *ss) portTest(value, op string, local bool) (expression, error) {
	k, text := s.splitKind(value)
	text = strings.TrimPrefix(text, ":")
	if text == "" || text == "*" || text == "*:*" {
		// A port that is not there matches every port, and nothing is
		// beyond it.
		yes := op == "=" || op == ">=" || op == "<="
		return test(func(x *applet.Socket) bool { return yes && k.has(x) }), nil
	}
	if k == unixKind {
		// A socket of the kind unix has no port that a filter can name.
		return test(func(*applet.Socket) bool { return op == "!=" }), nil
	}
	port, err := s.parsePort(k, strings.TrimPrefix(text, "*:"))
	if err != nil {
		return nil, err
	}
	return test(func(x *applet.Socket) bool {
		if !k.has(x) {
			return op == "!="
		}
		have, peer := ports(x)
		if !local {
			have = peer
		}
		switch op {
		case "=":
			return have == port
		case "!=":
			return have != port
		case ">":
			return have > port
		case "<":
			return have < port
		case ">=":
			return have >= port
		}
		return have <= port
	}), nil
}

// parsePort reads the port text of an address of the kind k.
func (s *ss) parsePort(k kindOf, text string) (int64, error) {
	switch k {
	case linkKind:
		if index, ok := s.names.LinkIndex(text); ok {
			return int64(index), nil
		}
		if n, err := strconv.ParseUint(text, 0, 31); err == nil {
			return int64(n), nil
		}
		return 0, badValue("", "dst/src address")
	case netlinkKind:
		if text == "kernel" {
			return 0, nil
		}
		if n, err := strconv.ParseInt(text, 0, 64); err == nil {
			return n, nil
		}
		return 0, badValue("", "dst/src address")
	}
	if n, err := strconv.ParseUint(text, 0, 32); err == nil {
		return int64(n), nil
	}
	if k == vsockKind {
		return 0, badValue("", "dst/src address")
	}
	for _, proto := range []string{"tcp", "udp", "sctp"} {
		if port, ok := s.names.ServicePort(text, proto); ok {
			return int64(port), nil
		}
	}
	return 0, badPort(text)
}

// hostTest returns the test of an address, with or without a port. local
// chooses the address of the socket itself.
func (s *ss) hostTest(value string, local bool) (expression, error) {
	k, text := s.splitKind(value)
	if k == unixKind {
		return unixTest(text, local), nil
	}
	host, port, err := splitPort(text, k)
	if err != nil {
		return nil, err
	}
	want := int64(-1)
	if port != "" && port != "*" {
		if want, err = s.parsePort(k, port); err != nil {
			return nil, err
		}
	}
	var has func(x *applet.Socket) bool
	switch k {
	case linkKind, netlinkKind, vsockKind:
		has, err = numberTest(k, host, local)
	default:
		has, err = s.addressTest(k, host, local)
	}
	if err != nil {
		return nil, err
	}
	return test(func(x *applet.Socket) bool {
		have, peer := ports(x)
		if !local {
			have = peer
		}
		return k.has(x) && (want < 0 || have == want) && has(x)
	}), nil
}

// splitPort splits text into the address and the port. An address of IPv6
// with a port is in brackets, and one with a prefix needs none.
func splitPort(text string, k kindOf) (host, port string, err error) {
	if rest, ok := strings.CutPrefix(text, "["); ok {
		host, after, ok := strings.Cut(rest, "]")
		if !ok {
			return "", "", badValue("", "dst/src address")
		}
		port, colon := strings.CutPrefix(after, ":")
		if after != "" && !colon {
			return "", "", badPort(after)
		}
		return host, port, nil
	}
	if k != linkKind && k != netlinkKind && k != vsockKind && strings.Contains(text, "/") && strings.Count(text, ":") > 1 {
		return text, "", nil
	}
	if i := strings.LastIndexByte(text, ':'); i >= 0 {
		return text[:i], text[i+1:], nil
	}
	return text, "", nil
}

// unixTest returns the test of the name of a socket of the kind unix, which
// can hold the wildcards of the shell. An @ stands for a NUL.
func unixTest(pattern string, local bool) expression {
	return test(func(x *applet.Socket) bool {
		if x.Kind != applet.SocketUnix {
			return false
		}
		name := ""
		if local {
			name = strings.ReplaceAll(x.Path, "\x00", "@")
		}
		if pattern == "*" {
			return true
		}
		return globMatch(pattern, name)
	})
}

// globMatch reports whether name matches pattern, where a * also matches a
// slash.
func globMatch(pattern, name string) bool {
	const slash = "\x01"
	ok, err := path.Match(strings.ReplaceAll(pattern, "/", slash), strings.ReplaceAll(name, "/", slash))
	return ok && err == nil
}

// numberTest returns the test of the first part of an address of the kind
// link, netlink or vsock: a protocol or a context, by its name or number.
func numberTest(k kindOf, host string, local bool) (func(x *applet.Socket) bool, error) {
	if host == "" || host == "*" {
		return func(*applet.Socket) bool { return true }, nil
	}
	want, ok := int64(0), false
	switch k {
	case linkKind:
		if host == "all" {
			want, ok = allPackets, true
		}
		for n, name := range etherNames {
			if strings.EqualFold(name, host) {
				want, ok = int64(n), true
			}
		}
	case netlinkKind:
		for n, name := range netlinkNames {
			if name == host {
				want, ok = int64(n), true
			}
		}
	}
	if !ok {
		n, err := strconv.ParseUint(host, 0, 32)
		if err != nil {
			return nil, badValue("", "dst/src address")
		}
		want = int64(n)
	}
	return func(x *applet.Socket) bool {
		switch k {
		case vsockKind:
			have := x.LocalID
			if !local {
				have = x.PeerID
			}
			return want == anyVsock || have == anyVsock || int64(have) == want
		case netlinkKind:
			return int64(x.Protocol) == want
		}
		return local && x.Kind == applet.SocketPacket && int64(x.Protocol) == want
	}, nil
}

// addressTest returns the test of an address of IP, of a prefix, or of every
// address of a host.
func (s *ss) addressTest(k kindOf, host string, local bool) (func(x *applet.Socket) bool, error) {
	switch host {
	case "", "*", "all", "any", "default":
		return func(*applet.Socket) bool { return true }, nil
	}
	list, err := s.prefixes(k, host)
	if err != nil {
		return nil, err
	}
	return func(x *applet.Socket) bool {
		if !x.Kind.Inet() {
			// The prefix with no bits is every address.
			return list[0].Bits() == 0
		}
		a := x.Local.Addr()
		if !local {
			a = x.Peer.Addr()
		}
		for _, p := range list {
			if hasAddress(p, a) {
				return true
			}
		}
		return false
	}, nil
}

// hasAddress reports whether the prefix p has the address a. An address of
// IPv4 also stands for the address of IPv6 that maps it, and the wildcard of
// one family for that of the other.
func hasAddress(p netip.Prefix, a netip.Addr) bool {
	if p.Bits() == 0 {
		return true
	}
	if p.Addr().Is4() {
		a = a.Unmap()
	}
	return p.Contains(a) || p.IsSingleIP() && p.Addr().IsUnspecified() && a.IsUnspecified()
}

// prefixes returns the prefixes that host names: an address with or without a
// length, where an address of IPv4 can leave out its last parts, or the
// addresses of a host by its name.
func (s *ss) prefixes(k kindOf, host string) ([]netip.Prefix, error) {
	text, length, hasLength := strings.Cut(host, "/")
	a, err := netip.ParseAddr(text)
	if err != nil || a.Zone() != "" {
		var ok bool
		if a, ok = shortAddr(text); !ok {
			if hasLength {
				return nil, badAddress(host)
			}
			return s.hostPrefixes(k, host)
		}
	}
	if k == inet4Kind && !a.Is4() || k == inet6Kind && !a.Is6() {
		return nil, badAddress(host)
	}
	bits := a.BitLen()
	if hasLength {
		n, err := strconv.ParseUint(length, 0, 16)
		if err != nil || int(n) > a.BitLen() {
			return nil, badAddress(host)
		}
		bits = int(n)
	}
	return []netip.Prefix{netip.PrefixFrom(a, bits).Masked()}, nil
}

// shortAddr reads an address of IPv4 with one to four parts, each a number
// in base 10, 8 or 16. The parts that are not there are 0.
func shortAddr(text string) (netip.Addr, bool) {
	var b [4]byte
	parts := strings.Split(text, ".")
	if len(parts) > 4 {
		return netip.Addr{}, false
	}
	for i, p := range parts {
		n, err := strconv.ParseUint(p, 0, 8)
		if err != nil || strings.Contains(p, "_") {
			return netip.Addr{}, false
		}
		b[i] = byte(n)
	}
	return netip.AddrFrom4(b), true
}

// hostPrefixes returns the addresses of the host name name.
func (s *ss) hostPrefixes(k kindOf, name string) ([]netip.Prefix, error) {
	network := "ip"
	switch k {
	case inet4Kind:
		network = "ip4"
	case inet6Kind:
		network = "ip6"
	}
	// A name of a host has no space and no slash. Do not send another text
	// to a server of DNS.
	if strings.ContainsAny(name, " /:@!=()[]\"'\\*?") {
		return nil, badAddress(name)
	}
	addrs, err := s.inv.ResolverOf().Lookup(s.ctx, network, name)
	if err != nil {
		return nil, badAddress(name)
	}
	var list []netip.Prefix
	for _, text := range addrs {
		if a, err := netip.ParseAddr(text); err == nil {
			a = a.WithZone("").Unmap()
			list = append(list, netip.PrefixFrom(a, a.BitLen()))
		}
	}
	if len(list) == 0 {
		return nil, badAddress(name)
	}
	return list, nil
}
