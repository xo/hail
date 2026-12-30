package vfs

import (
	"io/fs"
	"slices"
	"syscall"
	"time"
)

// permitted reports whether the user of m has the permissions want on n
// by the access ACL of n, as Linux decides it. The caller holds m.mu, and n has
// an access ACL.
func (m *Mem) permitted(n *memNode, want fs.FileMode) bool {
	a := n.acl[AccessACL]
	mask := fs.FileMode(7)
	if i := a.Find(ACLMask, 0); i >= 0 {
		mask = fs.FileMode(a[i].Perm)
	}
	group := false
	for _, e := range a {
		perm := fs.FileMode(e.Perm)
		switch e.Tag {
		case ACLUserObj:
			if m.uid == n.uid {
				return perm&want == want
			}
		case ACLUser:
			if m.uid == int(e.ID) {
				return perm&mask&want == want
			}
		case ACLGroupObj, ACLGroup:
			gid := n.gid
			if e.Tag == ACLGroup {
				gid = int(e.ID)
			}
			if m.inGroup(gid) {
				group = true
				if perm&want == want {
					return mask&want == want
				}
			}
		case ACLOther:
			return !group && perm&want == want
		}
	}
	return false
}

// setMode puts the permission bits of n into its access ACL, as chmod(2) does:
// the bits of the group set the mask. The caller holds m.mu.
func (n *memNode) setMode() {
	a := slices.Clone(n.acl[AccessACL])
	for i := range a {
		perm := n.mode.Perm()
		switch a[i].Tag {
		case ACLUserObj:
			a[i].Perm = uint8(perm >> 6 & 7)
		case ACLMask:
			a[i].Perm = uint8(perm >> 3 & 7)
		case ACLGroupObj:
			if a.Find(ACLMask, 0) < 0 {
				a[i].Perm = uint8(perm >> 3 & 7)
			}
		case ACLOther:
			a[i].Perm = uint8(perm & 7)
		}
	}
	n.acl[AccessACL] = a
}

// inherit gives the new file n the default ACL of its directory dir. The mode
// of n takes away the rights that it does not have. The caller holds m.mu.
func (n *memNode) inherit(dir *memNode) {
	def := dir.acl[DefaultACL]
	if len(def) == 0 || n.isLink() {
		return
	}
	a := slices.Clone(def)
	perm := n.mode.Perm()
	for i := range a {
		switch a[i].Tag {
		case ACLUserObj:
			a[i].Perm &= uint8(perm >> 6 & 7)
		case ACLMask:
			a[i].Perm &= uint8(perm >> 3 & 7)
		case ACLGroupObj:
			if a.Find(ACLMask, 0) < 0 {
				a[i].Perm &= uint8(perm >> 3 & 7)
			}
		case ACLOther:
			a[i].Perm &= uint8(perm & 7)
		}
	}
	n.mode = n.mode&^fs.ModePerm | a.Mode()
	if !a.Minimal() {
		n.acl[AccessACL] = a
	}
	if n.isDir() {
		n.acl[DefaultACL] = slices.Clone(def)
	}
}

// setACL sets the ACL kind of n to acl, with the rules of Linux. The caller
// holds m.mu.
func (m *Mem) setACL(n *memNode, kind ACLKind, acl ACL) error {
	switch {
	case n.isLink():
		return syscall.ENOTSUP
	case m.uid != 0 && m.uid != n.uid:
		return syscall.EPERM
	case kind == DefaultACL && !n.isDir() && len(acl) > 0:
		return syscall.EACCES
	case len(acl) > 0 && acl.Check() >= 0:
		return syscall.EINVAL
	}
	acl = slices.Clone(acl)
	if kind == AccessACL && len(acl) > 0 {
		n.mode = n.mode&^fs.ModePerm | acl.Mode()
		if m.uid != 0 && !m.inGroup(n.gid) {
			n.mode &^= fs.ModeSetgid
		}
		if acl.Minimal() {
			acl = nil
		}
	}
	n.acl[kind] = acl
	n.ctime = time.Now()
	return nil
}

// getACL returns the ACL kind of n. The caller holds m.mu.
func (n *memNode) getACL(kind ACLKind) (ACL, error) {
	if n.isLink() {
		return nil, syscall.ENOTSUP
	}
	return slices.Clone(n.acl[kind]), nil
}

// aclKindOf returns the ACL that the extended attribute attr holds.
func aclKindOf(attr string) (ACLKind, bool) {
	switch attr {
	case aclAccessXattr:
		return AccessACL, true
	case aclDefaultXattr:
		return DefaultACL, true
	}
	return 0, false
}

// GetACL returns the ACL kind of the named file.
func (m *Mem) GetACL(name string, kind ACLKind, follow bool) (a ACL, err error) {
	err = m.withNode("getfacl", name, follow, func(n *memNode) (err error) {
		a, err = n.getACL(kind)
		return err
	})
	return a, err
}

// SetACL sets the ACL kind of the named file.
func (m *Mem) SetACL(name string, kind ACLKind, acl ACL, follow bool) error {
	return m.withNode("setfacl", name, follow, func(n *memNode) error { return m.setACL(n, kind, acl) })
}

// GetACL returns the ACL kind of the entry name of d.
func (d *memDir) GetACL(name string, kind ACLKind, follow bool) (a ACL, err error) {
	err = d.withNode("getfacl", name, follow, func(n *memNode) (err error) {
		a, err = n.getACL(kind)
		return err
	})
	return a, err
}

// SetACL sets the ACL kind of the entry name of d.
func (d *memDir) SetACL(name string, kind ACLKind, acl ACL, follow bool) error {
	return d.withNode("setfacl", name, follow, func(n *memNode) error { return d.m.setACL(n, kind, acl) })
}
