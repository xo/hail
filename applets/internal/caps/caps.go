// Package caps holds the capabilities of Linux: their names, their text form
// of cap_from_text(3), and the form that the extended attribute
// security.capability of a file holds.
package caps

import (
	"encoding/binary"
	"errors"
	"math"
	"math/bits"
	"strconv"
	"strings"
)

// Names holds the names of the capabilities, by number, without the "cap_" at
// their start.
var Names = [...]string{
	"chown", "dac_override", "dac_read_search", "fowner", "fsetid", "kill",
	"setgid", "setuid", "setpcap", "linux_immutable", "net_bind_service",
	"net_broadcast", "net_admin", "net_raw", "ipc_lock", "ipc_owner",
	"sys_module", "sys_rawio", "sys_chroot", "sys_ptrace", "sys_pacct",
	"sys_admin", "sys_boot", "sys_nice", "sys_resource", "sys_time",
	"sys_tty_config", "mknod", "lease", "audit_write", "audit_control",
	"setfcap", "mac_override", "mac_admin", "syslog", "wake_alarm",
	"block_suspend", "audit_read", "perfmon", "bpf", "checkpoint_restore",
}

// Number returns the number of the capability name, in any case, or -1.
func Number(name string) int {
	for n, c := range Names {
		if strings.EqualFold(c, name) {
			return n
		}
	}
	return -1
}

// Max is the number of capabilities that a [Set] can hold.
const Max = 64

// Set is a set of capabilities. The bit n stands for the capability n.
type Set uint64

// All returns the set of the first known capabilities.
func All(known int) Set {
	if known >= Max {
		return ^Set(0)
	}
	return 1<<max(known, 0) - 1
}

// Caps is the capabilities of a file.
type Caps struct {
	Effective, Inheritable, Permitted Set
	// Root is the number of the user root of the user namespace that the
	// capabilities hold in, or 0 for each one.
	Root uint32
}

// ErrText is the error of a text that does not name capabilities.
var ErrText = errors.New("invalid argument")

// isSpace reports whether c is white space of C.
func isSpace(c byte) bool { return c == ' ' || c >= '\t' && c <= '\r' }

// isDigit reports whether c is a digit.
func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// isLetter reports whether c is a letter of ASCII or an underscore.
func isLetter(c byte) bool { return c|0x20 >= 'a' && c|0x20 <= 'z' || c == '_' }

// Parse reads the text form of capabilities: clauses with white space between
// them. A clause is a list of names or numbers with commas between them, and
// one or more actions. An action is =, + or -, and some of the letters e, i
// and p. "all" names the first known capabilities, and so does an empty list
// before =. A later clause changes what an earlier one gave.
func Parse(s string, known int) (Caps, error) {
	var c Caps
	for {
		for s != "" && isSpace(s[0]) {
			s = s[1:]
		}
		if s == "" {
			return c, nil
		}
		var ok bool
		if s, ok = c.clause(s, known); !ok {
			return Caps{}, ErrText
		}
	}
}

// clause applies the clause at the start of s to c, and returns the rest.
func (c *Caps) clause(s string, known int) (rest string, ok bool) {
	list, listed := All(known), false
	if isLetter(s[0]) || isDigit(s[0]) {
		if list, s, ok = parseList(s, known); !ok {
			return "", false
		}
		listed = true
	}
	for first := true; ; first = false {
		if s == "" || isSpace(s[0]) {
			return s, !first
		}
		op := s[0]
		s = s[1:]
		switch op {
		case '=':
			// An action that sets can only be the first one.
			if !first {
				return "", false
			}
			c.lower(list, "eip")
			if s == "" || s[0] != '+' && s[0] != '-' {
				break
			}
			// "=+" is "=", and "=-" lowers all.
			op = s[0]
			s = s[1:]
			fallthrough
		case '+', '-':
			if !listed {
				return "", false
			}
		default:
			return "", false
		}
		n := 0
		for n < len(s) && (s[n] == 'e' || s[n] == 'i' || s[n] == 'p') {
			n++
		}
		if n == 0 && (op != '=' || s != "" && !isSpace(s[0])) {
			return "", false
		}
		if op == '-' {
			c.lower(list, s[:n])
		} else {
			c.raise(list, s[:n])
		}
		s = s[n:]
	}
}

