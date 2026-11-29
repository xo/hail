//go:build windows

package compat

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

// runJob is the job object that holds the run and every process that it
// starts. It stays open until the run ends, and then ends what is left in
// it.
var runJob windows.Handle

// Contain makes the rest of the program run inside l, and returns how.
//
// On Windows, Contain puts the program in a job object with at most
// l.Tasks processes and l.Memory of memory for all of them, and
// JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE. Every process that the program starts
// joins the job, so the limits hold for the shells under test, and when
// the program ends, Windows ends each process that is left in it. Windows
// 8 and later let a process in a job, such as one that SSH started, join
// another one.
func Contain(l Limits) (string, error) {
	mem, err := parseMemory(l.Memory)
	if err != nil {
		return "", err
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return "", fmt.Errorf("making a job object: %w", err)
	}
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_ACTIVE_PROCESS |
		windows.JOB_OBJECT_LIMIT_JOB_MEMORY | windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	info.BasicLimitInformation.ActiveProcessLimit = uint32(l.Tasks)
	info.JobMemoryLimit = uintptr(mem)
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		_ = windows.CloseHandle(job)
		return "", fmt.Errorf("setting the limits of the job object: %w", err)
	}
	if err := windows.AssignProcessToJobObject(job, windows.CurrentProcess()); err != nil {
		_ = windows.CloseHandle(job)
		return "", fmt.Errorf("joining the job object: %w", err)
	}
	runJob = job
	return fmt.Sprintf("in a job object with at most %d processes and %s of memory", l.Tasks, l.Memory), nil
}

// KillLeftovers does nothing on Windows: each case ends its own job object,
// and the job object of Contain ends what is left when the run ends.
func KillLeftovers() {}
