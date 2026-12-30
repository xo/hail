package lslocks

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/mounts"
	"github.com/xo/hail/vfs"
)

// lock is a line of lslocks.
type lock struct {
	applet.FileLock
	// id is the number in /proc/locks, which a lock and those that wait for
	// it share.
	id        int
	blocked   bool
	mandatory bool
	// blocker is the process that holds the lock that this one waits for, or
	// 0.
	blocker int
	command string
	// found says that a process has the file open, and size is the size of
	// the file.
	found   bool
	size    uint64
	holders string
}

// noProcess is the name of the process of a lock without one, and noName that
// of a process whose name lslocks cannot read.
const (
	noProcess = "(undefined)"
	noName    = "(unknown)"
)

// readLocks returns the locks of the system, in the order in which lslocks
// writes them: the last one of /proc/locks is the first.
func readLocks(ctx context.Context, inv *applet.Invocation) ([]*lock, error) {
	procs := inv.Host.Procs
	if procs == nil {
		return nil, errNoList
	}
	if s, ok := procs.(applet.FileLocker); ok {
		return systemLocks(inv, s)
	}
	b, err := procs.ReadFile(0, "locks")
	switch {
	case errors.Is(err, errors.ErrUnsupported):
		return nil, errNoList
	case err != nil:
		return nil, fmt.Errorf("cannot open /proc/locks: %s", applet.ErrorText(err))
	}
	locks, err := parseLocks(string(b))
	if err != nil {
		return nil, err
	}
	s := &searcher{procs: procs, names: make(map[int]string)}
	s.files, _ = procs.(files)
	return locks, s.fill(ctx, locks)
}

// systemLocks returns the locks that the host lists.
func systemLocks(inv *applet.Invocation, s applet.FileLocker) ([]*lock, error) {
	list, err := s.FileLocks()
	switch {
	case errors.Is(err, errors.ErrUnsupported):
		return nil, errNoList
	case err != nil:
		return nil, fmt.Errorf("cannot list the locks: %s", applet.ErrorText(err))
	}
	names := &searcher{procs: inv.Host.Procs, names: make(map[int]string)}
	locks := make([]*lock, len(list))
	for i := range list {
		l := &lock{FileLock: list[i], command: names.name(list[i].PID), found: list[i].Path != ""}
		if l.found {
			if info, err := inv.Stat(l.Path); err == nil && info.Mode().IsRegular() {
				l.size = uint64(max(info.Size(), 0))
			}
		}
		locks[i] = l
	}
	return locks, nil
}

// parseLocks reads the text of /proc/locks.
func parseLocks(text string) ([]*lock, error) {
	var locks []*lock
	holder := make(map[int]*lock)
	for line := range strings.Lines(text) {
		l, err := parseLock(strings.TrimSuffix(line, "\n"))
		if err != nil {
			return nil, err
		}
		if !l.blocked {
			holder[l.id] = l
		}
		locks = append(locks, l)
	}
	for _, l := range locks {
		if h := holder[l.id]; l.blocked && h != nil {
			l.blocker = h.PID
		}
	}
	slices.Reverse(locks)
	return locks, nil
}

// parseLock reads a line of /proc/locks:
//
//	ID: [-> ]TYPE ADVISORY|MANDATORY|... MODE PID MAJOR:MINOR:INODE START END
func parseLock(line string) (*lock, error) {
	f := strings.Fields(line)
	bad := func(what string, i int) error {
		s := ""
		if i < len(f) {
			s = f[i]
		}
		return fmt.Errorf("failed to parse %s: '%s'", what, s)
	}
	l := &lock{}
	id, err := strconv.Atoi(strings.TrimSuffix(strings.Join(f[:min(1, len(f))], ""), ":"))
	if err != nil {
		return nil, bad("ID", 0)
	}
	l.id = id
	f = f[1:]
	if len(f) > 0 && f[0] == "->" {
		l.blocked, f = true, f[1:]
	}
	if len(f) < 7 {
		return nil, fmt.Errorf("failed to parse '%s'", line)
	}
	l.Type, l.mandatory, l.Mode = f[0], strings.HasPrefix(f[1], "M"), f[2]
	if l.PID, err = strconv.Atoi(f[3]); err != nil {
		return nil, bad("PID", 3)
	}
	dev := strings.Split(f[4], ":")
	if len(dev) != 3 {
		return nil, fmt.Errorf("failed to parse '%s'", f[4])
	}
	major, err1 := strconv.ParseUint(dev[0], 16, 32)
	minor, err2 := strconv.ParseUint(dev[1], 16, 32)
	inode, err3 := strconv.ParseUint(dev[2], 10, 64)
	if errors.Join(err1, err2, err3) != nil {
		return nil, fmt.Errorf("failed to parse '%s'", f[4])
	}
	l.Major, l.Minor, l.Inode = uint32(major), uint32(minor), inode
	if l.Start, err = offset(f[5]); err != nil {
		return nil, bad("start", 5)
	}
	if l.End, err = offset(f[6]); err != nil {
		return nil, bad("end", 6)
	}
	return l, nil
}

