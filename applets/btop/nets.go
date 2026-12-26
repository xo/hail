package btop

import (
	"cmp"
	"net/netip"
	"slices"

	"github.com/xo/hail/applet"
)

// flow is what goes through an interface in one direction, in bytes.
type flow struct {
	total uint64
	rate  float64
	// most is the highest rate, and zero the total at which the key z
	// started to count.
	most float64
	zero uint64
	hist history
}

// add takes the counter n after sec seconds.
func (f *flow) add(n uint64, sec float64) {
	if n < f.total {
		// The counter started again.
		f.zero = 0
	}
	if sec > 0 {
		f.rate = float64(since(n, f.total)) / sec
		f.most = max(f.most, f.rate)
		f.hist.push(f.rate)
	}
	f.total = n
}

// iface is a network interface.
type iface struct {
	name         string
	up, loop     bool
	ip4, ip6     netip.Addr
	down, upload flow
	seen         bool
}

// netState is what btop knows about the network.
type netState struct {
	list map[string]*iface
	// order holds the names, the busy ones first.
	order []string
	// name is the interface that shows.
	name string
	// chosen says that the user chose it.
	chosen bool
}

// readNets reads the counters of the interfaces.
func (c *collector) readNets() {
	h := c.inv.Host.Counters
	if h == nil {
		return
	}
	nets, err := h.Nets()
	if err != nil {
		return
	}
	s := &c.net
	for _, i := range s.list {
		i.seen = false
	}
	s.order = s.order[:0]
	for _, n := range nets {
		i := s.list[n.Name]
		sec := c.elapsed
		if i == nil {
			i, sec = &iface{name: n.Name}, 0
			s.list[n.Name] = i
		}
		if i.seen {
			continue
		}
		i.seen, i.up, i.loop = true, n.Up, n.Loopback
		i.ip4, i.ip6 = netip.Addr{}, netip.Addr{}
		for _, a := range n.Addrs {
			if a = a.Unmap(); a.Is4() && !i.ip4.IsValid() {
				i.ip4 = a
			} else if a.Is6() && !i.ip6.IsValid() {
				i.ip6 = a
			}
		}
		i.down.add(n.Received, sec)
		i.upload.add(n.Sent, sec)
		s.order = append(s.order, n.Name)
	}
	for k, i := range s.list {
		if !i.seen {
			delete(s.list, k)
		}
	}
	slices.Sort(s.order)
	c.chooseNet()
}

// chooseNet finds the interface that shows: the one that the user chose, the
// one of the option net_iface, or else the one that is up and moved most.
func (c *collector) chooseNet() {
	s := &c.net
	if s.chosen && s.list[s.name] != nil {
		return
	}
	if n := c.cfg.text("net_iface"); s.list[n] != nil {
		s.name = n
		return
	}
	if i := s.list[s.name]; i != nil && i.up {
		return
	}
	rank := func(n string) (r int) {
		i := s.list[n]
		if i.up {
			r += 4
		}
		if !i.loop {
			r += 2
		}
		if i.ip4.IsValid() || i.ip6.IsValid() {
			r++
		}
		return r
	}
	s.name = ""
	if len(s.order) > 0 {
		s.name = slices.MaxFunc(s.order, func(a, b string) int {
			x, y := s.list[a], s.list[b]
			return cmp.Or(rank(a)-rank(b), cmp.Compare(x.down.total+x.upload.total, y.down.total+y.upload.total))
		})
	}
}

// stepNet shows the interface that is n places further.
func (c *collector) stepNet(n int) {
	s := &c.net
	if len(s.order) == 0 {
		return
	}
	i := slices.Index(s.order, s.name)
	s.name, s.chosen = s.order[(i+n+len(s.order))%len(s.order)], true
}

// address returns the address that the box shows.
func (i *iface) address() string {
	switch {
	case i.ip4.IsValid():
		return i.ip4.String()
	case i.ip6.IsValid():
		return i.ip6.String()
	}
	return ""
}

// battery returns the battery of the machine, or nil.
func (c *collector) battery() *applet.Battery {
	return c.cpu.machine.Battery
}
