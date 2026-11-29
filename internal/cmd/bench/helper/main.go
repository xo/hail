//go:build unix

// Command helper starts one shell for internal/cmd/bench, and reports
// what the shell used. It is not part of hail.
//
//	helper PATH NAME [ARG...]
//
// It starts the program PATH with the name NAME and the arguments, with
// the descriptors, the directory and the environment of the helper, and
// waits for it. It then writes six numbers to descriptor 3, on one line:
// the exit status, the wall, user and system time in nanoseconds, the
// peak resident memory in bytes, and the floor of that peak in bytes.
//
// On Linux, Go starts a child with vfork, and the child counts the memory
// of its parent as its own until it runs exec. So the peak memory that
// wait4 reports for a shell is never less than the memory of the process
// that started it. The helper imports little, so that it holds as little
// memory as a Go program can, from 2 to 6 MB. bench holds more. The floor
// is the peak memory of the helper itself, which no peak of the shell
// reads under. On a system other than Linux, the floor is 0.
//
// A signal that would end the helper is caught, so that only the shell
// gets it, as when a script runs kill 0.
package main

import (
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func main() {
	report := os.NewFile(3, "report")
	syscall.CloseOnExec(3)
	signal.Notify(make(chan os.Signal, 1), syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT,
		syscall.SIGUSR1, syscall.SIGUSR2, syscall.SIGTSTP, syscall.SIGTTIN, syscall.SIGTTOU)
	if len(os.Args) < 3 {
		_, _ = report.WriteString("usage: helper PATH NAME [ARG...]\n")
		os.Exit(2)
	}
	cmd := exec.Command(os.Args[1], os.Args[3:]...)
	cmd.Args[0] = os.Args[2]
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	start := time.Now()
	if err := cmd.Start(); err != nil {
		_, _ = report.WriteString(err.Error() + "\n")
		os.Exit(2)
	}
	_ = cmd.Wait()
	wall := time.Since(start)
	ps := cmd.ProcessState
	status := ps.ExitCode()
	if ws, ok := ps.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		status = 128 + int(ws.Signal())
	}
	var rss int64
	if ru, ok := ps.SysUsage().(*syscall.Rusage); ok {
		// Linux gives the peak in kilobytes, and macOS in bytes.
		rss = int64(ru.Maxrss)
		if runtime.GOOS != "darwin" {
			rss *= 1024
		}
	}
	line := []byte{}
	for i, n := range []int64{int64(status), wall.Nanoseconds(), ps.UserTime().Nanoseconds(), ps.SystemTime().Nanoseconds(), rss, ownPeak()} {
		if i > 0 {
			line = append(line, ' ')
		}
		line = strconv.AppendInt(line, n, 10)
	}
	_, _ = report.Write(append(line, '\n'))
}

// ownPeak returns the peak resident memory of the helper in bytes, from
// the line VmHWM of /proc/self/status, or 0 where that file is missing.
func ownPeak() int64 {
	data, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(data), "\n") {
		if rest, ok := strings.CutPrefix(line, "VmHWM:"); ok {
			kb, err := strconv.ParseInt(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(rest), "kB")), 10, 64)
			if err != nil {
				return 0
			}
			return kb * 1024
		}
	}
	return 0
}
