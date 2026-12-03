//go:build tinygo && linux && !wasip2

// The runtime of Go opens /dev/null on each of the descriptors 0, 1 and 2
// that is closed when the process starts. The runtime of TinyGo does not,
// so this file does it for a build by TinyGo.

package proc

import "golang.org/x/sys/unix"

func init() {
	openStdFiles()
}

// openStdFiles opens /dev/null on each of the descriptors 0, 1 and 2 that
// is closed, as checkfds of the runtime of Go does.
//
// Without it, the next descriptor that hail opens takes the lowest number
// that is free, while os.Stdin, os.Stdout and os.Stderr still name 0, 1
// and 2. The error pipe of fork then took 0 and 2, and a child got the two
// ends of its own error pipe as its standard input and its standard error.
//
// It runs in an init function of proc, so that it runs at start-up, before
// hail opens a file, which D7 allows. The descriptors are the lowest that
// are free, so open gives each one its own number.
func openStdFiles() {
	for fd := range 3 {
		if _, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0); err != unix.EBADF {
			continue
		}
		n, err := unix.Open("/dev/null", unix.O_RDWR, 0)
		if err == nil && n != fd {
			_ = unix.Close(n)
		}
	}
}
