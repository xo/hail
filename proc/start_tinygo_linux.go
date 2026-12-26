//go:build tinygo && linux && !wasip2

// TinyGo cannot start a child for a shell through os/exec, so a build by
// TinyGo on Linux starts a child with raw system calls (D24, W22). This file
// grew from the spawner of the probe, in internal/cmd/probe/spawn_linux.go.

package proc

import (
	"errors"
	"fmt"
	"io/fs"
	"runtime"
	"slices"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// sysProcess is empty, because the spawner keeps nothing but the process ID.
type sysProcess struct{}

// sigset is a signal set of the kernel, for rt_sigprocmask.
type sigset [2]uint32

// sigsetSize is the size of a signal set of the kernel, in bytes. It is 8 on
// each architecture of Linux that TinyGo builds hail for. MIPS has 16, and
// this file does not handle MIPS.
const sigsetSize = 8

// numSig is the number of signals of Linux.
const numSig = 64

// step is a step of the child. When a step fails, the child writes the step
// to the error pipe with the errno, so that the parent can say which step
// failed.
type step uint32

// The steps of the child, in order.
const (
	stepGroup step = iota + 1
	stepTerminal
	stepDescriptors
	stepDir
	stepExec
	stepSession
	stepCtty
	stepMaps
	stepUnshare
	stepMount
	stepRoot
	stepGroups
	stepGID
	stepUID
	stepCaps
	stepPdeathsig
	stepProcPropagation
	stepProcMount
	stepTime
)

// child holds everything that the child reads or writes after the fork. The
// parent makes it before the fork, so that the child allocates nothing.
type child struct {
	path *byte
	argv []*byte
	env  []*byte
	dir  *byte
	// fds[i] is the descriptor of hail that becomes descriptor i of the
	// child, or -1 to leave descriptor i closed.
	fds []int
	// pipe is the write end of the error pipe.
	pipe int

	setpgid    bool
	pgid       int
	foreground bool
	tty        int
	setsid     bool
	setctty    bool
	// ignore has bit n-1 set for each signal n that the child starts with
	// ignored, and dfl for each that it starts with its default action.
	ignore, dflSigs uint64

	// pg is the group that the child, and the parent after the fork, give
	// the terminal to. Each process writes its own copy.
	pg int32
	// mask is the signal mask of hail before the fork. The child gets it
	// back just before execve.
	mask sigset
	// act holds the old action of a signal, and dfl is the default action.
	// The kernel reads and writes at most 32 bytes for each. The first word
	// of an action is its handler.
	act, dfl, ign [8]uintptr
	// report is what the child writes to the error pipe: the errno, then the
	// step.
	report [2]uint32

	// ns holds the namespaces of the child (ns.go), with what the child
	// needs of them.
	ns *Namespaces
	// syncR and syncW are the ends of the pipe on which the child waits
	// until the parent wrote the maps of its user namespace, or -1.
	syncR, syncW int
	syncBuf      [1]byte
	// keep holds the descriptors that a child that waits needs, in order.
	keep        []int
	none, slash *byte
	root        *byte
	lastCap     int
	capHdr      unix.CapUserHeader
	capData     [2]unix.CapUserData

	// procDir is MountProc of ns, and procName is "proc", or nil.
	procDir, procName *byte
	// timeFile is the file of the offsets of a new time namespace, and
	// timeText what the child writes to it, or nil.
	timeFile *byte
	timeText []byte
}

// start starts the child with clone, and waits on the error pipe until the
// child called execve or failed.
//
// The error pipe has O_CLOEXEC. When execve succeeds, the kernel closes the
// write end in the child, and the parent reads end of file. When a step
// fails, the child writes the errno and the step to the pipe and exits with
// status 127. The parent then waits for the child, so that no zombie stays,
// and returns the error of that step.
func start(path string, argv []string, attr *Attr) (*Process, error) {
	c, err := newChild(path, argv, attr)
	if err != nil {
		return nil, err
	}
	pid, rd, err := c.fork()
	runtime.KeepAlive(attr.Files)
	if err != nil {
		return nil, err
	}
	if c.syncW >= 0 {
		// The child waits until the maps hold. Without them it would
		// run as the overflow ID.
		var err error
		if c.ns.Outer != nil {
			err = giveMaps(pid, attr)
		} else {
			err = writeMaps(pid, c.ns)
		}
		if err == nil {
			_, err = syscall.Write(c.syncW, []byte{0})
		}
		_ = syscall.Close(c.syncW)
		if err != nil {
			_ = syscall.Close(rd)
			_ = syscall.Kill(pid, syscall.SIGKILL)
			reap(pid)
			var ne *NSError
			if errors.As(err, &ne) {
				return nil, ne
			}
			return nil, &NSError{Step: NSMaps, Err: err}
		}
	}
	var rep [2]uint32
	n, err := readFull(rd, (*[8]byte)(unsafe.Pointer(&rep))[:])
	_ = syscall.Close(rd)
	switch {
	case err != nil:
		// The state of the child is not known. End it, so that Start leaves
		// no child behind.
		_ = syscall.Kill(pid, syscall.SIGKILL)
		reap(pid)
		return nil, fmt.Errorf("reading the error pipe: %w", err)
	case n == 0:
		return &Process{Pid: pid}, nil
	}
	reap(pid)
	if n != len(rep)*4 {
		return nil, fmt.Errorf("reading the error pipe: %d bytes, want %d", n, len(rep)*4)
	}
	return nil, c.err(path, attr.Dir, step(rep[1]), syscall.Errno(rep[0]))
}

// newChild makes what the child needs from path, argv and attr.
func newChild(path string, argv []string, attr *Attr) (*child, error) {
	pathp, err := syscall.BytePtrFromString(path)
	if err != nil {
		return nil, fmt.Errorf("converting the path: %w", err)
	}
	argvp, err := syscall.SlicePtrFromStrings(argv)
	if err != nil {
		return nil, fmt.Errorf("converting the arguments: %w", err)
	}
	// SlicePtrFromStrings of a nil Env gives a list with only its end, which
	// is an empty environment.
	envp, err := syscall.SlicePtrFromStrings(attr.Env)
	if err != nil {
		return nil, fmt.Errorf("converting the environment: %w", err)
	}
	var dirp *byte
	if dir := childDir(attr); dir != "" {
		if dirp, err = syscall.BytePtrFromString(dir); err != nil {
			return nil, fmt.Errorf("converting the directory: %w", err)
		}
	}
	var ignore, dflSigs uint64
	for _, sig := range attr.Ignore {
		if sig > 0 && sig <= numSig {
			ignore |= 1 << (sig - 1)
		}
	}
	for _, sig := range attr.Default {
		if sig > 0 && sig <= numSig {
			dflSigs |= 1 << (sig - 1)
		}
	}
	fds := make([]int, len(attr.Files))
	for i, f := range attr.Files {
		fds[i] = -1
		if f != nil {
			fds[i] = int(f.Fd())
		}
	}
	c := &child{
		path:       pathp,
		argv:       argvp,
		env:        envp,
		dir:        dirp,
		fds:        fds,
		setpgid:    attr.Setpgid,
		pgid:       attr.Pgid,
		foreground: attr.Foreground,
		tty:        attr.TTY,
		setsid:     attr.Setsid,
		setctty:    attr.Setctty,
		ignore:     ignore,
		dflSigs:    dflSigs,
		syncR:      -1,
		syncW:      -1,
	}
	if ns := attr.Namespaces; ns != nil {
		c.ns = ns
		c.none, _ = syscall.BytePtrFromString("none")
		c.slash, _ = syscall.BytePtrFromString("/")
		if ns.Root != "" {
			if c.root, err = syscall.BytePtrFromString(ns.Root); err != nil {
				return nil, fmt.Errorf("converting the root: %w", err)
			}
		}
		if ns.MountProc != "" {
			if c.procDir, err = syscall.BytePtrFromString(ns.MountProc); err != nil {
				return nil, fmt.Errorf("converting the directory of proc: %w", err)
			}
			c.procName, _ = syscall.BytePtrFromString("proc")
		}
		if ns.KeepCaps {
			c.lastCap = lastCap()
		}
		if len(ns.TimeOffsets) > 0 {
			c.timeFile, _ = syscall.BytePtrFromString("/proc/self/timens_offsets")
			c.timeText = timeOffsetsText(ns.TimeOffsets)
		}
	}
	return c, nil
}

// needsIgnore reports false: the spawner itself makes the child ignore the
// signals of attr.Ignore.
func needsIgnore(*Attr) bool {
	return false
}

// fork makes the error pipe and forks. In the parent, it returns the process
// ID of the child and the read end of the pipe. The child never returns.
//
// fork holds syscall.ForkLock, so that no other fork of hail copies the write
// end of the pipe. It blocks every signal across the fork, as the runtime of
// Go does. So the child runs no handler of hail, and its TIOCSPGRP from a
// background group raises no SIGTTOU.
//
// fork allocates nothing while the signals are blocked. The collector of
// TinyGo stops every thread with a signal before it marks, and waits until
// each one stops. A thread that blocks every signal and then waits for the
// lock of the collector, as an allocation does, never stops, and the whole
// process hangs. A variable whose address goes to a system call escapes to
// the heap, so the parent uses the field pg of c for the process group.
func (c *child) fork() (int, int, error) {
	syscall.ForkLock.Lock()
	defer syscall.ForkLock.Unlock()
	var p [2]int
	if err := syscall.Pipe2(p[:], syscall.O_CLOEXEC); err != nil {
		return 0, 0, fmt.Errorf("making the error pipe: %w", err)
	}
	c.pipe = p[1]
	var flags uintptr
	if c.ns != nil {
		flags = c.ns.Clone
		if len(c.ns.UIDMap) > 0 || len(c.ns.GIDMap) > 0 || c.ns.Outer != nil {
			var sp [2]int
			if err := syscall.Pipe2(sp[:], syscall.O_CLOEXEC); err != nil {
				_ = syscall.Close(p[0])
				_ = syscall.Close(p[1])
				return 0, 0, fmt.Errorf("making the pipe of the maps: %w", err)
			}
			c.syncR, c.syncW = sp[0], sp[1]
			c.keep = append([]int{c.pipe, c.syncR}, c.fds...)
			if c.foreground {
				c.keep = append(c.keep, c.tty)
			}
			slices.Sort(c.keep)
		}
	}
	all := sigset{^uint32(0), ^uint32(0)}
	sigprocmask(unix.SIG_SETMASK, &all, &c.mask)
	r, _, errno := syscall.RawSyscall6(syscall.SYS_CLONE, uintptr(syscall.SIGCHLD)|flags, 0, 0, 0, 0, 0)
	if errno == 0 && r == 0 {
		c.run()
	}
	if errno == 0 && c.setpgid {
		// The parent sets the group and the terminal too, as a shell does,
		// so that both hold when Start returns, whichever of the two runs
		// first. Every signal is still blocked, so TIOCSPGRP raises no
		// SIGTTOU. The child reports its own errors. The parent ignores
		// its own, as it fails when the child already called execve.
		c.pg = int32(c.pgid)
		if c.pg == 0 {
			c.pg = int32(r)
		}
		_, _, _ = syscall.RawSyscall(syscall.SYS_SETPGID, r, uintptr(c.pg), 0)
		if c.foreground {
			_, _, _ = syscall.RawSyscall(syscall.SYS_IOCTL, uintptr(c.tty), syscall.TIOCSPGRP, uintptr(unsafe.Pointer(&c.pg)))
		}
	}
	sigprocmask(unix.SIG_SETMASK, &c.mask, nil)
	_ = syscall.Close(p[1])
	if c.syncR >= 0 {
		_ = syscall.Close(c.syncR)
	}
	if errno != 0 {
		_ = syscall.Close(p[0])
		if c.syncW >= 0 {
			_ = syscall.Close(c.syncW)
		}
		if flags != 0 {
			return 0, 0, &NSError{Step: NSUnshare, Err: errno}
		}
		return 0, 0, fmt.Errorf("forking: %w", errno)
	}
	return int(r), p[0], nil
}

// run is the child after the fork. It makes raw system calls only. It
// allocates nothing and calls nothing of the runtime, because the other
// threads of hail did not come with the fork, and a lock that one of them
// held stays held. It ends in execve, or in fail.
func (c *child) run() {
	if c.syncR >= 0 {
		c.closeOthers()
		// The parent writes one byte when the maps hold, and ends the
		// child when they do not.
		n, _, e := syscall.RawSyscall(syscall.SYS_READ, uintptr(c.syncR), uintptr(unsafe.Pointer(&c.syncBuf[0])), 1)
		if e != 0 || n != 1 {
			c.fail(stepMaps, syscall.EINVAL)
		}
	}
	if c.setsid {
		if _, _, e := syscall.RawSyscall(syscall.SYS_SETSID, 0, 0, 0); e != 0 {
			c.fail(stepSession, e)
		}
	}
	if c.setpgid {
		if _, _, e := syscall.RawSyscall(syscall.SYS_SETPGID, 0, uintptr(c.pgid), 0); e != 0 {
			c.fail(stepGroup, e)
		}
		if c.foreground {
			c.pg = int32(c.pgid)
			if c.pg == 0 {
				pid, _, _ := syscall.RawSyscall(syscall.SYS_GETPID, 0, 0, 0)
				c.pg = int32(pid)
			}
			if _, _, e := syscall.RawSyscall(syscall.SYS_IOCTL, uintptr(c.tty), syscall.TIOCSPGRP, uintptr(unsafe.Pointer(&c.pg))); e != 0 {
				c.fail(stepTerminal, e)
			}
		}
	}
	if c.ns != nil {
		if c.root == nil {
			c.chdir()
		}
		c.enter()
	}
	c.setDescriptors()
	if c.setctty {
		if _, _, e := syscall.RawSyscall(syscall.SYS_IOCTL, 0, syscall.TIOCSCTTY, 1); e != 0 {
			c.fail(stepCtty, e)
		}
	}
	if c.ns == nil {
		c.chdir()
	}
	c.resetHandlers()
	_, _, _ = syscall.RawSyscall6(syscall.SYS_RT_SIGPROCMASK, unix.SIG_SETMASK, uintptr(unsafe.Pointer(&c.mask)), 0, sigsetSize, 0, 0)
	_, _, e := syscall.RawSyscall(syscall.SYS_EXECVE,
		uintptr(unsafe.Pointer(c.path)),
		uintptr(unsafe.Pointer(&c.argv[0])),
		uintptr(unsafe.Pointer(&c.env[0])))
	c.fail(stepExec, e)
}

// closeOthers closes every descriptor of hail that the child does not need, before
// the child waits for its maps. Close-on-exec comes too late for a child that
// waits. The program that writes the maps would see no end of a pipe of hail, and
// the child itself no end of the pipe on which it waits when hail dies. Linux has
// close_range from 5.9. With an older kernel the descriptors stay open.
func (c *child) closeOthers() {
	low := 0
	for _, fd := range c.keep {
		if fd < low {
			continue
		}
		if fd > low {
			_, _, _ = syscall.RawSyscall(unix.SYS_CLOSE_RANGE, uintptr(low), uintptr(fd-1), 0)
		}
		low = fd + 1
	}
	_, _, _ = syscall.RawSyscall(unix.SYS_CLOSE_RANGE, uintptr(low), ^uintptr(0), 0)
}

// enter takes the namespaces of c.ns, and sets what the child sets inside
// them, in the order of unshare of util-linux.
func (c *child) enter() {
	ns := c.ns
	if ns.Unshare != 0 {
		if _, _, e := syscall.RawSyscall(unix.SYS_UNSHARE, ns.Unshare, 0, 0); e != 0 {
			c.fail(stepUnshare, e)
		}
	}
	if c.timeFile != nil {
		c.writeTime()
	}
	prop := ns.Propagation
	if prop == 0 && ns.Unshare&unix.CLONE_NEWNS != 0 {
		prop = unix.MS_REC | unix.MS_PRIVATE
	}
	if prop != 0 && (ns.Unshare|ns.Clone)&unix.CLONE_NEWNS != 0 {
		if _, _, e := syscall.RawSyscall6(unix.SYS_MOUNT, uintptr(unsafe.Pointer(c.none)), uintptr(unsafe.Pointer(c.slash)), 0, prop, 0, 0); e != 0 {
			c.fail(stepMount, e)
		}
	}
	if c.root != nil {
		if _, _, e := syscall.RawSyscall(unix.SYS_CHROOT, uintptr(unsafe.Pointer(c.root)), 0, 0); e != 0 {
			c.fail(stepRoot, e)
		}
		c.chdir()
	}
	if c.procDir != nil {
		// The change of the propagation of the root changed that of a
		// proc that is mounted, unless the root moved or the change was
		// not to private. A directory with no mount gives EINVAL.
		if c.root == nil && prop != unix.MS_REC|unix.MS_PRIVATE {
			if _, _, e := syscall.RawSyscall6(unix.SYS_MOUNT, uintptr(unsafe.Pointer(c.none)), uintptr(unsafe.Pointer(c.procDir)), 0, unix.MS_REC|unix.MS_PRIVATE, 0, 0); e != 0 && e != syscall.EINVAL {
				c.fail(stepProcPropagation, e)
			}
		}
		if _, _, e := syscall.RawSyscall6(unix.SYS_MOUNT, uintptr(unsafe.Pointer(c.procName)), uintptr(unsafe.Pointer(c.procDir)), uintptr(unsafe.Pointer(c.procName)), unix.MS_NOSUID|unix.MS_NOEXEC|unix.MS_NODEV, 0, 0); e != 0 {
			c.fail(stepProcMount, e)
		}
	}
	if ns.SetGID {
		if _, _, e := syscall.RawSyscall(sysSetgroups, 0, 0, 0); e != 0 {
			c.fail(stepGroups, e)
		}
		if _, _, e := syscall.RawSyscall(sysSetgid, uintptr(ns.GID), 0, 0); e != 0 {
			c.fail(stepGID, e)
		}
	}
	if ns.SetUID {
		if _, _, e := syscall.RawSyscall(sysSetuid, uintptr(ns.UID), 0, 0); e != 0 {
			c.fail(stepUID, e)
		}
	}
	if ns.KeepCaps {
		c.capHdr.Version = unix.LINUX_CAPABILITY_VERSION_3
		if _, _, e := syscall.RawSyscall(unix.SYS_CAPGET, uintptr(unsafe.Pointer(&c.capHdr)), uintptr(unsafe.Pointer(&c.capData[0])), 0); e != 0 {
			c.fail(stepCaps, e)
		}
		c.capData[0].Inheritable, c.capData[1].Inheritable = c.capData[0].Permitted, c.capData[1].Permitted
		if _, _, e := syscall.RawSyscall(unix.SYS_CAPSET, uintptr(unsafe.Pointer(&c.capHdr)), uintptr(unsafe.Pointer(&c.capData[0])), 0); e != 0 {
			c.fail(stepCaps, e)
		}
		for n := 0; n <= c.lastCap; n++ {
			_, _, _ = syscall.RawSyscall6(unix.SYS_PRCTL, unix.PR_CAP_AMBIENT, unix.PR_CAP_AMBIENT_RAISE, uintptr(n), 0, 0, 0)
		}
	}
	if ns.Pdeathsig != 0 {
		if _, _, e := syscall.RawSyscall(unix.SYS_PRCTL, unix.PR_SET_PDEATHSIG, uintptr(ns.Pdeathsig), 0); e != 0 {
			c.fail(stepPdeathsig, e)
		}
	}
}

// chdir changes the directory of the child. With namespaces, the child does
// it before it takes other IDs, which can have no right to the directory.
func (c *child) chdir() {
	if c.dir == nil {
		return
	}
	if _, _, e := syscall.RawSyscall(syscall.SYS_CHDIR, uintptr(unsafe.Pointer(c.dir)), 0, 0); e != 0 {
		c.fail(stepDir, e)
	}
}

// writeTime writes the offsets of the clocks of the new time namespace of
// the child, before execve enters it.
func (c *child) writeTime() {
	at := unix.AT_FDCWD
	fd, _, e := syscall.RawSyscall6(syscall.SYS_OPENAT, uintptr(at), uintptr(unsafe.Pointer(c.timeFile)), syscall.O_WRONLY|syscall.O_CLOEXEC, 0, 0, 0)
	if e != 0 {
		c.fail(stepTime, e)
	}
	if _, _, e := syscall.RawSyscall(syscall.SYS_WRITE, fd, uintptr(unsafe.Pointer(&c.timeText[0])), uintptr(len(c.timeText))); e != 0 {
		c.fail(stepTime, e)
	}
	_, _, _ = syscall.RawSyscall(syscall.SYS_CLOSE, fd, 0, 0)
}

// setDescriptors gives the child the descriptors of fds, in two passes.
//
// The low numbers, from 0 to the end of fds or to 2, are the targets. The
// first pass moves each descriptor that a later target can overwrite out of
// the way, to a number above the targets. These are the error pipe, when it
// sits on a target, and each fds[i] below i. The second pass then puts
// fds[i] at i, in order. It overwrites only i, and no later entry of fds
// holds i, because the first pass moved each such entry.
//
// The first pass moves a descriptor with F_DUPFD_CLOEXEC, which takes the
// lowest free number at or above the targets. So it never overwrites a
// descriptor that is in use, and the copy closes at execve.
func (c *child) setDescriptors() {
	low := max(len(c.fds), 3)
	if c.pipe < low {
		fd, _, e := syscall.RawSyscall(syscall.SYS_FCNTL, uintptr(c.pipe), syscall.F_DUPFD_CLOEXEC, uintptr(low))
		if e != 0 {
			c.fail(stepDescriptors, e)
		}
		c.pipe = int(fd)
	}
	for i, fd := range c.fds {
		if fd < 0 || fd >= i {
			continue
		}
		nfd, _, e := syscall.RawSyscall(syscall.SYS_FCNTL, uintptr(fd), syscall.F_DUPFD_CLOEXEC, uintptr(low))
		if e != 0 {
			c.fail(stepDescriptors, e)
		}
		c.fds[i] = int(nfd)
	}
	for i, fd := range c.fds {
		var e syscall.Errno
		switch {
		case fd < 0:
			// The descriptor was not open, or it is closed now.
			_, _, _ = syscall.RawSyscall(syscall.SYS_CLOSE, uintptr(i), 0, 0)
		case fd == i:
			// dup3 refuses to copy a descriptor onto itself. Clear
			// FD_CLOEXEC instead, so that the descriptor stays open.
			_, _, e = syscall.RawSyscall(syscall.SYS_FCNTL, uintptr(i), syscall.F_SETFD, 0)
		default:
			_, _, e = syscall.RawSyscall(syscall.SYS_DUP3, uintptr(fd), uintptr(i), 0)
		}
		if e != 0 {
			c.fail(stepDescriptors, e)
		}
	}
	for i := len(c.fds); i < 3; i++ {
		_, _, _ = syscall.RawSyscall(syscall.SYS_CLOSE, uintptr(i), 0, 0)
	}
	// os.OpenFile of TinyGo opens a file without O_CLOEXEC, so such a file
	// of hail stays open across execve. Mark every descriptor above the
	// targets close-on-exec, so that the child gets none of them, as under
	// Go. Linux has CLOSE_RANGE_CLOEXEC from 5.11. An older kernel fails
	// here, and the child then keeps such files.
	_, _, _ = syscall.RawSyscall(unix.SYS_CLOSE_RANGE, uintptr(low), ^uintptr(0), unix.CLOSE_RANGE_CLOEXEC)
}

// resetHandlers sets the action of each signal that hail handles back to the
// default, as the runtime of Go does in a child. Otherwise a signal that
// arrives after the mask is restored, and before execve, runs a handler of
// hail in the child. A signal that hail ignores stays ignored, as under Go
// and as execve does. A signal of Attr.Ignore is ignored.
func (c *child) resetHandlers() {
	for sig := uintptr(1); sig <= numSig; sig++ {
		if sig == uintptr(syscall.SIGKILL) || sig == uintptr(syscall.SIGSTOP) {
			continue
		}
		if c.ignore&(1<<(sig-1)) != 0 {
			// The first word of an action is its handler, and 1 is
			// SIG_IGN. The other words of ign are 0.
			c.ign[0] = 1
			_, _, _ = syscall.RawSyscall6(syscall.SYS_RT_SIGACTION, sig, uintptr(unsafe.Pointer(&c.ign)), 0, sigsetSize, 0, 0)
			continue
		}
		if _, _, e := syscall.RawSyscall6(syscall.SYS_RT_SIGACTION, sig, 0, uintptr(unsafe.Pointer(&c.act)), sigsetSize, 0, 0); e != 0 {
			continue
		}
		// The handler 0 is SIG_DFL, and 1 is SIG_IGN.
		if c.act[0] > 1 || c.act[0] == 1 && c.dflSigs&(1<<(sig-1)) != 0 {
			_, _, _ = syscall.RawSyscall6(syscall.SYS_RT_SIGACTION, sig, uintptr(unsafe.Pointer(&c.dfl)), 0, sigsetSize, 0, 0)
		}
	}
}

// fail writes the step and the errno to the error pipe, and ends the child
// with status 127. It does not return.
func (c *child) fail(s step, e syscall.Errno) {
	c.report[0], c.report[1] = uint32(e), uint32(s)
	_, _, _ = syscall.RawSyscall(syscall.SYS_WRITE, uintptr(c.pipe), uintptr(unsafe.Pointer(&c.report[0])), unsafe.Sizeof(c.report))
	for {
		_, _, _ = syscall.RawSyscall(syscall.SYS_EXIT_GROUP, 127, 0, 0)
	}
}

// err gives the error of the step s of the child. The errors of chdir and
// execve are of type [*fs.PathError], as under Go.
func (c *child) err(path, dir string, s step, e syscall.Errno) error {
	switch s {
	case stepGroup:
		return fmt.Errorf("putting the child in process group %d: %w", c.pgid, e)
	case stepTerminal:
		return fmt.Errorf("giving the terminal on descriptor %d to the child: %w", c.tty, e)
	case stepDescriptors:
		return fmt.Errorf("setting the descriptors of the child: %w", e)
	case stepDir:
		if c.ns != nil {
			return &NSError{Step: NSDir, Err: e}
		}
		return &fs.PathError{Op: "chdir", Path: dir, Err: e}
	case stepExec:
		return &fs.PathError{Op: "fork/exec", Path: path, Err: e}
	case stepSession:
		return fmt.Errorf("starting a new session for the child: %w", e)
	case stepCtty:
		return fmt.Errorf("giving the child its controlling terminal: %w", e)
	case stepMaps:
		return &NSError{Step: NSMaps, Err: e}
	case stepUnshare:
		return &NSError{Step: NSUnshare, Err: e}
	case stepMount:
		return &NSError{Step: NSMount, Err: e}
	case stepRoot:
		return &NSError{Step: NSRoot, Err: e}
	case stepGroups:
		return &NSError{Step: NSGroups, Err: e}
	case stepGID:
		return &NSError{Step: NSGID, Err: e}
	case stepUID:
		return &NSError{Step: NSUID, Err: e}
	case stepCaps:
		return &NSError{Step: NSCaps, Err: e}
	case stepPdeathsig:
		return &NSError{Step: NSPdeathsig, Err: e}
	case stepProcPropagation:
		return &NSError{Step: NSProcPropagation, Err: e}
	case stepProcMount:
		return &NSError{Step: NSProcMount, Err: e}
	case stepTime:
		return &NSError{Step: NSTime, Err: e}
	}
	return fmt.Errorf("starting the child: unknown step %d: %w", s, e)
}

// readFull reads from fd until b is full or the pipe ends. It returns the
// number of bytes read.
func readFull(fd int, b []byte) (int, error) {
	n := 0
	for n < len(b) {
		m, err := syscall.Read(fd, b[n:])
		switch {
		case errors.Is(err, syscall.EINTR):
			continue
		case err != nil:
			return n, err
		case m == 0:
			return n, nil
		}
		n += m
	}
	return n, nil
}

// nextChange takes the next change of the child with wait4, and tells a stop
// and a continue apart from an end. Without wait, it returns false when the
// child has no change.
func (p *Process) nextChange(wait bool) (Status, bool, error) {
	options := syscall.WUNTRACED | syscall.WCONTINUED
	if !wait {
		options |= syscall.WNOHANG
	}
	pid, ws, err := wait4(p.Pid, options)
	switch {
	case err != nil:
		return Status{}, false, fmt.Errorf("waiting for process %d: %w", p.Pid, err)
	case pid == 0:
		return Status{}, false, nil
	}
	return waitStatus(ws), true, nil
}

// reap waits for a child that failed to start, so that it does not stay a
// zombie.
func reap(pid int) {
	_, _, _ = wait4(pid, 0)
}

// wait4 waits for a change of the child pid that the options name, and
// tries again when a signal interrupts the wait. It returns the process ID that
// wait4 gives, which is 0 for a child without a change under WNOHANG.
func wait4(pid, options int) (int, syscall.WaitStatus, error) {
	var ws syscall.WaitStatus
	for {
		got, err := syscall.Wait4(pid, &ws, options, nil)
		if !errors.Is(err, syscall.EINTR) {
			return got, ws, err
		}
	}
}

// sigprocmask sets the signal mask of the thread, and saves the old one in
// old when old is not nil.
func sigprocmask(how int, set, old *sigset) {
	_, _, _ = syscall.RawSyscall6(syscall.SYS_RT_SIGPROCMASK, uintptr(how), uintptr(unsafe.Pointer(set)), uintptr(unsafe.Pointer(old)), sigsetSize, 0, 0)
}
