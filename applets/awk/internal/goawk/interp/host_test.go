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
			c.Exec = osExec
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

// osExec runs cmdline with the shell of the system, as the default of
// GoAWK, and returns the status that GoAWK gives.
func osExec(ctx context.Context, cmdline string, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
	shell := "/bin/sh"
	if runtime.GOOS == "windows" {
		shell = "sh"
	}
	cmd := exec.CommandContext(ctx, shell, "-c", cmdline)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, stderr
	cmd.WaitDelay = 250 * time.Millisecond
	err := cmd.Run()
	if err == nil {
		return 0, nil
	}
	var ee *exec.ExitError
	if !errors.As(err, &ee) {
		return -1, err
	}
	status, ok := ee.ProcessState.Sys().(syscall.WaitStatus)
	if !ok {
		return -1, err
	}
	switch {
	case status.CoreDump():
		return 512 + int(status.Signal()), nil
	case status.Signaled():
		return 256 + int(status.Signal()), nil
	case status.Exited():
		return status.ExitStatus(), nil
	}
	return -1, err
}
