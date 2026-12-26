//go:build !darwin && !freebsd && !netbsd && !openbsd && !windows

package applet

// hostUSB returns nil. Linux gives the devices under /sys/bus/usb, and the
// other systems have none.
func hostUSB() USBBus {
	return nil
}
