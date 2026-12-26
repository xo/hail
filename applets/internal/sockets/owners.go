package sockets

import (
	"context"
	"errors"
	"io/fs"
	"path"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/proc"
)

// Owner is a process, or a thread of one, that has a socket.
type Owner struct {
	PID int
	// TID is the thread, or 0 for a whole process.
	TID int
	// FD is the number of the descriptor, or -1 when it is not known.
	FD int
	// Command is the name of the program.
	Command string
}

// Owners finds the processes that have a socket.
type Owners struct {
	procs applet.Procs
	// byInode holds the owners of each inode, from the descriptors in /proc.
	byInode map[uint64][]Owner
	names   map[int]string
	// Hidden says that the user cannot read the descriptors of some process.
	Hidden bool
}

// dirReader is the part Procs that lists the folder fd or task of a process.
type dirReader interface {
	ReadDir(pid int, name string) ([]string, error)
}

// NewOwners returns the owners of the sockets of the host of inv. With
// inodes, it reads the descriptors of every process in /proc, as Linux names
// a socket there by its inode. With threads, it lists each thread.
func NewOwners(ctx context.Context, inv *applet.Invocation, inodes, threads bool) (*Owners, error) {
	o := &Owners{procs: inv.Host.Procs, byInode: make(map[uint64][]Owner), names: make(map[int]string)}
	if !inodes || o.procs == nil {
		return o, nil
	}
	dir, ok := o.procs.(dirReader)
	if !ok {
		return o, nil
	}
	pids, err := o.procs.PIDs()
	if err != nil {
		return nil, err
	}
	for _, pid := range pids {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		o.scan(dir, pid, 0, "fd")
		if !threads {
			continue
		}
		tasks, _ := dir.ReadDir(pid, "task")
		for _, t := range tasks {
			if tid, err := strconv.Atoi(t); err == nil && tid > 0 && tid != pid {
				o.scan(dir, pid, tid, path.Join("task", t, "fd"))
			}
		}
	}
	return o, nil
}

// scan reads the descriptors in the folder folder of the process pid. tid is
// the thread, or 0.
func (o *Owners) scan(dir dirReader, pid, tid int, folder string) {
	fds, err := dir.ReadDir(pid, folder)
	if err != nil {
		// A process can also end while this reads it.
		o.Hidden = o.Hidden || tid == 0 && errors.Is(err, fs.ErrPermission)
		return
	}
	for _, name := range fds {
		fd, err := strconv.Atoi(name)
		if err != nil {
			continue
		}
		target, err := o.procs.ReadLink(pid, path.Join(folder, name))
		if err != nil {
			continue
		}
		inode, ok := socketInode(target)
		if !ok {
			continue
		}
		o.byInode[inode] = append(o.byInode[inode], Owner{PID: pid, TID: tid, FD: fd, Command: o.command(pid, tid)})
	}
}

// Owns returns the name of the program of the process pid when the process has
// the socket with the inode inode. ok is false when it has not, or when the
// user cannot see the descriptors of the process.
func Owns(inv *applet.Invocation, pid int, inode uint64) (name string, ok bool) {
	o := &Owners{procs: inv.Host.Procs, byInode: make(map[uint64][]Owner), names: make(map[int]string)}
	dir, ok := o.procs.(dirReader)
	if !ok {
		return "", false
	}
	o.scan(dir, pid, 0, "fd")
	if found := o.byInode[inode]; found != nil {
		return found[0].Command, true
	}
	return "", false
}

// socketInode returns the inode of the target of a link in the folder fd,
// such as "socket:[1234]".
func socketInode(target string) (uint64, bool) {
	s, ok := strings.CutPrefix(target, "socket:[")
	if !ok {
		return 0, false
	}
	inode, err := strconv.ParseUint(strings.TrimSuffix(s, "]"), 10, 64)
	return inode, err == nil
}

// command returns the name of the program of the process pid, or of its
// thread tid.
func (o *Owners) command(pid, tid int) string {
	// The IDs of processes and threads come from one range.
	key := tid
	if tid == 0 {
		key = pid
	}
	if s, ok := o.names[key]; ok {
		return s
	}
	var p *proc.Proc
	var err error
	if tid == 0 {
		p, err = proc.Read(o.procs, pid)
	} else {
		p, err = proc.ReadTask(o.procs, pid, tid)
	}
	s := ""
	if err == nil {
		s = p.Comm
	}
	o.names[key] = s
	return s
}

// Of returns the owners of the socket s, the first process first.
func (o *Owners) Of(s *applet.Socket) []Owner {
	if s.Inode != 0 {
		if found := o.byInode[s.Inode]; found != nil {
			return found
		}
	}
	owners := make([]Owner, 0, len(s.Owners))
	for _, w := range s.Owners {
		name := w.Command
		if name == "" && o.procs != nil {
			name = o.command(w.PID, 0)
		}
		owners = append(owners, Owner{PID: w.PID, FD: w.FD, Command: name})
	}
	return owners
}
