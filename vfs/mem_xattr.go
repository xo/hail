package vfs

import (
	"cmp"
	"io/fs"
	"maps"
	"slices"
	"strings"
	"syscall"
	"time"
)

// The limits of the extended attributes of Linux: the length of a name, the
// length of a value, and the bytes that the attributes of one file of a
// [Mem] take together.
const (
	memXattrName  = 255
	memXattrValue = 64 << 10
	memXattrTotal = 1 << 20
)

// xattrAccess checks whether the user of m can read or write the attribute
// attr of n, as Linux does on tmpfs. The caller holds m.mu.
func (m *Mem) xattrAccess(n *memNode, attr string, write bool) error {
	if attr == "" || len(attr) > memXattrName {
		return syscall.ERANGE
	}
	space, rest, ok := strings.Cut(attr, ".")
	switch {
	case !ok || space != "user" && space != "trusted" && space != "security":
		return syscall.ENOTSUP
	case rest == "" || strings.IndexByte(attr, 0) >= 0:
		return syscall.EINVAL
	}
	want, deny := fs.FileMode(permRead), error(ErrNoXattr)
	if write {
		want, deny = permWrite, syscall.EPERM
	}
	switch {
	case space == "trusted" && m.uid != 0, space == "security" && write && m.uid != 0:
		return deny
	case space == "user" && !n.mode.IsRegular() && !n.isDir():
		return deny
	case space == "user" && write && n.isDir() && n.mode&fs.ModeSticky != 0 && m.uid != 0 && m.uid != n.uid:
		return syscall.EPERM
	case space == "user" && !m.can(n, want):
		return syscall.EACCES
	}
	return nil
}

// listxattr returns the names of the attributes of n that the user of m
// sees. The caller holds m.mu.
func (m *Mem) listxattr(n *memNode) []string {
	var names []string
	for _, a := range slices.Sorted(maps.Keys(n.xattrs)) {
		if m.uid == 0 || !strings.HasPrefix(a, "trusted.") {
			names = append(names, a)
		}
	}
	for kind := range ACLKind(len(n.acl)) {
		if len(n.acl[kind]) > 0 {
			names = append(names, aclXattr(kind))
		}
	}
	slices.Sort(names)
	return names
}

// getxattr returns the value of the attribute attr of n. The caller holds
// m.mu.
func (m *Mem) getxattr(n *memNode, attr string) ([]byte, error) {
	if kind, ok := aclKindOf(attr); ok {
		a, err := n.getACL(kind)
		if err != nil || len(a) == 0 {
			return nil, cmp.Or(err, ErrNoXattr)
		}
		return a.marshalXattr(), nil
	}
	if err := m.xattrAccess(n, attr, false); err != nil {
		return nil, err
	}
	v, ok := n.xattrs[attr]
	if !ok {
		return nil, ErrNoXattr
	}
	return slices.Clone(v), nil
}

// setxattr sets the attribute attr of n. The caller holds m.mu.
func (m *Mem) setxattr(n *memNode, attr string, value []byte) error {
	if kind, ok := aclKindOf(attr); ok {
		a, err := unmarshalXattr(value)
		if err != nil {
			return err
		}
		return m.setACL(n, kind, a)
	}
	if err := m.xattrAccess(n, attr, true); err != nil {
		return err
	}
	if len(value) > memXattrValue {
		return syscall.E2BIG
	}
	total := len(attr) + len(value)
	for k, v := range n.xattrs {
		if k != attr {
			total += len(k) + len(v)
		}
	}
	if total > memXattrTotal {
		return syscall.ENOSPC
	}
	if n.xattrs == nil {
		n.xattrs = make(map[string][]byte)
	}
	n.xattrs[attr] = slices.Clone(value)
	n.ctime = time.Now()
	return nil
}

// removexattr removes the attribute attr of n. The caller holds m.mu.
func (m *Mem) removexattr(n *memNode, attr string) error {
	if kind, ok := aclKindOf(attr); ok {
		return m.setACL(n, kind, nil)
	}
	if err := m.xattrAccess(n, attr, true); err != nil {
		return err
	}
	if _, ok := n.xattrs[attr]; !ok {
		return ErrNoXattr
	}
	delete(n.xattrs, attr)
	n.ctime = time.Now()
	return nil
}

