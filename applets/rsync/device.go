package rsync

import "runtime"

// splitDevice returns the major and the minor number of dev, as the system
// packs them.
func splitDevice(dev uint64) (major, minor uint32) {
	var a, b uint64
	switch runtime.GOOS {
	case "darwin":
		a, b = dev>>24&0xff, dev&0xffffff
	case "freebsd":
		a, b = dev>>32&0xffffff00|dev>>8&0xff, dev>>24&0xff00|dev&0xffff00ff
	case "netbsd":
		a, b = dev>>8&0xfff, dev>>12&0xfff00|dev&0xff
	case "openbsd":
		a, b = dev>>8&0xff, dev>>8&0xffff00|dev&0xff
	default:
		a, b = dev>>32&0xfffff000|dev>>8&0xfff, dev>>12&0xffffff00|dev&0xff
	}
	return uint32(a), uint32(b)
}

// joinDevice returns the number of the device major and minor.
func joinDevice(major, minor uint32) uint64 {
	a, b := uint64(major), uint64(minor)
	switch runtime.GOOS {
	case "darwin":
		return a<<24 | b&0xffffff
	case "freebsd":
		return (a&0xffffff00)<<32 | (a&0xff)<<8 | (b&0xff00)<<24 | b&0xffff00ff
	case "netbsd":
		return a<<8&0xfff00 | b<<12&0xfff00000 | b&0xff
	case "openbsd":
		return a<<8&0xff00 | b<<8&0xffff0000 | b&0xff
	}
	return (a&0xfffff000)<<32 | (a&0xfff)<<8 | (b&0xffffff00)<<12 | b&0xff
}
