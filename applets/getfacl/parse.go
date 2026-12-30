package getfacl

import (
	"strings"

	"github.com/xo/hail/vfs"
)

// parser reads the entries of an ACL from the text of an option or from a line
// of a file.
type parser struct {
	names *names
	s     string
	pos   int
	// kind is the ACL of an entry without the prefix "default".
	kind vfs.ACLKind
	// prefix allows the prefix "default".
	prefix bool
	// remove says that the entries are to remove. They need no rights, and
	// rights is true when they can have some.
	remove, rights bool
}

// space skips white space.
func (p *parser) space() {
	for p.pos < len(p.s) && isSpace(p.s[p.pos]) {
		p.pos++
	}
}

// isSpace reports whether c is white space of C.
func isSpace(c byte) bool { return c == ' ' || c >= '\t' && c <= '\r' }

// tag reads the word at the start of an entry, and the white space after it.
// whole is false when more comes before the next colon or comma.
func (p *parser) tag() (w string, whole bool) {
	start := p.pos
	for p.pos < len(p.s) && !isSpace(p.s[p.pos]) && p.s[p.pos] != ':' && p.s[p.pos] != ',' {
		p.pos++
	}
	w = p.s[start:p.pos]
	p.space()
	return w, p.pos == len(p.s) || p.s[p.pos] == ':' || p.s[p.pos] == ','
}

// colon skips white space and one colon. It returns false when none is there.
func (p *parser) colon() bool {
	p.space()
	if p.pos < len(p.s) && p.s[p.pos] == ':' {
		p.pos++
		return true
	}
	return false
}

// entry reads one entry. When it returns false, pos is the place of the error,
// or the end of the text when something is missing there.
func (p *parser) entry() (command, bool) {
	c := command{kind: p.kind}
	if p.remove {
		c.act = removeEntry
	}
	start := p.pos
	// White space can stand before the prefix "default", and not before a tag.
	p.space()
	w, whole := p.tag()
	if p.prefix && whole && (w == "d" || w == "default") {
		c.kind = vfs.DefaultACL
		p.colon()
		start = p.pos
	}
	p.pos = start
	w, whole = p.tag()
	if !whole {
		w = ""
	}
	bare := false
	switch w {
	case "u", "user":
		c.tag = vfs.ACLUserObj
	case "g", "group":
		c.tag = vfs.ACLGroupObj
	case "m", "mask":
		c.tag = vfs.ACLMask
	case "o", "other":
		c.tag = vfs.ACLOther
	default:
		// The name of a user can stand without a tag.
		c.tag, bare = vfs.ACLUserObj, true
		p.pos = start
	}
	more := bare || p.colon()
	if more && (c.tag == vfs.ACLUserObj || c.tag == vfs.ACLGroupObj) {
		start = p.pos
		for p.pos < len(p.s) && p.s[p.pos] != ':' && p.s[p.pos] != ',' && p.s[p.pos] != '\n' {
			p.pos++
		}
		if q := strings.Trim(p.s[start:p.pos], space); q != "" {
			// The tag of a named entry is the next bit.
			c.tag <<= 1
			id, ok := p.names.id(c.tag, unescape(q))
			if !ok {
				p.pos = start
				return c, false
			}
			c.id = id
		}
		more = p.colon()
	} else if more {
		// The colon of an empty name is optional for the mask and for
		// the others.
		p.colon()
	}
	p.space()
	if !p.remove || p.rights {
		if !p.perm(&c, more) {
			return c, false
		}
	}
	return c, true
}

// perm reads the rights of the entry c. more is false when no colon came
// before them.
func (p *parser) perm(c *command, more bool) bool {
	if !more {
		return p.remove
	}
	start := p.pos
	if p.pos < len(p.s) && p.s[p.pos] >= '0' && p.s[p.pos] <= '7' {
		for p.pos < len(p.s) && p.s[p.pos] == '0' {
			p.pos++
		}
		if p.pos < len(p.s) && p.s[p.pos] > '0' && p.s[p.pos] <= '7' {
			c.perm = p.s[p.pos] - '0'
			p.pos++
		}
		return true
	}
	for ; p.pos < len(p.s); p.pos++ {
		bit := uint8(0)
		switch p.s[p.pos] {
		case 'r':
			bit = 4
		case 'w':
			bit = 2
		case 'x':
			bit = 1
		case 'X':
			if c.execute {
				return false
			}
			c.execute = true
			continue
		case '-':
			continue
		default:
			return p.pos > start || p.remove
		}
		if c.perm&bit != 0 {
			return false
		}
		c.perm |= bit
	}
	return p.pos > start || p.remove
}

// parseACL reads the ACL in s, whose entries have commas between them. When ok
// is false, at is the place of the error, from 1, or 0 when the end of s misses
// something.
func (p *parser) parseACL(s string) (cmds []command, at int, ok bool) {
	p.s, p.pos = s, 0
	for p.pos < len(s) {
		c, ok := p.entry()
		if ok {
			p.space()
			if p.pos == len(s) || s[p.pos] == ',' {
				cmds = append(cmds, c)
				p.pos++
				continue
			}
		}
		if p.pos >= len(s) {
			return nil, 0, false
		}
		return nil, p.pos + 1, false
	}
	return cmds, 0, true
}

// parseLine reads the entry in the line s of a file. A # starts a comment.
// empty is true for a line without an entry.
func (p *parser) parseLine(s string) (c command, empty, ok bool) {
	p.s, p.pos = s, 0
	p.space()
	if p.pos == len(s) || s[p.pos] == '#' {
		return command{}, true, true
	}
	c, ok = p.entry()
	p.space()
	return c, false, ok && (p.pos == len(s) || s[p.pos] == '#')
}
