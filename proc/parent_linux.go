//go:build linux && !wasip2

package proc

import (
	"bytes"
	"errors"
	"fmt"
	"strconv"

	"golang.org/x/sys/unix"
)

// starterPath returns the path that starts a starter or a keeper:
// /proc/self/exe, the binary of the running hail, even after a package
// replaced the file of starter on the disk (D48).
func starterPath(string) string {
	return "/proc/self/exe"
}

// checkParent checks that the parent of a starter or a keeper is the same
// binary, by device and inode of its /proc/PID/exe, and that it runs with
// the same real and effective user and group IDs (D48). A user can give a
// copy of hail any argument through sudo, but cannot make sudo a copy of
// hail. After the check, it reads the parent ID again, and fails if it
// changed, so that a parent that ended and a process that took its ID do
// not pass (D56).
//
// The parent ID comes from /proc/self/status, so that a starter that is
// the first process of a new PID namespace still finds its parent outside
// that namespace.
func checkParent() error {
	ppid, err := parentID()
	if err != nil {
		return err
	}
	var self, parent unix.Stat_t
	if err := unix.Stat("/proc/self/exe", &self); err != nil {
		return fmt.Errorf("reading the binary of hail: %w", err)
	}
	exe := "/proc/" + strconv.Itoa(ppid) + "/exe"
	err = unix.Stat(exe, &parent)
	switch {
	case (errors.Is(err, unix.EACCES) || errors.Is(err, unix.EPERM)) && childUserNS():
		// A starter that hail starts in a new user namespace, as for
		// unshare --mount-proc, cannot read the binary of its parent in
		// the namespace of the parent. In that namespace it holds no
		// right that the process that made the namespace lacks.
	case err != nil:
		return fmt.Errorf("reading the binary of the parent: %w", err)
	case self.Dev != parent.Dev || self.Ino != parent.Ino:
		return errors.New("the parent process is not this binary of hail")
	}
	status, err := readProc("/proc/" + strconv.Itoa(ppid) + "/status")
	if err != nil {
		return fmt.Errorf("reading the IDs of the parent: %w", err)
	}
	uids, ok1 := statusIDs(status, "Uid:")
	gids, ok2 := statusIDs(status, "Gid:")
	if !ok1 || !ok2 {
		return errors.New("reading the IDs of the parent: no Uid or Gid line")
	}
	if uids[0] != unix.Getuid() || uids[1] != unix.Geteuid() || gids[0] != unix.Getgid() || gids[1] != unix.Getegid() {
		return errors.New("the parent process runs with other user or group IDs")
	}
	again, err := parentID()
	if err != nil {
		return err
	}
	if again != ppid {
		return errors.New("the parent process changed during the check")
	}
	return nil
}

// childUserNS reports whether the process runs in a user namespace that is
// not the first one of the system, whose map of user IDs is not the whole
// range of IDs.
func childUserNS() bool {
	m, err := readProc("/proc/self/uid_map")
	if err != nil {
		return false
	}
	f := bytes.Fields(m)
	return len(f) != 3 || string(f[0]) != "0" || string(f[1]) != "0" || string(f[2]) != "4294967295"
}

// parentID returns the ID of the parent process, as the PPid line of
// /proc/self/status gives it.
func parentID() (int, error) {
	status, err := readProc("/proc/self/status")
	if err != nil {
		return 0, fmt.Errorf("finding the parent process: %w", err)
	}
	ids, ok := statusIDs(status, "PPid:")
	if !ok || ids[0] <= 0 {
		return 0, errors.New("finding the parent process: no parent in this /proc")
	}
	return ids[0], nil
}

// statusIDs returns the numbers of the line of /proc/PID/status that starts
// with key, such as "Uid:".
func statusIDs(status []byte, key string) ([]int, bool) {
	for line := range bytes.SplitSeq(status, []byte("\n")) {
		rest, ok := bytes.CutPrefix(line, []byte(key))
		if !ok {
			continue
		}
		var ids []int
		for f := range bytes.FieldsSeq(rest) {
			n, err := strconv.Atoi(string(f))
			if err != nil {
				return nil, false
			}
			ids = append(ids, n)
		}
		return ids, len(ids) > 0
	}
	return nil, false
}

// readProc reads a small file of /proc. It opens no *os.File, so that the
// runtime of Go opens no descriptor of its own in a starter.
func readProc(path string) ([]byte, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	defer func() { _ = unix.Close(fd) }()
	var b []byte
	buf := make([]byte, 4096)
	for len(b) < 1<<20 {
		n, err := unix.Read(fd, buf)
		switch {
		case err == unix.EINTR:
			continue
		case err != nil:
			return nil, err
		case n == 0:
			return b, nil
		}
		b = append(b, buf[:n]...)
	}
	return b, nil
}
