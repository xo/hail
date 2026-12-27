package applet

// Loops sets up loop devices, for losetup and mount. A loop device is a block
// device of Linux whose content is a file.
//
// A path of a request is an absolute path without a symbolic link. Each call
// checks that the device is a loop device before it changes it.
type Loops interface {
	// Free returns the path of a loop device that has no file. The kernel
	// makes a new one when each has a file.
	Free() (string, error)
	// Attach connects a file to a loop device. The caller keeps the device
	// open with the result. Without Keep, the device goes away with its last
	// user.
	Attach(r LoopRequest) (Loop, error)
	// Detach disconnects the file of the device at path. A device with no
	// file is an error that wraps ENXIO.
	Detach(path string) error
	// Status asks the device at path for what /sys does not show. It needs
	// the right to read the device.
	Status(path string) (LoopStatus, error)
	// Keep makes the device at path stay after its last user.
	Keep(path string) error
	// SetCapacity makes the device read the size of its file again.
	SetCapacity(path string) error
	// SetSectorSize changes the size of a sector, in bytes.
	SetSectorSize(path string, size uint64) error
	// SetDirectIO says whether the device reads its file without the cache of
	// the kernel.
	SetDirectIO(path string, on bool) error
	// Remove takes away the device itself. It must have no file.
	Remove(path string) error
}

// LoopRequest asks for a loop device.
type LoopRequest struct {
	// File is the path of the file.
	File string
	// Device is the path of the device to use, or empty for a free one.
	Device string
	// Offset is where the content starts in the file, and SizeLimit is its
	// size, or 0 for all of it.
	Offset, SizeLimit uint64
	// ReadOnly opens the file only to read it.
	ReadOnly bool
	// Keep makes the device stay after its last user. It also makes the
	// node of Device when the kernel does not have that number yet.
	Keep bool
	// PartScan makes the kernel read the table of partitions of the device.
	PartScan bool
	// DirectIO reads the file without the cache of the kernel.
	DirectIO bool
	// SectorSize is the size of a sector in bytes, or 0 for that of the
	// kernel.
	SectorSize uint32
	// Ref is a name for the device, which only [Loops.Status] gives back. It
	// is the path of the file when it is empty.
	Ref string
}

// Loop is a loop device that the process holds open.
type Loop struct {
	// Path is the path of the device.
	Path string
	// ReadOnly is true when the device cannot be written.
	ReadOnly bool
	// Close lets the device go.
	Close func() error
}

// LoopStatus is what a loop device says about its file.
type LoopStatus struct {
	// Major and Minor are the number of the device that the file is on, and
	// Inode is the number of the file.
	Major, Minor uint32
	Inode        uint64
	// Ref is the name of [LoopRequest], cut to 63 bytes.
	Ref string
}
