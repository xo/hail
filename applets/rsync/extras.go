package rsync

import (
	"cmp"
	"crypto/md5"
	"encoding/binary"
	"errors"
	"io/fs"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/xo/hail/vfs"
)

// This file holds what -A and -X keep: the access control lists of POSIX,
// which Linux stores in two attributes, and the extended attributes.

// The parts of an access control list on the wire.
const (
	aclUser = 1 << iota
	aclGroup
	aclMask
	aclOther
	aclNames
)

// aclEntry is a named user or group of an access control list.
type aclEntry struct {
	id   int32
	perm uint8
	user bool
}

// acl is an access control list. A part that is not there has the value
// aclNone.
type acl struct {
	user, group, mask, other uint8
	names                    []aclEntry
}

const aclNone = 0xff

func emptyACL() acl { return acl{user: aclNone, group: aclNone, mask: aclNone, other: aclNone} }

// The names and the format of the attributes of Linux.
const (
	aclAccess  = "system.posix_acl_access"
	aclDefault = "system.posix_acl_default"
	maxACL     = 64 << 10
)

// decodeACL reads the value of the attribute of Linux.
func decodeACL(b []byte) (acl, bool) {
	a := emptyACL()
	if len(b) < 4 || (len(b)-4)%8 != 0 || binary.LittleEndian.Uint32(b) != 2 {
		return a, false
	}
	for b = b[4:]; len(b) >= 8; b = b[8:] {
		perm := uint8(binary.LittleEndian.Uint16(b[2:]) & 7)
		id := int32(binary.LittleEndian.Uint32(b[4:]))
		switch binary.LittleEndian.Uint16(b) {
		case 1:
			a.user = perm
		case 2:
			a.names = append(a.names, aclEntry{id, perm, true})
		case 4:
			a.group = perm
		case 8:
			a.names = append(a.names, aclEntry{id, perm, false})
		case 16:
			a.mask = perm
		case 32:
			a.other = perm
		default:
			return a, false
		}
	}
	return a, true
}

// encode returns the value of the attribute of Linux.
func (a *acl) encode() []byte {
	b := binary.LittleEndian.AppendUint32(nil, 2)
	put := func(tag uint16, perm uint8, id uint32) {
		if perm == aclNone {
			return
		}
		b = binary.LittleEndian.AppendUint16(b, tag)
		b = binary.LittleEndian.AppendUint16(b, uint16(perm))
		b = binary.LittleEndian.AppendUint32(b, id)
	}
	names := slices.Clone(a.names)
	slices.SortFunc(names, func(x, y aclEntry) int { return cmp.Compare(uint32(x.id), uint32(y.id)) })
	named := func(user bool, tag uint16) {
		for _, n := range names {
			if n.user == user {
				put(tag, n.perm, uint32(n.id))
			}
		}
	}
	const none = ^uint32(0)
	put(1, a.user, none)
	named(true, 2)
	put(4, a.group, none)
	named(false, 8)
	put(16, a.mask, none)
	put(32, a.other, none)
	return b
}

// extras holds the lists that the entries point into. The mutex guards them,
// because the reader adds to them while the generator uses them.
type extras struct {
	mu     sync.Mutex
	access []acl
	deflt  []acl
	attrs  []*attrSet
	// index finds what went out already.
	index [3]map[string]int32
	// seen finds the lists that the sender has already.
	seen [3]map[string]int32
}

// attr is an extended attribute.
type attr struct {
	name string
	size int
	// data is the value, or its MD5 when digest is true.
	data   string
	digest bool
}

// attrSet holds the attributes of a file, in the order of the wire.
type attrSet struct {
	attrs []attr
	// asked holds the numbers of the values that the generator asked for.
	// The files that share the set get the value from here.
	asked map[int32]bool
}

// The limits of the attributes.
const (
	fullAttr     = 32
	maxAttr      = 16 << 20
	maxAttrName  = 256
	maxAttrs     = 64 << 10
	maxAllAttrs  = 64 << 20
	statAttr     = "user.rsync."
	digestOfAttr = md5.Size
)

// xattrsAt returns the attributes of the directory of the path p, and the
// name to ask for.
func (t *tree) xattrsAt(p string) (vfs.Xattrs, string, error) {
	if p == "." || p == "" {
		x, ok := vfs.XattrsOf(t.top)
		if !ok {
			return nil, "", errors.ErrUnsupported
		}
		return x, ".", nil
	}
	d, base, err := t.at(p)
	if err != nil {
		return nil, "", err
	}
	x, ok := vfs.XattrsOf(d)
	if !ok {
		return nil, "", errors.ErrUnsupported
	}
	return x, base, nil
}

