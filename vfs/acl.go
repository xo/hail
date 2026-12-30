package vfs

import (
	"encoding/binary"
	"errors"
	"io/fs"
	"slices"
	"syscall"
)

// ErrOtherACL is the error of a file system whose access control lists are of
// another kind than those of POSIX, such as NFSv4 on ZFS. Such a list can
// give or refuse a right that the mode of the file does not show.
var ErrOtherACL = errors.New("the ACLs of this file system are not of POSIX")

// ACLTag says to whom an entry of an [ACL] gives its rights. The values are
// those of Linux, FreeBSD and NetBSD.
type ACLTag uint16

// The tags of the entries of an [ACL].
const (
	// ACLUserObj is the owner of the file.
	ACLUserObj ACLTag = 0x01
	// ACLUser is the user with the number of the entry.
	ACLUser ACLTag = 0x02
	// ACLGroupObj is the group of the file.
	ACLGroupObj ACLTag = 0x04
	// ACLGroup is the group with the number of the entry.
	ACLGroup ACLTag = 0x08
	// ACLMask is the most that the entries of ACLUser, ACLGroupObj and
	// ACLGroup give.
	ACLMask ACLTag = 0x10
	// ACLOther is every other user.
	ACLOther ACLTag = 0x20
)

// Named reports whether an entry of the tag t has the number of a user or of
// a group.
func (t ACLTag) Named() bool { return t == ACLUser || t == ACLGroup }

// aclNoID is the number of an entry whose tag needs none.
const aclNoID = 1<<32 - 1

// ACLEntry is one entry of an [ACL].
type ACLEntry struct {
	Tag ACLTag
	// Perm holds the rights: 4 to read, 2 to write and 1 to execute.
	Perm uint8
	// ID is the number of the user or of the group, or 0 for a tag that is
	// not [ACLTag.Named].
	ID uint32
}

// ACL is an access control list of POSIX, in the order that the kernel
// takes: by tag, and then by number.
type ACL []ACLEntry

// Sort puts the entries of a into the order of an ACL.
func (a ACL) Sort() {
	slices.SortStableFunc(a, func(x, y ACLEntry) int {
		if x.Tag != y.Tag {
			return int(x.Tag) - int(y.Tag)
		}
		switch {
		case x.ID < y.ID:
			return -1
		case x.ID > y.ID:
			return 1
		}
		return 0
	})
}

// Find returns the index of the entry with the tag tag and the number id, or
// -1.
func (a ACL) Find(tag ACLTag, id uint32) int {
	return slices.IndexFunc(a, func(e ACLEntry) bool {
		return e.Tag == tag && (e.ID == id || !tag.Named())
	})
}

// Check returns the index of the first entry of a that is wrong, or the
// length of a when an entry is missing at the end. It returns -1 for a valid
// ACL. A valid ACL has one entry each of ACLUserObj, ACLGroupObj and
// ACLOther, and one of ACLMask when an entry is named.
func (a ACL) Check() int {
	order := []ACLTag{ACLUserObj, ACLUser, ACLGroupObj, ACLGroup, ACLMask, ACLOther}
	i, named := 0, false
	for _, tag := range order {
		start := i
		for i < len(a) && a[i].Tag == tag {
			if a[i].Perm > 7 || i > start && (!tag.Named() || a[i].ID < a[i-1].ID) {
				return i
			}
			i++
		}
		found := i > start
		if tag.Named() {
			named = named || found
		} else if !found && (tag != ACLMask || named) {
			return i
		}
	}
	if i < len(a) {
		return i
	}
	return -1
}

// Minimal reports whether the mode of a file holds all that the valid ACL a
// says: a has no named entry and no mask.
func (a ACL) Minimal() bool { return len(a) == 3 }

// Mode returns the nine permission bits that the valid ACL a gives a file.
// The bits of the group are those of the mask, when a has one.
func (a ACL) Mode() fs.FileMode {
	var mode, group fs.FileMode
	masked := false
	for _, e := range a {
		perm := fs.FileMode(e.Perm & 7)
		switch e.Tag {
		case ACLUserObj:
			mode |= perm << 6
		case ACLGroupObj:
			if !masked {
				group = perm
			}
		case ACLMask:
			group, masked = perm, true
		case ACLOther:
			mode |= perm
		}
	}
	return mode | group<<3
}

// ModeACL returns the ACL of three entries that says what mode says.
func ModeACL(mode fs.FileMode) ACL {
	return ACL{
		{Tag: ACLUserObj, Perm: uint8(mode >> 6 & 7)},
		{Tag: ACLGroupObj, Perm: uint8(mode >> 3 & 7)},
		{Tag: ACLOther, Perm: uint8(mode & 7)},
	}
}

// ACLKind names one of the two access control lists of a file.
type ACLKind int

const (
	// AccessACL is the list that decides who can use the file.
	AccessACL ACLKind = iota
	// DefaultACL is the list of a directory that a new file in it takes.
	DefaultACL
)

// ACLs reads and changes the access control lists of POSIX of files. As for
// [Xattrs], a file system gives it for its names, and a [Dir] can give it for
// its entries, so that a walk does not leave its tree. When follow is false,
// an operation on a symbolic link fails, and never reaches the file that the
// link names.
//
// The errors are of type [*fs.PathError]. They wrap [syscall.ENOTSUP] for a
// file system without ACLs, whose modes then say who can use a file, and
// [ErrOtherACL] for one with ACLs of another kind. An error that is
// [errors.ErrUnsupported] itself, and no error number, says that hail cannot
// reach the ACLs of that kind of file on this system.
type ACLs interface {
	// GetACL returns an ACL of the file. It returns none, and no error, for
	// a file that has only a mode, and for a directory with no default ACL.
	GetACL(name string, kind ACLKind, follow bool) (ACL, error)
	// SetACL sets an ACL of the file to acl, which must be valid. An access
	// ACL sets the mode of the file too. An empty default ACL is removed.
	SetACL(name string, kind ACLKind, acl ACL, follow bool) error
}