// offset reads a place in a file. The kernel writes EOF for the end, which is
// 0 here, and a place past the largest number of 63 bits as a number of 64.
func offset(s string) (int64, error) {
	if s == "EOF" {
		return 0, nil
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		return n, nil
	}
	n, err := strconv.ParseUint(s, 10, 64)
	return int64(n), err
}

// files is what lslocks needs of the part Procs to look at the open files of
// a process.
type files interface {
	ReadDir(pid int, name string) ([]string, error)
	Stat(pid int, name string, follow bool) (fs.FileInfo, error)
}

// searcher looks for the processes and the files of the locks.
type searcher struct {
	procs applet.Procs
	files files
	// names holds the names of the processes that name read.
	names map[int]string
}

// name returns the name of the process pid.
func (s *searcher) name(pid int) string {
	if pid <= 0 {
		return noProcess
	}
	if n, ok := s.names[pid]; ok {
		return n
	}
	n := noName
	if b, err := s.procs.ReadFile(pid, "comm"); err == nil {
		n = strings.TrimSuffix(string(b), "\n")
	}
	s.names[pid] = n
	return n
}

// lockKey is what the line of a lock in fdinfo and that in /proc/locks have
// in common.
type lockKey struct {
	typ, mode    string
	major, minor uint32
	inode        uint64
	start, end   int64
}

// key returns the key of l.
func (l *lock) key() lockKey {
	return lockKey{l.Type, l.Mode, l.Major, l.Minor, l.Inode, l.Start, l.End}
}

// fill finds the process, the name, the file and the holders of each lock.
func (s *searcher) fill(ctx context.Context, locks []*lock) error {
	byKey := make(map[lockKey][]*lock)
	for _, l := range locks {
		if !l.blocked {
			byKey[l.key()] = append(byKey[l.key()], l)
		}
	}
	if s.files != nil && len(locks) > 0 {
		pids, err := s.procs.PIDs()
		if err != nil {
			return fmt.Errorf("failed to open /proc: %s", applet.ErrorText(err))
		}
		for _, pid := range pids {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			s.holders(pid, byKey)
		}
	}
	var list []mounts.Entry
	read := false
	for _, l := range locks {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		l.command = s.name(l.PID)
		if s.files != nil && l.PID > 0 {
			s.find(l)
		}
		if l.found {
			continue
		}
		if !read {
			b, _ := s.procs.ReadFile(0, "self/mountinfo")
			list, read = mounts.ParseMountinfo(string(b)), true
		}
		for _, m := range list {
			if m.HasDev && m.Major == uint64(l.Major) && m.Minor == uint64(l.Minor) {
				l.Path = m.Target + "..."
				break
			}
		}
	}
	return nil
}

// holders adds the process pid to the locks that its open files hold. A lock
// of an open file has no process in /proc/locks, so it gets the first one.
func (s *searcher) holders(pid int, byKey map[lockKey][]*lock) {
	fds, err := s.files.ReadDir(pid, "fdinfo")
	if err != nil {
		return
	}
	for _, fd := range fds {
		b, err := s.procs.ReadFile(pid, "fdinfo/"+fd)
		if err != nil {
			continue
		}
		for line := range strings.Lines(string(b)) {
			text, ok := strings.CutPrefix(line, "lock:")
			if !ok {
				continue
			}
			held, err := parseLock(strings.TrimSpace(text))
			if err != nil || held.blocked {
				continue
			}
			for _, l := range byKey[held.key()] {
				if l.PID < 0 {
					l.PID = pid
				}
				if l.holders != "" {
					l.holders += "\n"
				}
				l.holders += strconv.Itoa(pid) + "," + s.name(pid) + "," + fd
			}
		}
	}
}

// find looks for the file of l among the open files of its process. The number
// of the inode tells the file, because some file systems, such as btrfs, give
// a lock another device than stat does. When two files have the number, the
// one on the device of the lock is right.
func (s *searcher) find(l *lock) {
	fds, err := s.files.ReadDir(l.PID, "fd")
	if err != nil {
		return
	}
	dev := (&mounts.Entry{Major: uint64(l.Major), Minor: uint64(l.Minor)}).Dev()
	for _, fd := range fds {
		info, err := s.files.Stat(l.PID, "fd/"+fd, true)
		if err != nil {
			continue
		}
		st, ok := vfs.StatOf(info)
		same := ok && st.Dev == dev
		if !ok || st.Ino != l.Inode || l.found && !same || fd == "0" && !same {
			// The reference never looks at the descriptor 0, which is often
			// /dev/null, a file with a small number.
			continue
		}
		path, err := s.procs.ReadLink(l.PID, "fd/"+fd)
		if err != nil {
			continue
		}
		l.found, l.size, l.Path = true, uint64(max(info.Size(), 0)), path
		if same {
			return
		}
	}
}
