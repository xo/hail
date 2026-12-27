//go:build linux && !wasip2

package proc

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// rawClone reports whether this file can make a child on the architecture. The
// signal set of MIPS has another size, and clone of s390x takes its arguments in
// another order.
const rawClone = runtime.GOARCH != "s390x" && runtime.GOARCH != "mips" && runtime.GOARCH != "mipsle" &&
	runtime.GOARCH != "mips64" && runtime.GOARCH != "mips64le"

// startEnter starts a child that enters namespaces, with a raw clone of this
// process. A build by Go calls it only in a process without a starter, such as a
// standalone binary of nsenter.
func startEnter(path string, argv []string, attr *Attr) (*Process, error) {
	if !rawClone {
		return nil, &NSError{Step: NSFork, Err: errors.ErrUnsupported}
	}
	return spawn(path, argv, attr)
}

// setEnter makes what the child needs of e to enter namespaces and to run the
// program name with the arguments argv.
func (c *child) setEnter(e *Enter, name string, argv, env []string) error {
	c.enters = true
	c.earlyGroups, c.looseGroups, c.forks = e.EarlyGroups && c.ns.SetGID, e.LooseGroups, e.Fork
	for _, s := range e.Spaces {
		c.spaces = append(c.spaces, int(s.File.Fd()))
		c.spaceFlags = append(c.spaceFlags, s.Flags)
	}
	c.cgroup, c.rootFile, c.dirFile = fileFd(e.Cgroup), fileFd(e.Root), fileFd(e.Dir)
	c.owner, c.ownerUID, c.ownerGID = fileFd(e.Owner), e.OwnerUID, e.OwnerGID
	var err error
	if e.OpenDir {
		if c.dirPath, err = syscall.BytePtrFromString(e.DirPath); err != nil {
			return fmt.Errorf("converting the directory: %w", err)
		}
	}
	c.empty, _ = syscall.BytePtrFromString("")
	c.zero, _ = syscall.BytePtrFromString("0")
	c.dot, _ = syscall.BytePtrFromString(".")
	c.shell, _ = syscall.BytePtrFromString("/bin/sh")
	var paths []string
	paths, c.search = searchPaths(name, env)
	for _, p := range paths {
		b, err := syscall.BytePtrFromString(p)
		if err != nil {
			return fmt.Errorf("converting the path: %w", err)
		}
		c.keepAlive = append(c.keepAlive, b)
		c.paths = append(c.paths, uintptr(unsafe.Pointer(b)))
	}
	// The arguments of the shell are argv[0], the path of the script, and the
	// other arguments. exec sets the path.
	c.shArgs = []uintptr{uintptr(unsafe.Pointer(c.argv[0])), 0}
	for _, a := range c.argv[1:] {
		c.shArgs = append(c.shArgs, uintptr(unsafe.Pointer(a)))
	}
	return nil
}

// fileFd returns the descriptor of f, or -1 for nil.
func fileFd(f *os.File) int {
	if f == nil {
		return -1
	}
	return int(f.Fd())
}

// searchPaths returns the paths where execvp of glibc looks for the program name
// with the environment env, and whether they come from PATH.
func searchPaths(name string, env []string) ([]string, bool) {
	if name == "" {
		return nil, false
	}
	if strings.Contains(name, "/") {
		return []string{name}, false
	}
	path := "/bin:/usr/bin"
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "PATH="); ok {
			path = v
			break
		}
	}
	var list []string
	for dir := range strings.SplitSeq(path, ":") {
		if dir != "" {
			dir += "/"
		}
		list = append(list, dir+name)
	}
	return list, true
}

// join enters the namespaces, in the order that [Enter] gives, and joins the
// cgroup.
//
//go:nosplit
//go:norace
func (c *child) join() bool {
	// A process of the namespaces must not reach the memory and the descriptors
	// of hail through /proc before execve. execve gives the program its own
	// value.
	_ = c.call(stepEnter, unix.SYS_PRCTL, unix.PR_SET_DUMPABLE, 0, 0, 0, 0)
	if c.earlyGroups {
		c.groupsDone = c.call(stepGroups, sysSetgroups, 0, 0, 0, 0, 0)
	}
	for pass := range 2 {
		for i, fd := range c.spaces {
			flags := c.spaceFlags[i]
			if pass == 0 {
				flags &^= unix.CLONE_NEWUSER
			}
			if flags == 0 {
				continue
			}
			if c.call(stepEnter, unix.SYS_SETNS, uintptr(fd), flags, 0, 0, 0) {
				c.spaceFlags[i] &^= flags
			} else if pass == 1 {
				c.report[0] |= uint32(i) << spaceShift
				return false
			}
		}
	}
	// 0 is the process that writes.
	return c.cgroup < 0 || c.call(stepCgroup, syscall.SYS_WRITE, uintptr(c.cgroup), uintptr(unsafe.Pointer(c.zero)), 1, 0, 0)
}