// noAttr reports whether err says that there is no attribute, or that the
// file system has none.
func noAttr(err error) bool {
	return errors.Is(err, vfs.ErrNoXattr) || errors.Is(err, errors.ErrUnsupported)
}

// getACL reads an access control list of the file p. For a file without one,
// it returns the list that the mode m means, or an empty default list.
func (t *tree) getACL(p, name string, m uint32) (acl, error) {
	x, base, err := t.xattrsAt(p)
	if err != nil {
		return emptyACL(), err
	}
	b, err := x.Getxattr(base, name, false)
	switch {
	case err == nil && len(b) > 0:
		a, ok := decodeACL(b)
		if !ok {
			return a, errors.New("wrong access control list")
		}
		return a, nil
	case err != nil && !noAttr(err):
		return emptyACL(), err
	}
	if name == aclDefault {
		return emptyACL(), nil
	}
	return modeACL(m), nil
}

// modeACL returns the access control list that the mode m means.
func modeACL(m uint32) acl {
	return acl{user: uint8(m >> 6 & 7), group: uint8(m >> 3 & 7), mask: aclNone, other: uint8(m & 7)}
}

// intern returns the number of the list whose form on the wire is b, and
// false when it did not go out yet.
func (x *extras) intern(kind int, b []byte) (int32, bool) {
	if x.index[kind] == nil {
		x.index[kind] = map[string]int32{}
	}
	if n, ok := x.index[kind][string(b)]; ok {
		return n, true
	}
	n := int32(len(x.index[kind]))
	x.index[kind][string(b)] = n
	return n, false
}

// appendACL adds the access control lists of e, which the walk read.
func (s *session) appendACL(b []byte, e *entry) []byte {
	b = s.appendOneACL(b, 0, s.extras.access[e.acl], e.mode)
	if e.isDir() {
		b = s.appendOneACL(b, 1, s.extras.deflt[e.defaultACL], 0)
	}
	return b
}

func (s *session) appendOneACL(b []byte, kind int, a acl, m uint32) []byte {
	if kind == 0 {
		// The other side takes these parts from the mode.
		a.user, a.other = aclNone, aclNone
		if a.mask == aclNone {
			a.group = aclNone
		} else if uint32(a.mask) == m>>3&7 {
			a.mask = aclNone
		}
	}
	var p []byte
	flags := byte(0)
	for i, v := range []uint8{a.user, a.group, a.mask, a.other} {
		if v != aclNone {
			flags |= 1 << i
			p = appendVarint(p, int32(v))
		}
	}
	key := append([]byte{flags}, p...)
	for _, n := range a.names {
		key = binary.LittleEndian.AppendUint32(key, uint32(n.id))
		key = append(key, n.perm, pick(n.user, "u", "g")[0])
	}
	if n, ok := s.extras.intern(kind, key); ok {
		return appendVarint(b, n+1)
	}
	if len(a.names) > 0 {
		flags |= aclNames
		p = appendVarint(p, int32(len(a.names)))
		for _, n := range a.names {
			ids, sent := s.users, s.codec.users
			v := int32(n.perm) << 2
			if n.user {
				v |= 2
			} else {
				ids, sent = s.groups, s.codec.groups
			}
			name := ""
			if s.steps && !s.o.numeric && !sent[n.id] {
				sent[n.id] = true
				name = ids.name(n.id)
			} else if !s.steps {
				ids.use(n.id)
			}
			if name != "" {
				v |= 1
			}
			p = appendVarint(appendVarint(p, n.id), v)
			if name != "" {
				p = append(append(p, byte(len(name))), name...)
			}
		}
	}
	return append(append(b, 0, flags), p...)
}

// readACL reads the access control lists of e.
func (s *session) readACL(e *entry) {
	e.acl = s.readOneACL(&s.extras.access)
	if e.isDir() {
		e.defaultACL = s.readOneACL(&s.extras.deflt)
	}
}