// withNode calls f on the named file, and gives its error the operation op
// and the name.
func (m *Mem) withNode(op, name string, follow bool, f func(n *memNode) error) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	n, err := m.find(name, follow)
	if err == nil {
		err = f(n)
	}
	if err != nil {
		return &fs.PathError{Op: op, Path: name, Err: err}
	}
	return nil
}

// Listxattr returns the names of the extended attributes of the named file,
// sorted. The attributes of the namespace trusted show to the user 0 only.
func (m *Mem) Listxattr(name string, follow bool) (names []string, err error) {
	err = m.withNode("listxattr", name, follow, func(n *memNode) error {
		names = m.listxattr(n)
		return nil
	})
	return names, err
}

// Getxattr returns the value of the attribute attr of the named file.
func (m *Mem) Getxattr(name, attr string, follow bool) (value []byte, err error) {
	err = m.withNode("getxattr", name, follow, func(n *memNode) (err error) {
		value, err = m.getxattr(n, attr)
		return err
	})
	return value, err
}

// Setxattr sets the attribute attr of the named file. As on tmpfs of Linux,
// a user who is not 0 can set only the namespace user, and only on a regular
// file or a directory.
func (m *Mem) Setxattr(name, attr string, value []byte, follow bool) error {
	return m.withNode("setxattr", name, follow, func(n *memNode) error {
		return m.setxattr(n, attr, value)
	})
}

// Removexattr removes the attribute attr of the named file.
func (m *Mem) Removexattr(name, attr string, follow bool) error {
	return m.withNode("removexattr", name, follow, func(n *memNode) error {
		return m.removexattr(n, attr)
	})
}

// withNode calls f on the entry name of d, or on d itself for ".". It
// follows a link of the entry when follow is true.
func (d *memDir) withNode(op, name string, follow bool, f func(n *memNode) error) error {
	d.m.mu.Lock()
	defer d.m.mu.Unlock()
	n := d.n
	if name != "." {
		c, err := d.child(op, name)
		if err != nil {
			return err
		}
		n = c
	}
	var err error
	if follow && n.isLink() {
		n, err = d.m.followFrom(d.n, name)
	}
	if err == nil {
		err = f(n)
	}
	if err != nil {
		return &fs.PathError{Op: op, Path: name, Err: err}
	}
	return nil
}

// followFrom returns the file that the entry name of the directory dir
// names after its links. The caller holds m.mu.
func (m *Mem) followFrom(dir *memNode, name string) (*memNode, error) {
	p, ok := m.pathOf(dir)
	if !ok {
		return nil, fs.ErrNotExist
	}
	if p == "." {
		p = name
	} else {
		p += "/" + name
	}
	return m.find(p, true)
}

// pathOf returns the name of the directory dir. It is false when no name
// leads to dir, because it was removed. The caller holds m.mu.
func (m *Mem) pathOf(dir *memNode) (string, bool) {
	type step struct {
		n    *memNode
		path string
	}
	for todo := []step{{m.root, "."}}; len(todo) > 0; {
		s := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if s.n == dir {
			return s.path, true
		}
		for name, c := range s.n.children {
			if !c.isDir() {
				continue
			}
			if s.path != "." {
				name = s.path + "/" + name
			}
			todo = append(todo, step{c, name})
		}
	}
	return "", false
}

// Listxattr returns the names of the attributes of the entry name of d.
func (d *memDir) Listxattr(name string, follow bool) (names []string, err error) {
	err = d.withNode("listxattr", name, follow, func(n *memNode) error {
		names = d.m.listxattr(n)
		return nil
	})
	return names, err
}

// Getxattr returns the value of the attribute attr of the entry name of d.
func (d *memDir) Getxattr(name, attr string, follow bool) (value []byte, err error) {
	err = d.withNode("getxattr", name, follow, func(n *memNode) (err error) {
		value, err = d.m.getxattr(n, attr)
		return err
	})
	return value, err
}

// Setxattr sets the attribute attr of the entry name of d.
func (d *memDir) Setxattr(name, attr string, value []byte, follow bool) error {
	return d.withNode("setxattr", name, follow, func(n *memNode) error {
		return d.m.setxattr(n, attr, value)
	})
}

// Removexattr removes the attribute attr of the entry name of d.
func (d *memDir) Removexattr(name, attr string, follow bool) error {
	return d.withNode("removexattr", name, follow, func(n *memNode) error {
		return d.m.removexattr(n, attr)
	})
}
