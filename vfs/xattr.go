package vfs

import (
	"errors"
	"io/fs"
)

// ErrNoXattr is the error of a read or a removal of an extended attribute
// that the file does not have. Linux gives ENODATA there, and macOS and the
// BSD systems give ENOATTR.
var ErrNoXattr = errors.New("no such attribute")

// maxXattr is the longest value, and the longest list of names, that the os
// backend reads. Linux allows 64 KiB. A resource fork of macOS is an
// extended attribute too, and can be much longer.
const maxXattr = 16 << 20

// Xattrs reads and changes the extended attributes of files. A file system
// that is an [XattrFS] gives it for its names, and a [Dir] can give it for
// its entries, so that a walk does not leave its tree. For a Dir, a name is
// one element, or "." for the directory itself.
//
// When follow is false, an operation works on a symbolic link in the last
// element of name, and not on the file that the link names.
//
// The name of an attribute is that of Linux, with its namespace, such as
// user.comment. FreeBSD and NetBSD have the namespaces user and system.
// macOS has no namespaces, and there a name is the whole name, such as
// com.apple.quarantine.
//
// The errors are of type [*fs.PathError], with the name of the file. They
// wrap [ErrNoXattr] for an attribute that is not there, and
// [syscall.ENOTSUP] for a namespace or a file system without extended
// attributes. An error that is [errors.ErrUnsupported] itself, and no error
// number, says that hail cannot reach the attributes of that kind of file
// on this system.
type Xattrs interface {
	// Listxattr returns the names of the attributes of the file, in the
	// order that the system gives them.
	Listxattr(name string, follow bool) ([]string, error)
	// Getxattr returns the value of the attribute attr of the file.
	Getxattr(name, attr string, follow bool) ([]byte, error)
	// Setxattr sets the attribute attr of the file to value.
	Setxattr(name, attr string, value []byte, follow bool) error
	// Removexattr removes the attribute attr of the file.
	Removexattr(name, attr string, follow bool) error
}

// XattrFS is a file system whose files have extended attributes.
type XattrFS interface {
	fs.FS
	Xattrs
}

// XattrsOf returns the part of fsys that reads and changes extended
// attributes, where fsys is an [fs.FS] or a [Dir]. ok is false when fsys has
// none, as for the files of OpenBSD and Windows.
func XattrsOf(fsys any) (x Xattrs, ok bool) {
	x, ok = fsys.(Xattrs)
	return x, ok
}

// splitXattrs returns the names in the list buf of FreeBSD and NetBSD. A
// byte with the length of a name comes before each name. A name that the end
// of buf cuts is left out.
func splitXattrs(buf []byte) []string {
	var names []string
	for len(buf) > 0 {
		n := int(buf[0])
		if n >= len(buf) {
			break
		}
		if n > 0 {
			names = append(names, string(buf[1:1+n]))
		}
		buf = buf[1+n:]
	}
	return names
}
