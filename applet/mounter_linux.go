//go:build linux && !wasip2

package applet

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// Constants that golang.org/x/sys/unix does not have.
const (
	moveMountBeneath     = 0x200
	fsconfigCreateExcl   = 8
	msNoSymFollow        = 0x100
	maxFsconfigValue     = 255
	maxMountMessages     = 16
	maxLoopTries         = 16
	loopRetryWait        = 20 * time.Millisecond
	loopFlagReadOnly     = 1
	loopFlagAutoclear    = 4
	loopDirectory        = "/dev/loop"
	loopControl          = "/dev/loop-control"
	emptyPathNoAutomount = unix.AT_EMPTY_PATH | unix.AT_NO_AUTOMOUNT
)

// systemMounter is the part Mounter of Linux. It uses the calls that build a
// mount from an open file, which Linux 5.12 completed, and mount(2) on an
// older kernel.
type systemMounter struct{}

func hostMounter() Mounter {
	return systemMounter{}
}

// Mount does what r asks.
func (systemMounter) Mount(r MountRequest) error {
	moves := r.Op == MountNew || r.Op == MountBind || r.Op == MountMove
	if !newMountCalls() || slices.ContainsFunc(r.Options, longOption) {
		return oldMount(r)
	}
	var at int
	var err error
	if moves {
		at, err = attach(r)
	} else {
		at, err = openTarget(r)
	}
	if err != nil {
		return err
	}
	defer unix.Close(at)
	if r.Op == MountRemount {
		if err := reconfigure(r, at); err != nil {
			return err
		}
	}
	if r.Op == MountRemount || r.Op == MountAttrs {
		if err := setAttrs(at, r); err != nil {
			return err
		}
	}
	return propagate(r.Propagation, func(p PropagationChange) error {
		return unix.MountSetattr(at, "", atRecursive(p.Recursive), &unix.MountAttr{Propagation: uint64(propagationFlag(p.To))})
	})
}

// openTarget opens the target of r.
func openTarget(r MountRequest) (int, error) {
	fd, err := openPath(r.Target, r.TargetLinks)
	if err != nil {
		return -1, &MountError{Step: StepTarget, Err: err}
	}
	return fd, nil
}

// propagate makes each change of list with set.
func propagate(list []PropagationChange, set func(PropagationChange) error) error {
	for _, p := range list {
		if err := set(p); err != nil {
			return &MountError{Step: StepPropagation, Err: err}
		}
	}
	return nil
}

// newMountCalls reports whether the kernel has the calls that build a mount.
// The newest of them is mount_setattr. A kernel that has it finds a wrong
// descriptor.
func newMountCalls() bool {
	err := unix.MountSetattr(-1, "", unix.AT_EMPTY_PATH, &unix.MountAttr{Attr_set: unix.MOUNT_ATTR_RDONLY})
	return !errors.Is(err, unix.ENOSYS) && !errors.Is(err, unix.EPERM)
}

// longOption reports whether fsconfig(2) refuses the value of the option o
// for its length. mount(2) takes a longer one, such as the lowerdir of an
// overlay with many layers.
func longOption(o string) bool {
	_, value, _ := strings.Cut(o, "=")
	return len(value) > maxFsconfigValue
}

// openPath opens the path p only as a place in the tree.
func openPath(p string, links PathLinks) (int, error) {
	flags := unix.O_PATH | unix.O_CLOEXEC
	if links != LinksFollowed {
		flags |= unix.O_NOFOLLOW
	}
	if links != LinksRefused {
		return retryInt(func() (int, error) { return unix.Open(p, flags, 0) })
	}
	fd, err := retryInt(func() (int, error) {
		return unix.Openat2(unix.AT_FDCWD, p, &unix.OpenHow{Flags: uint64(flags), Resolve: unix.RESOLVE_NO_SYMLINKS})
	})
	if errors.Is(err, unix.ENOSYS) || errors.Is(err, unix.EPERM) {
		return retryInt(func() (int, error) { return unix.Open(p, flags, 0) })
	}
	return fd, err
}

// retryInt calls f again while a signal interrupts it.
func retryInt(f func() (int, error)) (int, error) {
	for {
		n, err := f()
		if !errors.Is(err, unix.EINTR) {
			return n, err
		}
	}
}

