package server

import (
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// child is a process in the list of the system.
type child struct {
	pid, parent uint32
	name        string
}

// listProcesses returns the processes of the system.
func listProcesses() []child {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil
	}
	defer func() { _ = windows.CloseHandle(snapshot) }()
	var list []child
	e := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err = windows.Process32First(snapshot, &e); err == nil; err = windows.Process32Next(snapshot, &e) {
		list = append(list, child{pid: e.ProcessID, parent: e.ParentProcessID, name: windows.UTF16ToString(e.ExeFile[:])})
	}
	return list
}

// startOf returns when a process started, or 0.
func startOf(pid uint32) int64 {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return 0
	}
	defer func() { _ = windows.CloseHandle(h) }()
	var start, end, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(h, &start, &end, &kernel, &user); err != nil {
		return 0
	}
	return start.Nanoseconds()
}

// foregroundName returns the name of the program in front, or nothing. Windows
// has no group in front, so it is the youngest child of the youngest child and
// so on. A number of a process can come back, so a child that is older than its
// parent does not count.
func (p *pane) foregroundName() string {
	if p.terminal == nil || p.pid <= 0 {
		return ""
	}
	list := listProcesses()
	pid, name := uint32(p.pid), ""
	for _, c := range list {
		if c.pid == pid {
			name = c.name
		}
	}
	start := startOf(pid)
	for range list {
		next, at := child{}, start
		for _, c := range list {
			if c.parent != pid || c.pid == pid || strings.EqualFold(c.name, "conhost.exe") {
				continue
			}
			if t := startOf(c.pid); t != 0 && t >= at {
				next, at = c, t
			}
		}
		if next.pid == 0 {
			break
		}
		pid, name, start = next.pid, next.name, at
	}
	if n := len(name) - len(".exe"); n > 0 && strings.EqualFold(name[n:], ".exe") {
		name = name[:n]
	}
	return name
}

// foregroundPath returns nothing, because Windows does not tell the directory
// of another process.
func (p *pane) foregroundPath() string { return "" }
