//go:build linux && !wasip2

package vfs

import "errors"

// getXattrACL returns the ACL kind of the file name of x, which is a file
// system or a directory of Linux.
func getXattrACL(x Xattrs, name string, kind ACLKind, follow bool) (ACL, error) {
	b, err := x.Getxattr(name, aclXattr(kind), follow)
	switch {
	case errors.Is(err, ErrNoXattr):
		return nil, nil
	case err != nil:
		return nil, err
	}
	a, err := unmarshalXattr(b)
	return a, xattrErr("getfacl", name, err)
}

// setXattrACL sets the ACL kind of the file name of x to acl.
func setXattrACL(x Xattrs, name string, kind ACLKind, acl ACL, follow bool) error {
	if kind == DefaultACL && len(acl) == 0 {
		err := x.Removexattr(name, aclXattr(kind), follow)
		if errors.Is(err, ErrNoXattr) {
			return nil
		}
		return err
	}
	return x.Setxattr(name, aclXattr(kind), acl.marshalXattr(), follow)
}

// GetACL returns the ACL kind of the named file.
func (f *osFS) GetACL(name string, kind ACLKind, follow bool) (ACL, error) {
	return getXattrACL(f, name, kind, follow)
}

// SetACL sets the ACL kind of the named file.
func (f *osFS) SetACL(name string, kind ACLKind, acl ACL, follow bool) error {
	return setXattrACL(f, name, kind, acl, follow)
}

// GetACL returns the ACL kind of the entry name of d.
func (d *osDir) GetACL(name string, kind ACLKind, follow bool) (ACL, error) {
	return getXattrACL(d, name, kind, follow)
}

// SetACL sets the ACL kind of the entry name of d.
func (d *osDir) SetACL(name string, kind ACLKind, acl ACL, follow bool) error {
	return setXattrACL(d, name, kind, acl, follow)
}