// move changes the root and the directory of the child inside the namespaces, and
// starts the new process of Fork.
//
//go:nosplit
//go:norace
func (c *child) move() bool {
	if c.dirPath != nil {
		at := unix.AT_FDCWD
		if !c.call(stepDirPath, syscall.SYS_OPENAT, uintptr(at), uintptr(unsafe.Pointer(c.dirPath)), syscall.O_RDONLY|syscall.O_CLOEXEC, 0, 0) {
			return false
		}
		c.dirFile = int(c.ret)
	}
	if c.rootFile >= 0 && !(c.call(stepRootDir, syscall.SYS_FCHDIR, uintptr(c.rootFile), 0, 0, 0, 0) &&
		c.call(stepRoot, syscall.SYS_CHROOT, uintptr(unsafe.Pointer(c.dot)), 0, 0, 0, 0) &&
		c.call(stepRootSlash, syscall.SYS_CHDIR, uintptr(unsafe.Pointer(c.slash)), 0, 0, 0, 0)) {
		return false
	}
	if c.dirFile >= 0 && !c.call(stepWorkDir, syscall.SYS_FCHDIR, uintptr(c.dirFile), 0, 0, 0, 0) {
		return false
	}
	if !c.forks {
		return true
	}
	// The parent of the new process is that of this process, so hail
	// waits for the program itself.
	if !c.call(stepFork, syscall.SYS_CLONE, uintptr(syscall.SIGCHLD)|unix.CLONE_PARENT, 0, 0, 0, 0) {
		return false
	}
	if c.ret != 0 {
		c.report[0], c.report[1] = uint32(c.ret), uint32(stepForked)
		c.tell()
		c.exit(0)
	}
	return true
}

// starterSteps gives each step of a child the code of the starter.
func starterSteps() *[stepForked + 1]byte {
	codes := new([stepForked + 1]byte)
	for s := range stepLast {
		codes[s] = starterUsage
		if name, ok := nsSteps[s]; ok {
			codes[s] = nsCode(name)
		}
	}
	codes[stepExec], codes[stepForked] = starterExec, starterFork
	return codes
}

// openEnter gives st.ns.Enter its files, which follow those of the child.
func openEnter(st *starter) error {
	e := st.ns.Enter
	fd := st.files + starterShift
	next := func() (*os.File, error) {
		if _, err := unix.FcntlInt(uintptr(fd), unix.F_SETFD, unix.FD_CLOEXEC); err != nil {
			return nil, err
		}
		fd++
		return os.NewFile(uintptr(fd-1), "namespace"), nil
	}
	var err error
	for i := range e.Spaces {
		if e.Spaces[i].File, err = next(); err != nil {
			return err
		}
	}
	for _, name := range st.enterFiles {
		f, err := next()
		if err != nil {
			return err
		}
		switch name {
		case "cgroup":
			e.Cgroup = f
		case "root":
			e.Root = f
		case "dir":
			e.Dir = f
		case "owner":
			e.Owner = f
		}
	}
	return nil
}

// runEnter enters the namespaces of st and runs the child, on the locked thread of
// the starter. It does not return.
//
// The kernel gives a user namespace, a time namespace and a fork only to a
// process with one thread, so the starter makes such a child with a raw clone, and
// tells hail its process ID. In any other case this thread enters the
// namespaces, and the kernel ends the other threads at execve. A thread cannot
// enter a mount namespace while it shares its directory with others, so it takes
// a copy of its own first.
func runEnter(st *starter) {
	if err := openEnter(st); err != nil {
		failStarter(st.fd, starterUsage, errnoOf(err))
	}
	files := make([]*os.File, st.files)
	for i := range files {
		if passes(i) {
			files[i] = os.NewFile(uintptr(i), "file")
		}
	}
	c, err := newChild(st.path, st.argv, &Attr{Env: os.Environ(), Files: files, Namespaces: &st.ns})
	if err != nil || !rawClone {
		failStarter(st.fd, nsCode(NSFork), syscall.ENOSYS)
	}
	c.pipe, c.codes = st.fd, starterSteps()
	if !st.ns.Enter.alone() {
		c.all = sigset{^uint32(0), ^uint32(0)}
		if err := unix.Unshare(unix.CLONE_FS); err != nil {
			failStarter(st.fd, nsCode(NSFork), errnoOf(err))
		}
		sigprocmask(unix.SIG_SETMASK, &c.all, &c.mask)
		c.run()
	}
	pid, errno := c.clone(uintptr(syscall.SIGCHLD) | unix.CLONE_PARENT)
	runtime.KeepAlive(files)
	runtime.KeepAlive(st)
	if errno != 0 {
		failStarter(st.fd, nsCode(NSFork), errno)
	}
	msg := [starterMsg]byte{starterChild, byte(pid), byte(pid >> 8), byte(pid >> 16), byte(pid >> 24)}
	_, _ = syscall.Write(st.fd, msg[:])
	os.Exit(0)
}
