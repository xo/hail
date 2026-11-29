//go:build linux

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"unsafe"
)

// spawnAttr is what a shell sets on a child that it starts.
type spawnAttr struct {
	// dir is the directory of the child, or empty for the directory of the
	// probe.
	dir string
	// fds gives the descriptors of the child: fds[i] becomes descriptor i.
	fds []int
	// group puts the child in a process group of its own.
	group bool
	// tty, when it is not -1, is the terminal that the group of the child
	// gets as its foreground. It needs group.
	tty int
}

// sigsetSize is the size of the signal set of rt_sigprocmask, in bytes.
const sigsetSize = 8

// The values of how for rt_sigprocmask.
const (
	sigBlock   = 0
	sigSetmask = 2
)

// spawn starts path with argv and env, with raw Linux system calls. TinyGo
// 0.44.0 refuses a directory, a SysProcAttr and any file in
// os.StartProcess, so os/exec cannot start a child for a shell under it.
//
// spawn allocates everything that the child needs before it forks, because
// the child of a program with many threads can only make system calls until
// it calls execve. It blocks every signal across the fork, as the runtime of
// Go does, so that the child runs no handler of the probe, and so that its
// TIOCSPGRP from a background group raises no SIGTTOU.
func spawn(path string, argv, env []string, a spawnAttr) (int, error) {
	pathp, err := syscall.BytePtrFromString(path)
	if err != nil {
		return 0, fmt.Errorf("converting %s: %w", path, err)
	}
	argvp, err := syscall.SlicePtrFromStrings(argv)
	if err != nil {
		return 0, fmt.Errorf("converting the arguments: %w", err)
	}
	envp, err := syscall.SlicePtrFromStrings(env)
	if err != nil {
		return 0, fmt.Errorf("converting the environment: %w", err)
	}
	var dirp *byte
	if a.dir != "" {
		if dirp, err = syscall.BytePtrFromString(a.dir); err != nil {
			return 0, fmt.Errorf("converting %s: %w", a.dir, err)
		}
	}
	var all, old [2]uint32
	all[0], all[1] = ^uint32(0), ^uint32(0)
	sigprocmask(sigSetmask, &all, &old)
	pid, _, errno := syscall.RawSyscall6(syscall.SYS_CLONE, uintptr(syscall.SIGCHLD), 0, 0, 0, 0, 0)
	if errno != 0 {
		sigprocmask(sigSetmask, &old, nil)
		return 0, fmt.Errorf("forking for %s: %w", path, errno)
	}
	if pid != 0 {
		// The parent sets the group and the foreground too, as a shell does,
		// so that both hold when spawn returns, whichever of the two runs
		// first. Every signal is still blocked, so TIOCSPGRP raises no
		// SIGTTOU here either.
		if a.group {
			_, _, _ = syscall.RawSyscall(syscall.SYS_SETPGID, pid, pid, 0)
			if a.tty != -1 {
				pgid := int32(pid)
				_, _, _ = syscall.RawSyscall(syscall.SYS_IOCTL, uintptr(a.tty), syscall.TIOCSPGRP, uintptr(unsafe.Pointer(&pgid)))
			}
		}
		sigprocmask(sigSetmask, &old, nil)
		return int(pid), nil
	}
	childExec(pathp, argvp, envp, dirp, a, &old)
	return 0, nil
}

// childExec runs in the child after the fork. It makes raw system calls
// only, and ends the child with status 127 when one fails.
func childExec(pathp *byte, argvp, envp []*byte, dirp *byte, a spawnAttr, old *[2]uint32) {
	fail := func() {
		_, _, _ = syscall.RawSyscall(syscall.SYS_EXIT_GROUP, 127, 0, 0)
	}
	if a.group {
		if _, _, e := syscall.RawSyscall(syscall.SYS_SETPGID, 0, 0, 0); e != 0 {
			fail()
		}
		if a.tty != -1 {
			pid, _, _ := syscall.RawSyscall(syscall.SYS_GETPID, 0, 0, 0)
			pgid := int32(pid)
			if _, _, e := syscall.RawSyscall(syscall.SYS_IOCTL, uintptr(a.tty), syscall.TIOCSPGRP, uintptr(unsafe.Pointer(&pgid))); e != 0 {
				fail()
			}
		}
	}
	for i, fd := range a.fds {
		if fd == i {
			continue
		}
		if _, _, e := syscall.RawSyscall(syscall.SYS_DUP3, uintptr(fd), uintptr(i), 0); e != 0 {
			fail()
		}
	}
	if dirp != nil {
		if _, _, e := syscall.RawSyscall(syscall.SYS_CHDIR, uintptr(unsafe.Pointer(dirp)), 0, 0); e != 0 {
			fail()
		}
	}
	_, _, _ = syscall.RawSyscall6(syscall.SYS_RT_SIGPROCMASK, sigSetmask, uintptr(unsafe.Pointer(old)), 0, sigsetSize, 0, 0)
	_, _, _ = syscall.RawSyscall(syscall.SYS_EXECVE, uintptr(unsafe.Pointer(pathp)), uintptr(unsafe.Pointer(&argvp[0])), uintptr(unsafe.Pointer(&envp[0])))
	fail()
}

