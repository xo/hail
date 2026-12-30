package rsync

import (
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/xo/hail/applet"
)

// idMap maps the users or the groups of the other side to those of this
// side, by name where there is one.
type idMap struct {
	inv    *applet.Invocation
	group  bool
	option string
	// keep keeps the numbers as they are.
	keep  bool
	rules []idRule

	mu sync.Mutex
	// names holds the names of the other side, and local the numbers of
	// this side that were looked up. own holds the names of this side.
	names map[int32]string
	local map[int32]int32
	own   map[int32]string
	// used holds the numbers that a list has, in order.
	used []int32
}

// idRule is a rule of --usermap or --groupmap.
type idRule struct {
	lo, hi int32
	// name is a pattern for a name when hi is below lo.
	name string
	wild glob
	to   int32
}

func newIDMap(inv *applet.Invocation, group, keep bool) *idMap {
	m := &idMap{inv: inv, group: group, keep: keep, option: "usermap", names: map[int32]string{}, local: map[int32]int32{}, own: map[int32]string{}}
	if group {
		m.option = "groupmap"
	}
	return m
}

// byName returns the number of the name of this side.
func (m *idMap) byName(name string) (int32, bool) {
	u := m.inv.Host.Users
	if u == nil || name == "" {
		return 0, false
	}
	if m.group {
		g, err := u.LookupGroup(name, 0, false)
		return int32(g.GID), err == nil
	}
	p, err := u.LookupUser(name, 0, false)
	return int32(p.UID), err == nil
}

// name returns the name that the number id has on this side, or "".
func (m *idMap) name(id int32) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if n, ok := m.own[id]; ok {
		return n
	}
	name := ""
	if u := m.inv.Host.Users; u != nil && !m.keep {
		if m.group {
			if g, err := u.LookupGroup("", int(id), true); err == nil {
				name = g.Name
			}
		} else if p, err := u.LookupUser("", int(id), true); err == nil {
			name = p.Name
		}
	}
	if len(name) > 255 {
		name = ""
	}
	m.own[id] = name
	return name
}

// use notes that a list has the number id.
func (m *idMap) use(id int32) {
	if id != 0 && !slices.Contains(m.used, id) {
		m.used = append(m.used, id)
	}
}

// learn notes the name that the other side gives id.
func (m *idMap) learn(id int32, name string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.names) < 1<<20 {
		m.names[id] = name
		delete(m.local, id)
	}
}

// addRules parses the rules in text. warn takes the message about a name that
// this side does not have.
func (m *idMap) addRules(text string, warn func(format string, args ...any)) error {
	if text == "" {
		return nil
	}
	for part := range strings.SplitSeq(text, ",") {
		from, to, ok := strings.Cut(part, ":")
		if !ok {
			return usageError("No colon found in --%s: %s", m.option, part)
		}
		r := idRule{lo: 0, hi: -1}
		number := func(s string) (int32, bool) {
			n, err := strconv.ParseUint(s, 10, 32)
			return int32(n), err == nil
		}
		if from != "" && from[0] >= '0' && from[0] <= '9' {
			lo, hi, two := strings.Cut(from, "-")
			if !two {
				hi = lo
			}
			var okLo, okHi bool
			r.lo, okLo = number(lo)
			r.hi, okHi = number(hi)
			if !okLo || !okHi || uint32(r.hi) < uint32(r.lo) {
				return usageError("Invalid number in --%s: %s", m.option, from)
			}
		} else if r.name = from; hasWild(from) {
			r.wild = compile(from)
		}
		if to != "" && to[0] >= '0' && to[0] <= '9' {
			if r.to, ok = number(to); !ok {
				return usageError("Invalid number in --%s: %s", m.option, to)
			}
		} else if r.to, ok = m.byName(to); !ok {
			warn("Unknown --%s name on receiver: %s", m.option, to)
			continue
		}
		m.rules = append(m.rules, r)
	}
	return nil
}

// matches reports whether the rule takes the number id with the name name.
func (r *idRule) matches(id int32, name string) bool {
	switch {
	case uint32(r.hi) >= uint32(r.lo) && r.hi != -1:
		return uint32(id) >= uint32(r.lo) && uint32(id) <= uint32(r.hi)
	case r.wild != nil:
		return r.wild.match(name)
	}
	return r.name == name
}

// here returns the number of this side for the number id of the other one.
func (m *idMap) here(id int32) int32 {
	m.mu.Lock()
	n, ok := m.local[id]
	name := m.names[id]
	m.mu.Unlock()
	if ok {
		return n
	}
	n = id
	mapped := false
	match := name
	if id == 0 && match == "" {
		match = m.name(0)
	}
	for i := range m.rules {
		if m.rules[i].matches(id, match) {
			n, mapped = m.rules[i].to, true
			break
		}
	}
	if !mapped && !m.keep && id != 0 {
		if v, ok := m.byName(name); ok {
			n = v
		}
	}
	m.mu.Lock()
	m.local[id] = n
	m.mu.Unlock()
	return n
}

// writeNames sends the names of the numbers in use, after a list that holds
// the whole transfer.
func (m *idMap) writeNames(s *session) {
	b := []byte(nil)
	for _, id := range m.used {
		if name := m.name(id); name != "" {
			b = append(s.conn.appendNumber(b, id), byte(len(name)))
			b = append(b, name...)
		}
	}
	b = s.conn.appendNumber(b, 0)
	if s.has(canID0Names) {
		name := m.name(0)
		b = append(append(b, byte(len(name))), name...)
	}
	s.conn.write(b)
}

// readNames reads what writeNames sends.
func (m *idMap) readNames(s *session) {
	in := s.conn
	for {
		id := in.readVarint()
		if id == 0 && !s.has(canID0Names) {
			return
		}
		m.learn(id, in.readString(int(in.readByte())))
		if id == 0 {
			return
		}
	}
}
