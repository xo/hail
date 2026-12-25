package applet

import (
	"encoding/binary"
)

// This file decodes the structures passwd and group of the C library of
// macOS, for users_darwin.go. It builds on every system, so that its tests
// run on Linux.

// The sizes of the structures, from <pwd.h> and <grp.h>.
const (
	passwdSize = 72
	groupSize  = 32
)

// cMemory is the buffer that a function of the C library filled, and the
// address of its first byte. The pointers of a structure point into it.
type cMemory struct {
	buf  []byte
	base uint64
}

// from returns the bytes that start at the address p, or nil when p is not
// in the buffer.
func (m cMemory) from(p uint64) []byte {
	if p < m.base || p-m.base >= uint64(len(m.buf)) {
		return nil
	}
	return m.buf[p-m.base:]
}

// text returns the string whose address st holds at the offset off.
func (m cMemory) text(st []byte, off int) string {
	return cText(m.from(binary.LittleEndian.Uint64(st[off:])))
}

// decodePasswd returns the user of the structure passwd st.
func decodePasswd(st []byte, m cMemory) User {
	return User{
		Name:  m.text(st, 0),
		UID:   int(binary.LittleEndian.Uint32(st[16:])),
		GID:   int(binary.LittleEndian.Uint32(st[20:])),
		Gecos: m.text(st, 40),
		Home:  m.text(st, 48),
		Shell: m.text(st, 56),
	}
}

// decodeGroup returns the group of the structure group st.
func decodeGroup(st []byte, m cMemory) Group {
	g := Group{Name: m.text(st, 0), GID: int(binary.LittleEndian.Uint32(st[16:]))}
	for list := m.from(binary.LittleEndian.Uint64(st[24:])); len(list) >= 8; list = list[8:] {
		p := binary.LittleEndian.Uint64(list)
		if p == 0 {
			break
		}
		g.Members = append(g.Members, cText(m.from(p)))
	}
	return g
}
