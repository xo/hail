package nmap

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"math/bits"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/applet"
)

// octets holds the values that each byte of an address of IPv4 can have.
type octets [4][4]uint64

// has reports whether the byte i can have the value v.
func (o *octets) has(i int, v byte) bool { return o[i][v>>6]&(1<<(v&63)) != 0 }

// add adds the values from lo to hi to the byte i.
func (o *octets) add(i, lo, hi int) {
	for v := lo; v <= hi; v++ {
		o[i][v>>6] |= 1 << (v & 63)
	}
}

// next returns the first value of the byte i that is v or more, or -1.
func (o *octets) next(i, v int) int {
	for w := v >> 6; w < 4; w++ {
		set := o[i][w]
		if w == v>>6 {
			set &= ^uint64(0) << (v & 63)
		}
		if set != 0 {
			return w<<6 + bits.TrailingZeros64(set)
		}
	}
	return -1
}

// full reports whether the byte i can have every value.
func (o *octets) full(i int) bool {
	return o[i] == [4]uint64{^uint64(0), ^uint64(0), ^uint64(0), ^uint64(0)}
}

// mask adds each address that has the first n bits of an address of o.
func (o *octets) mask(n int) {
	for i := range o {
		free := min(max(8*(i+1)-n, 0), 8)
		size := 1 << free
		for v := 0; v < 256; v += size {
			if w := o.next(i, v); w >= 0 && w < v+size {
				o.add(i, v, v+size-1)
			}
		}
	}
}

// spec is a target as the user gave it: one address or many. It never holds
// a list of its addresses.
type spec struct {
	// v4 holds the addresses of IPv4, or is nil.
	v4 *octets
	// v6 and zone hold the addresses of IPv6.
	v6   netip.Prefix
	zone string
	// name is the name of the host, when the user gave one. addr is the
	// address that it stands for, and others are its other addresses.
	name   string
	addr   netip.Addr
	others []netip.Addr
}

// contains reports whether a is an address of s.
func (s *spec) contains(a netip.Addr) bool {
	if s.v4 == nil {
		return s.v6.Contains(a.WithZone("")) && s.zone == a.Zone()
	}
	if !a.Is4() {
		return false
	}
	b := a.As4()
	return s.v4.has(0, b[0]) && s.v4.has(1, b[1]) && s.v4.has(2, b[2]) && s.v4.has(3, b[3])
}

// single reports whether s is one address.
func (s *spec) single() (netip.Addr, bool) {
	if s.v4 == nil {
		return s.v6.Addr().WithZone(s.zone), s.v6.IsSingleIP()
	}
	var b [4]byte
	for i := range b {
		v := s.v4.next(i, 0)
		if v < 0 || v < 255 && s.v4.next(i, v+1) >= 0 {
			return netip.Addr{}, false
		}
		b[i] = byte(v)
	}
	return netip.AddrFrom4(b), true
}

// walk goes through the addresses of a spec, one at a time.
type walk struct {
	*spec
	cur netip.Addr
}

// start goes to the first address.
func (w *walk) start() bool {
	if w.v4 == nil {
		w.cur = w.v6.Masked().Addr().WithZone(w.zone)
		return true
	}
	var b [4]byte
	for i := range b {
		v := w.v4.next(i, 0)
		if v < 0 {
			return false
		}
		b[i] = byte(v)
	}
	w.cur = netip.AddrFrom4(b)
	return true
}

// next goes to the next address. It returns false after the last one.
func (w *walk) next() bool { return w.skip(3) }

// skip goes to the next address whose bytes from 0 to level differ from those
// of the address now. For IPv6 it goes to the next address.
func (w *walk) skip(level int) bool {
	if w.v4 == nil {
		return w.after(w.cur)
	}
	b := w.cur.As4()
	for i := level; i >= 0; i-- {
		v := -1
		if b[i] < 255 {
			v = w.v4.next(i, int(b[i])+1)
		}
		if v < 0 {
			continue
		}
		b[i] = byte(v)
		for j := i + 1; j < 4; j++ {
			b[j] = byte(w.v4.next(j, 0))
		}
		w.cur = netip.AddrFrom4(b)
		return true
	}
	return false
}

// after goes to the address of IPv6 after a.
func (w *walk) after(a netip.Addr) bool {
	a = a.WithZone("").Next()
	if !a.IsValid() || !w.v6.Contains(a) {
		return false
	}
	w.cur = a.WithZone(w.zone)
	return true
}

// excluded holds the addresses that a scan leaves out.
type excluded struct {
	addrs map[netip.Addr]struct{}
	specs []*spec
}

