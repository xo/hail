//go:build !darwin && !freebsd && !netbsd && !openbsd && !windows

package applet

// hostPCI returns nil. Linux gives the devices under /sys/bus/pci, and the
// other systems have none.
func hostPCI() PCIBus {
	return nil
}
