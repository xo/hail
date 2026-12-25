package interp

// hail: this file is not part of GoAWK. The copy never reaches the operating
// system, and the tests of GoAWK expect it as the default for the files, the
// commands, the environment and the clock. So the tests give the copy those
// defaults through hostDefaults, as GoAWK gives them itself.

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"
	"time"
)

func init() {
	hostDefaults = func(c *Config) {
		if c.Stdin == nil {
			c.Stdin = os.Stdin
		}
		if c.Output == nil {
			c.Output = os.Stdout
		}
		if c.Error == nil {
			c.Error = os.Stderr
		}
		if c.Environ == nil {
			c.Environ = []string{}
			for _, kv := range os.Environ() {
				if k, v, ok := strings.Cut(kv, "="); ok {
					c.Environ = append(c.Environ, k, v)
				}
			}
		}
		if c.FileSystem == nil {
			c.FileSystem = osFS{}
		}
		if c.Exec == nil {
			c.Exec = shellExec(defaultShellCommand)
		}
		if c.Now == nil {
			c.Now = time.Now
		}
	}
}

// osFS is the file system of the operating system, relative to the working
// directory of the process, as the default of GoAWK.
type osFS struct{}

func (osFS) Open(name string) (fs.File, error) {
	return os.Open(name)
}

func (osFS) Create(name string) (io.WriteCloser, error) {
	return os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
}

func (osFS) Append(name string) (io.WriteCloser, error) {
	return os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o644)
}

// shellExec returns the default Config.Exec function, which runs the command
// line using shellCommand and os/exec.
//
// The exit status returned mimics gawk:
//
//  1. Returns the exit status of the child process and nil error on normal exit.
//  2. Returns 256 + signal on unhandled signal exit.
//  3. Returns 512 + signal on unhandled signal exit which caused a core dump.
//
// Any other error (such as failure to start the command) returns -1 and err.
func shellExec(shellCommand []string) ExecFunc {
	return func(ctx context.Context, cmdline string, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
		args := append(shellCommand[1:len(shellCommand):len(shellCommand)], cmdline)
		cmd := exec.CommandContext(ctx, shellCommand[0], args...)
		cmd.Stdin = stdin
		cmd.Stdout = stdout
		cmd.Stderr = stderr
		// Ensure stdout/stderr pipes being held open don't keep process running.
		cmd.WaitDelay = 250 * time.Millisecond
		err := cmd.Run()
		if err != nil {
			var ee *exec.ExitError
			if !errors.As(err, &ee) {
				// Start error or I/O error copying stdin/stdout/stderr.
				return -1, err
			}
			status, ok := ee.ProcessState.Sys().(syscall.WaitStatus)
			if !ok {
				// Maybe not all platforms support WaitStatus?
				return -1, err
			}
			switch {
			case status.CoreDump():
				return 512 + int(status.Signal()), nil
			case status.Signaled():
				return 256 + int(status.Signal()), nil
			case status.Exited():
				return status.ExitStatus(), nil
			default:
				return -1, err
			}
		}
		return 0, nil
	}
}

// defaultShellCommand is the default of Config.ShellCommand of GoAWK, which
// the copy does not have.
var defaultShellCommand = getDefaultShellCommand()

func getDefaultShellCommand() []string {
	executable := "/bin/sh"
	if runtime.GOOS == "windows" {
		executable = "sh"
	}
	return []string{executable, "-c"}
}
