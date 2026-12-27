// Package usbids holds a copy of usb.ids, the names of the vendors, the devices
// and the classes of USB, and of some values of descriptors. lsusb reads it on a
// system that has no list of its own (D125).
//
// The list comes from the USB ID Repository, https://usb-ids.gowdy.us/. It is under
// the GPL, version 2 or later, or the 3-clause BSD License. hail takes the second,
// which the file LICENSE holds. internal/cmd/deviceids writes list.gz. [Version]
// and [Updated] tell which list it is.
package usbids

import (
	_ "embed" // for list.gz

	"github.com/xo/hail/applets/internal/sysdev"
)

// data holds the list in the form that [sysdev.ReadPacked] reads.
//
//go:embed list.gz
var data string

// Read unpacks the list. An applet calls it only when it needs the names.
func Read() *sysdev.List {
	return sysdev.ReadPacked(data)
}
