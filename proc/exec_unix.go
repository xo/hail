//go:build (linux || (!tinygo && unix)) && !wasip2

package proc

// This file replaces the process with a program after it sets the
// attributes of a wrapper on the process itself (D57).

import (
	"errors"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// CanExec reports whether this build can replace the process with a
// program, as execve(2) does. It is false where [Exec] fails.
const CanExec = true

// GroupLeader reports whether the process leads its process group, as a
// program that a shell with job control starts does.
func GroupLeader() bool {
	return unix.Getpgrp() == os.Getpid()
}

// Exec replaces the process with the file at path, with the arguments argv
// and the attributes attr, as GNU nice, nohup and chroot do. It sets each
// attribute on the process itself, and then calls execve. Only a process
// that holds nothing but a wrapper calls it: a standalone binary of an
// applet, or a link to hail that another program runs (D54, D57). The
// shell never calls it (D7).
//
// Files becomes the descriptors 0, 1 and 2, and Dir the working directory.
// Setsid and Setpgid apply to the process, and Setctty makes descriptor 0
// its controlling terminal. Exec returns only when it fails. When execve
// fails, the descriptors 0, 1 and 2, the working directory and the umask
// are given back, so that the caller can report the error where its
// standard error was. A setting that fails
// gives an [*AttrError].
func Exec(path string, argv []string, attr *Attr) error {
	if attr == nil {
		attr = &Attr{}
	}
	if len(argv) == 0 {
		return errors.New("the argument list is empty")
	}
	attr = keepDir(tellIgnored(path, attr))
	// Linux keeps the niceness, the affinity and the scheduling policy of
	// each thread. The thread that sets them must call execve.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	restore, err := dupFiles(attr.Files)
	if err != nil {
		return err
	}
	back, err := saveSelf(attr)
	if err != nil {
		restore()
		return err
	}
	if err := setSelf(attr); err != nil {
		back()
		restore()
		return err
	}
	err = execSearch(path, argv, attr.Env, attr.Settings.Search)
	back()
	restore()
	return err
}

// saveSelf keeps the working directory and the umask that setSelf changes,
// and returns a function that puts them back when execve fails (D57). The
// directory is kept as an open descriptor, so that it comes back even when
// its path changed.
func saveSelf(attr *Attr) (func(), error) {
	dir := -1
	if attr.Dir != "" {
		fd, err := unix.Open(".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
		if err != nil {
			return nil, err
		}
		dir = fd
	}
	mask := -1
	if attr.SetUmask {
		mask = syscall.Umask(0)
		syscall.Umask(mask)
	}
	return func() {
		if dir >= 0 {
			_ = unix.Fchdir(dir)
			_ = unix.Close(dir)
		}
		if mask >= 0 {
			syscall.Umask(mask)
		}
	}, nil
}

// setSelf sets the attributes of attr, other than the files, on the
// process.
func setSelf(attr *Attr) error {
	if attr.Dir != "" {
		if err := syscall.Chdir(attr.Dir); err != nil {
			return err
		}
	}
	if attr.SetUmask {
		syscall.Umask(int(attr.Umask))
	}
	for _, l := range attr.Limits {
		if err := setLimit(l); err != nil {
			return &LimitError{Err: err}
		}
	}
	for _, sig := range attr.Default {
		setDefault(sig)
	}
	for _, sig := range attr.Ignore {
		signal.Ignore(sig)
	}
	pid := os.Getpid()
	switch {
	case attr.Setsid:
		if _, err := unix.Setsid(); err != nil {
			return &AttrError{Setting: SettingSetsid, Pid: pid, Err: err}
		}
		if attr.Setctty {
			if err := unix.IoctlSetInt(0, unix.TIOCSCTTY, 1); err != nil {
				return &AttrError{Setting: SettingCtty, Pid: pid, Err: err}
			}
		}
	case attr.Setpgid:
		if err := unix.Setpgid(0, attr.Pgid); err != nil {
			return err
		}
	}
	if s, err := applySettings(&attr.Settings); err != nil {
		return &AttrError{Setting: s, Pid: pid, Err: err}
	}
	return nil
}

// dupFiles makes files the descriptors 0, 1 and 2 of the process, and
// returns a function that gives the old ones back. A descriptor whose file
// is already that descriptor stays as it is.
func dupFiles(files []*os.File) (restore func(), err error) {
	n := min(len(files), 3)
	src := make([]int, n)
	same := true
	for i := range n {
		src[i] = -1
		if files[i] != nil {
			src[i] = int(files[i].Fd())
		}
		same = same && src[i] == i
	}
	if same {
		return func() {}, nil
	}
	// Copy each source above the targets first, so that a dup onto one
	// target cannot close the source of another.
	tmp := make([]int, n)
	saved := make([]int, n)
	closeAll := func(fds []int) {
		for _, fd := range fds {
			if fd >= 0 {
				_ = unix.Close(fd)
			}
		}
	}
	for i := range n {
		tmp[i], saved[i] = -1, -1
		if s, err := unix.FcntlInt(uintptr(i), unix.F_DUPFD_CLOEXEC, n); err == nil {
			saved[i] = s
		}
		if src[i] < 0 {
			continue
		}
		t, err := unix.FcntlInt(uintptr(src[i]), unix.F_DUPFD_CLOEXEC, n)
		if err != nil {
			closeAll(tmp)
			closeAll(saved)
			return nil, err
		}
		tmp[i] = t
	}
	put := func(fds []int) {
		for i, fd := range fds {
			if fd < 0 {
				_ = unix.Close(i)
				continue
			}
			_ = unix.Dup2(fd, i)
		}
	}
	put(tmp)
	closeAll(tmp)
	return func() {
		put(saved)
		closeAll(saved)
	}, nil
}

// execSearch replaces the process with the program name, as execvp of
// glibc does when search is true: a name without a slash is found in the
// PATH of env, or in /bin and /usr/bin without PATH, and a file that the
// kernel refuses with ENOEXEC runs under /bin/sh. When search is false, it
// calls execve once. It returns only when it fails.
func execSearch(name string, argv, env []string, search bool) error {
	if name == "" {
		return syscall.ENOENT
	}
	if env == nil {
		env = []string{}
	}
	if !search {
		return syscall.Exec(name, argv, env)
	}
	if strings.Contains(name, "/") {
		return execFile(name, argv, env)
	}
	path, ok := "", false
	for _, kv := range env {
		if v, found := strings.CutPrefix(kv, "PATH="); found {
			path, ok = v, true
		}
	}
	if !ok {
		path = "/bin:/usr/bin"
	}
	denied := false
	for _, dir := range strings.Split(path, ":") {
		if dir == "" {
			dir = "."
		}
		err := execFile(dir+"/"+name, argv, env)
		switch {
		case errors.Is(err, syscall.EACCES):
			denied = true
		case errors.Is(err, syscall.ENOENT), errors.Is(err, syscall.ENOTDIR),
			errors.Is(err, syscall.ESTALE), errors.Is(err, syscall.ENODEV),
			errors.Is(err, syscall.ETIMEDOUT):
		default:
			return err
		}
	}
	if denied {
		return syscall.EACCES
	}
	return syscall.ENOENT
}

// execFile replaces the process with the file at path, or with /bin/sh
// reading it when the kernel refuses it with ENOEXEC.
func execFile(path string, argv, env []string) error {
	err := syscall.Exec(path, argv, env)
	if errors.Is(err, syscall.ENOEXEC) {
		sh := append([]string{argv[0], path}, argv[1:]...)
		_ = syscall.Exec("/bin/sh", sh, env)
	}
	return err
}
