// Package pciids holds a copy of pci.ids, the names of the vendors, the devices,
// the cards and the classes of PCI. lspci reads it on a system that has no list
// of its own (D125).
//
// The list comes from the PCI ID Project, https://pci-ids.ucw.cz/. It is under the
// GPL, version 2 or later, or the 3-clause BSD License. hail takes the second,
// which the file LICENSE holds. internal/cmd/deviceids writes list.gz. [Version]
// and [Updated] tell which list it is.
package pciids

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
