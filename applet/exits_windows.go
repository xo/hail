package applet

import (
	"errors"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

// maxWaitObjects is the most handles of one call of WaitForMultipleObjects.
const maxWaitObjects = 64

// exitSet holds a handle of each process, which is signaled when the process
// ends. A handle that is 0 belongs to a process that ended.
type exitSet struct {
	handles []windows.Handle
}

// Watch returns an empty set.
func (systemExits) Watch() (ExitSet, error) { return &exitSet{}, nil }

// Add opens the process pid.
func (s *exitSet) Add(pid int) (uint64, error) {
	// Windows takes the numbers from 4 to 7 for the process 4.
	if pid <= 0 || pid%4 != 0 {
		return 0, syscall.ESRCH
	}
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	switch {
	case errors.Is(err, windows.ERROR_INVALID_PARAMETER):
		return 0, syscall.ESRCH
	case errors.Is(err, windows.ERROR_ACCESS_DENIED):
		return 0, syscall.EPERM
	case err != nil:
		return 0, err
	}
	// A process that ended still has its number while a program holds a handle
	// of it.
	if r, _ := windows.WaitForSingleObject(h, 0); r == windows.WAIT_OBJECT_0 {
		_ = windows.CloseHandle(h)
		return 0, syscall.ESRCH
	}
	s.handles = append(s.handles, h)
	return 0, nil
}

// Wait waits for the handles.
func (s *exitSet) Wait(d time.Duration) ([]int, error) {
	for end := time.Now().Add(d); ; {
		var ended []int
		var live []windows.Handle
		for i, h := range s.handles {
			if h == 0 {
				continue
			}
			switch r, err := windows.WaitForSingleObject(h, 0); r {
			case windows.WAIT_OBJECT_0:
				_ = windows.CloseHandle(h)
				s.handles[i] = 0
				ended = append(ended, i)
			case uint32(windows.WAIT_TIMEOUT):
				live = append(live, h)
			default:
				return nil, err
			}
		}
		left := time.Until(end)
		if len(ended) > 0 || left <= 0 {
			return ended, nil
		}
		if len(live) > maxWaitObjects {
			// One call cannot wait for all of them, so the next turn
			// looks at the others.
			live, left = live[:maxWaitObjects], min(left, 50*time.Millisecond)
		}
		ms := uint32((min(left, time.Hour) + time.Millisecond - 1) / time.Millisecond)
		if len(live) == 0 {
			time.Sleep(left)
		} else if _, err := windows.WaitForMultipleObjects(live, false, ms); err != nil {
			if !errors.Is(err, syscall.Errno(windows.WAIT_TIMEOUT)) {
				return nil, err
			}
		}
	}
}

// Close closes the handles.
func (s *exitSet) Close() error {
	for _, h := range s.handles {
		if h != 0 {
			_ = windows.CloseHandle(h)
		}
	}
	s.handles = nil
	return nil
}