// parseList reads the names and the numbers at the start of s.
func parseList(s string, known int) (list Set, rest string, ok bool) {
	for {
		n := 0
		for n < len(s) && isLetter(s[n]) {
			n++
		}
		switch name := strings.ToLower(s[:n]); {
		case n == 0:
			v, size := Uint(s)
			if size == 0 || v >= Max {
				return 0, "", false
			}
			list |= 1 << v
			n = size
		case name == "all" && (n == len(s) || !isDigit(s[n])):
			// As in the reference, it replaces what came before it.
			list = All(known)
		default:
			v := -1
			if name, ok := strings.CutPrefix(name, "cap_"); ok {
				v = Number(name)
			}
			if v < 0 {
				return 0, "", false
			}
			list |= 1 << v
		}
		s = s[n:]
		if s == "" || s[0] != ',' {
			return list, s, true
		}
		s = s[1:]
		if s == "" {
			return 0, "", false
		}
	}
}

// Uint reads the number at the start of s as strtoul(3) of glibc does: octal
// after 0, hexadecimal after 0x and binary after 0b. size is the length of its
// text, or 0 without a number. A number that is too large is [math.MaxUint64].
func Uint(s string) (v uint64, size int) {
	base, start := 10, 0
	if s != "" && s[0] == '0' {
		base = 8
		if len(s) > 2 && s[1]|0x20 == 'x' && digit(s[2]) < 16 {
			base, start = 16, 2
		} else if len(s) > 2 && s[1]|0x20 == 'b' && digit(s[2]) < 2 {
			base, start = 2, 2
		}
	}
	size = start
	for size < len(s) && digit(s[size]) < base {
		size++
	}
	if size == start {
		return 0, 0
	}
	v, err := strconv.ParseUint(s[start:size], base, 64)
	if err != nil {
		return math.MaxUint64, size
	}
	return v, size
}

// digit returns the value of the hexadecimal digit c, or 16.
func digit(c byte) int {
	switch {
	case isDigit(c):
		return int(c - '0')
	case c|0x20 >= 'a' && c|0x20 <= 'f':
		return int(c|0x20-'a') + 10
	}
	return 16
}

// sets returns the sets of c that the letters of flags name.
func (c *Caps) sets(flags string) []*Set {
	var sets []*Set
	for i := range len(flags) {
		switch flags[i] {
		case 'e':
			sets = append(sets, &c.Effective)
		case 'i':
			sets = append(sets, &c.Inheritable)
		case 'p':
			sets = append(sets, &c.Permitted)
		}
	}
	return sets
}

// raise adds list to the sets that flags names.
func (c *Caps) raise(list Set, flags string) {
	for _, s := range c.sets(flags) {
		*s |= list
	}
}

// lower removes list from the sets that flags names.
func (c *Caps) lower(list Set, flags string) {
	for _, s := range c.sets(flags) {
		*s &^= list
	}
}

// The bits of the state of a capability. Text prefers the lowest state among
// equals.
const (
	stateE = 1 << iota
	stateP
	stateI
)

// stateText returns the letters of the state s.
func stateText(s int) string {
	var b []byte
	if s&stateE != 0 {
		b = append(b, 'e')
	}
	if s&stateI != 0 {
		b = append(b, 'i')
	}
	if s&stateP != 0 {
		b = append(b, 'p')
	}
	return string(b)
}

// states returns the set of the capabilities of each state, among those of
// the set in.
func (c Caps) states(in Set) [8]Set {
	var sets [8]Set
	for s := range sets {
		set := in
		for _, f := range []struct {
			bit int
			set Set
		}{{stateE, c.Effective}, {stateP, c.Permitted}, {stateI, c.Inheritable}} {
			if s&f.bit != 0 {
				set &= f.set
			} else {
				set &^= f.set
			}
		}
		sets[s] = set
	}
	return sets
}

