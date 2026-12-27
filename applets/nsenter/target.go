package nsenter

// This file reads what nsenter takes from the target of --target.

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/proc"
	"github.com/xo/hail/vfs"
)

// cgroupRoot is where a system mounts the cgroups.
const cgroupRoot = "/sys/fs/cgroup"

// maxProcFile bounds a file of /proc that the applet reads.
const maxProcFile = 16 << 20

// wantAll marks every namespace of the target for --all. It leaves out the user
// namespace when it is that of nsenter, because setns(2) refuses it, and a
// namespace that the kernel does not have.
func (o *options) wantAll() error {
	if o.target != 0 && o.inv.Host.NamespaceFiles == nil {
		return errNoNamespaces()
	}
	name := o.procPath("ns/user")
	theirs, err := o.inv.Stat(name)
	if err != nil {
		return failf("stat of %s failed: %s", name, applet.ErrorText(err))
	}
	own, err := o.inv.Stat("/proc/self/ns/user")
	if err != nil {
		return failf("stat of /proc/self/ns/user failed: %s", applet.ErrorText(err))
	}
	for kind := range o.wanted {
		if kind == user {
			o.wanted[kind] = o.wanted[kind] || !vfs.SameFile(theirs, own)
			continue
		}
		if _, err := o.inv.Stat(o.procPath("ns/" + kinds[kind].file)); !errors.Is(err, fs.ErrNotExist) {
			o.wanted[kind] = true
		}
	}
	return nil
}

// openTarget opens the namespaces of the target. One descriptor of the process
// stands for all of them where the kernel can enter namespaces with it, so that
// they come from one process. Otherwise it opens the file of each.
func (o *options) openTarget() error {
	var flags uintptr
	for kind, wanted := range o.wanted {
		if o.files[kind] != nil {
			o.wanted[kind] = false
		} else if wanted {
			flags |= kinds[kind].flag
		}
	}
	if flags == 0 && !o.parent && o.socket == -1 {
		return nil
	}
	if o.target == 0 {
		return failf("no target PID specified")
	}
	if o.inv.Host.NamespaceFiles == nil {
		return errNoNamespaces()
	}
	if o.parent {
		if err := o.openParent(); err != nil {
			return err
		}
		flags &^= cloneNewUser
		o.wanted[user] = false
	}
	if flags == 0 {
		return nil
	}
	if o.entersProcess() {
		if f, err := o.inv.Host.NamespaceFiles.Process(o.target, o.inode); err == nil {
			o.opened = append(o.opened, f)
			o.process, o.processFlags = f, flags
			return nil
		}
	}
	for kind, wanted := range o.wanted {
		if !wanted {
			continue
		}
		f, err := o.openPath(o.procPath("ns/" + kinds[kind].file))
		if err != nil {
			return err
		}
		o.files[kind] = f
	}
	return nil
}

// entersProcess reports whether setns(2) takes the descriptor of a process,
// which Linux has from 5.8.
func (o *options) entersProcess() bool {
	if o.inv.Host.System == nil {
		return false
	}
	u, err := o.inv.Host.System.Uname()
	if err != nil {
		return false
	}
	return releaseFrom(u.Release, 5, 8)
}

// releaseFrom reports whether the release of Linux is major.minor or later.
func releaseFrom(release string, major, minor int) bool {
	a, rest, _ := strings.Cut(release, ".")
	b := rest
	if i := strings.IndexFunc(rest, func(r rune) bool { return r < '0' || r > '9' }); i >= 0 {
		b = rest[:i]
	}
	x, err := strconv.Atoi(a)
	if err != nil {
		return false
	}
	y, err := strconv.Atoi(b)
	if err != nil {
		return false
	}
	return x > major || x == major && y >= minor
}

// openParent puts the parent of the user namespace in its place: that of the file
// of --user, or else that of the target.
func (o *options) openParent() error {
	f := o.files[user]
	if f == nil {
		var err error
		if f, err = o.openPath(o.procPath("ns/user")); err != nil {
			return err
		}
	}
	p, err := o.inv.Host.NamespaceFiles.UserParent(f)
	if err != nil {
		return failf("failed to open parent namespace: %s", applet.ErrorText(err))
	}
	o.opened = append(o.opened, p)
	o.files[user] = p
	return nil
}

