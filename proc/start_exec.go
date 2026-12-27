//go:build !tinygo && !wasip1 && !js && !windows

// A build by Go starts a child through os/exec (D24).

package proc

import (
	"os/exec"
)

// sysProcess is what a build by Go keeps of a child.
type sysProcess struct {
	// cmd is nil for a child that enters namespaces (ns_enter.go).
	cmd *exec.Cmd
}

// start starts the child through an exec.Cmd. Every descriptor of the child
// is an *os.File, so os/exec starts no goroutine to copy data. Start of
// exec.Cmd returns after the child called execve, which gives the promise of
// [Start].
func start(path string, argv []string, attr *Attr) (*Process, error) {
	if attr.Namespaces != nil && attr.Namespaces.Enter != nil {
		return startEnter(path, argv, attr)
	}
	env := attr.Env
	if env == nil {
		// os/exec gives the child the environment of hail for a nil Env.
		env = []string{}
	}
	cmd := &exec.Cmd{
		Path: path,
		Args: argv,
		Env:  env,
		Dir:  childDir(attr),
	}
	setFiles(cmd, attr.Files)
	sys, err := sysProcAttr(attr)
	if err != nil {
		return nil, err
	}
	cmd.SysProcAttr = sys
	if err := cmd.Start(); err != nil {
		return nil, nsError(attr.Namespaces, err)
	}
	return &Process{Pid: cmd.Process.Pid, sys: sysProcess{cmd: cmd}}, nil
}