func (s *session) readOneACL(list *[]acl) int32 {
	in := s.conn
	n := in.readVarint()
	if n < 0 || int(n) > len(*list) {
		failf(exitStream, "wrong index %d of an access control list", n)
	}
	if n > 0 {
		return n - 1
	}
	flags := in.readByte()
	a := emptyACL()
	perm := func(bit byte, p *uint8) {
		if flags&bit != 0 {
			*p = uint8(in.readCount("permission", 7))
		}
	}
	perm(aclUser, &a.user)
	perm(aclGroup, &a.group)
	perm(aclMask, &a.mask)
	perm(aclOther, &a.other)
	if flags&aclNames != 0 {
		for range in.readCount("size of an access control list", maxACL) {
			id := in.readVarint()
			v := in.readCount("permission", 31)
			ent := aclEntry{id: id, perm: uint8(v >> 2), user: v&2 != 0}
			if v&1 != 0 {
				name := in.readString(int(in.readByte()))
				if ent.user {
					s.users.learn(id, name)
				} else {
					s.groups.learn(id, name)
				}
			}
			a.names = append(a.names, ent)
		}
	}
	s.extras.mu.Lock()
	defer s.extras.mu.Unlock()
	*list = append(*list, a)
	return int32(len(*list) - 1)
}

// wantACL returns the access control list that a file with the mode m gets,
// with the numbers of this side. The second value is false when the mode
// says all of it.
func (s *session) wantACL(n int32, deflt bool, m uint32) (acl, bool) {
	s.extras.mu.Lock()
	list := s.extras.access
	if deflt {
		list = s.extras.deflt
	}
	a := list[n]
	s.extras.mu.Unlock()
	names := make([]aclEntry, 0, len(a.names))
	for _, e := range a.names {
		if e.user {
			e.id = s.users.here(e.id)
		} else {
			e.id = s.groups.here(e.id)
		}
		names = append(names, e)
	}
	a.names = names
	if deflt {
		if a.user == aclNone && a.group == aclNone && a.other == aclNone && len(names) == 0 {
			return a, false
		}
		if len(names) > 0 && a.mask == aclNone {
			a.mask = 7
		}
		return a, true
	}
	w := modeACL(m)
	if len(names) == 0 && a.mask == aclNone {
		return w, false
	}
	w.names, w.mask = names, a.mask
	if a.mask == aclNone {
		w.mask = w.group
	}
	if a.group != aclNone {
		w.group = a.group
	}
	return w, true
}

// beyond returns what a says that the mode m of its file does not.
func (a acl) beyond(m uint32) acl {
	a.user, a.other = aclNone, aclNone
	if len(a.names) == 0 && a.mask == aclNone {
		a.group = aclNone
	}
	if a.mask != aclNone && uint32(a.mask) == m>>3&7 {
		a.mask = aclNone
	}
	return a
}

func (a acl) equal(b acl) bool { return string(a.encode()) == string(b.encode()) }

// keepsAttr reports whether the attribute name takes part in the transfer.
func (s *session) keepsAttr(name string) bool {
	if strings.HasPrefix(name, statAttr) {
		return false
	}
	if s.rules.xattrRules() {
		return !s.rules.xattrExcluded(name)
	}
	if runtime.GOOS == "darwin" {
		return true
	}
	if !s.root {
		return strings.HasPrefix(name, "user.")
	}
	return !strings.HasPrefix(name, "system.")
}

// getAttrs reads the attributes of the file p, in the order of their names.
func (s *session) getAttrs(t *tree, p string) ([]attr, error) {
	x, base, err := t.xattrsAt(p)
	if err != nil {
		if noAttr(err) {
			return nil, nil
		}
		return nil, err
	}
	return s.attrsOf(x, base)
}

// attrsOf reads the attributes of the file base of x, which can be nil.
func (s *session) attrsOf(x vfs.Xattrs, base string) ([]attr, error) {
	if x == nil {
		return nil, nil
	}
	names, err := x.Listxattr(base, false)
	if err != nil {
		if noAttr(err) {
			return nil, nil
		}
		return nil, err
	}
	slices.Sort(names)
	var out []attr
	for _, name := range names {
		if !s.keepsAttr(name) {
			continue
		}
		v, err := x.Getxattr(base, name, false)
		if err != nil {
			if noAttr(err) {
				continue
			}
			return nil, err
		}
		out = append(out, attr{name: name, size: len(v), data: string(v)})
	}
	return out, nil
}

// brief returns a with a digest in place of a long value.
func (a attr) brief() attr {
	if len(a.data) > fullAttr && !a.digest {
		sum := md5.Sum([]byte(a.data))
		a.data, a.digest = string(sum[:]), true
	}
	return a
}

