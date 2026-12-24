package applet

import (
	"fmt"
	"syscall"

	"golang.org/x/sys/windows"

	"github.com/xo/hail/proc"
)

// This file holds the parts Signals and Priority of Windows, which has no
// signals between processes and no nice values.

// systemSignals is the part Signals of the system.
type systemSignals struct{}

// Kill sends the signal sig to pid, as proc.Kill gives signals on Windows:
// most signals end the process, and the signals that stop one fail.
func (systemSignals) Kill(pid int, sig syscall.Signal) error {
	return proc.Kill(pid, sig)
}

// systemPriority is the part Priority of the system. It turns a priority
// class of Windows into a nice value, and back.
type systemPriority struct{}

// open opens the process who with the rights access. The process 0 is hail.
func (systemPriority) open(which, who int, access uint32) (windows.Handle, error) {
	if which != PrioProcess {
		return 0, fmt.Errorf("priority of a group or a user: %w", unsupported)
	}
	if who == 0 {
		who = int(windows.GetCurrentProcessId())
	}
	return openProcess(who, access)
}

// Priority returns the nice value of the process who.
func (p systemPriority) Priority(which, who int) (int, error) {
	h, err := p.open(which, who, windows.PROCESS_QUERY_LIMITED_INFORMATION)
	if err != nil {
		return 0, err
	}
	defer windows.CloseHandle(h)
	class, err := windows.GetPriorityClass(h)
	if err != nil {
		return 0, fmt.Errorf("reading the priority class: %w", err)
	}
	return niceOfClass(class), nil
}

// SetPriority sets the priority class of the process who to the one for the
// nice value prio. Windows gives the class of real time only to a user with
// the right to it, and the class HIGH_PRIORITY_CLASS in its place to others.
func (p systemPriority) SetPriority(which, who, prio int) error {
	h, err := p.open(which, who, windows.PROCESS_SET_INFORMATION)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	if err := windows.SetPriorityClass(h, classOfNice(prio)); err != nil {
		return fmt.Errorf("setting the priority class: %w", windowsProcError(err))
	}
	return nil
}