// openSource opens the source of a bind mount or of a move. A folder opens
// as a folder first, because that makes an automounter mount it.
func openSource(r MountRequest) (int, error) {
	fd, err := openPath(r.Source, r.SourceLinks)
	if err != nil {
		return -1, err
	}
	dir, err := unix.Openat(fd, ".", unix.O_PATH|unix.O_CLOEXEC|unix.O_DIRECTORY, 0)
	if err != nil {
		return fd, nil
	}
	unix.Close(fd)
	return dir, nil
}

// attach makes the mount of r and puts it at the target. It returns the new
// mount.
func attach(r MountRequest) (int, error) {
	var fd int
	var err error
	if r.Op == MountNew {
		fd, err = newMount(r)
	} else {
		fd, err = copyMount(r)
	}
	if err != nil {
		return -1, err
	}
	target, err := openTarget(r)
	if err != nil {
		unix.Close(fd)
		return -1, err
	}
	defer unix.Close(target)
	flags := unix.MOVE_MOUNT_F_EMPTY_PATH | unix.MOVE_MOUNT_T_EMPTY_PATH
	if r.Beneath {
		flags |= moveMountBeneath
	}
	if err := unix.MoveMount(fd, "", target, "", flags); err != nil {
		unix.Close(fd)
		return -1, &MountError{Step: StepAttach, Err: err}
	}
	return fd, nil
}

// copyMount opens the source of a bind mount or of a move, and changes its
// attributes before it appears in the tree.
func copyMount(r MountRequest) (int, error) {
	source, err := openSource(r)
	if err != nil {
		return -1, &MountError{Step: StepSource, Err: err}
	}
	defer unix.Close(source)
	flags := uint(unix.OPEN_TREE_CLOEXEC | unix.AT_EMPTY_PATH)
	if r.Op == MountBind {
		flags |= unix.OPEN_TREE_CLONE
		if r.Recursive {
			flags |= unix.AT_RECURSIVE
		}
	}
	fd, err := unix.OpenTree(source, "", flags)
	if err != nil {
		return -1, &MountError{Step: StepSource, Err: err}
	}
	if err := setAttrs(fd, r); err != nil {
		unix.Close(fd)
		return -1, err
	}
	return fd, nil
}

// newMount returns a new mount that is not in the tree yet.
func newMount(r MountRequest) (int, error) {
	fs, err := unix.Fsopen(r.Type, unix.FSOPEN_CLOEXEC)
	if err != nil {
		return -1, &MountError{Step: StepType, Err: err}
	}
	defer unix.Close(fs)
	if err := unix.FsconfigSetString(fs, "source", r.Source); err != nil {
		return -1, contextError(fs, StepConfig, err)
	}
	if err := setOptions(fs, r.Options); err != nil {
		return -1, err
	}
	if r.Exclusive {
		_, _, errno := unix.Syscall6(unix.SYS_FSCONFIG, uintptr(fs), fsconfigCreateExcl, 0, 0, 0, 0)
		err = nil
		if errno != 0 {
			err = errno
		}
	} else {
		err = unix.FsconfigCreate(fs)
	}
	if err != nil {
		return -1, contextError(fs, StepConfig, err)
	}
	fd, err := unix.Fsmount(fs, unix.FSMOUNT_CLOEXEC, int(attrFlags(r.Set|r.SetAll)))
	if err != nil {
		return -1, contextError(fs, StepConfig, err)
	}
	return fd, nil
}

// reconfigure gives the file system of the mount target the options of r.
func reconfigure(r MountRequest, target int) error {
	fs, err := unix.Fspick(target, "", unix.FSPICK_CLOEXEC|unix.FSPICK_EMPTY_PATH|unix.FSPICK_NO_AUTOMOUNT)
	if err != nil {
		return &MountError{Step: StepTarget, Err: err}
	}
	defer unix.Close(fs)
	if err := setOptions(fs, r.Options); err != nil {
		return err
	}
	if err := unix.FsconfigReconfigure(fs); err != nil {
		return contextError(fs, StepConfig, err)
	}
	return nil
}

// setOptions gives the options to the file system context fs.
func setOptions(fs int, options []string) error {
	for _, o := range options {
		var err error
		if key, value, ok := strings.Cut(o, "="); ok {
			err = unix.FsconfigSetString(fs, key, value)
		} else {
			err = unix.FsconfigSetFlag(fs, key)
		}
		if err != nil {
			return contextError(fs, StepConfig, err)
		}
	}
	return nil
}

