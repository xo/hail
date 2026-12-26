package sockets

import (
	"context"
	"errors"
	"io/fs"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/openfiles"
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
	files openfiles.Reader
	// byInode holds the owners of each inode, from the descriptors in /proc.
	byInode map[uint64][]Owner
	names   map[int]string
	// Hidden says that the user cannot read the descriptors of some process.
	Hidden bool
}

// newOwners returns Owners without an owner.
func newOwners(procs applet.Procs) *Owners {
	return &Owners{procs: procs, files: openfiles.New(procs), byInode: make(map[uint64][]Owner), names: make(map[int]string)}
}

// NewOwners returns the owners of the sockets of the host of inv. With
// inodes, it reads the descriptors of every process in /proc, as Linux names
// a socket there by its inode. With threads, it lists each thread.
func NewOwners(ctx context.Context, inv *applet.Invocation, inodes, threads bool) (*Owners, error) {
	o := newOwners(inv.Host.Procs)
	if !inodes || o.procs == nil {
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
		if err := o.scan(pid, 0); errors.Is(err, errors.ErrUnsupported) {
			return o, nil
		}
		if !threads {
			continue
		}
		for _, tid := range proc.Tasks(o.procs, pid) {
			if tid != pid {
				o.scan(pid, tid)
			}
		}
	}
	return o, nil
}

// scan reads the descriptors of the process pid, or of its thread tid when
// tid is not 0.
func (o *Owners) scan(pid, tid int) error {
	ds, err := o.files.Descriptors(pid, tid)
	if err != nil {
		// A process can also end while this reads it.
		o.Hidden = o.Hidden || tid == 0 && errors.Is(err, fs.ErrPermission)
		return err
	}
	for _, d := range ds {
		if inode, ok := openfiles.SocketInode(d.Target); ok && d.Err == nil {
			o.byInode[inode] = append(o.byInode[inode], Owner{PID: pid, TID: tid, FD: d.FD, Command: o.command(pid, tid)})
		}
	}
	return nil
}

// Owns returns the name of the program of the process pid when the process has
// the socket with the inode inode. ok is false when it has not, or when the
// user cannot see the descriptors of the process.
func Owns(inv *applet.Invocation, pid int, inode uint64) (name string, ok bool) {
	o := newOwners(inv.Host.Procs)
	o.scan(pid, 0)
	if found := o.byInode[inode]; found != nil {
		return found[0].Command, true
	}
	return "", false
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
