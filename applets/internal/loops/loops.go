// Package loops reads the loop devices of Linux from /sys/block, for losetup
// and mount. The part Loops of the host changes them.
package loops

import (
	"cmp"
	"errors"
	"io"
	"io/fs"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
)

// maxAttr is the most that the package reads of one file of /sys.
const maxAttr = 1 << 16

// ErrOverlap is the error of a file with another loop device on a part of it.
// Two file systems on the same bytes destroy each other.
var ErrOverlap = errors.New("overlapping loop device")

// Device is a loop device.
type Device struct {
	// Name is the name in the kernel, such as loop0.
	Name string
	// Number is the number of the device, as MAJ:MIN, or empty when the
	// system has no such device.
	Number string
	// File is the path of the file, and InUse is false for a device that has
	// none.
	File  string
	InUse bool
	// Offset is where the content starts in the file, and SizeLimit is its
	// size, or 0 for all of it.
	Offset, SizeLimit uint64
	// Sector is the size of a sector, or empty when the system does not say.
	Sector string
	// Autoclear is true for a device that goes away with its last user.
	Autoclear, PartScan, DirectIO, ReadOnly bool
}

// Path returns the path of the device.
func (d *Device) Path() string {
	return "/dev/" + d.Name
}

// attr returns the value of an attribute of the device.
func attr(inv *applet.Invocation, device, name string) (string, bool) {
	f, err := inv.Open("/sys/block/" + device + "/" + name)
	if err != nil {
		return "", false
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxAttr))
	return strings.TrimSuffix(string(b), "\n"), err == nil
}

// BackingFile returns the path of the file of the device with the name, such
// as loop0.
func BackingFile(inv *applet.Invocation, name string) (string, bool) {
	return attr(inv, name, "loop/backing_file")
}

// Get returns the device with the name.
func Get(inv *applet.Invocation, name string) Device {
	d := Device{Name: name}
	d.Number, _ = attr(inv, name, "dev")
	d.File, d.InUse = BackingFile(inv, name)
	number := func(name string) uint64 {
		s, _ := attr(inv, d.Name, name)
		n, _ := strconv.ParseUint(s, 10, 64)
		return n
	}
	d.ReadOnly = number("ro") == 1
	d.Sector, _ = attr(inv, name, "queue/logical_block_size")
	if d.InUse {
		d.Offset, d.SizeLimit = number("loop/offset"), number("loop/sizelimit")
		d.Autoclear, d.PartScan, d.DirectIO = number("loop/autoclear") == 1, number("loop/partscan") == 1, number("loop/dio") == 1
	}
	return d
}

// List returns the devices that have a file, in the order of their numbers.
// The error wraps [errors.ErrUnsupported] on a system without /sys/block.
func List(inv *applet.Invocation) ([]Device, error) {
	fsys, name, err := inv.Resolve("/sys/block")
	if err != nil {
		return nil, err
	}
	entries, err := fs.ReadDir(fsys, name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, errors.ErrUnsupported
	}
	if err != nil {
		return nil, err
	}
	var list []Device
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), "loop") {
			continue
		}
		if d := Get(inv, e.Name()); d.InUse {
			list = append(list, d)
		}
	}
	slices.SortFunc(list, func(a, b Device) int {
		return cmp.Or(len(a.Name)-len(b.Name), strings.Compare(a.Name, b.Name))
	})
	return list, nil
}

// Find returns the open device that shows the part of the file p already. The
// path of the result is empty when there is none. The error is ErrOverlap when
// a device shows another part that has bytes of this one.
func Find(inv *applet.Invocation, p string, offset, sizeLimit uint64) (applet.Loop, error) {
	list, _ := List(inv)
	for _, d := range list {
		if d.File != p {
			continue
		}
		if d.Offset != offset || d.SizeLimit != sizeLimit {
			if (d.SizeLimit == 0 || offset < d.Offset+d.SizeLimit) && (sizeLimit == 0 || d.Offset < offset+sizeLimit) {
				return applet.Loop{}, ErrOverlap
			}
			continue
		}
		// The open device keeps its file until the caller is done.
		f, err := inv.Open(d.Path())
		if err != nil {
			return applet.Loop{}, err
		}
		if again, ok := BackingFile(inv, d.Name); !ok || again != p {
			f.Close()
			continue
		}
		return applet.Loop{Path: d.Path(), ReadOnly: d.ReadOnly, Close: f.Close}, nil
	}
	return applet.Loop{}, nil
}

// Detach disconnects the file of the device at path. A device that the kernel
// cleared itself has no file, which is no error.
func Detach(inv *applet.Invocation, path string) error {
	if inv.Host.Loops == nil {
		return errors.ErrUnsupported
	}
	if err := inv.Host.Loops.Detach(path); err != nil && !errors.Is(err, syscall.ENXIO) {
		return err
	}
	return nil
}
