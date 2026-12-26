//go:build !windows

package applet

// hostSCSI returns nil. Linux gives the devices under /sys/bus/scsi. The BSD
// systems and macOS have other addresses, which hail does not read.
func hostSCSI() SCSIBus {
	return nil
}
