//go:build linux && !wasip2

package applet

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// Constants of linux/loop.h that golang.org/x/sys/unix does not have, and the
// limits of the search for a free device.
const (
	loopMajor         = 7
	loopFlagReadOnly  = 1
	loopFlagAutoclear = 4
	loopFlagPartScan  = 8
	loopFlagDirectIO  = 16
	loopDirectory     = "/dev/loop"
	loopControl       = "/dev/loop-control"
	maxLoopTries      = 16
	loopRetryWait     = 20 * time.Millisecond
)

// systemLoops is the part Loops of Linux.
type systemLoops struct{}

func hostLoops() Loops {
	return systemLoops{}
}

// Attach takes a loop device and connects the file to it.
func (systemLoops) Attach(r LoopRequest) (Loop, error) {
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
	if r.Keep && r.Device != "" {
		if err := addLoop(r.Device); err != nil {
			return Loop{}, err
		}
	}
	// Another process can take the free device first, so this tries again.
	for try := range maxLoopTries {
		if try > 0 {
			time.Sleep(loopRetryWait)
		}
		device := r.Device
		if device == "" {
			if device, err = (systemLoops{}).Free(); err != nil {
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

// controlLoop makes a call on the control device of the loop devices.
func controlLoop(name string, req uint, n int) (int, error) {
	fd, err := unix.Open(loopControl, unix.O_RDWR|unix.O_CLOEXEC, 0)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", loopControl, err)
	}
	defer unix.Close(fd)
	r, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), uintptr(req), uintptr(n))
	if errno != 0 {
		return 0, fmt.Errorf("%s: %w", name, errno)
	}
	return int(r), nil
}

// Free returns the path of a loop device that no file is connected to.
func (systemLoops) Free() (string, error) {
	n, err := controlLoop("LOOP_CTL_GET_FREE", unix.LOOP_CTL_GET_FREE, 0)
	if err != nil {
		return "", err
	}
	return loopDirectory + strconv.Itoa(n), nil
}

// loopNumber returns the number of the loop device at path.
func loopNumber(path string) (int, bool) {
	s, ok := strings.CutPrefix(path, loopDirectory)
	if !ok {
		return 0, false
	}
	n, err := strconv.ParseUint(s, 10, 20)
	return int(n), err == nil
}

// addLoop makes the loop device at path when the system does not have it.
func addLoop(path string) error {
	var st unix.Stat_t
	n, ok := loopNumber(path)
	if err := unix.Lstat(path, &st); !ok || !errors.Is(err, unix.ENOENT) {
		return nil
	}
	if _, err := controlLoop("LOOP_CTL_ADD", unix.LOOP_CTL_ADD, n); err != nil && !errors.Is(err, unix.EEXIST) {
		return err
	}
	return nil
}

// openLoop opens the loop device at path. A pipe or a file at that path fails
// with ENOTTY, before a call can change it.
func openLoop(path string, mode int) (int, error) {
	fd, err := retryInt(func() (int, error) {
		return unix.Open(path, mode|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	})
	if err != nil {
		return -1, fmt.Errorf("%s: %w", path, err)
	}
	var st unix.Stat_t
	if err = unix.Fstat(fd, &st); err == nil && (st.Mode&unix.S_IFMT != unix.S_IFBLK || unix.Major(uint64(st.Rdev)) != loopMajor) {
		err = unix.ENOTTY
	}
	if err != nil {
		unix.Close(fd)
		return -1, fmt.Errorf("%s: %w", path, err)
	}
	return fd, nil
}

// connectLoop connects the open file to the loop device, and returns the open
// device.
func connectLoop(device string, file int, readOnly bool, r LoopRequest) (int, error) {
	mode := unix.O_RDWR
	if readOnly {
		mode = unix.O_RDONLY
	}
	fd, err := openLoop(device, mode)
	if err != nil {
		return -1, err
	}
	config := unix.LoopConfig{Fd: uint32(file), Size: r.SectorSize}
	config.Info.Offset, config.Info.Sizelimit = r.Offset, r.SizeLimit
	if !r.Keep {
		config.Info.Flags |= loopFlagAutoclear
	}
	if readOnly {
		config.Info.Flags |= loopFlagReadOnly
	}
	if r.PartScan {
		config.Info.Flags |= loopFlagPartScan
	}
	if r.DirectIO {
		config.Info.Flags |= loopFlagDirectIO
	}
	name := r.Ref
	if name == "" {
		name = r.File
	}
	copy(config.Info.File_name[:len(config.Info.File_name)-1], name)
	err = unix.IoctlLoopConfigure(fd, &config)
	// Linux 5.8 added LOOP_CONFIGURE. An older kernel needs a call for each
	// part.
	if errors.Is(err, unix.EINVAL) || errors.Is(err, unix.ENOTTY) || errors.Is(err, unix.ENOSYS) {
		if err = unix.IoctlSetInt(fd, unix.LOOP_SET_FD, file); err == nil {
			if err = configureOld(fd, &config, r); err != nil {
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

// configureOld sets the parts of config, for a kernel without LOOP_CONFIGURE.
func configureOld(fd int, config *unix.LoopConfig, r LoopRequest) error {
	if r.SectorSize != 0 {
		if err := unix.IoctlSetInt(fd, unix.LOOP_SET_BLOCK_SIZE, int(r.SectorSize)); err != nil {
			return err
		}
	}
	if err := unix.IoctlLoopSetStatus64(fd, &config.Info); err != nil {
		return err
	}
	if r.DirectIO {
		return unix.IoctlSetInt(fd, unix.LOOP_SET_DIRECT_IO, 1)
	}
	return nil
}

// change opens the loop device at path and makes one call on it.
func (systemLoops) change(path, name string, req uint, value int) error {
	fd, err := openLoop(path, unix.O_RDONLY)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	// A device that another process uses for a moment answers EAGAIN.
	for range maxLoopTries {
		if err = unix.IoctlSetInt(fd, req, value); !errors.Is(err, unix.EAGAIN) {
			break
		}
		time.Sleep(loopRetryWait)
	}
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

// Detach sends LOOP_CLR_FD.
func (l systemLoops) Detach(path string) error {
	return l.change(path, "LOOP_CLR_FD", unix.LOOP_CLR_FD, 0)
}

// SetCapacity sends LOOP_SET_CAPACITY.
func (l systemLoops) SetCapacity(path string) error {
	return l.change(path, "LOOP_SET_CAPACITY", unix.LOOP_SET_CAPACITY, 0)
}

// SetSectorSize sends LOOP_SET_BLOCK_SIZE.
func (l systemLoops) SetSectorSize(path string, size uint64) error {
	if size > 1<<30 {
		return fmt.Errorf("LOOP_SET_BLOCK_SIZE: %w", unix.EINVAL)
	}
	return l.change(path, "LOOP_SET_BLOCK_SIZE", unix.LOOP_SET_BLOCK_SIZE, int(size))
}

// SetDirectIO sends LOOP_SET_DIRECT_IO.
func (l systemLoops) SetDirectIO(path string, on bool) error {
	value := 0
	if on {
		value = 1
	}
	return l.change(path, "LOOP_SET_DIRECT_IO", unix.LOOP_SET_DIRECT_IO, value)
}

// Remove sends LOOP_CTL_REMOVE for the number of the device.
func (systemLoops) Remove(path string) error {
	n, ok := loopNumber(path)
	if !ok {
		return fmt.Errorf("%s: %w", path, unix.ENOTTY)
	}
	_, err := controlLoop("LOOP_CTL_REMOVE", unix.LOOP_CTL_REMOVE, n)
	return err
}

// Status reads the status with LOOP_GET_STATUS64.
func (systemLoops) Status(path string) (LoopStatus, error) {
	fd, err := openLoop(path, unix.O_RDONLY)
	if err != nil {
		return LoopStatus{}, err
	}
	defer unix.Close(fd)
	info, err := unix.IoctlLoopGetStatus64(fd)
	if err != nil {
		return LoopStatus{}, fmt.Errorf("LOOP_GET_STATUS64: %w", err)
	}
	return LoopStatus{
		Major: unix.Major(info.Device), Minor: unix.Minor(info.Device), Inode: info.Inode,
		Ref: unix.ByteSliceToString(info.File_name[:]),
	}, nil
}

// Keep clears the flag that makes the device go away with its last user.
func (systemLoops) Keep(path string) error {
	fd, err := openLoop(path, unix.O_RDONLY)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	info, err := unix.IoctlLoopGetStatus64(fd)
	if err != nil {
		return fmt.Errorf("LOOP_GET_STATUS64: %w", err)
	}
	if info.Flags&loopFlagAutoclear == 0 {
		return nil
	}
	info.Flags &^= loopFlagAutoclear
	if err := unix.IoctlLoopSetStatus64(fd, info); err != nil {
		return fmt.Errorf("LOOP_SET_STATUS64: %w", err)
	}
	return nil
}
