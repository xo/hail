package proc

import (
	"crypto/rand"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

// pipeSize is the size of the buffer of a pipe, as in Git Bash.
const pipeSize = 1 << 16

// Pipe returns the two ends of a pipe whose end w a child can get as an output.
//
// The end w takes overlapped output, as the one that Git Bash gives a child
// does. ssh.exe of Windows never ends when its standard output is a pipe
// without this, such as one of [os.Pipe]. The end r is an ordinary one.
func Pipe() (r, w *os.File, err error) {
	return pipe(windows.PIPE_ACCESS_INBOUND, windows.GENERIC_WRITE|windows.FILE_READ_ATTRIBUTES)
}

// OverlappedPipe returns the two ends of a pipe whose end r takes overlapped
// input. ssh.exe of Windows never ends when its standard input is another pipe
// and data comes through it. Git Bash gives no child such an input, so only a
// child that needs it gets one.
func OverlappedPipe() (r, w *os.File, err error) {
	w, r, err = pipe(windows.PIPE_ACCESS_OUTBOUND, windows.GENERIC_READ|windows.FILE_WRITE_ATTRIBUTES)
	return r, w, err
}

// pipe makes a pipe. The end ours is an ordinary one with the access mode, and
// the end child is an overlapped one with access.
func pipe(mode, access uint32) (ours, child *os.File, err error) {
	name := `\\.\pipe\hail-` + rand.Text()
	p, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, nil, err
	}
	// The pipe has one instance, so nobody else can open it after the call of
	// CreateFile.
	oh, err := windows.CreateNamedPipe(p, mode|windows.FILE_FLAG_FIRST_PIPE_INSTANCE,
		windows.PIPE_TYPE_BYTE|windows.PIPE_REJECT_REMOTE_CLIENTS, 1, pipeSize, pipeSize, 0, nil)
	if err != nil {
		return nil, nil, os.NewSyscallError("CreateNamedPipe", err)
	}
	sa := &windows.SecurityAttributes{}
	sa.Length = uint32(unsafe.Sizeof(*sa))
	ch, err := windows.CreateFile(p, access, 0, sa, windows.OPEN_EXISTING, windows.FILE_FLAG_OVERLAPPED, 0)
	if err != nil {
		_ = windows.CloseHandle(oh)
		return nil, nil, os.NewSyscallError("CreateFile", err)
	}
	ours, child = os.NewFile(uintptr(oh), "|0"), os.NewFile(uintptr(ch), "|1")
	// Fd takes the file from the completion port of Go. The input and output
	// of a child would end up there too, and Fd cannot take the file away
	// while a call uses it.
	_ = child.Fd()
	return ours, child, nil
}