// maxExcluded is the most entries of --exclude and --excludefile.
const maxExcluded = 1 << 17

// add adds the addresses of s, and for a name every address that it has.
func (e *excluded) add(s *spec) error {
	if len(e.addrs)+len(e.specs) >= maxExcluded {
		return fmt.Errorf("more than %d addresses and networks to exclude", maxExcluded)
	}
	a, ok := s.single()
	if !ok {
		e.specs = append(e.specs, s)
		return nil
	}
	if e.addrs == nil {
		e.addrs = make(map[netip.Addr]struct{})
	}
	e.addrs[a] = struct{}{}
	for _, a := range s.others {
		e.addrs[a] = struct{}{}
	}
	return nil
}

// pass moves w past the addresses that e holds, a whole network at a time
// where it can. It returns false when no address is left.
func (e *excluded) pass(ctx context.Context, w *walk) (bool, error) {
	for n := 1; ; n++ {
		if n%4096 == 0 && ctx.Err() != nil {
			return false, ctx.Err()
		}
		if _, ok := e.addrs[w.cur]; ok {
			if !w.next() {
				return false, nil
			}
			continue
		}
		var hit *spec
		for _, s := range e.specs {
			if s.contains(w.cur) {
				hit = s
				break
			}
		}
		switch {
		case hit == nil:
			return true, nil
		case hit.v4 == nil:
			if !w.after(lastOf(hit.v6)) {
				return false, nil
			}
		default:
			level := 3
			for level > 0 && hit.v4.full(level) {
				level--
			}
			if !w.skip(level) {
				return false, nil
			}
		}
	}
}

// lastOf returns the last address of the prefix p of IPv6.
func lastOf(p netip.Prefix) netip.Addr {
	b := p.Masked().Addr().As16()
	for i := p.Bits(); i < 128; i++ {
		b[i/8] |= 0x80 >> (i % 8)
	}
	return netip.AddrFrom16(b)
}

// lookupTime is the longest wait for the addresses of a name.
const lookupTime = 15 * time.Second

// finder reads targets and finds the addresses of names.
type finder struct {
	inv *applet.Invocation
	six bool
}

// errNoSpec is the error of a target that is no address, name or range.
var errNoSpec = errors.New("this is not an address, a name or a range of addresses")

// find reads the target text.
func (f *finder) find(ctx context.Context, text string) (*spec, error) {
	host, size, sized := strings.Cut(text, "/")
	limit := 32
	if f.six {
		limit = 128
	}
	n := limit
	if sized {
		v, err := strconv.ParseUint(size, 10, 16)
		if err != nil || v > uint64(limit) {
			return nil, fmt.Errorf("the size of the network must be a number from 0 to %d", limit)
		}
		n = int(v)
	}
	switch {
	case host == "":
		return nil, errNoSpec
	case strings.Contains(host, ":"):
		a, err := netip.ParseAddr(host)
		switch {
		case err != nil:
			return nil, errNoSpec
		case !f.six:
			return nil, errors.New("this is an address of IPv6, which needs the option -6")
		}
		return prefixOf(a, n), nil
	case strings.Trim(host, "0123456789.,-") == "":
		o, err := parseOctets(host)
		switch {
		case err != nil:
			return nil, err
		case f.six:
			return nil, errors.New("this is an address of IPv4, and -6 asks for IPv6")
		}
		o.mask(n)
		return &spec{v4: o}, nil
	case strings.ContainsAny(host, " %"):
		return nil, errNoSpec
	}
	return f.lookup(ctx, host, n)
}

// prefixOf returns the addresses of IPv6 that have the first n bits of a.
func prefixOf(a netip.Addr, n int) *spec {
	return &spec{v6: netip.PrefixFrom(a.WithZone(""), n), zone: a.Zone()}
}

// parseOctets reads an address of IPv4 whose bytes can each be a list of
// values and ranges, such as 10.0.0-3.1,7 and 10.0.0.-.
func parseOctets(s string) (*octets, error) {
	parts := strings.Split(s, ".")
	if len(parts) != 4 {
		return nil, errNoSpec
	}
	var o octets
	for i, part := range parts {
		for r := range strings.SplitSeq(part, ",") {
			from, to, isRange := strings.Cut(r, "-")
			lo, hi := 0, 255
			var err error
			if from != "" || !isRange {
				if lo, err = octet(from); err != nil {
					return nil, err
				}
			}
			switch {
			case !isRange:
				hi = lo
			case to != "":
				if hi, err = octet(to); err != nil {
					return nil, err
				}
			}
			if lo > hi {
				return nil, fmt.Errorf("the range %s goes down", r)
			}
			o.add(i, lo, hi)
		}
	}
	return &o, nil
}