// sigprocmask sets the signal mask of the thread, and saves the old one in
// old when old is not nil.
func sigprocmask(how int, set, old *[2]uint32) {
	_, _, _ = syscall.RawSyscall6(syscall.SYS_RT_SIGPROCMASK, uintptr(how), uintptr(unsafe.Pointer(set)), uintptr(unsafe.Pointer(old)), sigsetSize, 0, 0)
}

// wait4 waits for the child pid to end.
func wait4(pid int) (syscall.WaitStatus, error) {
	var ws syscall.WaitStatus
	for {
		_, err := syscall.Wait4(pid, &ws, 0, nil)
		if !errors.Is(err, syscall.EINTR) {
			return ws, err
		}
	}
}

// takeTerminal gives the terminal on fd to the group pgid, with SIGTTOU
// blocked, because the caller is not in the foreground group yet.
func takeTerminal(fd, pgid int) error {
	var set, old [2]uint32
	set[0] = 1 << (uint(syscall.SIGTTOU) - 1)
	sigprocmask(sigBlock, &set, &old)
	defer sigprocmask(sigSetmask, &old, nil)
	pg := int32(pgid)
	if _, _, e := syscall.RawSyscall(syscall.SYS_IOCTL, uintptr(fd), syscall.TIOCSPGRP, uintptr(unsafe.Pointer(&pg))); e != 0 {
		return fmt.Errorf("giving the terminal to group %d: %w", pgid, e)
	}
	return nil
}

// probeSpawn starts sh and tr with spawn, joined by a pipe, with sh in its
// own directory and tr in a process group of its own, and waits for SIGCHLD.
func probeSpawn(context.Context) error {
	sigs := make(chan os.Signal, 8)
	signal.Notify(sigs, syscall.SIGCHLD)
	defer signal.Stop(sigs)
	var p, o [2]int
	if err := syscall.Pipe2(p[:], syscall.O_CLOEXEC); err != nil {
		return fmt.Errorf("making a pipe: %w", err)
	}
	if err := syscall.Pipe2(o[:], syscall.O_CLOEXEC); err != nil {
		return fmt.Errorf("making a pipe: %w", err)
	}
	env := os.Environ()
	sh, err := spawn("/bin/sh", []string{"sh", "-c", "echo hello from $(pwd)"}, env,
		spawnAttr{dir: "/", fds: []int{0, p[1], 2}, tty: -1})
	if err != nil {
		return err
	}
	tr, err := spawn("/usr/bin/tr", []string{"tr", "a-z", "A-Z"}, env,
		spawnAttr{fds: []int{p[0], o[1], 2}, group: true, tty: -1})
	if err != nil {
		return err
	}
	_ = syscall.Close(p[0])
	_ = syscall.Close(p[1])
	_ = syscall.Close(o[1])
	var out strings.Builder
	buf := make([]byte, 512)
	for {
		n, err := syscall.Read(o[0], buf)
		if n <= 0 || err != nil {
			break
		}
		out.Write(buf[:n])
	}
	_ = syscall.Close(o[0])
	trGroup, gerr := syscall.Getpgid(tr)
	if _, err := wait4(sh); err != nil {
		return fmt.Errorf("waiting for sh: %w", err)
	}
	if _, err := wait4(tr); err != nil {
		return fmt.Errorf("waiting for tr: %w", err)
	}
	switch got := strings.TrimSpace(out.String()); {
	case got != "HELLO FROM /":
		return fmt.Errorf("reading the pipe: got %q, want %q", got, "HELLO FROM /")
	case gerr == nil && trGroup != tr:
		return fmt.Errorf("checking the group of tr: group %d, want %d", trGroup, tr)
	}
	return waitSignal(sigs, syscall.SIGCHLD)
}
