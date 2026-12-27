package applet

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/xo/hail/internal/winprio"
	"github.com/xo/hail/vfs"
)

// This file holds the part Procs of Windows. The list, the names and the
// parents of the processes come from the snapshot of the tool help library.
// The times, the sizes and the threads come from NtQuerySystemInformation,
// which gives them for the processes of every user. The rest comes from the
// process itself, which the user must be allowed to open.

// The functions that golang.org/x/sys/windows does not wrap.
var (
	procGlobalMemoryStatusEx   = windows.NewLazySystemDLL("kernel32.dll").NewProc("GlobalMemoryStatusEx")
	procGetConsoleProcessList  = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetConsoleProcessList")
	procNtQueryInformationFile = windows.NewLazySystemDLL("ntdll.dll").NewProc("NtQueryInformationFile")
)

// The limits of the memory that a call can fill.
const (
	maxSystemAnswer = 64 << 20
	maxCommandLine  = 1 << 17
	maxWindowsEnv   = 1 << 20
	maxWindowsPath  = 1 << 15
	maxConsoleProcs = 1 << 14
	windowsPIDLimit = 1 << 22
	windowsConsole  = 0x8800
	windowsSystem   = 4 // the process of the kernel
	wordSize        = unsafe.Sizeof(uintptr(0))
	fileProcessIDs  = 47 // FileProcessIdsUsingFileInformation
)

// systemProcs returns the part Procs of the system.
func systemProcs() Procs {
	return windowsProcs{newHostProcs(windowsSource{}, windows.MAX_PATH)}
}

// windowsProcs is the part Procs of Windows, which can also say which
// processes use a file.
type windowsProcs struct {
	*hostProcs
}

// windowsSource is the procSource of Windows.
type windowsSource struct{}

// windowsProcError gives the error number of Unix for an error of a call on
// a process, so that an applet prints what it prints on Linux.
func windowsProcError(err error) error {
	switch {
	case errors.Is(err, windows.ERROR_INVALID_PARAMETER):
		return syscall.ESRCH
	case errors.Is(err, windows.ERROR_ACCESS_DENIED), errors.Is(err, windows.STATUS_ACCESS_DENIED):
		return syscall.EPERM
	}
	return err
}

// openProcess opens the process pid with the rights access.
func openProcess(pid int, access uint32) (windows.Handle, error) {
	h, err := windows.OpenProcess(access, false, uint32(pid))
	if err != nil {
		return 0, windowsProcError(err)
	}
	return h, nil
}

// systemQuery returns the answer of NtQuerySystemInformation for class. size
// is the first size of the buffer, which grows until the answer fits.
func systemQuery(class int32, size int) ([]byte, error) {
	for size <= maxSystemAnswer {
		b := make([]byte, size)
		var n uint32
		err := windows.NtQuerySystemInformation(class, unsafe.Pointer(&b[0]), uint32(size), &n)
		switch {
		case err == nil:
			return b[:min(int(n), size)], nil
		case !errors.Is(err, windows.STATUS_INFO_LENGTH_MISMATCH):
			return nil, fmt.Errorf("NtQuerySystemInformation %d: %w", class, err)
		}
		// New processes can start before the next call.
		size = max(2*size, int(n)+1<<16)
	}
	return nil, fmt.Errorf("NtQuerySystemInformation %d: %w", class, errLayout)
}

// snapshot returns the ID, the parent, the threads and the name of every
// process.
func (windowsSource) snapshot() ([]procInfo, error) {
	h, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, fmt.Errorf("taking a snapshot of the processes: %w", err)
	}
	defer windows.CloseHandle(h)
	var infos []procInfo
	e := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err = windows.Process32First(h, &e); err == nil; err = windows.Process32Next(h, &e) {
		pid := int(e.ProcessID)
		infos = append(infos, procInfo{
			pid: pid, ppid: int(e.ParentProcessID), pgrp: pid, tpgid: noID,
			uids: [3]int{noID, noID, noID}, gids: [3]int{noID, noID, noID},
			state: 'S', comm: windows.UTF16ToString(e.ExeFile[:]),
			threads: int(e.Threads), nice: winprio.OfBase(int(e.PriClassBase)),
		})
	}
	if !errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return nil, fmt.Errorf("reading the snapshot of the processes: %w", err)
	}
	return infos, nil
}