// appendXattrs adds the attributes of e, which the walk read.
func (s *session) appendXattrs(b []byte, e *entry) []byte {
	set := s.extras.attrs[e.xattr]
	p := appendVarint(nil, int32(len(set.attrs)))
	for _, a := range set.attrs {
		p = appendVarint(p, int32(len(a.name)+1))
		p = appendVarint(p, int32(a.size))
		p = append(append(p, a.name...), 0)
		p = append(p, a.data...)
	}
	if n, ok := s.extras.intern(2, p); ok {
		return appendVarint(b, n+1)
	}
	return append(append(b, 0), p...)
}

// readXattrs reads the attributes of an entry, and returns the index of the
// set.
func (s *session) readXattrs() int32 {
	in := s.conn
	n := in.readVarint()
	if n < 0 || int(n) > len(s.extras.attrs) {
		failf(exitStream, "wrong index %d of extended attributes", n)
	}
	if n > 0 {
		return n - 1
	}
	set := &attrSet{}
	for range in.readCount("number of extended attributes", maxAttrs) {
		name := in.readCount("length of the name of an attribute", maxAttrName)
		size := in.readCount("size of an attribute", maxAttr)
		if name < 2 {
			failf(exitStream, "an extended attribute has no name")
		}
		a := attr{size: size}
		a.name = strings.TrimSuffix(in.readString(name), "\x00")
		if strings.IndexByte(a.name, 0) >= 0 || len(a.name) != name-1 {
			failf(exitStream, "wrong name of an extended attribute")
		}
		if size > fullAttr {
			a.digest, size = true, digestOfAttr
		}
		a.data = in.readString(size)
		set.attrs = append(set.attrs, a)
	}
	s.extras.mu.Lock()
	defer s.extras.mu.Unlock()
	s.extras.attrs = append(s.extras.attrs, set)
	return int32(len(s.extras.attrs) - 1)
}

// wanted returns the attributes that a file gets. missing holds the numbers,
// from 1 on, of the ones whose value the other side has to send, because the
// file have does not have them.
func (s *session) wanted(n int32, have []attr) (want []attr, missing []int32, changed bool) {
	s.extras.mu.Lock()
	defer s.extras.mu.Unlock()
	count := 0
	for i, a := range s.extras.attrs[n].attrs {
		if !s.keepsAttr(a.name) {
			continue
		}
		count++
		k := slices.IndexFunc(have, func(h attr) bool { return h.name == a.name })
		if k >= 0 && have[k].size == a.size && (!a.digest && have[k].data == a.data || a.digest && have[k].brief().data == a.data) {
			want = append(want, have[k])
			continue
		}
		changed = true
		if a.digest {
			missing = append(missing, int32(i+1))
		}
		want = append(want, a)
	}
	for _, h := range have {
		if !slices.ContainsFunc(want, func(a attr) bool { return a.name == h.name }) {
			changed = true
		}
	}
	return want, missing, changed || count != len(have)
}