// contextError returns the error err of step with the messages of the file
// system context fs. The kernel starts the text of an error with "e ".
func contextError(fs int, step string, err error) error {
	e := &MountError{Step: step, Err: err}
	buf := make([]byte, 4096)
	for range maxMountMessages {
		n, err := unix.Read(fs, buf)
		if err != nil || n <= 0 {
			break
		}
		if s, ok := strings.CutPrefix(strings.TrimRight(string(buf[:n]), "\n"), "e "); ok {
			e.Messages = append(e.Messages, s)
		}
	}
	return e
}

// setAttrs changes the attributes of the mount fd.
func setAttrs(fd int, r MountRequest) error {
	for _, c := range [...]struct {
		set, clear MountAttr
		flags      uint
	}{{r.Set, r.Clear, 0}, {r.SetAll, r.ClearAll, unix.AT_RECURSIVE}} {
		if c.set|c.clear == 0 {
			continue
		}
		a := unix.MountAttr{Attr_set: attrFlags(c.set), Attr_clr: attrFlags(c.clear &^ AttrAtime)}
		if (c.set|c.clear)&AttrAtime != 0 {
			a.Attr_clr |= unix.MOUNT_ATTR__ATIME
		}
		if err := unix.MountSetattr(fd, "", emptyPathNoAutomount|c.flags, &a); err != nil {
			return &MountError{Step: StepAttrs, Err: err}
		}
	}
	return nil
}

func atRecursive(on bool) uint {
	if on {
		return emptyPathNoAutomount | unix.AT_RECURSIVE
	}
	return emptyPathNoAutomount
}

// attrTable gives the flags of the kernel for each attribute, for
// mount_setattr(2) and for mount(2).
var attrTable = [...]struct {
	attr     MountAttr
	new, old uint64
}{
	{AttrReadOnly, unix.MOUNT_ATTR_RDONLY, unix.MS_RDONLY},
	{AttrNoSUID, unix.MOUNT_ATTR_NOSUID, unix.MS_NOSUID},
	{AttrNoDev, unix.MOUNT_ATTR_NODEV, unix.MS_NODEV},
	{AttrNoExec, unix.MOUNT_ATTR_NOEXEC, unix.MS_NOEXEC},
	{AttrNoAtime, unix.MOUNT_ATTR_NOATIME, unix.MS_NOATIME},
	{AttrStrictAtime, unix.MOUNT_ATTR_STRICTATIME, unix.MS_STRICTATIME},
	{AttrRelAtime, unix.MOUNT_ATTR_RELATIME, unix.MS_RELATIME},
	{AttrNoDirAtime, unix.MOUNT_ATTR_NODIRATIME, unix.MS_NODIRATIME},
	{AttrNoSymFollow, unix.MOUNT_ATTR_NOSYMFOLLOW, msNoSymFollow},
}

func attrFlags(a MountAttr) (flags uint64) {
	for _, e := range attrTable {
		if a&e.attr != 0 {
			flags |= e.new
		}
	}
	return flags
}

func propagationFlag(p Propagation) uintptr {
	switch p {
	case PropagationShared:
		return unix.MS_SHARED
	case PropagationSlave:
		return unix.MS_SLAVE
	case PropagationUnbindable:
		return unix.MS_UNBINDABLE
	}
	return unix.MS_PRIVATE
}

// superFlags holds the options of a file system that mount(2) takes as a
// flag.
var superFlags = map[string]struct {
	flag uintptr
	on   bool
}{
	"ro": {unix.MS_RDONLY, true}, "rw": {unix.MS_RDONLY, false},
	"sync": {unix.MS_SYNCHRONOUS, true}, "async": {unix.MS_SYNCHRONOUS, false},
	"dirsync": {unix.MS_DIRSYNC, true},
	"mand":    {unix.MS_MANDLOCK, true}, "nomand": {unix.MS_MANDLOCK, false},
	"lazytime": {unix.MS_LAZYTIME, true}, "nolazytime": {unix.MS_LAZYTIME, false},
}