func (w windowsSource) list() ([]procInfo, error) {
	infos, err := w.snapshot()
	if err != nil {
		return nil, err
	}
	// Without the counters, each process keeps what the snapshot says.
	var counters map[int]procInfo
	if wordSize == 8 {
		if b, err := systemQuery(windows.SystemProcessInformation, 1<<20); err == nil {
			counters, _ = decodeWindowsProcs(b)
		}
	}
	console := consoleProcesses()
	accounts := newProcAccounts()
	for i := range infos {
		p := &infos[i]
		if c, ok := counters[p.pid]; ok {
			c.ppid, c.pgrp, c.tpgid = p.ppid, p.pgrp, p.tpgid
			c.uids, c.gids, c.comm = p.uids, p.gids, p.comm
			*p = c
		}
		uid, name := accounts.of(p.pid)
		p.uids, p.user = [3]int{uid, uid, uid}, name
		if slices.Contains(console, uint32(p.pid)) {
			p.tty = windowsConsole
		}
	}
	fixParents(infos)
	return infos, nil
}

func (w windowsSource) one(pid int) (procInfo, error) {
	infos, err := w.list()
	if err != nil {
		return procInfo{}, err
	}
	for _, p := range infos {
		if p.pid == pid {
			return p, nil
		}
	}
	return procInfo{}, syscall.ESRCH
}

// procAccounts finds the users of processes. names holds the names of the
// SIDs without a number, by their text.
type procAccounts struct {
	names map[string]string
}

// newProcAccounts returns a procAccounts for one list of processes.
func newProcAccounts() *procAccounts {
	return &procAccounts{names: make(map[string]string)}
}

// of returns the number of the user of the process pid, or noID and the name
// of the user when it has no number. The name is empty when Windows does not
// let hail read the user.
func (a *procAccounts) of(pid int) (int, string) {
	own, err := ofProcess()
	if err != nil {
		return noID, ""
	}
	if pid == windowsSystem {
		// Windows gives the user of the kernel to nobody.
		return sidLocalSystem, ""
	}
	sid := processSID(pid)
	if sid == nil {
		return noID, ""
	}
	if id := sidNumber(sidOf(sid), own.machine); id != noID {
		return id, ""
	}
	key := sid.String()
	name, ok := a.names[key]
	if !ok {
		if full, _, kind, err := sid.LookupAccount(""); err == nil && isAccount(kind) {
			name = full
		}
		a.names[key] = name
	}
	return noID, name
}

// processSID returns the user of the process pid from its token, or nil when
// Windows does not let hail read it.
func processSID(pid int) *windows.SID {
	h, err := openProcess(pid, windows.PROCESS_QUERY_LIMITED_INFORMATION)
	if err != nil {
		return nil
	}
	defer windows.CloseHandle(h)
	var token windows.Token
	if err := windows.OpenProcessToken(h, windows.TOKEN_QUERY, &token); err != nil {
		return nil
	}
	defer token.Close()
	usr, err := token.GetTokenUser()
	if err != nil {
		return nil
	}
	return usr.User.Sid
}

// consoleProcesses returns the processes on the console of hail, or none
// when hail has no console.
func consoleProcesses() []uint32 {
	for size := 256; size <= maxConsoleProcs; {
		pids := make([]uint32, size)
		r, _, _ := procGetConsoleProcessList.Call(uintptr(unsafe.Pointer(&pids[0])), uintptr(size))
		if int(r) <= size {
			return pids[:r]
		}
		size = int(r) + 64
	}
	return nil
}

func (windowsSource) args(pid int) ([]string, error) {
	h, err := openProcess(pid, windows.PROCESS_QUERY_LIMITED_INFORMATION)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(h)
	// The answer is a UNICODE_STRING, and its text after it.
	b := make([]byte, maxCommandLine)
	var n uint32
	err = windows.NtQueryInformationProcess(h, windows.ProcessCommandLineInformation, unsafe.Pointer(&b[0]), uint32(len(b)), &n)
	if err != nil {
		return nil, fmt.Errorf("reading the command line: %w", windowsProcError(err))
	}
	size := int(record(b).u16(0))
	head := int(2 * wordSize)
	text := utf16Text(record(b).at(head, size))
	if text == "" {
		return nil, nil
	}
	args, err := windows.DecomposeCommandLine(text)
	if err != nil {
		return nil, fmt.Errorf("splitting the command line: %w", err)
	}
	return args, nil
}

// memory returns the n bytes at the address addr of the process h.
func (windowsSource) memory(h windows.Handle, addr uint64, n int) ([]byte, error) {
	if addr == 0 || n <= 0 {
		return nil, fmt.Errorf("reading the memory of a process: %w", errLayout)
	}
	b := make([]byte, n)
	var done uintptr
	if err := windows.ReadProcessMemory(h, uintptr(addr), &b[0], uintptr(n), &done); err != nil {
		return nil, fmt.Errorf("reading the memory of a process: %w", err)
	}
	return b[:done], nil
}

