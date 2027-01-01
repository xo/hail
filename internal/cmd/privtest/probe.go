//go:build linux && !tinygo

package main

import (
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// probe writes the state of its process, one value a line, so that two runs compare.
// It leaves out what differs in each run, such as the process ID.
func probe(args []string) error {
	var b strings.Builder
	line := func(name string, v any) { fmt.Fprintf(&b, "probe %s: %v\n", name, v) }
	line("args", fmt.Sprintf("%q", args))
	wd, err := syscall.Getwd()
	line("dir", fmt.Sprint(wd, err))
	status, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return err
	}
	for l := range strings.Lines(string(status)) {
		name, v, _ := strings.Cut(strings.TrimSpace(l), ":")
		switch name {
		case "Uid", "Gid", "Groups", "CapInh", "CapPrm", "CapEff", "CapBnd", "CapAmb", "NoNewPrivs", "Umask",
			"SigIgn", "SigBlk":
			line(name, strings.Join(strings.Fields(v), " "))
		}
	}
	for _, r := range []struct {
		name string
		n    int
	}{{"core", unix.RLIMIT_CORE}, {"nofile", unix.RLIMIT_NOFILE}, {"stack", unix.RLIMIT_STACK}} {
		var lim unix.Rlimit
		if err := unix.Getrlimit(r.n, &lim); err == nil {
			line("limit "+r.name, fmt.Sprint(lim.Cur, lim.Max))
		}
	}
	env := os.Environ()
	slices.Sort(env)
	for _, kv := range env {
		line("env", kv)
	}
	fds, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		return err
	}
	for _, fd := range fds {
		// The runtime of Go and the read of the folder open more. They close on
		// execve, and a descriptor of the parent does not.
		n, _ := strconv.Atoi(fd.Name())
		if flags, err := unix.FcntlInt(uintptr(n), unix.F_GETFD, 0); err != nil || flags&unix.FD_CLOEXEC != 0 {
			continue
		}
		target, _ := os.Readlink("/proc/self/fd/" + fd.Name())
		if kind, _, ok := strings.Cut(target, ":["); ok {
			target = kind
		}
		line("fd "+fd.Name(), target)
	}
	_, err = os.Stdout.WriteString(b.String())
	return err
}

// system runs the command args[1] with the shell args[0] and the options after them,
// as a program with the set-user-ID bit that calls system(3) does. Its effective IDs
// stay as they are.
func system(args []string) error {
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Args[0] = args[0][strings.LastIndex(args[0], "/")+1:]
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}