// openSocket opens the network namespace of the socket of --net-socket, which
// takes the place of the one of --net.
func (o *options) openSocket() error {
	p, err := o.inv.Host.NamespaceFiles.Process(o.target, o.inode)
	if err != nil {
		return failf("failed to pidfd_open() for %d: %s", o.target, applet.ErrorText(err))
	}
	defer p.Close()
	f, err := o.inv.Host.NamespaceFiles.Socket(p, o.socket)
	if err != nil {
		var se *os.SyscallError
		if errors.As(err, &se) {
			return failf("%s: %s", se.Syscall, applet.ErrorText(se.Err))
		}
		return failf("cannot open the namespace of socket %d: %s", o.socket, applet.ErrorText(err))
	}
	o.opened = append(o.opened, f)
	o.files[net] = f
	o.processFlags &^= kinds[net].flag
	return nil
}

// openOfTarget opens the file name of the target in /proc, for what the messages
// of nsenter call what.
func (o *options) openOfTarget(name, what string) (*os.File, error) {
	if o.target == 0 {
		return nil, failf("neither filename nor target pid supplied for %s", what)
	}
	if o.inv.Host.NamespaceFiles == nil {
		return nil, errNoNamespaces()
	}
	return o.openPath(o.procPath(name))
}

// readOfTarget reads the file name of the target in /proc.
func (o *options) readOfTarget(name string) ([]byte, error) {
	f, err := o.openOfTarget(name, name)
	if err != nil {
		return nil, err
	}
	b, err := io.ReadAll(io.LimitReader(f, maxProcFile))
	if err != nil {
		return nil, failf("cannot read %s: %s", o.procPath(name), applet.ErrorText(err))
	}
	return b, nil
}

// readEnv reads the environment of the target.
func (o *options) readEnv() error {
	b, err := o.readOfTarget("environ")
	if err != nil {
		return err
	}
	o.environ = applet.Environ{}
	for kv := range strings.SplitSeq(string(b), "\x00") {
		// A program can write another text there.
		if strings.IndexByte(kv, '=') > 0 {
			o.environ = append(o.environ, kv)
		}
	}
	return nil
}

// openCgroup opens the list of the processes in the cgroup of the target, to
// which the program adds itself. Only version 2 has one cgroup for a process.
func (o *options) openCgroup() error {
	b, err := o.readOfTarget("cgroup")
	if err != nil {
		return err
	}
	if _, err := o.inv.Stat(cgroupRoot + "/cgroup.controllers"); err != nil {
		return failf("--join-cgroup needs version 2 of cgroups on %s", cgroupRoot)
	}
	for line := range strings.Lines(string(b)) {
		if dir, ok := strings.CutPrefix(strings.TrimSuffix(line, "\n"), "0::"); ok {
			f, err := o.openFile(cgroupRoot+dir+"/cgroup.procs", vfs.O_WRONLY|vfs.O_APPEND)
			if err != nil {
				return failf("failed to open cgroup.procs: %s", applet.ErrorText(err))
			}
			o.enter.Cgroup = f
			return nil
		}
	}
	return failf("process %d has no cgroup of version 2", o.target)
}

// spaces fills the list of the namespaces to enter, and their names for a
// message. The user namespace of a file comes first, because it gives the right to
// enter those of the target.
func (o *options) spaces() {
	add := func(f *os.File, flags uintptr, name string) {
		if f != nil && flags != 0 {
			o.enter.Spaces = append(o.enter.Spaces, proc.EnterSpace{File: f, Flags: flags})
			o.names = append(o.names, name)
		}
	}
	add(o.files[user], cloneNewUser, "namespace 'ns/user'")
	add(o.process, o.processFlags, "namespaces")
	for kind, f := range o.files {
		if kind != user {
			add(f, kinds[kind].flag, "namespace 'ns/"+kinds[kind].file+"'")
		}
	}
}