// params returns the handle of the process pid and its parameters, which
// hold the working folder and the environment. The caller closes the
// handle.
func (w windowsSource) params(pid int) (h windows.Handle, params record, err error) {
	if wordSize != 8 {
		return 0, nil, fmt.Errorf("parameters of a process: %w", unsupported)
	}
	h, err = openProcess(pid, windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.PROCESS_VM_READ)
	if err != nil {
		return 0, nil, err
	}
	defer func() {
		if err != nil {
			windows.CloseHandle(h)
		}
	}()
	var basic windows.PROCESS_BASIC_INFORMATION
	err = windows.NtQueryInformationProcess(h, windows.ProcessBasicInformation, unsafe.Pointer(&basic), uint32(unsafe.Sizeof(basic)), nil)
	if err != nil {
		return 0, nil, fmt.Errorf("reading the address of the parameters: %w", windowsProcError(err))
	}
	peb, err := w.memory(h, uint64(uintptr(unsafe.Pointer(basic.PebBaseAddress))), winPEBParams+8)
	if err != nil {
		return 0, nil, err
	}
	params, err = w.memory(h, record(peb).u64(winPEBParams), winParamSize)
	if err != nil {
		return 0, nil, err
	}
	return h, params, nil
}

func (w windowsSource) environ(pid int) ([]string, error) {
	h, params, err := w.params(pid)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(h)
	size := params.u64(winParamEnvSz)
	if size == 0 || size > maxWindowsEnv {
		return nil, fmt.Errorf("environment of %d bytes: %w", size, errLayout)
	}
	b, err := w.memory(h, params.u64(winParamEnv), int(size))
	if err != nil {
		return nil, err
	}
	return winEnviron(b), nil
}

// link returns the paths as the shell writes them (D36), as in /c/Windows.
func (w windowsSource) link(pid int, name string) (string, error) {
	switch name {
	case "root":
		return "/", nil
	case "cwd":
		h, params, err := w.params(pid)
		if err != nil {
			return "", err
		}
		defer windows.CloseHandle(h)
		n, addr := params.winString(winParamCwd)
		b, err := w.memory(h, addr, n)
		if err != nil {
			return "", err
		}
		return path.Clean(vfs.HostMSYS().Shell(utf16Text(b))), nil
	}
	h, err := openProcess(pid, windows.PROCESS_QUERY_LIMITED_INFORMATION)
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(h)
	b := make([]uint16, maxWindowsPath)
	n := uint32(len(b))
	if err := windows.QueryFullProcessImageName(h, 0, &b[0], &n); err != nil {
		return "", fmt.Errorf("reading the path of the program: %w", windowsProcError(err))
	}
	return vfs.HostMSYS().Shell(windows.UTF16ToString(b[:n])), nil
}

// files fails. Windows gives the open handles of a process without a safe
// way to read the name of each: the call that reads the name of a pipe can
// wait for ever. FileUsers answers the question the other way around.
func (windowsSource) files(int) ([]procFile, error) {
	return nil, fmt.Errorf("open files of a process: %w", unsupported)
}

// FileUsers returns the processes that have the file name open, without
// hail itself. name is a path of the shell.
func (windowsProcs) FileUsers(name string) ([]int, error) {
	p, err := windows.UTF16PtrFromString(vfs.HostMSYS().NativeBackslash(name))
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: name, Err: err}
	}
	// The right to read the attributes alone opens also a file that another
	// process does not share.
	h, err := windows.CreateFile(p, windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: name, Err: err}
	}
	defer windows.CloseHandle(h)
	for size := 1 << 12; size <= maxSystemAnswer; size *= 4 {
		b := make([]byte, size)
		var iosb windows.IO_STATUS_BLOCK
		r, _, _ := procNtQueryInformationFile.Call(uintptr(h), uintptr(unsafe.Pointer(&iosb)),
			uintptr(unsafe.Pointer(&b[0])), uintptr(size), fileProcessIDs)
		switch status := windows.NTStatus(uint32(r)); status {
		case windows.STATUS_SUCCESS:
			self := int(windows.GetCurrentProcessId())
			return slices.DeleteFunc(decodeUsers(b), func(pid int) bool { return pid == self }), nil
		case windows.STATUS_INFO_LENGTH_MISMATCH, windows.STATUS_BUFFER_OVERFLOW, windows.STATUS_BUFFER_TOO_SMALL:
		default:
			return nil, &fs.PathError{Op: "query", Path: name, Err: status}
		}
	}
	return nil, &fs.PathError{Op: "query", Path: name, Err: errLayout}
}