// octet reads one byte of an address.
func octet(s string) (int, error) {
	v, err := strconv.ParseUint(s, 10, 8)
	if err != nil {
		return 0, errNoSpec
	}
	return int(v), nil
}

// lookup finds the addresses of the name host. It takes the first one of the
// family that the scan is for.
func (f *finder) lookup(ctx context.Context, host string, n int) (*spec, error) {
	lctx, cancel := context.WithTimeout(ctx, lookupTime)
	defer cancel()
	found, err := f.inv.ResolverOf().Lookup(lctx, "ip", host)
	if err != nil {
		if errors.Is(err, errors.ErrUnsupported) {
			return nil, errors.New("this system gives hail no names of hosts")
		}
		return nil, errors.New("the name has no address")
	}
	s := &spec{name: host}
	for _, text := range found {
		a, err := netip.ParseAddr(text)
		if err != nil {
			continue
		}
		if a = a.Unmap(); !s.addr.IsValid() && a.Is4() != f.six {
			s.addr = a
			continue
		}
		s.others = append(s.others, a)
	}
	switch {
	case !s.addr.IsValid() && f.six:
		return nil, errors.New("the name has no address of IPv6")
	case !s.addr.IsValid():
		return nil, errors.New("the name has no address of IPv4. The option -6 asks for IPv6")
	case f.six:
		p := prefixOf(s.addr, n)
		s.v6, s.zone = p.v6, p.zone
		return s, nil
	}
	s.v4 = new(octets)
	for i, v := range s.addr.As4() {
		s.v4.add(i, int(v), int(v))
	}
	s.v4.mask(n)
	return s, nil
}

// target is one address to scan.
type target struct {
	addr netip.Addr
	// name is the name that the user gave for this address, and others are
	// the other addresses of that name.
	name   string
	others []netip.Addr
	// ptr is the name that DNS gives the address.
	ptr string
}

// source gives the targets of a scan one at a time, so that a large network
// takes no memory.
type source struct {
	finder
	// words gives the text of the next target. It returns io.EOF after the
	// last one.
	words func() (string, error)
	skip  excluded
	// warn writes a message about a target that the scan leaves out.
	warn func(text string, err error)
	// several tells the user that a name has more than one address.
	several func(s *spec)

	walk *walk
}

// next returns the next target, or nil after the last one.
func (s *source) next(ctx context.Context) (*target, error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if s.walk == nil {
			text, err := s.words()
			if err == io.EOF {
				return nil, nil
			}
			if err != nil {
				return nil, err
			}
			sp, err := s.find(ctx, text)
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if err != nil {
				s.warn(text, err)
				continue
			}
			if len(sp.others) > 0 {
				s.several(sp)
			}
			w := &walk{spec: sp}
			if !w.start() {
				continue
			}
			s.walk = w
		}
		w := s.walk
		ok, err := s.skip.pass(ctx, w)
		if err != nil {
			return nil, err
		}
		if !ok {
			s.walk = nil
			continue
		}
		t := &target{addr: w.cur}
		if w.name != "" && w.cur == w.addr {
			t.name, t.others = applet.SafeName(w.name), w.others
		}
		if !w.next() {
			s.walk = nil
		}
		return t, nil
	}
}

// maxWord is the longest line of a file of targets.
const maxWord = 1 << 20

// wordsOf returns a function that gives the words of r, without the comments
// that start with #.
func wordsOf(r io.Reader) func() (string, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(nil, maxWord)
	var line []string
	return func() (string, error) {
		for len(line) == 0 {
			if !sc.Scan() {
				if err := sc.Err(); err != nil {
					return "", err
				}
				return "", io.EOF
			}
			text, _, _ := strings.Cut(sc.Text(), "#")
			line = strings.FieldsFunc(text, func(r rune) bool { return r == ' ' || r == '\t' || r == '\r' })
		}
		w := line[0]
		line = line[1:]
		return w, nil
	}
}

// listOf returns a function that gives the words of list.
func listOf(list []string) func() (string, error) {
	return func() (string, error) {
		if len(list) == 0 {
			return "", io.EOF
		}
		w := list[0]
		list = list[1:]
		return w, nil
	}
}

// joined returns a function that gives the words of a and then those of b.
func joined(a, b func() (string, error)) func() (string, error) {
	return func() (string, error) {
		if a != nil {
			w, err := a()
			if err != io.EOF {
				return w, err
			}
			a = nil
		}
		return b()
	}
}
