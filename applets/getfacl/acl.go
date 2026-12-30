package getfacl

import (
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/octal"
	"github.com/xo/hail/vfs"
)

// names finds the names of users and groups, and keeps what it found.
type names struct {
	inv *applet.Invocation
	// numeric shows each number as it is.
	numeric       bool
	users, groups map[uint32]string
}

// newNames returns the names of the system of inv.
func newNames(inv *applet.Invocation, numeric bool) *names {
	return &names{inv: inv, numeric: numeric, users: make(map[uint32]string), groups: make(map[uint32]string)}
}

// user returns the name of the user id, or its number.
func (n *names) user(id uint32) string {
	return n.lookup(n.users, id, func(u applet.Users) (string, error) {
		e, err := u.LookupUser("", int(id), true)
		return e.Name, err
	})
}

// group returns the name of the group id, or its number.
func (n *names) group(id uint32) string {
	return n.lookup(n.groups, id, func(u applet.Users) (string, error) {
		e, err := u.LookupGroup("", int(id), true)
		return e.Name, err
	})
}

// lookup returns the name of id that find gives, or id itself.
func (n *names) lookup(known map[uint32]string, id uint32, find func(applet.Users) (string, error)) string {
	number := strconv.FormatUint(uint64(id), 10)
	if n.numeric || n.inv.Host.Users == nil {
		return number
	}
	if s, ok := known[id]; ok {
		return s
	}
	s, err := find(n.inv.Host.Users)
	if err != nil || s == "" {
		s = number
	}
	known[id] = s
	return s
}

// id returns the number that the text s of an entry of the tag tag names: the
// number of a user or a group with that name, or the number itself. As in the
// reference, a small negative number counts back from 65536.
func (n *names) id(tag vfs.ACLTag, s string) (uint32, bool) {
	if users := n.inv.Host.Users; users != nil {
		if tag == vfs.ACLUser {
			if u, err := users.LookupUser(s, 0, false); err == nil {
				return uint32(u.UID), true
			}
		} else if g, err := users.LookupGroup(s, 0, false); err == nil {
			return uint32(g.GID), true
		}
	}
	return number(s)
}

// space holds the white space of C.
const space = " \t\n\v\f\r"

// number returns the number of a user or a group in s, which can be in the
// forms of C: decimal, octal after 0 and hexadecimal after 0x.
func number(s string) (uint32, bool) {
	s = strings.TrimLeft(s, space)
	if rest, ok := strings.CutPrefix(s, "-"); ok {
		// The reference takes white space after the sign.
		s = "-" + strings.TrimLeft(rest, space)
	}
	// ParseInt takes these forms of Go, and C does not.
	if strings.ContainsAny(s, "_oObB") && !strings.HasPrefix(strings.ToLower(strings.TrimLeft(s, "+-")), "0x") || strings.Contains(s, "_") {
		return 0, false
	}
	v, err := strconv.ParseInt(s, 0, 64)
	switch {
	case err != nil:
		return 0, false
	case v < 0 && v > -32768:
		return uint32(v + 65536), true
	case v < 0 || v >= 1<<32-1:
		return 0, false
	}
	return uint32(v), true
}

// permText returns the rights perm as rwx, with a - for each that is not
// there.
func permText(perm uint8) string {
	b := []byte("---")
	for i, c := range []byte("rwx") {
		if perm&(4>>i) != 0 {
			b[i] = c
		}
	}
	return string(b)
}

// tagText returns the tag t in full, or its first letter when short is set.
func tagText(t vfs.ACLTag, short bool) string {
	s := "other"
	switch t {
	case vfs.ACLUserObj, vfs.ACLUser:
		s = "user"
	case vfs.ACLGroupObj, vfs.ACLGroup:
		s = "group"
	case vfs.ACLMask:
		s = "mask"
	}
	if short {
		return s[:1]
	}
	return s
}

// entryText returns the entry e as an ACL shows it, such as user:joe:rwx. tty
// says that the text goes to a terminal.
func (n *names) entryText(e vfs.ACLEntry, short, tty bool) string {
	name := ""
	switch e.Tag {
	case vfs.ACLUser:
		name = n.user(e.ID)
	case vfs.ACLGroup:
		name = n.group(e.ID)
	}
	return tagText(e.Tag, short) + ":" + printable(name, nameEscapes, tty) + ":" + permText(e.Perm)
}

// aclText returns the entries of a on one line, each after prefix.
func (n *names) aclText(a vfs.ACL, prefix string, short, tty bool) string {
	texts := make([]string, len(a))
	for i, e := range a {
		texts[i] = prefix + n.entryText(e, short, tty)
	}
	return strings.Join(texts, ",")
}

// The bytes that the output writes in octal: in the name of a file, in the
// name of a user or a group, and in such a name in a table.
const (
	pathEscapes  = "\n\r"
	nameEscapes  = " \t\n\r:,"
	tableEscapes = "\t\n\r"
)