// oldMount does r with mount(2). It reaches the target through its open file,
// and through its path where /proc is not mounted.
func oldMount(r MountRequest) error {
	if r.Beneath || r.Exclusive {
		return &MountError{Step: StepMount, Err: unix.ENOSYS}
	}
	if r.SetAll|r.ClearAll != 0 {
		return &MountError{Step: StepAttrs, Err: unix.ENOSYS}
	}
	target, err := openTarget(r)
	if err != nil {
		return err
	}
	defer unix.Close(target)
	place := fdPath(target, r.Target)
	var attrs, super uintptr
	for _, e := range attrTable {
		if r.Set&e.attr != 0 {
			attrs |= uintptr(e.old)
		}
	}
	var data []string
	for _, o := range r.Options {
		f, ok := superFlags[o]
		switch {
		case !ok:
			data = append(data, o)
		case f.on:
			super |= f.flag
		default:
			super &^= f.flag
		}
	}
	call := func(source, fstype string, flags uintptr, data string) error {
		if err := unix.Mount(source, place, fstype, flags, data); err != nil {
			return &MountError{Step: StepMount, Err: err}
		}
		return nil
	}
	switch r.Op {
	case MountNew:
		err = call(r.Source, r.Type, attrs|super, strings.Join(data, ","))
	case MountBind, MountMove:
		source, serr := openSource(r)
		if serr != nil {
			return &MountError{Step: StepSource, Err: serr}
		}
		defer unix.Close(source)
		flags := uintptr(unix.MS_MOVE)
		if r.Op == MountBind {
			flags = unix.MS_BIND
			if r.Recursive {
				flags |= unix.MS_REC
			}
		}
		err = call(fdPath(source, r.Source), "", flags, "")
	case MountRemount:
		err = call("", "", unix.MS_REMOUNT|attrs|super, strings.Join(data, ","))
	}
	if err != nil {
		return err
	}
	// The new mount is on top of the open target, so a later call opens the
	// path again.
	if r.Op == MountNew || r.Op == MountBind || r.Op == MountMove {
		top, err := openTarget(r)
		if err != nil {
			return err
		}
		defer unix.Close(top)
		target, place = top, fdPath(top, r.Target)
	}
	if (r.Op == MountAttrs || r.Op == MountBind) && r.Set|r.Clear != 0 {
		// This call clears each attribute that it does not name.
		attrs |= oldAttrs(target, r.Set|r.Clear)
		if err := call("", "", unix.MS_REMOUNT|unix.MS_BIND|attrs, ""); err != nil {
			return err
		}
	}
	return propagate(r.Propagation, func(p PropagationChange) error {
		flags := propagationFlag(p.To)
		if p.Recursive {
			flags |= unix.MS_REC
		}
		return unix.Mount("", place, "", flags, "")
	})
}

// oldAttrs returns the attributes of the mount fd as flags of mount(2),
// without those of the set change.
func oldAttrs(fd int, change MountAttr) (flags uintptr) {
	var st unix.Statfs_t
	if unix.Fstatfs(fd, &st) != nil {
		return 0
	}
	if change&AttrAtime != 0 {
		change |= AttrAtime
	}
	for _, e := range [...]struct {
		attr MountAttr
		has  int64
		flag uintptr
	}{
		{AttrReadOnly, unix.ST_RDONLY, unix.MS_RDONLY},
		{AttrNoSUID, unix.ST_NOSUID, unix.MS_NOSUID},
		{AttrNoDev, unix.ST_NODEV, unix.MS_NODEV},
		{AttrNoExec, unix.ST_NOEXEC, unix.MS_NOEXEC},
		{AttrNoAtime, unix.ST_NOATIME, unix.MS_NOATIME},
		{AttrRelAtime, unix.ST_RELATIME, unix.MS_RELATIME},
		{AttrNoDirAtime, unix.ST_NODIRATIME, unix.MS_NODIRATIME},
	} {
		if change&e.attr == 0 && int64(st.Flags)&e.has != 0 {
			flags |= e.flag
		}
	}
	return flags
}

// fdPath returns the path of the open file fd in /proc, or p where /proc
// does not show it.
func fdPath(fd int, p string) string {
	name := "/proc/self/fd/" + strconv.Itoa(fd)
	var st unix.Stat_t
	if unix.Lstat(name, &st) != nil {
		return p
	}
	return name
}

// Unmount calls umount2(2).
func (systemMounter) Unmount(target string, how UnmountFlags) error {
	flags := unix.UMOUNT_NOFOLLOW
	if how&UnmountForce != 0 {
		flags |= unix.MNT_FORCE
	}
	if how&UnmountLazy != 0 {
		flags |= unix.MNT_DETACH
	}
	return unix.Unmount(target, flags)
}

