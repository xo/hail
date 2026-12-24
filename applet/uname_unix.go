//go:build unix && !wasip2

package applet

import "golang.org/x/sys/unix"

// uname returns the fields of uname(2).
func uname() (Uname, error) {
	var u unix.Utsname
	if err := unix.Uname(&u); err != nil {
		return Uname{}, err
	}
	return Uname{
		Sysname:    unix.ByteSliceToString(u.Sysname[:]),
		Nodename:   unix.ByteSliceToString(u.Nodename[:]),
		Release:    unix.ByteSliceToString(u.Release[:]),
		Version:    unameVersion(&u),
		Machine:    unix.ByteSliceToString(u.Machine[:]),
		Domainname: domainname(&u),
		Processor:  processor(),
	}, nil
}
