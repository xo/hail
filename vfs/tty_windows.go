//go:build windows

package vfs

import (
	"os"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// This file opens the console of the process for /dev/tty (W329).

// ttyRoot is the root of a [ttyFS]. It is the name of the console in Windows.
const ttyRoot = `\\.\CON`

// getConsoleWindow is GetConsoleWindow, which golang.org/x/sys/windows does
// not wrap.
var getConsoleWindow = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetConsoleWindow")

// openConsole opens the input buffer of the console, or its screen when
// screen is true. Both open to read and to write, because Windows gives and
// sets the mode of a console only through a handle that can read it.
//
// It fails with ENXIO when no user can reach the console:
//
//   - The process has no console, as one that DETACHED_PROCESS started.
//   - The console has no window, as one that CREATE_NO_WINDOW made. A read of
//     it never ends. A pseudo console has the handle of a window.
//   - The process runs in a pseudo terminal of MSYS2 or Cygwin, such as the
//     window of mintty, without a pseudo console. The runtime of MSYS2 then
//     gives the process a hidden console, and the terminal is a pipe that a
//     program of Windows cannot open by a name.
func openConsole(screen bool) (*os.File, error) {
	if w, _, _ := getConsoleWindow.Call(); w == 0 || inMSYSTerminal() {
		return nil, syscall.ENXIO
	}
	name := "CONIN$"
	if screen {
		name = "CONOUT$"
	}
	f, err := os.OpenFile(name, os.O_RDWR, 0)
	if err != nil {
		return nil, unixErrno(underlying(err))
	}
	if screen {
		// A terminal of Unix always reads escape sequences. The console does so
		// only when a program asks for it. The mode belongs to the screen, and
		// not to this file, so it stays on after the file closes.
		h := windows.Handle(f.Fd())
		var mode uint32
		if windows.GetConsoleMode(h, &mode) == nil {
			_ = windows.SetConsoleMode(h, mode|windows.ENABLE_PROCESSED_OUTPUT|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING)
		}
	}
	return f, nil
}

// consolePairs reports whether the console ends a line with CR LF. It does
// so when it reads whole lines and handles the control keys. In another mode,
// Enter is CR alone.
func consolePairs(keys *os.File) bool {
	const pairs = windows.ENABLE_LINE_INPUT | windows.ENABLE_PROCESSED_INPUT
	var mode uint32
	return windows.GetConsoleMode(windows.Handle(keys.Fd()), &mode) == nil && mode&pairs == pairs
}

// inMSYSTerminal reports whether the standard output or the standard error is
// a pseudo terminal of MSYS2 or Cygwin. It does not ask about the standard
// input, because Windows does not answer while another read of that pipe waits.
func inMSYSTerminal() bool {
	for _, std := range []uint32{windows.STD_OUTPUT_HANDLE, windows.STD_ERROR_HANDLE} {
		h, err := windows.GetStdHandle(std)
		if err != nil || h == 0 || h == windows.InvalidHandle {
			continue
		}
		if t, err := windows.GetFileType(h); err != nil || t != windows.FILE_TYPE_PIPE {
			continue
		}
		// A FILE_NAME_INFO: the length of the name in bytes, and the name.
		var info struct {
			size uint32
			name [windows.MAX_PATH]uint16
		}
		if windows.GetFileInformationByHandleEx(h, windows.FileNameInfo, (*byte)(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))) != nil {
			continue
		}
		n := min(int(info.size/2), len(info.name))
		if isMSYSTerminalName(strings.TrimPrefix(windows.UTF16ToString(info.name[:n]), `\`)) {
			return true
		}
	}
	return false
}
