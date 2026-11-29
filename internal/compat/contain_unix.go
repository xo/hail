//go:build unix

package compat

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"syscall"

	"golang.org/x/sys/unix"
)

// ownScopeEnv marks a process that Contain started again inside a scope of
// systemd of its own, which holds only that process and what it starts.
// contrib/contain.sh does not set it, because its scope holds the command
// that it runs, such as go test. A case gets none of the environment of the
// harness, so no shell under test inherits it.
const ownScopeEnv = "HAIL_OWN_SCOPE"

// Contain makes the rest of the program run inside l, and returns how.
//
// Where systemd-run and a systemd user manager are present, Contain starts
// the program again inside a scope of systemd with TasksMax and MemoryMax set
// to l, waits for it, and exits with its status. It never returns in that
// case. Inside that scope, or where systemd is not present, it lowers the
// limit of processes of the user (RLIMIT_NPROC) to the processes that the
// user has now plus l.Tasks, which the shells under test inherit. That limit
// counts every process of the user, so it is a weaker guard, and it does not
// limit memory.
//
// In a scope of its own, a signal that ends the program, such as the
// SIGINT of Ctrl+C, first ends every case that still runs (KillLeftovers).
// The program calls KillLeftovers itself when it ends in the normal way.
func Contain(l Limits) (string, error) {
	if os.Getenv(ContainedEnv) == "" {
		if path, err := exec.LookPath("systemd-run"); err == nil {
			if status, ok := runInScope(path, l); ok {
				os.Exit(status)
			}
		}
	}
	if os.Getenv(ContainedEnv) == "scope" {
		if os.Getenv(ownScopeEnv) == "1" {
			go killLeftoversOnSignal()
		}
		return fmt.Sprintf("in a systemd scope with TasksMax=%d and MemoryMax=%s", l.Tasks, l.Memory), nil
	}
	n, err := userProcesses()
	if err != nil {
		return "", fmt.Errorf("counting the processes of the user: %w", err)
	}
	limit := n + l.Tasks
	var cur unix.Rlimit
	if err := unix.Getrlimit(unix.RLIMIT_NPROC, &cur); err != nil {
		return "", fmt.Errorf("reading the limit of processes: %w", err)
	}
	if cur.Cur != unix.RLIM_INFINITY && int64(cur.Cur) <= int64(limit) {
		return fmt.Sprintf("with the limit of processes that was set before, %d", cur.Cur), nil
	}
	setLimit(&cur.Cur, limit)
	if err := unix.Setrlimit(unix.RLIMIT_NPROC, &cur); err != nil {
		return "", fmt.Errorf("setting the limit of processes to %d: %w", limit, err)
	}
	return fmt.Sprintf("with the limit of processes set to %d, as systemd-run was not used", limit), nil
}

// runInScope runs the program again inside a scope of systemd. It returns
// false when the scope cannot be made, so that Contain falls back to the
// limit of processes.
func runInScope(systemdRun string, l Limits) (int, bool) {
	self, err := os.Executable()
	if err != nil {
		return 0, false
	}
	// Ask systemd once whether it can make a scope, so that a host without a
	// user manager falls back at once. Without --expand-environment=no,
	// systemd-run expands $ in the arguments, so that $$ arrives as $. A
	// systemd older than 254 does not know the flag, and also falls back.
	probe := exec.Command(systemdRun, "--user", "--scope", "--quiet", "--expand-environment=no", "true")
	if probe.Run() != nil {
		return 0, false
	}
	// With OOMPolicy=continue, the scope lives on when the kernel kills a
	// shell under test that ran out of memory. The default policy stops the
	// whole scope, and with it the run and its report.
	args := []string{
		"--user", "--scope", "--quiet", "--expand-environment=no",
		"-p", "TasksMax=" + strconv.Itoa(l.Tasks),
		"-p", "MemoryMax=" + l.Memory,
		"-p", "MemorySwapMax=0",
		"-p", "OOMPolicy=continue",
		"--", self,
	}
	cmd := exec.Command(systemdRun, append(args, os.Args[1:]...)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.Env = append(os.Environ(), ContainedEnv+"=scope", ownScopeEnv+"=1")
	// A signal that would end this process goes to the copy in the scope
	// instead, which kills its cases and exits, so that the run ends as a
	// whole. This process waits for it.
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(sigs)
	if err = cmd.Start(); err == nil {
		done := make(chan struct{})
		go func() {
			for {
				select {
				case sig := <-sigs:
					_ = cmd.Process.Signal(sig)
				case <-done:
					return
				}
			}
		}()
		err = cmd.Wait()
		close(done)
	}
	var exitErr *exec.ExitError
	switch {
	case err == nil:
		return 0, true
	case errors.As(err, &exitErr):
		if ws, ok := exitErr.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			return 128 + int(ws.Signal()), true
		}
		return exitErr.ExitCode(), true
	}
	fmt.Fprintf(os.Stderr, "running in a systemd scope: %v\n", err)
	return 1, true
}

// killLeftoversOnSignal waits for a signal that ends the program, kills
// every other process of its scope, and exits as the signal would.
func killLeftoversOnSignal() {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	sig := <-ch
	KillLeftovers()
	n := 1
	if s, ok := sig.(syscall.Signal); ok {
		n = int(s)
	}
	os.Exit(128 + n)
}

// userProcesses counts the processes of the user with ps, which every Unix
// system has, so that the limit of processes leaves room for them.
func userProcesses() (int, error) {
	out, err := exec.Command("ps", "-U", strconv.Itoa(os.Getuid()), "-o", "pid=").Output()
	if err != nil {
		return 0, fmt.Errorf("running ps: %w", err)
	}
	n := 0
	for _, b := range out {
		if b == '\n' {
			n++
		}
	}
	return n, nil
}

// setLimit sets a field of unix.Rlimit, whose type is uint64 on some systems
// and int64 on others.
func setLimit[T int64 | uint64](p *T, v int) {
	*p = T(v)
}