// list returns the names of the capabilities in s, with commas between them.
func (s Set) list() string {
	var names []string
	for n := range Max {
		switch {
		case s&(1<<n) == 0:
		case n < len(Names):
			names = append(names, "cap_"+Names[n])
		default:
			names = append(names, strconv.Itoa(n))
		}
	}
	return strings.Join(names, ",")
}

// Text returns the text form of c, as cap_to_text(3) gives it for a kernel
// that knows the first known capabilities. The state that most of them have
// comes first, as "=" and its letters, and then what differs from it.
func (c Caps) Text(known int) string {
	sets := c.states(All(known))
	most := 0
	for s := range sets {
		if bits.OnesCount64(uint64(sets[s])) > bits.OnesCount64(uint64(sets[most])) {
			most = s
		}
	}
	var parts []string
	if most != 0 {
		parts = append(parts, "="+stateText(most))
	}
	for s := len(sets) - 1; s >= 0; s-- {
		if s == most || sets[s] == 0 {
			continue
		}
		text := sets[s].list()
		if up := s &^ most; up != 0 {
			op := "+"
			if len(parts) == 0 {
				op = "="
			}
			text += op + stateText(up)
		}
		if down := most &^ s; down != 0 {
			text += "-" + stateText(down)
		}
		parts = append(parts, text)
	}
	if len(parts) == 0 {
		parts = append(parts, "=")
	}
	// The capabilities that the kernel does not know.
	rest := c.states(^All(known))
	for s := len(rest) - 1; s > 0; s-- {
		if rest[s] != 0 {
			parts = append(parts, rest[s].list()+"+"+stateText(s))
		}
	}
	return strings.Join(parts, " ")
}

// Attr is the name of the extended attribute that holds the capabilities of
// a file.
const Attr = "security.capability"

// The format of the attribute: a number with the revision in its high byte
// and a flag, and then the permitted and the inheritable set, 32 capabilities
// at a time. The revision 1 has one such pair and the others two. The
// revision 3 has the root of the user namespace at its end. Each number is
// little-endian on every system.
const (
	revisionMask = 0xff000000
	revision1    = 0x01000000
	revision2    = 0x02000000
	revision3    = 0x03000000
	// flagEffective makes each capability of the two sets effective.
	flagEffective = 1
)

// ErrFormat is the error of an attribute that holds no capabilities.
var ErrFormat = errors.New("the attribute " + Attr + " does not hold capabilities")

// Unmarshal returns the capabilities that the attribute b holds.
func Unmarshal(b []byte) (Caps, error) {
	if len(b) < 4 {
		return Caps{}, ErrFormat
	}
	le := binary.LittleEndian
	magic := le.Uint32(b)
	size, ok := map[uint32]int{revision1: 12, revision2: 20, revision3: 24}[magic&revisionMask]
	if !ok || len(b) != size {
		return Caps{}, ErrFormat
	}
	c := Caps{Permitted: Set(le.Uint32(b[4:])), Inheritable: Set(le.Uint32(b[8:]))}
	if size > 12 {
		c.Permitted |= Set(le.Uint32(b[12:])) << 32
		c.Inheritable |= Set(le.Uint32(b[16:])) << 32
	}
	if size > 20 {
		c.Root = le.Uint32(b[20:])
	}
	if magic&flagEffective != 0 {
		c.Effective = c.Permitted | c.Inheritable
	}
	return c, nil
}

// Marshal returns c as an attribute holds it. ok is false when the attribute
// cannot hold c: it has one flag for the effective set, so either no
// capability of c is effective, or each one that is permitted or inheritable.
func (c Caps) Marshal() (b []byte, ok bool) {
	le := binary.LittleEndian
	magic := uint32(revision2)
	if c.Root != 0 {
		magic = revision3
	}
	if c.Effective != 0 {
		if (c.Permitted|c.Inheritable)&^c.Effective != 0 {
			return nil, false
		}
		magic |= flagEffective
	}
	for _, v := range []uint32{
		magic, uint32(c.Permitted), uint32(c.Inheritable),
		uint32(c.Permitted >> 32), uint32(c.Inheritable >> 32),
	} {
		b = le.AppendUint32(b, v)
	}
	if c.Root != 0 {
		b = le.AppendUint32(b, c.Root)
	}
	return b, true
}
