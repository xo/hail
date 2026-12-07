//go:build unix && !wasip2

package applet

import "golang.org/x/sys/unix"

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
