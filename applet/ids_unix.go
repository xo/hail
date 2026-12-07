//go:build unix && !wasip2

package applet

import "golang.org/x/sys/unix"

// processIDs returns the IDs of the process. It reads them through
// golang.org/x/sys/unix, because TinyGo has no os.Getgroups.
func processIDs() (IDs, error) {
	groups, err := unix.Getgroups()
	if err != nil {
		return IDs{}, err
	}
	return IDs{UID: unix.Getuid(), EUID: unix.Geteuid(), GID: unix.Getgid(), EGID: unix.Getegid(), Groups: groups}, nil
}