// modules returns the paths of the program and the libraries of the process
// pid, by their addresses.
func (windowsSource) modules(pid int) map[uintptr]string {
	h, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPMODULE|windows.TH32CS_SNAPMODULE32, uint32(pid))
	if err != nil {
		return nil
	}
	defer windows.CloseHandle(h)
	mods := make(map[uintptr]string)
	e := windows.ModuleEntry32{Size: uint32(unsafe.Sizeof(windows.ModuleEntry32{}))}
	for err = windows.Module32First(h, &e); err == nil; err = windows.Module32Next(h, &e) {
		mods[e.ModBaseAddr] = vfs.HostMSYS().Shell(windows.UTF16ToString(e.ExePath[:]))
	}
	return mods
}

// The kinds of a region of memory, from <winnt.h>.
const (
	memPrivate   = 0x20000
	maxWinRegion = 1 << 20
)

// maps returns the regions of the memory that have pages. The call does not
// give the resident pages.
func (w windowsSource) maps(pid int) ([]procMap, error) {
	h, err := openProcess(pid, windows.PROCESS_QUERY_INFORMATION)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(h)
	mods := w.modules(pid)
	var maps []procMap
	for addr := uintptr(0); len(maps) < maxWinRegion; {
		var m windows.MemoryBasicInformation
		// The call fails at the end of the addresses of the process.
		if err := windows.VirtualQueryEx(h, addr, &m, unsafe.Sizeof(m)); err != nil {
			break
		}
		end := m.BaseAddress + m.RegionSize
		if end <= addr {
			break
		}
		if m.State == windows.MEM_COMMIT {
			maps = append(maps, procMap{
				start: uint64(m.BaseAddress), end: uint64(end), offset: uint64(m.BaseAddress - m.AllocationBase),
				perms: winProtection(m.Protect, m.Type != memPrivate), path: mods[m.AllocationBase],
			})
		}
		addr = end
	}
	return maps, nil
}

// bootTime returns the time at which the system started. The process keeps
// the first answer, so that the time of the start of another process does
// not change between two reads.
var bootTime = sync.OnceValue(func() time.Time {
	return systemClock{}.Now().Add(-windows.DurationSinceBoot())
})

func (windowsSource) boot() (time.Time, error) {
	return bootTime(), nil
}

// system returns the counters. Windows has no average of the load, which
// stays 0.
func (windowsSource) system() (procSystem, error) {
	s := procSystem{now: systemClock{}.Now(), boot: bootTime(), pidMax: windowsPIDLimit}
	// MEMORYSTATUSEX has 64 bytes, and starts with its size.
	var status [8]uint64
	*(*uint32)(unsafe.Pointer(&status[0])) = uint32(unsafe.Sizeof(status))
	r, _, err := procGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&status[0])))
	if r == 0 {
		return s, fmt.Errorf("reading the size of the memory: %w", err)
	}
	decodeMemoryStatus(unsafe.Slice((*byte)(unsafe.Pointer(&status[0])), unsafe.Sizeof(status)), &s.mem)
	// Windows takes only a buffer of whole records, and a group of
	// processors has 64 at most.
	if b, err := systemQuery(windows.SystemProcessorPerformanceInformation, 64*windowsCPUSize); err == nil {
		s.cpus, s.interrupts = decodeWindowsCPUs(b)
	}
	if wordSize == 8 {
		if b, err := systemQuery(windows.SystemPerformanceInformation, 1<<10); err == nil {
			decodeWindowsCounters(b, uint64(windows.Getpagesize()), &s)
		}
	}
	return s, nil
}

// mounts returns the drives, as in /c.
func (windowsSource) mounts() ([]string, error) {
	b := make([]uint16, 512)
	n, err := windows.GetLogicalDriveStrings(uint32(len(b)), &b[0])
	if err != nil {
		return nil, fmt.Errorf("listing the drives: %w", err)
	}
	// Each drive ends with a NUL, as in C:\.
	var points []string
	for _, d := range splitNUL([]byte(string(utf16.Decode(b[:min(int(n), len(b))])))) {
		points = append(points, vfs.HostMSYS().Shell(d))
	}
	return points, nil
}

// ttyName names the console, as Git Bash does.
func (windowsSource) ttyName(tty uint64) (string, bool) {
	return "cons0", tty == windowsConsole
}