// printable returns s with each byte of set as a backslash and three octal
// digits, and with each backslash doubled. [unescape] reads both back. For a
// terminal, it writes each other control character in octal too (D82).
func printable(s, set string, tty bool) string {
	return octal.Escape(strings.ReplaceAll(s, `\`, `\\`), set, tty)
}

// unescape returns s with each backslash and three octal digits as the byte
// that they name, and with one backslash for two. Another backslash stays. A
// byte 0 ends the name, as in C.
func unescape(s string) string {
	if strings.IndexByte(s, '\\') < 0 {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			if s[i+1] == '\\' {
				b.WriteByte('\\')
				i++
				continue
			}
			if i+3 < len(s) && s[i+1] >= '0' && s[i+1] <= '3' && s[i+2] >= '0' && s[i+2] <= '7' && s[i+3] >= '0' && s[i+3] <= '7' {
				c := (s[i+1]-'0')<<6 | (s[i+2]-'0')<<3 | (s[i+3] - '0')
				if c == 0 {
					return b.String()
				}
				b.WriteByte(c)
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// action is what a command does to the ACLs of a file.
type action int

// The actions.
const (
	// setEntry sets the rights of an entry, and adds it when it is missing.
	setEntry action = iota
	// removeEntry removes an entry.
	removeEntry
	// clearACL removes each entry of an ACL.
	clearACL
	// stripACL removes the named entries and the mask of an ACL.
	stripACL
)

// command is one step of setfacl.
type command struct {
	act  action
	kind vfs.ACLKind
	tag  vfs.ACLTag
	id   uint32
	perm uint8
	// execute is true for the right X: to execute a directory, or a file
	// that someone can execute already.
	execute bool
}

// maskMode says what happens to the mask of an ACL that changes.
type maskMode int

// The kinds of maskMode.
const (
	// maskAuto computes the mask, unless a command sets it.
	maskAuto maskMode = iota
	// maskKeep computes no mask: -n.
	maskKeep
	// maskAlways computes the mask in each case: --mask.
	maskAlways
)

// union returns the rights that the entries of a under its mask have together.
func union(a vfs.ACL) uint8 {
	var perm uint8
	for _, e := range a {
		if e.Tag.Named() || e.Tag == vfs.ACLGroupObj {
			perm |= e.Perm
		}
	}
	return perm
}

// put sets the entry e of a.
func put(a vfs.ACL, e vfs.ACLEntry) vfs.ACL {
	if i := a.Find(e.Tag, e.ID); i >= 0 {
		a[i].Perm = e.Perm
		return a
	}
	a = append(a, e)
	a.Sort()
	return a
}

// apply returns the ACLs that the commands cmds make of acls, which holds the
// access ACL and the default ACL of a file. An ACL that a command changes can
// miss an entry afterwards.
func apply(acls [2]vfs.ACL, cmds []command, dir bool, mode maskMode) [2]vfs.ACL {
	var out [2]vfs.ACL
	for k := range acls {
		out[k] = append(vfs.ACL(nil), acls[k]...)
	}
	var touched, maskSet [2]bool
	for _, c := range cmds {
		a := out[c.kind]
		touched[c.kind] = true
		switch c.act {
		case setEntry:
			perm := c.perm
			if c.execute && (dir || executable(a)) {
				perm |= 1
			}
			if c.tag == vfs.ACLMask {
				maskSet[c.kind] = true
			}
			a = put(a, vfs.ACLEntry{Tag: c.tag, ID: c.id, Perm: perm})
		case removeEntry:
			if c.tag == vfs.ACLMask {
				// The user wants no mask, so none comes back.
				maskSet[c.kind] = true
			}
			if i := a.Find(c.tag, c.id); i >= 0 {
				a = append(a[:i], a[i+1:]...)
			}
		case clearACL:
			a = nil
		case stripACL:
			// The group keeps only what the mask let it have.
			if m, g := a.Find(vfs.ACLMask, 0), a.Find(vfs.ACLGroupObj, 0); m >= 0 && g >= 0 {
				a[g].Perm &= a[m].Perm
			}
			kept := a[:0]
			for _, e := range a {
				if !e.Tag.Named() && e.Tag != vfs.ACLMask {
					kept = append(kept, e)
				}
			}
			a = kept
		}
		out[c.kind] = a
	}
	if def := out[vfs.DefaultACL]; touched[vfs.DefaultACL] && len(def) > 0 {
		for _, tag := range []vfs.ACLTag{vfs.ACLUserObj, vfs.ACLGroupObj, vfs.ACLOther} {
			if i := out[vfs.AccessACL].Find(tag, 0); i >= 0 && def.Find(tag, 0) < 0 {
				def = put(def, vfs.ACLEntry{Tag: tag, Perm: out[vfs.AccessACL][i].Perm})
			}
		}
		out[vfs.DefaultACL] = def
	}
	for k, a := range out {
		if !touched[k] {
			continue
		}
		named := false
		for _, e := range a {
			named = named || e.Tag.Named()
		}
		mask := a.Find(vfs.ACLMask, 0) >= 0
		switch {
		case !named && !mask:
		case mode == maskAlways, mode == maskAuto && !maskSet[k]:
			a = put(a, vfs.ACLEntry{Tag: vfs.ACLMask, Perm: union(a)})
		case named && !mask && !maskSet[k]:
			if i := a.Find(vfs.ACLGroupObj, 0); i >= 0 {
				a = put(a, vfs.ACLEntry{Tag: vfs.ACLMask, Perm: a[i].Perm})
			}
		}
		out[k] = a
	}
	return out
}

// executable reports whether an entry of a gives the right to execute.
func executable(a vfs.ACL) bool {
	for _, e := range a {
		if e.Perm&1 != 0 {
			return true
		}
	}
	return false
}
