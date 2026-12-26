package applet

// Descriptors gives the descriptors of an invocation above 2, such as the
// descriptor 9 of "exec 9>lock; flock 9". The shell gives the descriptors
// of the command. A whole process gives its own.
type Descriptors interface {
	// Descriptor returns the file of the descriptor fd, or false when
	// fd is not open.
	Descriptor(fd int) (any, bool)
}

// RawDescriptor is a descriptor of the process that the applet does not
// own. It gives its number, reads and writes, and never closes it.
type RawDescriptor int

// Fd returns the number of the descriptor.
func (d RawDescriptor) Fd() uintptr {
	return uintptr(d)
}

// Descriptor returns the file of the descriptor fd of inv: Stdin, Stdout
// or Stderr for 0, 1 and 2, and a file of inv.Descriptors above 2. It
// returns false when the descriptor is not open. A caller asserts the
// method that it needs on the file, such as Fd() uintptr.
func (inv *Invocation) Descriptor(fd int) (any, bool) {
	switch {
	case fd == 0:
		return inv.Stdin, inv.Stdin != nil
	case fd == 1:
		return inv.Stdout, inv.Stdout != nil
	case fd == 2:
		return inv.Stderr, inv.Stderr != nil
	case fd > 2 && inv.Descriptors != nil:
		return inv.Descriptors.Descriptor(fd)
	}
	return nil, false
}
