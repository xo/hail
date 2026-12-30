package vfs

import "encoding/binary"

// Deduper is a file that can share the blocks of another file.
type Deduper interface {
	// Dedupe makes the first size bytes of the file use the blocks of the
	// same bytes of src, when both hold the same data.
	Dedupe(src File, size int64) (same bool, err error)
}

// Dedupe makes the first size bytes of the open file dst use the blocks of the
// same bytes of the open file src, as the ioctl FIDEDUPERANGE of Linux does.
// The file system compares the data while it holds both files, so a file that
// changes at the same time keeps its data. same is false when the data differ,
// and nothing changes then. The owner, the mode and the times of dst stay.
//
// Dedupe fails with an error that wraps errors.ErrUnsupported on a system
// without the call, and with an error of the system on a file system that
// cannot share blocks.
func Dedupe(dst, src File, size int64) (same bool, err error) {
	if d, ok := dst.(Deduper); ok {
		return d.Dedupe(src, size)
	}
	return dedupe(dst, src, size)
}

// SharesBlocks reports whether the open files a and b use the same blocks for
// all of their data. It fails with an error that wraps errors.ErrUnsupported on
// a system that does not show the blocks of a file.
func SharesBlocks(a, b File) (bool, error) {
	return sharesBlocks(a, b)
}

// The sizes and the flags of the ioctl FS_IOC_FIEMAP of Linux, from
// linux/fiemap.h.
const (
	fiemapHeader = 32
	fiemapExtent = 56

	// fiemapSync writes the data of the file to the disk first.
	fiemapSync = 0x1
	// extentLast marks the last extent of a file.
	extentLast = 0x1
	// extentOpaque has the flags of an extent whose place is not known,
	// or that has no blocks of its own: UNKNOWN, DELALLOC, NOT_ALIGNED,
	// DATA_INLINE and DATA_TAIL.
	extentOpaque = 0x2 | 0x4 | 0x100 | 0x200 | 0x400
)

// extent is one run of blocks of a file.
type extent struct {
	logical, physical, length uint64
	flags                     uint32
}

// parseExtents returns the extents in the answer buf of FS_IOC_FIEMAP.
func parseExtents(buf []byte) []extent {
	if len(buf) < fiemapHeader {
		return nil
	}
	n := int(min(binary.NativeEndian.Uint32(buf[20:]), uint32((len(buf)-fiemapHeader)/fiemapExtent)))
	list := make([]extent, 0, n)
	for i := range n {
		b := buf[fiemapHeader+i*fiemapExtent:]
		list = append(list, extent{
			logical:  binary.NativeEndian.Uint64(b),
			physical: binary.NativeEndian.Uint64(b[8:]),
			length:   binary.NativeEndian.Uint64(b[16:]),
			flags:    binary.NativeEndian.Uint32(b[40:]),
		})
	}
	return list
}

// sameExtents reports whether the lists a and b name the same blocks, and
// whether both hold the last extent of a file.
func sameExtents(a, b []extent) (same, last bool) {
	if len(a) != len(b) || len(a) == 0 {
		return false, false
	}
	for i := range a {
		x, y := a[i], b[i]
		if x.flags&extentOpaque != 0 || y.flags&extentOpaque != 0 ||
			x.logical != y.logical || x.physical != y.physical || x.length != y.length {
			return false, false
		}
	}
	return true, a[len(a)-1].flags&extentLast != 0
}
