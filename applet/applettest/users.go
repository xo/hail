package applettest

import (
	"io/fs"
	"testing/fstest"

	"github.com/xo/hail/applet"
)

// Passwd and Group are the /etc/passwd and the /etc/group of [Users]. They
// hold root, the one user and group that Arch Linux and Ubuntu both have
// with the same ID, and no user of a host. A case names no other user or
// group, so that its answer is the same on every host.
const (
	Passwd = "root:x:0:0:root:/root:/bin/sh\n"
	Group  = "root:x:0:\n"
)

// Users returns the database of users and groups of a case in memory. It
// reads [Passwd] and [Group], and gives the IDs of the process. The names
// of the host do not reach a case, so that a case gives the same answer
// on Linux, macOS and Windows, and on a host with other users.
func Users() applet.Users {
	return &applet.FileUsers{FS: usersNamespace{}}
}

// usersNamespace holds /etc/passwd and /etc/group of [Users], and no
// other file.
type usersNamespace struct{}

// Resolve gives /etc/passwd and /etc/group, and fails for any other path.
func (usersNamespace) Resolve(p string) (fs.FS, string, error) {
	fsys := fstest.MapFS{
		"passwd": &fstest.MapFile{Data: []byte(Passwd), Mode: 0o644},
		"group":  &fstest.MapFile{Data: []byte(Group), Mode: 0o644},
	}
	switch p {
	case "/etc/passwd":
		return fsys, "passwd", nil
	case "/etc/group":
		return fsys, "group", nil
	}
	return nil, "", &fs.PathError{Op: "open", Path: p, Err: fs.ErrNotExist}
}
