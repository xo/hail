package applet

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// GroupLister is a part Users that lists the groups of a user, as
// getgrouplist of C lists them. A part Users that lacks it gives only the
// primary group of a user.
type GroupLister interface {
	// UserGroups returns the groups whose members name the user name,
	// in the order of the database, without the group gid.
	UserGroups(name string, gid int) ([]Group, error)
}

// LoginNamer is a part Users that knows the user who logged in, as
// getlogin of C knows it.
type LoginNamer interface {
	// LoginName returns the name of the user of the login session. It
	// fails with an error that wraps ErrNotFound when there is none.
	LoginName() (string, error)
}

// UserGroups returns the groups of /etc/group whose members name the user
// name.
func (u *FileUsers) UserGroups(name string, gid int) ([]Group, error) {
	var groups []Group
	err := u.scan("/etc/group", 4, func(f []string) bool {
		id, err := strconv.Atoi(f[2])
		if err != nil || id == gid || f[3] == "" {
			return false
		}
		for _, m := range strings.Split(f[3], ",") {
			if m == name {
				groups = append(groups, Group{Name: f[0], GID: id, Members: strings.Split(f[3], ",")})
				break
			}
		}
		return false
	})
	if err != nil && !errors.Is(err, ErrNotFound) {
		return nil, err
	}
	return groups, nil
}

// unsetLoginUID is the value of /proc/self/loginuid of a process outside a
// login session.
const unsetLoginUID = 4294967295

// LoginName returns the user of /proc/self/loginuid. glibc then looks in
// utmp for the terminal of the standard input, which hail does not read.
func (u *FileUsers) LoginName() (string, error) {
	fsys, name, err := u.FS.Resolve("/proc/self/loginuid")
	if err != nil {
		return "", err
	}
	f, err := fsys.Open(name)
	if err != nil {
		return "", fmt.Errorf("loginuid: %w", ErrNotFound)
	}
	defer f.Close()
	buf, err := io.ReadAll(io.LimitReader(f, 64))
	if err != nil {
		return "", err
	}
	id, err := strconv.ParseUint(string(bytes.TrimSpace(buf)), 10, 32)
	if err != nil || id == unsetLoginUID {
		return "", fmt.Errorf("loginuid: %w", ErrNotFound)
	}
	usr, err := u.LookupUser("", int(id), true)
	if err != nil {
		return "", err
	}
	return usr.Name, nil
}
