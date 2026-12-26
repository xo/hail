//go:build unix && !wasip2

package applet

import (
	"io"

	"golang.org/x/sys/unix"
)

// processDescriptors gives the descriptors of the process above 2, for an
// applet that runs as a whole process.
type processDescriptors struct{}

// Descriptor returns the descriptor fd of the process, when it is open.
// It is not an *os.File, whose finalizer would close the descriptor.
func (processDescriptors) Descriptor(fd int) (any, bool) {
	if fd < 0 {
		return nil, false
	}
	if _, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0); err != nil {
		return nil, false
	}
	return RawDescriptor(fd), true
}

// Read reads from the descriptor. An interrupted call starts again.
func (d RawDescriptor) Read(p []byte) (int, error) {
	for {
		n, err := unix.Read(int(d), p)
		switch {
		case err == unix.EINTR:
			continue
		case err != nil:
			return 0, err
		case n == 0 && len(p) > 0:
			return 0, io.EOF
		}
		return n, nil
	}
}

// Write writes the whole of p to the descriptor. An interrupted call starts
// again.
func (d RawDescriptor) Write(p []byte) (int, error) {
	done := 0
	for done < len(p) {
		n, err := unix.Write(int(d), p[done:])
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			return done, err
		}
		done += n
	}
	return done, nil
}