// setAttrs gives the file p the attributes want in place of have. It leaves
// out a value that is not there yet.
func (s *session) setAttrs(t *tree, p string, want, have []attr) error {
	x, base, err := t.xattrsAt(p)
	if err != nil {
		if noAttr(err) && len(want) == 0 {
			return nil
		}
		return err
	}
	old, statErr := t.lstat(p)
	var first error
	for _, a := range want {
		if a.digest || slices.ContainsFunc(have, func(h attr) bool { return h.name == a.name && h.data == a.data && !h.digest }) {
			continue
		}
		if err := x.Setxattr(base, a.name, []byte(a.data), false); err != nil && first == nil {
			first = err
		}
	}
	for _, h := range have {
		if slices.ContainsFunc(want, func(a attr) bool { return a.name == h.name }) {
			continue
		}
		if err := x.Removexattr(base, h.name, false); err != nil && !noAttr(err) && first == nil {
			first = err
		}
	}
	if statErr == nil {
		if err := t.keepTime(p, old.mtime); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// keepTime gives the file p its time back after a change of its attributes. On
// NetBSD, such a change also sets the time of the file.
func (t *tree) keepTime(p string, mtime stamp) error {
	now, err := t.lstat(p)
	if err != nil || now.mtime == mtime {
		return err
	}
	d, base := t.top, "."
	if p != "." && p != "" {
		if d, base, err = t.at(p); err != nil {
			return err
		}
	}
	return d.Chtimes(base, time.Time{}, time.Unix(mtime.sec, int64(mtime.nsec)))
}

// writeRequest asks for the attributes with the numbers list.
func (s *session) writeRequest(list []int32) {
	prev := int32(0)
	var b []byte
	for _, n := range list {
		b = appendVarint(b, n-prev)
		prev = n
	}
	s.conn.write(append(b, 0))
}

// readRequest reads the numbers of the attributes that the other side wants.
func (s *session) readRequest(e *entry) []int32 {
	var list []int32
	n := int32(0)
	most := int32(len(s.extras.attrs[e.xattr].attrs))
	for {
		d := s.conn.readVarint()
		if d == 0 {
			return list
		}
		if d < 0 || d > most-n {
			failf(exitStream, "wrong number of an extended attribute")
		}
		n += d
		list = append(list, n)
	}
}

// readValues reads the values of attributes of e that the other side sends.
func (s *session) readValues(e *entry) {
	in := s.conn
	n := int32(0)
	for {
		d := in.readVarint()
		if d == 0 {
			return
		}
		s.extras.mu.Lock()
		set := s.extras.attrs[e.xattr]
		s.extras.mu.Unlock()
		if d < 0 || int(d) > len(set.attrs)-int(n) {
			failf(exitStream, "wrong number of an extended attribute")
		}
		n += d
		size := in.readCount("size of an attribute", maxAttr)
		v := in.readString(size)
		s.extras.mu.Lock()
		a := &set.attrs[n-1]
		if a.digest && len(v) == a.size {
			if sum := md5.Sum([]byte(v)); string(sum[:]) == a.data {
				a.data, a.digest = v, false
			}
		}
		s.extras.mu.Unlock()
	}
}

// writeValues sends the values of the attributes list of e.
func (s *session) writeValues(e *entry, list []int32) {
	prev := int32(0)
	set := s.extras.attrs[e.xattr]
	for _, n := range list {
		a := set.attrs[n-1]
		var v []byte
		if x, base, err := e.src.xattrs(e); err == nil {
			v, err = x.Getxattr(base, a.name, false)
			if err != nil {
				v = nil
				if !noAttr(err) && !errors.Is(err, fs.ErrNotExist) {
					s.fileError(exitPartial, err, "failed to read the extended attribute %s of %s", s.show(a.name), s.quote(e))
				}
			}
		}
		b := appendVarint(appendVarint(nil, n-prev), int32(len(v)))
		s.conn.write(append(b, v...))
		prev = n
	}
	s.conn.writeByte(0)
}

// keepACL returns the index of the list a, for the sender.
func (x *extras) keepACL(kind int, a acl) int32 {
	if x.seen[kind] == nil {
		x.seen[kind] = map[string]int32{}
	}
	key := string(a.encode())
	if n, ok := x.seen[kind][key]; ok {
		return n
	}
	list := &x.access
	if kind == 1 {
		list = &x.deflt
	}
	n := int32(len(*list))
	*list = append(*list, a)
	x.seen[kind][key] = n
	return n
}

// keepAttrs returns the index of the attributes list, for the sender.
func (x *extras) keepAttrs(list []attr) int32 {
	if x.seen[2] == nil {
		x.seen[2] = map[string]int32{}
	}
	var b []byte
	for _, a := range list {
		b = appendVarint(append(append(b, a.name...), 0), int32(a.size))
		b = append(b, a.data...)
	}
	if n, ok := x.seen[2][string(b)]; ok {
		return n
	}
	n := int32(len(x.attrs))
	x.attrs = append(x.attrs, &attrSet{attrs: list})
	x.seen[2][string(b)] = n
	return n
}

// ask returns those of the numbers list of the set n that nobody asked for yet.
func (x *extras) ask(n int32, list []int32) []int32 {
	x.mu.Lock()
	defer x.mu.Unlock()
	set := x.attrs[n]
	var out []int32
	for _, i := range list {
		if !set.asked[i] {
			if set.asked == nil {
				set.asked = map[int32]bool{}
			}
			set.asked[i] = true
			out = append(out, i)
		}
	}
	return out
}

// set returns the attributes with the index n.
func (x *extras) set(n int32) []attr {
	x.mu.Lock()
	defer x.mu.Unlock()
	if n < 0 || int(n) >= len(x.attrs) {
		return nil
	}
	return x.attrs[n].attrs
}