// ACLsOf returns the part of fsys that reads and changes access control
// lists, where fsys is an [fs.FS] or a [Dir]. ok is false when hail reads none,
// as for the files of macOS, OpenBSD and Windows.
func ACLsOf(fsys any) (a ACLs, ok bool) {
	a, ok = fsys.(ACLs)
	return a, ok
}

// The extended attributes of Linux that hold the ACLs of a file.
const (
	aclAccessXattr  = "system.posix_acl_access"
	aclDefaultXattr = "system.posix_acl_default"
)

// aclXattr returns the attribute of Linux that holds the ACL kind.
func aclXattr(kind ACLKind) string {
	if kind == DefaultACL {
		return aclDefaultXattr
	}
	return aclAccessXattr
}

// The format of the attributes: a version of four bytes, and then eight
// bytes for each entry. Each number is little-endian on every system.
const (
	aclXattrVersion = 2
	aclXattrHeader  = 4
	aclXattrEntry   = 8
)

// marshalXattr returns the ACL a as an attribute of Linux holds it.
func (a ACL) marshalXattr() []byte {
	le := binary.LittleEndian
	b := le.AppendUint32(make([]byte, 0, aclXattrHeader+aclXattrEntry*len(a)), aclXattrVersion)
	for _, e := range a {
		id := uint32(aclNoID)
		if e.Tag.Named() {
			id = e.ID
		}
		b = le.AppendUint16(b, uint16(e.Tag))
		b = le.AppendUint16(b, uint16(e.Perm))
		b = le.AppendUint32(b, id)
	}
	return b
}

// unmarshalXattr returns the ACL that the attribute b of Linux holds. It
// fails with the errors of the kernel: ENOTSUP for another version, and
// EINVAL for a bad length or a bad entry.
func unmarshalXattr(b []byte) (ACL, error) {
	le := binary.LittleEndian
	switch {
	case len(b) < aclXattrHeader || (len(b)-aclXattrHeader)%aclXattrEntry != 0:
		return nil, syscall.EINVAL
	case le.Uint32(b) != aclXattrVersion:
		return nil, syscall.ENOTSUP
	}
	var a ACL
	for b = b[aclXattrHeader:]; len(b) > 0; b = b[aclXattrEntry:] {
		e := ACLEntry{Tag: ACLTag(le.Uint16(b)), Perm: uint8(le.Uint16(b[2:]) & 7)}
		if le.Uint16(b[2:]) > 7 {
			return nil, syscall.EINVAL
		}
		if e.Tag.Named() {
			e.ID = le.Uint32(b[4:])
		}
		a = append(a, e)
	}
	// The kernel does not sort the numbers of the users and the groups.
	a.Sort()
	if len(a) > 0 && a.Check() >= 0 {
		return nil, syscall.EINVAL
	}
	return a, nil
}

// The layout of struct acl of FreeBSD and NetBSD, from sys/acl.h: the most
// entries that it can hold, the number of its entries, four spare numbers,
// and then the entries. An entry has a tag, a number, the rights, and the
// type and the flags of an NFSv4 entry, which the lists of POSIX do not use.
// Each number has the byte order of the processor.
const (
	aclMaxEntries = 254
	aclHeader     = 24
	aclEntry      = 16
	aclSize       = aclHeader + aclMaxEntries*aclEntry
)

// marshalStruct returns the struct acl of FreeBSD and NetBSD that holds a. It
// fails with ENOSPC when a has too many entries.
func (a ACL) marshalStruct(order binary.ByteOrder) ([]byte, error) {
	if len(a) > aclMaxEntries {
		return nil, syscall.ENOSPC
	}
	b := make([]byte, aclSize)
	order.PutUint32(b, aclMaxEntries)
	order.PutUint32(b[4:], uint32(len(a)))
	for i, e := range a {
		id := uint32(aclNoID)
		if e.Tag.Named() {
			id = e.ID
		}
		p := b[aclHeader+i*aclEntry:]
		order.PutUint32(p, uint32(e.Tag))
		order.PutUint32(p[4:], id)
		order.PutUint32(p[8:], uint32(e.Perm))
	}
	return b, nil
}

// unmarshalStruct returns the ACL in the struct acl b of FreeBSD or NetBSD.
func unmarshalStruct(b []byte, order binary.ByteOrder) (ACL, error) {
	if len(b) < aclHeader {
		return nil, syscall.EINVAL
	}
	n := order.Uint32(b[4:])
	if n > aclMaxEntries || int(n) > (len(b)-aclHeader)/aclEntry {
		return nil, syscall.EINVAL
	}
	var a ACL
	for i := range int(n) {
		p := b[aclHeader+i*aclEntry:]
		tag, perm := order.Uint32(p), order.Uint32(p[8:])
		if tag > uint32(ACLOther) || perm > 7 {
			return nil, syscall.EINVAL
		}
		e := ACLEntry{Tag: ACLTag(tag), Perm: uint8(perm)}
		if e.Tag.Named() {
			e.ID = order.Uint32(p[4:])
		}
		a = append(a, e)
	}
	a.Sort()
	if len(a) > 0 && a.Check() >= 0 {
		return nil, syscall.EINVAL
	}
	return a, nil
}
