package applet

import (
	"errors"
	"io"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/vfs"
)

// Procs is the part of the host that reads the processes, as /proc of
// Linux shows them. The applets that list or inspect processes, such as ps,
// pgrep, pidof and pwdx, read it. On FreeBSD, NetBSD, OpenBSD, macOS and
// Windows, hostProcs writes the same files from the calls of the system.
// Another platform without /proc fails with an error that wraps
// errors.ErrUnsupported.
type Procs interface {
	// PIDs returns the IDs of the processes, in increasing order.
	PIDs() ([]int, error)
	// ReadFile returns the file name of the process pid, such as "stat",
	// "status" or "cmdline". A pid of 0 reads a file of /proc itself, such
	// as "meminfo" or "modules".
	ReadFile(pid int, name string) ([]byte, error)
	// ReadLink returns the target of the link name of the process pid,
	// such as "cwd" or "exe".
	ReadLink(pid int, name string) (string, error)
}

// procLimit is the largest file of /proc that FileProcs reads.
const procLimit = 16 << 20

// FileProcs is the part Procs over the folder /proc of a file system. The
// system part on Linux is a FileProcs on the file system of the operating
// system. A test fills a file system in memory instead.
type FileProcs struct {
	// FS holds the folder /proc.
	FS vfs.Namespace
}

// procPath returns the path of the file name of the process pid.
func procPath(pid int, name string) string {
	if pid == 0 {
		return path.Join("/proc", name)
	}
	return path.Join("/proc", strconv.Itoa(pid), name)
}

// resolve returns the file system that holds the path p, and the name of p
// in it.
func (p *FileProcs) resolve(name string) (fs.FS, string, error) {
	if p == nil || p.FS == nil {
		return nil, "", errors.ErrUnsupported
	}
	return p.FS.Resolve(name)
}

// PIDs returns the IDs of the processes: the names in /proc that are
// numbers. A system without /proc gives an error that wraps
// errors.ErrUnsupported.
func (p *FileProcs) PIDs() ([]int, error) {
	fsys, name, err := p.resolve("/proc")
	if err != nil {
		return nil, err
	}
	entries, err := fs.ReadDir(fsys, name)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, errors.Join(errors.ErrUnsupported, err)
		}
		return nil, err
	}
	var pids []int
	for _, e := range entries {
		if n, err := strconv.Atoi(e.Name()); err == nil && n > 0 && !strings.HasPrefix(e.Name(), "+") {
			pids = append(pids, n)
		}
	}
	slices.Sort(pids)
	return pids, nil
}

// ReadFile returns the file name of the process pid. A file of /proc
// reports a size of 0, so it reads to the end, up to procLimit.
func (p *FileProcs) ReadFile(pid int, name string) ([]byte, error) {
	fsys, rel, err := p.resolve(procPath(pid, name))
	if err != nil {
		return nil, err
	}
	f, err := fsys.Open(rel)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, procLimit))
}

// ReadLink returns the target of the link name of the process pid.
func (p *FileProcs) ReadLink(pid int, name string) (string, error) {
	fsys, rel, err := p.resolve(procPath(pid, name))
	if err != nil {
		return "", err
	}
	return fs.ReadLink(fsys, rel)
}

// ReadDir returns the names in the folder name of the process pid, such as
// "fd" or "task", in increasing order. It is not a method of Procs, so an
// applet asserts it, as fuser does.
func (p *FileProcs) ReadDir(pid int, name string) ([]string, error) {
	fsys, rel, err := p.resolve(procPath(pid, name))
	if err != nil {
		return nil, err
	}
	entries, err := fs.ReadDir(fsys, rel)
	if err != nil {
		return nil, err
	}
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.Name()
	}
	return names, nil
}

// ReadDirOrder returns the names in the folder name of the process pid in
// the order of the folder, as the kernel gives them, and not sorted. The
// kernel gives the threads of a process in "task" in the order in which
// they started, and procps lists them in that order. It is not a method of
// Procs, so an applet asserts it.
func (p *FileProcs) ReadDirOrder(pid int, name string) ([]string, error) {
	fsys, rel, err := p.resolve(procPath(pid, name))
	if err != nil {
		return nil, err
	}
	f, err := fsys.Open(rel)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	d, ok := f.(fs.ReadDirFile)
	if !ok {
		return nil, &fs.PathError{Op: "readdir", Path: rel, Err: errors.ErrUnsupported}
	}
	entries, err := d.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.Name()
	}
	return names, nil
}

// Stat returns what describes the file name of the process pid. With follow,
// it describes the file that a link names, so that "fd/3" gives the open file
// itself, also when no path leads to it. It is not a method of Procs, so an
// applet asserts it.
func (p *FileProcs) Stat(pid int, name string, follow bool) (fs.FileInfo, error) {
	fsys, rel, err := p.resolve(procPath(pid, name))
	if err != nil {
		return nil, err
	}
	if follow {
		return fs.Stat(fsys, rel)
	}
	return fs.Lstat(fsys, rel)
}

// Getxattr returns the extended attribute attr of the file that the link name
// of the process pid names. The kernel names the protocol of a socket so. It
// is not a method of Procs, so an applet asserts it.
func (p *FileProcs) Getxattr(pid int, name, attr string) ([]byte, error) {
	fsys, rel, err := p.resolve(procPath(pid, name))
	if err != nil {
		return nil, err
	}
	x, ok := vfs.XattrsOf(fsys)
	if !ok {
		return nil, &fs.PathError{Op: "getxattr", Path: rel, Err: errors.ErrUnsupported}
	}
	return x.Getxattr(rel, attr, true)
}
