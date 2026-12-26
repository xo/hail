package nmap

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/services"
	"github.com/xo/hail/applets/internal/services/iana"
)

// fastPorts is the number of ports of -F.
const fastPorts = 100

// names holds the names of the ports of TCP. It reads them only when it needs
// them.
type names struct {
	inv  *applet.Invocation
	list []services.Service
	// first holds the first name of each port.
	first map[int]string
	read  bool
}

// load reads /etc/services, or the copy of the registry of IANA when the
// system names no port of TCP.
func (n *names) load() {
	if n.read {
		return
	}
	n.read = true
	if n.take(services.Read(n.inv)); len(n.first) == 0 {
		n.take(iana.Read())
	}
}

// take keeps the ports of TCP of list.
func (n *names) take(list []services.Service) {
	n.first = make(map[int]string)
	for _, s := range list {
		if s.Proto != "tcp" || s.Port < 0 || s.Port > 65535 {
			continue
		}
		n.list = append(n.list, s)
		if _, ok := n.first[s.Port]; !ok {
			n.first[s.Port] = applet.SafeName(s.Names[0])
		}
	}
}

// name returns the name of port, or "".
func (n *names) name(port uint16) string {
	n.load()
	return n.first[int(port)]
}

// portSet is a set of ports.
type portSet [1024]uint64

func (s *portSet) add(p int)      { s[p>>6] |= 1 << (p & 63) }
func (s *portSet) remove(p int)   { s[p>>6] &^= 1 << (p & 63) }
func (s *portSet) has(p int) bool { return s[p>>6]&(1<<(p&63)) != 0 }

// list returns the ports of s in their order.
func (s *portSet) list() []uint16 {
	var out []uint16
	for p := range 65536 {
		if s.has(p) {
			out = append(out, uint16(p))
		}
	}
	return out
}

// errNoPorts is the error of a list that has no port.
var errNoPorts = errors.New("the list of ports is empty")

// parsePorts reads a list of ports, such as 22,80-90,-10,http*,[1-1024]. A
// range in brackets holds only the ports that have a name. other is true when
// the list has ports of another protocol, which hail does not scan.
func (n *names) parsePorts(text string) (set *portSet, other bool, err error) {
	set = new(portSet)
	proto, found := byte('T'), false
	for item := range strings.SplitSeq(text, ",") {
		item = strings.TrimSpace(item)
		if len(item) > 1 && item[1] == ':' {
			proto = item[0]
			if strings.IndexByte("TUSP", proto) < 0 {
				return nil, false, fmt.Errorf("unknown protocol in the list of ports: %s", item)
			}
			item = item[2:]
		}
		if item == "" {
			continue
		}
		if proto != 'T' {
			other = true
			continue
		}
		if err := n.addPorts(set, item); err != nil {
			return nil, false, err
		}
		found = true
	}
	if !found && !other {
		return nil, false, errNoPorts
	}
	return set, other, nil
}

// addPorts adds one item of a list of ports to set.
func (n *names) addPorts(set *portSet, item string) error {
	inner, named := strings.CutPrefix(item, "[")
	if named {
		var ok bool
		if inner, ok = strings.CutSuffix(inner, "]"); !ok {
			return fmt.Errorf("a bracket is missing in the list of ports: %s", item)
		}
	}
	if inner == "" || strings.Trim(inner, "0123456789-") != "" {
		return n.addNames(set, item)
	}
	from, to, isRange := strings.Cut(inner, "-")
	// A range that is open at its start begins with 1. Port 0 must be named.
	lo, hi := 1, 65535
	var err error
	if from != "" || !isRange {
		if lo, err = portNumber(from); err != nil {
			return err
		}
	}
	switch {
	case !isRange:
		hi = lo
	case to != "":
		if hi, err = portNumber(to); err != nil {
			return err
		}
	}
	if lo > hi {
		return fmt.Errorf("the range of ports %s goes down", inner)
	}
	for p := lo; p <= hi; p++ {
		if !named || n.name(uint16(p)) != "" {
			set.add(p)
		}
	}
	return nil
}

// portNumber reads a port.
func portNumber(s string) (int, error) {
	p, err := strconv.ParseUint(s, 10, 16)
	if err != nil {
		return 0, fmt.Errorf("a port must be a number from 0 to 65535: %s", s)
	}
	return int(p), nil
}

// addNames adds each port whose name matches pattern, where * stands for any
// text and ? for one character.
func (n *names) addNames(set *portSet, pattern string) error {
	n.load()
	found := false
	for _, s := range n.list {
		if slices.ContainsFunc(s.Names, func(name string) bool { return match(pattern, name) }) {
			set.add(s.Port)
			found = true
		}
	}
	if !found {
		return fmt.Errorf("no port of TCP has the name %s", applet.SafeText(pattern))
	}
	return nil
}

// match reports whether name matches pattern.
func match(pattern, name string) bool {
	// star is the place after the last *, and from is where the name went on
	// after it.
	p, i, star, from := 0, 0, -1, 0
	for i < len(name) {
		switch {
		case p < len(pattern) && pattern[p] == '*':
			p++
			star, from = p, i
		case p < len(pattern) && (pattern[p] == '?' || pattern[p] == name[i]):
			p++
			i++
		case star >= 0:
			from++
			p, i = star, from
		default:
			return false
		}
	}
	return strings.Trim(pattern[p:], "*") == ""
}

// usual returns the ports of a scan without -p: each port below 1024 that has
// a name, and the ports of common.
func (n *names) usual() *portSet {
	n.load()
	set := new(portSet)
	for p := range n.first {
		if p > 0 && p < 1024 {
			set.add(p)
		}
	}
	for _, p := range common {
		if p >= 1024 {
			set.add(int(p))
		}
	}
	return set
}

// top returns the count most common ports of in. The ports of common come
// first, then the other ports with a name, then the rest.
func (n *names) top(count int, in *portSet) *portSet {
	set := new(portSet)
	take := func(p int) {
		if count > 0 && in.has(p) && !set.has(p) {
			set.add(p)
			count--
		}
	}
	for _, p := range common {
		take(int(p))
	}
	if count > 0 {
		n.load()
	}
	for p := 1; p < 65536 && count > 0; p++ {
		if n.first[p] != "" {
			take(p)
		}
	}
	for p := 1; p < 65536 && count > 0; p++ {
		take(p)
	}
	return set
}

// ranges writes the ports of list, which is in order, as 1-3,22.
func ranges(list []uint16) string {
	var b strings.Builder
	for i := 0; i < len(list); {
		j := i
		for j+1 < len(list) && list[j+1] == list[j]+1 {
			j++
		}
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.Itoa(int(list[i])))
		if j > i {
			b.WriteByte('-')
			b.WriteString(strconv.Itoa(int(list[j])))
		}
		i = j + 1
	}
	return b.String()
}