// AttachLoop takes a free loop device and connects the file to it.
func (systemMounter) AttachLoop(r LoopRequest) (Loop, error) {
	readOnly := r.ReadOnly
	how := unix.OpenHow{Flags: unix.O_RDWR | unix.O_CLOEXEC, Resolve: unix.RESOLVE_NO_SYMLINKS}
	if readOnly {
		how.Flags = unix.O_RDONLY | unix.O_CLOEXEC
	}
	open := func() (int, error) {
		fd, err := unix.Openat2(unix.AT_FDCWD, r.File, &how)
		if errors.Is(err, unix.ENOSYS) {
			return unix.Open(r.File, int(how.Flags)|unix.O_NOFOLLOW, 0)
		}
		return fd, err
	}
	file, err := retryInt(open)
	if !readOnly && (errors.Is(err, unix.EROFS) || errors.Is(err, unix.EACCES)) {
		readOnly = true
		how.Flags = unix.O_RDONLY | unix.O_CLOEXEC
		file, err = retryInt(open)
	}
	if err != nil {
		return Loop{}, fmt.Errorf("open: %w", err)
	}
	defer unix.Close(file)
	// Another process can take the free device first, so this tries again.
	for try := range maxLoopTries {
		if try > 0 {
			time.Sleep(loopRetryWait)
		}
		device := r.Device
		if device == "" {
			if device, err = freeLoop(); err != nil {
				return Loop{}, err
			}
		}
		var fd int
		if fd, err = connectLoop(device, file, readOnly, r); err == nil {
			return Loop{Path: device, ReadOnly: readOnly, Close: func() error { return unix.Close(fd) }}, nil
		}
		if !errors.Is(err, unix.EBUSY) || r.Device != "" {
			break
		}
	}
	return Loop{}, err
}

// freeLoop returns the path of a loop device that no file is connected to.
func freeLoop() (string, error) {
	fd, err := unix.Open(loopControl, unix.O_RDWR|unix.O_CLOEXEC, 0)
	if err != nil {
		return "", fmt.Errorf("%s: %w", loopControl, err)
	}
	defer unix.Close(fd)
	n, err := unix.IoctlRetInt(fd, unix.LOOP_CTL_GET_FREE)
	if err != nil {
		return "", fmt.Errorf("LOOP_CTL_GET_FREE: %w", err)
	}
	return loopDirectory + strconv.Itoa(n), nil
}

// connectLoop connects the open file to the loop device, and returns the open
// device. The device disconnects itself after its last user.
func connectLoop(device string, file int, readOnly bool, r LoopRequest) (int, error) {
	mode := unix.O_RDWR
	if readOnly {
		mode = unix.O_RDONLY
	}
	fd, err := unix.Open(device, mode|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return -1, fmt.Errorf("%s: %w", device, err)
	}
	config := unix.LoopConfig{Fd: uint32(file)}
	config.Info.Offset, config.Info.Sizelimit = r.Offset, r.SizeLimit
	config.Info.Flags = loopFlagAutoclear
	if readOnly {
		config.Info.Flags |= loopFlagReadOnly
	}
	copy(config.Info.File_name[:len(config.Info.File_name)-1], r.File)
	err = unix.IoctlLoopConfigure(fd, &config)
	// Linux 5.8 added LOOP_CONFIGURE. An older kernel needs two calls.
	if errors.Is(err, unix.EINVAL) || errors.Is(err, unix.ENOTTY) || errors.Is(err, unix.ENOSYS) {
		if err = unix.IoctlSetInt(fd, unix.LOOP_SET_FD, file); err == nil {
			if err = unix.IoctlLoopSetStatus64(fd, &config.Info); err != nil {
				_ = unix.IoctlSetInt(fd, unix.LOOP_CLR_FD, 0)
			}
		}
	}
	if err != nil {
		unix.Close(fd)
		return -1, fmt.Errorf("%s: %w", device, err)
	}
	return fd, nil
}

// DetachLoop sends LOOP_CLR_FD. A device that the kernel cleared itself has
// no file, which is no error.
func (systemMounter) DetachLoop(path string) error {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return fmt.Errorf("open: %w", err)
	}
	defer unix.Close(fd)
	if err := unix.IoctlSetInt(fd, unix.LOOP_CLR_FD, 0); err != nil && !errors.Is(err, unix.ENXIO) {
		return fmt.Errorf("LOOP_CLR_FD: %w", err)
	}
	return nil
}
